// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestInventorySourceSyncTimeoutSchema pins D2: sync_timeout defaults to 0 (inherit) and accepts 0
// to 86400 seconds.
func TestInventorySourceSyncTimeoutSchema(t *testing.T) {
	var resp fwresource.SchemaResponse
	NewAnsibleInventorySourceResource().Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
	attr, ok := resp.Schema.Attributes["sync_timeout"].(schema.Int64Attribute)
	if !ok {
		t.Fatalf("sync_timeout is missing or not an Int64Attribute: %T", resp.Schema.Attributes["sync_timeout"])
	}
	if !attr.Optional || !attr.Computed || attr.Default == nil {
		t.Fatalf("sync_timeout optional=%v computed=%v default=%v, want optional, computed, default 0", attr.Optional, attr.Computed, attr.Default)
	}
	var def defaults.Int64Response
	attr.Default.DefaultInt64(context.Background(), defaults.Int64Request{}, &def)
	if def.PlanValue.ValueInt64() != 0 {
		t.Errorf("default = %v, want 0", def.PlanValue)
	}
	for _, tc := range []struct {
		v     int64
		valid bool
	}{{-1, false}, {0, true}, {86400, true}, {86401, false}} {
		var diags int
		for _, v := range attr.Validators {
			var vr validator.Int64Response
			v.ValidateInt64(context.Background(), validator.Int64Request{ConfigValue: types.Int64Value(tc.v)}, &vr)
			diags += vr.Diagnostics.ErrorsCount()
		}
		if (diags == 0) != tc.valid {
			t.Errorf("sync_timeout = %d: errors %d, want valid=%v", tc.v, diags, tc.valid)
		}
	}
}

func testAccInventorySourceRunSettingsConfig(org, image, binding string, syncTimeout *int) string {
	settings := ""
	if image != "" {
		settings += fmt.Sprintf("  run_image_id        = %q\n", image)
	}
	if binding != "" {
		settings += fmt.Sprintf("  identity_binding_id = %q\n", binding)
	}
	if syncTimeout != nil {
		settings += fmt.Sprintf("  sync_timeout        = %d\n", *syncTimeout)
	}
	return testAccRunNames(fmt.Sprintf(`
resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = "tf-acc-src-run-settings"
}

resource "stackweaver_ansible_inventory_source" "src" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "tf-acc-src-run-settings"
  source_type  = "aws"
%[2]s}
`, org, settings))
}

// TestAccStackweaverAnsibleInventorySource_runSettings proves AC-01 for inventory sources.
func TestAccStackweaverAnsibleInventorySource_runSettings(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	images, _, bindings := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_inventory_source.src"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccInventorySourceRunSettingsConfig(org, images[0], bindings[0], nil),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("run_image_id"), knownvalue.StringExact(images[0])),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.StringExact(bindings[0])),
				},
			},
			{
				Config: testAccInventorySourceRunSettingsConfig(org, images[1], bindings[1], nil),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("run_image_id"), knownvalue.StringExact(images[1])),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.StringExact(bindings[1])),
				},
			},
			{
				// Uppercase spellings of the same run image and binding UUIDs apply, state keeps them,
				// and the refresh after plans no change (R-29 F-06).
				Config: testAccInventorySourceRunSettingsConfig(org, strings.ToUpper(images[1]), strings.ToUpper(bindings[1]), nil),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("run_image_id"), knownvalue.StringExact(strings.ToUpper(images[1]))),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.StringExact(strings.ToUpper(bindings[1]))),
				},
			},
			{
				Config:   testAccInventorySourceRunSettingsConfig(org, strings.ToUpper(images[1]), strings.ToUpper(bindings[1]), nil),
				PlanOnly: true,
			},
			{
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", nil),
				Check:  testAccCheckLevelRefsCleared(addr, "/ansible/inventory-sources/%s"),
			},
			{
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleInventorySource_syncTimeout proves AC-02: set, change and remove
// sync_timeout, removal returning it to 0.
func TestAccStackweaverAnsibleInventorySource_syncTimeout(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_inventory_source.src"
	v600, v1200, v86401 := 600, 1200, 86401

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", &v600),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("sync_timeout"), knownvalue.Int64Exact(600)),
				},
			},
			{
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", &v1200),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("sync_timeout"), knownvalue.Int64Exact(1200)),
				},
			},
			{
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", nil),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("sync_timeout"), knownvalue.Int64Exact(0)),
				},
			},
			{
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// A known value out of range fails at plan with the API's sentence (R-13 F-01).
				Config:      testAccInventorySourceRunSettingsConfig(org, "", "", &v86401),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(syncTimeoutRefusalPattern),
			},
			{
				// A value only known at apply, from terraform_data, fails there before the update.
				Config: strings.Replace(testAccInventorySourceRunSettingsConfig(org, "", "", &v86401),
					"sync_timeout        = 86401", "sync_timeout        = terraform_data.timeout.output", 1) + `
resource "terraform_data" "timeout" {
  input = 86401
}
`,
				ExpectError: regexp.MustCompile(syncTimeoutRefusalPattern),
			},
			{
				// The update never reached Stackweaver: the source still reads 0 and plans no change
				// (only the terraform_data the failed step created is destroyed).
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop)},
				},
				Check: func(s *terraform.State) error {
					id := s.RootModule().Resources[addr].Primary.ID
					out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventory-sources/"+id, nil, os.Getenv("TFE_TOKEN"))
					if err != nil {
						return fmt.Errorf("reading the source: %w", err)
					}
					if status != http.StatusOK {
						return fmt.Errorf("reading the source: status %d", status)
					}
					if got := testAccAttribute(out, "sync-timeout"); got != float64(0) {
						return fmt.Errorf("API sync-timeout = %v, want 0", got)
					}
					return nil
				},
			},
		},
	})
}

// syncTimeoutRefusalPattern matches the sync_timeout refusal as Terraform prints it.
var syncTimeoutRefusalPattern = strings.Join(strings.Fields(
	`sync-timeout must be zero \(inherit\) or a number of seconds up to 86400 \(24 hours\)\. Set sync_timeout between 0 and 86400\.`), `\s+`)

// TestAccStackweaverAnsibleInventorySource_upgradeKeepsAPISettings proves the README's upgrade
// guidance (R-13 F-02): a source managed by provider 0.4.1 (the newest release in the Terraform Registry), which has no run image, identity binding
// or sync timeout arguments, gets them set through the API. After the upgrade, a configuration that
// leaves them out plans to clear them; adding the values already set makes the plan empty and the
// API keeps them.
func TestAccStackweaverAnsibleInventorySource_upgradeKeepsAPISettings(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	images, _, bindings := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_inventory_source.src"
	v900 := 900
	var sourceID string

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccInventorySourceRunSettingsConfig(org, "", "", nil),
				Check: func(s *terraform.State) error {
					sourceID = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
			},
			{
				// Set through the API while the old provider managed the source; the upgraded
				// provider, with the arguments left out, plans to clear them.
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/inventory-sources/"+sourceID, map[string]any{
						"data": map[string]any{"type": "inventory-sources", "attributes": map[string]any{
							"run-image-id": images[0], "identity-binding-id": bindings[0], "sync-timeout": 900,
						}},
					}, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						t.Fatalf("setting the source's settings through the API: status %d, %v", status, err)
					}
				},
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   testAccInventorySourceRunSettingsConfig(org, "", "", nil),
				PlanOnly:                 true,
				ExpectNonEmptyPlan:       true,
			},
			{
				// With the values already set added to the configuration, nothing changes.
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   testAccInventorySourceRunSettingsConfig(org, images[0], bindings[0], &v900),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop)},
				},
				Check: func(*terraform.State) error {
					out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventory-sources/"+sourceID, nil, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						return fmt.Errorf("reading the source: status %d: %w", status, err)
					}
					if testAccAttribute(out, "sync-timeout") != float64(900) || testAccAttribute(out, "run-image-id") != images[0] || testAccAttribute(out, "identity-binding-id") != bindings[0] {
						return fmt.Errorf("API settings = %v, %v, %v; want 900, %s, %s", testAccAttribute(out, "sync-timeout"),
							testAccAttribute(out, "run-image-id"), testAccAttribute(out, "identity-binding-id"), images[0], bindings[0])
					}
					return nil
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved proves AC-07: a source the published
// provider created plans no change under this provider, and a configuration that still sets
// sync_schedule fails at plan with Terraform's unsupported argument error.
func TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	org := testAccOrganization()
	name := testAccName("inv-nosync")
	config := func(extra string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory_source" "src" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[2]q
  source_type  = "aws"
%[3]s}
`, org, name, extra)
	}
	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.10.1"},
				},
				Config: config(""),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				}},
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config("  sync_schedule = \"0 * * * *\"\n"),
				PlanOnly:                 true,
				ExpectError:              regexp.MustCompile(`Unsupported\s+argument`),
			},
			{
				// The test's destroy runs with the last configuration, so it ends on a valid one.
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config(""),
				PlanOnly:                 true,
			},
		},
	})
}

// TestAccStackweaverAnsibleInventorySource_enabledVariable proves the enabled variable of a source
// (#120): both arguments set, the value removed alone, then the
// variable. After each step the API and the refreshed state hold what the configuration states and
// the next plan is empty.
func TestAccStackweaverAnsibleInventorySource_enabledVariable(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_inventory_source.src"
	config := func(arguments string) string {
		return testAccRunNames(fmt.Sprintf(`
resource "stackweaver_ansible_inventory" "inv" {
  organization = %q
  name         = "tf-acc-src-enabled-variable"
}

resource "stackweaver_ansible_inventory_source" "src" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "tf-acc-src-enabled-variable"
  source_type  = "aws"
%s}
`, org, arguments))
	}
	const variable = "  enabled_var   = \"state.name\"\n"
	const value = "  enabled_value = \"running\"\n"

	steps := []resource.TestStep{{
		Config:      config(value),
		PlanOnly:    true,
		ExpectError: regexp.MustCompile(`enabled_value\s+needs\s+enabled_var`),
	}}
	for _, want := range []struct{ arguments, variable, value string }{
		{variable + value, "state.name", "running"},
		{variable, "state.name", ""},
		{variable + value, "state.name", "running"},
		{"", "", ""},
	} {
		inState := []statecheck.StateCheck{
			statecheck.ExpectKnownValue(addr, tfjsonpath.New("enabled_var"), knownvalue.StringExact(want.variable)),
			statecheck.ExpectKnownValue(addr, tfjsonpath.New("enabled_value"), knownvalue.StringExact(want.value)),
		}
		inAPI := func(s *terraform.State) error {
			id := s.RootModule().Resources[addr].Primary.ID
			doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventory-sources/"+id, nil, os.Getenv("TFE_TOKEN"))
			if err != nil {
				return fmt.Errorf("reading the source: %w", err)
			}
			if status != http.StatusOK {
				return fmt.Errorf("reading the source: status %d", status)
			}
			if gotVar, gotValue := testAccAttribute(doc, "enabled-var"), testAccAttribute(doc, "enabled-value"); gotVar != want.variable || gotValue != want.value {
				return fmt.Errorf("API enabled-var, enabled-value = %v, %v, want %q, %q", gotVar, gotValue, want.variable, want.value)
			}
			return nil
		}
		steps = append(steps,
			resource.TestStep{Config: config(want.arguments), ConfigStateChecks: inState, Check: inAPI},
			resource.TestStep{RefreshState: true},
			resource.TestStep{
				Config:            config(want.arguments),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				ConfigStateChecks: inState,
			},
		)
	}

	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccStackweaverProviders(), Steps: steps})
}

// TestInventorySourceEnabledValueNeedsVariable pins the plan-time refusal: Stackweaver clears the
// value with the variable, so a value alone would never settle. An unknown variable is left to the
// API.
func TestInventorySourceEnabledValueNeedsVariable(t *testing.T) {
	for _, tc := range []struct {
		name            string
		variable, value types.String
		refused         bool
	}{
		{"both", types.StringValue("state.name"), types.StringValue("running"), false},
		{"neither", types.StringNull(), types.StringNull(), false},
		{"an empty value alone", types.StringNull(), types.StringValue(""), false},
		{"a value alone", types.StringNull(), types.StringValue("running"), true},
		{"a value with an empty variable", types.StringValue(""), types.StringValue("running"), true},
		{"a value with an unknown variable", types.StringUnknown(), types.StringValue("running"), false},
		{"an unknown value alone", types.StringNull(), types.StringUnknown(), false},
	} {
		if got := enabledValueError(tc.variable, tc.value) != ""; got != tc.refused {
			t.Errorf("%s: refused = %v, want %v", tc.name, got, tc.refused)
		}
	}
}

// TestInventorySourceAddressAndFilterSchema pins the schema contract for hostname_var and
// instance_filters: hostname_var has no default so Stackweaver chooses auto on cloud sources and
// keeps the stored value when left out; instance_filters is marked deprecated for cloud sources
// and points to config.
func TestInventorySourceAddressAndFilterSchema(t *testing.T) {
	var resp fwresource.SchemaResponse
	NewAnsibleInventorySourceResource().Schema(context.Background(), fwresource.SchemaRequest{}, &resp)

	hv, ok := resp.Schema.Attributes["hostname_var"].(schema.StringAttribute)
	if !ok {
		t.Fatalf("hostname_var is missing or not a StringAttribute: %T", resp.Schema.Attributes["hostname_var"])
	}
	if !hv.Optional || !hv.Computed || hv.Default != nil {
		t.Fatalf("hostname_var optional=%v computed=%v default=%v, want optional, computed, no default", hv.Optional, hv.Computed, hv.Default)
	}
	if len(hv.PlanModifiers) == 0 {
		t.Error("hostname_var needs UseStateForUnknown so omitting it plans no change")
	}
	for _, token := range []string{"auto", "public_ip", "private_ip", "name", "dns_name"} {
		if !strings.Contains(hv.Description, token) {
			t.Errorf("hostname_var description %q does not name %q", hv.Description, token)
		}
	}

	filters, ok := resp.Schema.Attributes["instance_filters"].(schema.StringAttribute)
	if !ok {
		t.Fatalf("instance_filters is missing or not a StringAttribute: %T", resp.Schema.Attributes["instance_filters"])
	}
	lower := strings.ToLower(filters.Description)
	for _, token := range []string{"deprecated", "aws", "azure", "gcp", "config"} {
		if !strings.Contains(lower, token) {
			t.Errorf("instance_filters description %q does not mention %q", filters.Description, token)
		}
	}
}

// TestInventorySourceAddressLifecycle exercises Create and Update on NewAnsibleInventorySourceResource
// against a fake API: an omitted hostname_var sends nothing and reads back auto, an unrelated update
// leaves hostname_var, group_by_tag and instance_filters unsent, changing hostname_var sends only the
// new value, and a 400 refusal on instance_filters reaches the diagnostic with the API's text.
func TestInventorySourceAddressLifecycle(t *testing.T) {
	var lastMethod string
	var lastAttrs map[string]any
	storedHostname := "auto"
	refuseFilters := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var doc struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &doc)
		lastMethod = req.Method
		lastAttrs = doc.Data.Attributes
		w.Header().Set("Content-Type", "application/vnd.api+json")
		if refuseFilters {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"errors":[{"status":"400","title":"Bad Request","detail":"instance-filters is not supported on aws sources; set filters in config"}]}`)
			return
		}
		if v, ok := doc.Data.Attributes["hostname-var"].(string); ok && v != "" {
			storedHostname = v
		}
		_, _ = fmt.Fprintf(w, `{"data":{"id":"src-1","type":"inventory-sources","attributes":{
  "name":"aws-ec2","description":%q,"source-type":"aws","config":{},"update-on-launch":true,
  "update-cache-timeout":0,"overwrite":false,"overwrite-vars":false,"verbosity":0,
  "group-by-instance-id":false,"group-by-region":true,"group-by-availability-zone":false,
  "group-by-tag":"","hostname-var":%q,"instance-filters":"","enabled":true,"sync-timeout":0,
  "enabled-var":"","enabled-value":"","status":"never_synced","last-sync-at":null,
  "last-sync-error":"","last-sync-log":"","hosts-count":0
},"relationships":{"inventory":{"data":{"id":"inv-1","type":"ansible-inventories"}}}}}`,
			fmt.Sprint(doc.Data.Attributes["description"]), storedHostname)
	}))
	t.Cleanup(srv.Close)

	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r := NewAnsibleInventorySourceResource().(*resourceStackweaverAnsibleInventorySource)
	r.Configure(ctx, fwresource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &fwresource.ConfigureResponse{})
	var sr fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &sr)

	base := map[string]any{
		"id": updateUnknown{}, "inventory_id": "inv-1", "name": "aws-ec2", "description": "",
		"source_type": "aws", "config": "{}", "update_on_launch": true, "update_cache_timeout": int64(0),
		"overwrite": false, "overwrite_vars": false, "verbosity": int64(0),
		"group_by_instance_id": false, "group_by_region": true, "group_by_availability_zone": false,
		"group_by_tag": "", "hostname_var": updateUnknown{}, "instance_filters": "", "enabled": true,
		"sync_timeout": int64(0), "enabled_var": "", "enabled_value": "",
		"status": updateUnknown{}, "last_sync_at": updateUnknown{}, "last_sync_error": updateUnknown{},
		"last_sync_log": updateUnknown{}, "hosts_count": updateUnknown{},
	}
	createPlan := updateValue(t, sr.Schema, base)
	createResp := &fwresource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: createPlan}}
	r.Create(ctx, fwresource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: createPlan},
		Config: tfsdk.Config{Schema: sr.Schema, Raw: createPlan},
	}, createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatalf("create: %v", createResp.Diagnostics)
	}
	if lastMethod != http.MethodPost {
		t.Fatalf("method = %s, want POST", lastMethod)
	}
	for _, k := range []string{"hostname-var", "group-by-tag", "instance-filters"} {
		if _, sent := lastAttrs[k]; sent {
			t.Errorf("create sent %s = %v when omitted", k, lastAttrs[k])
		}
	}
	var hv types.String
	createResp.Diagnostics.Append(createResp.State.GetAttribute(ctx, path.Root("hostname_var"), &hv)...)
	if hv.ValueString() != "auto" {
		t.Fatalf("state hostname_var after create = %q, want auto", hv.ValueString())
	}

	// An unrelated description update leaves hostname-var, group-by-tag and instance-filters unsent.
	stateValues := map[string]any{}
	for k, v := range base {
		stateValues[k] = v
	}
	stateValues["id"] = "src-1"
	stateValues["hostname_var"] = "auto"
	stateValues["status"] = "never_synced"
	stateValues["last_sync_at"] = ""
	stateValues["last_sync_error"] = ""
	stateValues["last_sync_log"] = ""
	stateValues["hosts_count"] = int64(0)
	prior := updateValue(t, sr.Schema, stateValues)

	descValues := map[string]any{}
	for k, v := range stateValues {
		descValues[k] = v
	}
	descValues["description"] = "updated"
	descPlan := updateValue(t, sr.Schema, descValues)
	updResp := &fwresource.UpdateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: prior}}
	r.Update(ctx, fwresource.UpdateRequest{
		State:  tfsdk.State{Schema: sr.Schema, Raw: prior},
		Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: descPlan},
		Config: tfsdk.Config{Schema: sr.Schema, Raw: descPlan},
	}, updResp)
	if updResp.Diagnostics.HasError() {
		t.Fatalf("unrelated update: %v", updResp.Diagnostics)
	}
	for _, k := range []string{"hostname-var", "group-by-tag", "instance-filters"} {
		if _, sent := lastAttrs[k]; sent {
			t.Errorf("unrelated update sent %s = %v", k, lastAttrs[k])
		}
	}

	// Changing hostname_var sends only hostname-var and stores private_ip.
	hvValues := map[string]any{}
	for k, v := range descValues {
		hvValues[k] = v
	}
	hvValues["hostname_var"] = "private_ip"
	hvPlan := updateValue(t, sr.Schema, hvValues)
	updResp2 := &fwresource.UpdateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: descPlan}}
	r.Update(ctx, fwresource.UpdateRequest{
		State:  tfsdk.State{Schema: sr.Schema, Raw: descPlan},
		Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: hvPlan},
		Config: tfsdk.Config{Schema: sr.Schema, Raw: hvPlan},
	}, updResp2)
	if updResp2.Diagnostics.HasError() {
		t.Fatalf("hostname_var update: %v", updResp2.Diagnostics)
	}
	if lastAttrs["hostname-var"] != "private_ip" || len(lastAttrs) != 1 {
		t.Errorf("hostname_var update sent %v, want only hostname-var=private_ip", lastAttrs)
	}
	updResp2.Diagnostics.Append(updResp2.State.GetAttribute(ctx, path.Root("hostname_var"), &hv)...)
	if hv.ValueString() != "private_ip" {
		t.Fatalf("state hostname_var after update = %q, want private_ip", hv.ValueString())
	}

	// A 400 refusal on instance_filters reaches the diagnostic with the API's message.
	refuseFilters = true
	badValues := map[string]any{}
	for k, v := range base {
		badValues[k] = v
	}
	badValues["instance_filters"] = `[{"Name":"tag:Env","Values":["prod"]}]`
	badPlan := updateValue(t, sr.Schema, badValues)
	badResp := &fwresource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: badPlan}}
	r.Create(ctx, fwresource.CreateRequest{
		Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: badPlan},
		Config: tfsdk.Config{Schema: sr.Schema, Raw: badPlan},
	}, badResp)
	if !badResp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(badResp.Diagnostics), "instance-filters is not supported on aws sources; set filters in config") {
		t.Fatalf("400 diagnostics = %v, want the API's instance-filters refusal", badResp.Diagnostics)
	}
}

// TestAccStackweaverAnsibleInventorySource_addressOptions proves hostname_var and instance_filters
// on a live Stackweaver API: an AWS source without hostname_var reads auto and plans empty, setting
// hostname_var updates it, removing hostname_var keeps the stored address with an empty plan, and a
// non-empty instance_filters on an AWS source fails with the API's 400 error.
func TestAccStackweaverAnsibleInventorySource_addressOptions(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_inventory_source.src"
	config := func(extra string) string {
		return testAccRunNames(fmt.Sprintf(`
resource "stackweaver_ansible_inventory" "inv" {
  organization = %q
  name         = "tf-acc-src-address-options"
  type         = "dynamic"
}

resource "stackweaver_ansible_inventory_source" "src" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "tf-acc-src-address-options"
  source_type  = "aws"
%s}
`, org, extra))
	}
	checkAPI := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id := s.RootModule().Resources[addr].Primary.ID
			doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventory-sources/"+id, nil, os.Getenv("TFE_TOKEN"))
			if err != nil {
				return fmt.Errorf("reading the source: %w", err)
			}
			if status != http.StatusOK {
				return fmt.Errorf("reading the source: status %d", status)
			}
			if got := testAccAttribute(doc, "hostname-var"); got != want {
				return fmt.Errorf("API hostname-var = %v, want %q", got, want)
			}
			return nil
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("hostname_var"), knownvalue.StringExact("auto")),
				},
				Check: checkAPI("auto"),
			},
			{
				Config: config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: config("  hostname_var = \"private_ip\"\n"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("hostname_var"), knownvalue.StringExact("private_ip")),
				},
				Check: checkAPI("private_ip"),
			},
			{
				// Removing hostname_var keeps the stored value and plans no change.
				Config: config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("hostname_var"), knownvalue.StringExact("private_ip")),
				},
				Check: checkAPI("private_ip"),
			},
			{
				Config: config("  hostname_var = \"auto\"\n"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("hostname_var"), knownvalue.StringExact("auto")),
				},
				Check: checkAPI("auto"),
			},
			{
				Config:      config("  instance_filters = \"[{\\\"Name\\\":\\\"tag:Env\\\",\\\"Values\\\":[\\\"prod\\\"]}]\"\n"),
				ExpectError: regexp.MustCompile(`(?i)instance[-_]filters|config`),
			},
		},
	})
}
