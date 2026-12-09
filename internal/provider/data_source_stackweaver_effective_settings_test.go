// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestEffectiveSettingsDataSourceSchema(t *testing.T) {
	s := dataSourceSchema(t, NewEffectiveSettingsDataSource())
	for _, k := range []string{"object", "id"} {
		if a := s.Attributes[k]; a == nil || !a.IsRequired() {
			t.Errorf("%s must be Required", k)
		}
	}
	if a := s.Attributes["settings"]; a == nil || !a.IsComputed() {
		t.Error("settings must be Computed")
	}
	obj, ok := s.Attributes["object"].(schema.StringAttribute)
	if !ok {
		t.Fatal("object is not a string attribute")
	}
	accepts := func(v string) bool {
		for _, val := range obj.Validators {
			resp := &validator.StringResponse{}
			val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("object"), ConfigValue: types.StringValue(v)}, resp)
			if resp.Diagnostics.HasError() {
				return false
			}
		}
		return true
	}
	for v, want := range map[string]bool{"workspace": true, "job_template": true, "inventory_source": true, "inventory": true, "project": false, "": false} {
		if got := accepts(v); got != want {
			t.Errorf("object %q accepted = %v, want %v", v, got, want)
		}
	}
}

// effectiveSettings reads the data source for object and id against a server answering response
// and returns the request it sent and the settings it stored, as "value|level" by name.
func effectiveSettings(t *testing.T, object, id, response string) (string, map[string]string) {
	t.Helper()
	rec := &seamRecorder{response: response}
	meta := newSeamClient(t, rec)
	resp := readFrameworkDataSource(t, NewEffectiveSettingsDataSource(), meta, map[string]tftypes.Value{
		"object": tftypes.NewValue(tftypes.String, object),
		"id":     tftypes.NewValue(tftypes.String, id),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var settings map[string]struct {
		Value types.String `tfsdk:"value"`
		Level types.String `tfsdk:"level"`
	}
	resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root("settings"), &settings)...)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	out := map[string]string{}
	for k, v := range settings {
		level := v.Level.ValueString()
		if v.Level.IsNull() {
			level = "<null>"
		}
		out[k] = v.Value.ValueString() + "|" + level
	}
	return rec.requests[0], out
}

func TestEffectiveSettingsDataSourceKinds(t *testing.T) {
	full := `{"data":{"id":"x","type":"effective-settings","attributes":{
"execution-mode":{"value":"agent","level":"project"},
"agent-pool-id":{"value":"apool-1","level":"project"},
"tofu-version":{"value":"1.9.0","level":"deployment"},
"run-timeout":{"value":3600,"level":"organization"},
"run-image-id":{"value":null,"level":"deployment"},
"identity-binding-id":{"value":"ib-1","level":"organization"}}}}`
	template := `{"data":{"id":"x","type":"effective-settings","attributes":{
"agent-pool-id":{"value":null,"level":"organization"},
"run-timeout":{"value":7200,"level":"organization"},
"run-image-id":{"value":"ri-1","level":"job-template"},
"identity-binding-id":{"value":null,"level":"deployment"}}}}`
	source := `{"data":{"id":"x","type":"effective-settings","attributes":{
"run-timeout":{"value":900,"level":"inventory-source"},
"run-image-id":{"value":null,"level":"deployment"},
"identity-binding-id":{"value":"ib-2","level":"project"}}}}`
	inventory := `{"data":{"id":"x","type":"effective-settings","attributes":{
"identity-binding-id":{"value":"ib-1","level":"organization"}}}}`

	cases := []struct {
		object, id, response, request string
		want                          map[string]string
	}{
		{"workspace", "ws-1", full, "GET /api/v2/workspaces/ws-1/effective-settings", map[string]string{
			"execution_mode": "agent|project", "agent_pool_id": "apool-1|project", "tofu_version": "1.9.0|deployment",
			"run_timeout": "3600|organization", "run_image_id": "|deployment", "identity_binding_id": "ib-1|organization",
		}},
		{"job_template", "jt-1", template, "GET /api/v2/ansible/job-templates/jt-1/effective-settings", map[string]string{
			"agent_pool_id": "|organization", "run_timeout": "7200|organization", "run_image_id": "ri-1|job-template",
			"identity_binding_id": "|deployment",
		}},
		{"inventory_source", "src-1", source, "GET /api/v2/ansible/inventory-sources/src-1/effective-settings", map[string]string{
			"run_timeout": "900|inventory-source", "run_image_id": "|deployment", "identity_binding_id": "ib-2|project",
		}},
		{"inventory", "inv-1", inventory, "GET /api/v2/ansible/inventories/inv-1/effective-settings", map[string]string{
			"identity_binding_id": "ib-1|organization",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.object, func(t *testing.T) {
			req, got := effectiveSettings(t, tc.object, tc.id, tc.response)
			if req != tc.request {
				t.Errorf("request = %s, want %s", req, tc.request)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("settings = %v\nwant %v", got, tc.want)
			}
		})
	}
}

// --- acceptance tests ---

// TestAccStackweaverEffectiveSettingsDataSource_kinds sets an organization run timeout and
// identity binding through the API, then reads each kind's effective settings. It records the
// organization's two values first and restores exactly those afterwards.
func TestAccStackweaverEffectiveSettingsDataSource_kinds(t *testing.T) {
	testAccRunnerPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	pool := testAccAgentPoolFixture(t)
	binding := testAccCreate(t, "/agent-pools/"+pool+"/identity-bindings", "identity-bindings",
		map[string]any{"name": testAccName("bind"), "mechanism": "gcp-workload-identity",
			"service-account": "sw-acc-effective", "reference": true}, nil, "/identity-bindings/%s")
	const timeout = 1234
	name := testAccName("eff")

	// The objects are created with only the organization run timeout set; the organization
	// identity binding is set afterwards, because the API refuses to save an object whose
	// effective binding its pool does not offer, and reading effective settings saves nothing.
	var recorded bool
	recordOrganization := func() {
		if recorded {
			return
		}
		recorded = true
		before := testAccAPI(t, http.MethodGet, "/organizations/"+org, nil)
		priorTimeout := testAccAttribute(before, "run-timeout")
		priorBinding, _ := testAccAttribute(before, "identity-binding-id").(string)
		t.Cleanup(func() {
			testAccAPI(t, http.MethodPatch, "/organizations/"+org, map[string]any{"data": map[string]any{
				"type": "organizations", "attributes": map[string]any{
					"run-timeout": priorTimeout, "identity-binding-id": priorBinding,
				},
			}})
		})
	}
	setTimeout := func() {
		recordOrganization()
		testAccAPI(t, http.MethodPatch, "/organizations/"+org, map[string]any{"data": map[string]any{
			"type": "organizations", "attributes": map[string]any{"run-timeout": timeout},
		}})
	}
	setBinding := func() {
		recordOrganization()
		testAccAPI(t, http.MethodPatch, "/organizations/"+org, map[string]any{"data": map[string]any{
			"type": "organizations", "attributes": map[string]any{"identity-binding-id": binding},
		}})
	}

	config := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_workspace" "w" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[2]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[2]q
  vcs_connection_id = %[3]q
  vcs_repository    = %[4]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[2]q
}

resource "stackweaver_ansible_job_template" "jt" {
  organization  = %[1]q
  project_id    = stackweaver_project.p.id
  playbook_id   = stackweaver_ansible_playbook.pb.id
  inventory_id  = stackweaver_ansible_inventory.inv.id
  agent_pool_id = %[5]q
  name          = %[2]q
}

resource "stackweaver_ansible_inventory_source" "src" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[2]q
  source_type  = "aws"
}

data "stackweaver_effective_settings" "ws" {
  object = "workspace"
  id     = stackweaver_workspace.w.id
}

data "stackweaver_effective_settings" "jt" {
  object = "job_template"
  id     = stackweaver_ansible_job_template.jt.id
}

data "stackweaver_effective_settings" "src" {
  object = "inventory_source"
  id     = stackweaver_ansible_inventory_source.src.id
}

data "stackweaver_effective_settings" "inv" {
  object = "inventory"
  id     = stackweaver_ansible_inventory.inv.id
}
`, org, name, vcs[0], vcs[1], pool)

	want := fmt.Sprint(timeout)
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				PreConfig: setTimeout,
				Config:    config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.ws", "settings.run_timeout.value", want),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.ws", "settings.run_timeout.level", "organization"),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.jt", "settings.run_timeout.value", want),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.jt", "settings.run_timeout.level", "organization"),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.src", "settings.run_timeout.value", want),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.src", "settings.run_timeout.level", "organization"),
				),
			},
			{
				PreConfig: setBinding,
				Config:    config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.inv", "settings.%", "1"),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.inv", "settings.identity_binding_id.value", binding),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.inv", "settings.identity_binding_id.level", "organization"),
				),
			},
		},
	})
}
