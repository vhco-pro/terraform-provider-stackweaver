// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// An API without the attribute reads as null, and a configured value is an error there, false included,
// because null and false differ in every later plan. An answer that differs from what was sent is one too.
func TestJobTemplateSourceModeOlderAPI(t *testing.T) {
	older := &stackweaver.AnsibleJobTemplate{ID: "jt1"}
	m, err := modelFromJobTemplate(older, "org", types.DynamicNull())
	if err != nil {
		t.Fatal(err)
	}
	if !m.AskSourceModeOnLaunch.IsNull() {
		t.Errorf("read from an API without the attribute = %s, want null", m.AskSourceModeOnLaunch)
	}
	stored, on := false, true
	current := &stackweaver.AnsibleJobTemplate{ID: "jt1", AskSourceModeOnLaunch: &stored}
	for name, tc := range map[string]struct {
		planned  types.Bool
		sent     *bool
		template *stackweaver.AnsibleJobTemplate
		want     bool
	}{
		"on, older API":       {types.BoolValue(true), &on, older, true},
		"off, older API":      {types.BoolValue(false), &stored, older, true},
		"left out, older API": {types.BoolUnknown(), nil, older, false},
		"null, older API":     {types.BoolNull(), nil, older, false},
		"off, current API":    {types.BoolValue(false), &stored, current, false},
		"on, answered off":    {types.BoolValue(true), &on, current, true},
		// Another writer changed a value this apply did not send.
		"on, not sent": {types.BoolValue(true), nil, current, false},
	} {
		plan := modelStackweaverAnsibleJobTemplate{AskSourceModeOnLaunch: tc.planned}
		if got := jobTemplateSourceModeIgnored(plan, tc.sent, tc.template).HasError(); got != tc.want {
			t.Errorf("%s: error = %v, want %v", name, got, tc.want)
		}
	}
}

// An update that is answered with the other value fails, and the state keeps the value it held.
func TestJobTemplateUpdateChecksTheSourceMode(t *testing.T) {
	answer := func(mode bool) string {
		return fmt.Sprintf(`{"data":{"id":"jt-1","type":"ansible-job-templates","attributes":{"name":"deploy","job-type":"run","enabled":true,"ask-source-mode-on-launch":%t},"relationships":{"playbook":{"data":{"id":"pb-1","type":"ansible-playbooks"}},"inventory":{"data":{"id":"inv-1","type":"ansible-inventories"}}}}}`, mode)
	}
	for _, answered := range []bool{true, false} {
		p := newResourceProtocol(t, "stackweaver_ansible_job_template", answer(false))
		state := p.refresh(1, []byte(`{"id":"jt-1","organization":"demo"}`))
		config := p.full(map[string]string{"organization": "demo", "name": "deploy", "playbook_id": "pb-1", "inventory_id": "inv-1"})
		config["ask_source_mode_on_launch"] = tftypes.NewValue(tftypes.Bool, true)
		planned := p.plan(config, state)
		p.diagnostics(planned.Diagnostics)
		p.answer = answer(answered)
		applied := p.apply(config, state, planned.PlannedState)
		if msg := protocolError(applied.Diagnostics); strings.Contains(msg, "ask_source_mode_on_launch") == answered {
			t.Errorf("answered %t: error = %q", answered, msg)
		}
		if got := p.value(applied.NewState)["ask_source_mode_on_launch"]; !got.Equal(tftypes.NewValue(tftypes.Bool, answered)) {
			t.Errorf("answered %t: state = %s", answered, got)
		}
	}
}

// TestAccStackweaverAnsibleJobTemplate_sourceMode creates a template with ask_source_mode_on_launch on, turns
// it off and on again, and leaves it out, and reads each value back from the API.
func TestAccStackweaverAnsibleJobTemplate_sourceMode(t *testing.T) {
	org, name := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0], testAccName("source-mode")
	playbook := testAccCreate(t, "/organizations/"+org+"/ansible/playbooks", "ansible-playbooks",
		map[string]any{"name": name, "playbook-path": "site.yml"}, nil, "/ansible/playbooks/%s")
	inventory := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": name, "inventory-type": "static"}, nil, "/ansible/inventories/%s")
	const addr = "stackweaver_ansible_job_template.jt"
	step := func(argument string, want bool, action plancheck.ResourceActionType) tfresource.TestStep {
		return tfresource.TestStep{
			Config: fmt.Sprintf(`
resource "stackweaver_ansible_job_template" "jt" {
  organization = %q
  name         = %q
  playbook_id  = %q
  inventory_id = %q
  %s
}
`, org, name, playbook, inventory, argument),
			ConfigPlanChecks: tfresource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, action)},
			},
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr(addr, "ask_source_mode_on_launch", fmt.Sprint(want)),
				func(s *terraform.State) error {
					id := s.RootModule().Resources[addr].Primary.ID
					if got := testAccAttribute(testAccAPI(t, http.MethodGet, "/ansible/job-templates/"+id, nil), "ask-source-mode-on-launch"); got != want {
						return fmt.Errorf("the API reads ask-source-mode-on-launch %v, want %v", got, want)
					}
					return nil
				},
			),
		}
	}
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			step("ask_source_mode_on_launch = true", true, plancheck.ResourceActionCreate),
			step("ask_source_mode_on_launch = false", false, plancheck.ResourceActionUpdate),
			step("ask_source_mode_on_launch = true", true, plancheck.ResourceActionUpdate),
			step("", true, plancheck.ResourceActionNoop),
		},
	})
}
