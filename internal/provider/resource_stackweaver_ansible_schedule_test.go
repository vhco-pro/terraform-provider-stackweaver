// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func TestAnsibleScheduleImportTarget(t *testing.T) {
	r := &resourceStackweaverAnsibleSchedule{}
	for _, tc := range []struct {
		name string
		data stackweaver.AnsibleSchedule
	}{
		{"job template", stackweaver.AnsibleSchedule{Type: "job_template", JobTemplateID: "template-id"}},
		{"inventory source", stackweaver.AnsibleSchedule{Type: "inventory_source", InventorySourceID: "source-id"}},
		{"playbook", stackweaver.AnsibleSchedule{Type: "playbook_sync", PlaybookID: "playbook-id", StartDateTime: "2026-11-19T08:00:00Z"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := r.stateFromSchedule(&tc.data, modelStackweaverAnsibleSchedule{}, false)
			if state.JobTemplateID.ValueString() != tc.data.JobTemplateID ||
				state.InventorySourceID.ValueString() != tc.data.InventorySourceID ||
				state.PlaybookID.ValueString() != tc.data.PlaybookID ||
				state.StartDateTime.ValueString() != tc.data.StartDateTime {
				t.Fatalf("schedule import discarded the readable target")
			}
		})
	}
	t.Run("retain configured target when response omits it", func(t *testing.T) {
		prior := modelStackweaverAnsibleSchedule{JobTemplateID: types.StringValue("configured")}
		state := r.stateFromSchedule(&stackweaver.AnsibleSchedule{Type: "job_template"}, prior, false)
		if state.JobTemplateID.ValueString() != "configured" {
			t.Fatal("refresh lost the configured target")
		}
	})
}

// testAccScheduleJobTemplateConfig is a job template schedule with the given launch-value lines,
// on a playbook and inventory created alongside it. The provider block carries the organization
// the schedule resource takes from the provider configuration.
func testAccScheduleJobTemplateConfig(org, connection, repository, launch string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = "tf-acc-schedule-launch"
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = "tf-acc-schedule-launch"
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = "tf-acc-schedule-launch"
}

resource "stackweaver_ansible_job_template" "jt" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  playbook_id  = stackweaver_ansible_playbook.pb.id
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "tf-acc-schedule-launch"
}

resource "stackweaver_ansible_schedule" "s" {
  name            = "tf-acc-schedule-launch"
  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id
  cron_expression = "0 3 * * *"
%[4]s}
`, org, connection, repository, launch)
}

// testAccCheckScheduleConfig reads the schedule through the API and compares its config.
func testAccCheckScheduleConfig(addr string, want map[string]any) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not in state", addr)
		}
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
		if err != nil {
			return fmt.Errorf("reading schedule: %w", err)
		}
		if status != http.StatusOK {
			return fmt.Errorf("reading schedule: status %d", status)
		}
		got, _ := testAccAttribute(out, "config").(map[string]any)
		if got == nil {
			got = map[string]any{}
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("config = %#v, want %#v", got, want)
		}
		return nil
	}
}

// TestAccStackweaverAnsibleSchedule_launchValues proves AC-05.
func TestAccStackweaverAnsibleSchedule_launchValues(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	addr := "stackweaver_ansible_schedule.s"
	all := `  extra_vars = { reboot = "false" }
  limit      = "web"
  tags       = "deploy"
  skip_tags  = "slow"
`
	changed := `  extra_vars = { reboot = "true" }
  limit      = "db"
  tags       = "patch"
  skip_tags  = ""
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccScheduleJobTemplateConfig(org, vcs[0], vcs[1], all),
				Check: testAccCheckScheduleConfig(addr, map[string]any{
					"extra_vars": map[string]any{"reboot": "false"}, "limit": "web", "tags": "deploy", "skip_tags": "slow",
				}),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, vcs[0], vcs[1], changed),
				Check: testAccCheckScheduleConfig(addr, map[string]any{
					"extra_vars": map[string]any{"reboot": "true"}, "limit": "db", "tags": "patch", "skip_tags": "",
				}),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, vcs[0], vcs[1], ""),
				Check:  testAccCheckScheduleConfig(addr, map[string]any{}),
			},
			{
				Config: fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_schedule" "bad" {
  name            = "tf-acc-schedule-bad"
  type            = "playbook_sync"
  playbook_id     = "00000000-0000-0000-0000-000000000000"
  cron_expression = "0 3 * * *"
  limit           = "web"
}
`, org),
				ExpectError: regexp.MustCompile(`only a job_template schedule`),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_upgradeFromConfig proves AC-06: state written by provider
// 0.4.1 with a config string upgrades to the typed attributes with no change planned.
func TestAccStackweaverAnsibleSchedule_upgradeFromConfig(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	org := testAccOrganization()

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccScheduleJobTemplateConfig(org, vcs[0], vcs[1],
					`  config = jsonencode({ limit = "web", extra_vars = { a = "1" } })
`),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config: testAccScheduleJobTemplateConfig(org, vcs[0], vcs[1], `  limit      = "web"
  extra_vars = { a = "1" }
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
