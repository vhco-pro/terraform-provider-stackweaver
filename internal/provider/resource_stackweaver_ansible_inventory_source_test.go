// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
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
