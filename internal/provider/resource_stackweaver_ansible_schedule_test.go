// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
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
	t.Run("a target the response omits was deleted", func(t *testing.T) {
		// The API returns the relationship whenever the target exists (schedules.go:357-375), so a
		// missing one means the target was deleted and cleared (R-17 F-02).
		prior := modelStackweaverAnsibleSchedule{JobTemplateID: types.StringValue("configured")}
		state := r.stateFromSchedule(&stackweaver.AnsibleSchedule{Type: "job_template"}, prior, false)
		if !state.JobTemplateID.IsNull() {
			t.Fatalf("job_template_id = %v after the target was deleted, want null", state.JobTemplateID)
		}
	})
	t.Run("a workflow target is kept, the read has no relationship for it", func(t *testing.T) {
		prior := modelStackweaverAnsibleSchedule{WorkflowID: types.StringValue("wf-1")}
		state := r.stateFromSchedule(&stackweaver.AnsibleSchedule{Type: "workflow"}, prior, false)
		if state.WorkflowID.ValueString() != "wf-1" {
			t.Fatalf("workflow_id = %v, want the configured wf-1", state.WorkflowID)
		}
	})
}

// testAccScheduleJobTemplateConfig is a job template schedule with the given launch-value lines,
// on a playbook and inventory created alongside it. The provider block carries the organization
// the schedule resource takes from the provider configuration. name is unique per test, so an
// object a failed earlier run left behind does not collide. template holds further lines of the job
// template, such as testAccScheduleTemplatePrompts.
func testAccScheduleJobTemplateConfig(org, name, connection, repository, template, launch string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[5]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[5]q
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[5]q
}

resource "stackweaver_ansible_job_template" "jt" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  playbook_id  = stackweaver_ansible_playbook.pb.id
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[5]q
  forks        = 5
%[6]s}

resource "stackweaver_ansible_schedule" "s" {
  name            = %[5]q
  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id
  cron_expression = "0 3 * * *"
%[4]s}
`, org, connection, repository, launch, name, template)
}

// testAccScheduleTemplatePrompts lets a schedule of the template set every launch value; Stackweaver
// refuses a value the template does not prompt for.
const testAccScheduleTemplatePrompts = `  ask_variables_on_launch = true
  ask_limit_on_launch     = true
  ask_tags_on_launch      = true
  ask_skip_tags_on_launch = true
`

// testAccTurnOnTemplatePrompts turns the template's launch prompts on through the API, for a test
// whose first step runs a published provider without the ask_*_on_launch arguments.
func testAccTurnOnTemplatePrompts(s *terraform.State) error {
	const addr = "stackweaver_ansible_job_template.jt"
	rs, ok := s.RootModule().Resources[addr]
	if !ok {
		return fmt.Errorf("%s not in state", addr)
	}
	_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/job-templates/"+rs.Primary.ID, map[string]any{
		"data": map[string]any{"type": "job-templates", "attributes": map[string]any{
			"ask-variables-on-launch": true, "ask-limit-on-launch": true,
			"ask-tags-on-launch": true, "ask-skip-tags-on-launch": true,
		}},
	}, os.Getenv("TFE_TOKEN"))
	if err != nil {
		return fmt.Errorf("turning on the template's prompts: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("turning on the template's prompts: status %d", status)
	}
	return nil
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

// scheduleLaunchRefusalPattern matches the refusal of launch values on a playbook_sync schedule as
// Terraform prints it, wrapped or not: the API's sentence, then the Terraform remedy (R-12 F-04).
var scheduleLaunchRefusalPattern = strings.Join(strings.Fields(
	`config is not accepted for playbook_sync schedules; send an empty config\. `+
		`Remove extra_vars, limit, tags and skip_tags: they apply only to a job_template schedule's launch\.`), `\s+`)

// TestScheduleLaunchRefusalPattern lists the pattern's must-pass and must-fail examples (AC-05).
func TestScheduleLaunchRefusalPattern(t *testing.T) {
	re := regexp.MustCompile(scheduleLaunchRefusalPattern)
	for _, v := range []string{
		scheduleLaunchValuesConfigError(types.StringValue("playbook_sync"), true),
		"Error: Invalid launch values\n\n  config is not accepted for playbook_sync schedules; send an empty\n  config. Remove extra_vars, limit, tags and skip_tags: they apply only to a\n  job_template schedule's launch.",
	} {
		if !re.MatchString(v) {
			t.Errorf("pattern does not match %q", v)
		}
	}
	for _, v := range []string{
		"config is not accepted for playbook_sync schedules; send an empty config",
		"extra_vars, limit, tags and skip_tags apply only a job_template schedule's launch; a playbook_sync schedule takes none",
		"config is not accepted for workflow schedules; send an empty config. Remove extra_vars, limit, tags and skip_tags: they apply only to a job_template schedule's launch.",
	} {
		if re.MatchString(v) {
			t.Errorf("pattern matches %q", v)
		}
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
	name := testAccName("sched-lv")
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
	withoutLimit := `  extra_vars = { reboot = "true" }
  tags       = "patch"
  skip_tags  = ""
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// The invalid configuration comes first: the destroy after the last step plans
				// from that step's configuration.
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
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(scheduleLaunchRefusalPattern),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], testAccScheduleTemplatePrompts, all),
				Check: testAccCheckScheduleConfig(addr, map[string]any{
					"extra_vars": map[string]any{"reboot": "false"}, "limit": "web", "tags": "deploy", "skip_tags": "slow",
				}),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], testAccScheduleTemplatePrompts, changed),
				Check: testAccCheckScheduleConfig(addr, map[string]any{
					"extra_vars": map[string]any{"reboot": "true"}, "limit": "db", "tags": "patch", "skip_tags": "",
				}),
			},
			{
				// Removing limit alone removes it on the server and keeps the other launch values
				// (R-13 F-03).
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], testAccScheduleTemplatePrompts, withoutLimit),
				Check: testAccCheckScheduleConfig(addr, map[string]any{
					"extra_vars": map[string]any{"reboot": "true"}, "tags": "patch", "skip_tags": "",
				}),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], testAccScheduleTemplatePrompts, ""),
				Check:  testAccCheckScheduleConfig(addr, map[string]any{}),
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
	name := testAccName("sched-up")

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "", ""),
				Check:  testAccTurnOnTemplatePrompts,
			},
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "",
					`  config = jsonencode({ limit = "web", extra_vars = { a = "1" } })
`),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "", `  limit      = "web"
  extra_vars = { a = "1" }
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestScheduleInventoryIDIsForceNewTarget pins D7's schema: inventory_id is an optional, ForceNew
// target, and the type description names inventory_sync.
func TestScheduleInventoryIDIsForceNewTarget(t *testing.T) {
	sch := scheduleSchema(2)
	attr, ok := sch.Attributes["inventory_id"].(schema.StringAttribute)
	if !ok {
		t.Fatal("inventory_id is missing")
	}
	if !attr.Optional || len(attr.PlanModifiers) == 0 {
		t.Errorf("inventory_id optional=%v plan modifiers=%d, want optional and ForceNew", attr.Optional, len(attr.PlanModifiers))
	}
	if typ := sch.Attributes["type"].(schema.StringAttribute); !regexp.MustCompile(`inventory_sync`).MatchString(typ.Description) {
		t.Errorf("type description %q does not name inventory_sync", typ.Description)
	}
}

func testAccScheduleInventorySyncConfig(org, connection, repository, inventory string) string {
	return testAccRunNames(fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization      = %[1]q
  name              = "tf-acc-inv-sync-a"
  type              = "vcs"
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  vcs_branch        = "main"
  inventory_path    = "ansible-examples/inventory/test.ini"
}

resource "stackweaver_ansible_inventory" "b" {
  organization      = %[1]q
  name              = "tf-acc-inv-sync-b"
  type              = "vcs"
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  vcs_branch        = "main"
  inventory_path    = "ansible-examples/inventory/test.ini"
}

# A VCS inventory with a repository and path but no VCS connection is not eligible (R-12 F-03).
resource "stackweaver_ansible_inventory" "noconn" {
  organization   = %[1]q
  name           = "tf-acc-inv-sync-noconn"
  type           = "vcs"
  vcs_repository = %[3]q
  vcs_branch     = "main"
  inventory_path = "ansible-examples/inventory/test.ini"
}

resource "stackweaver_ansible_inventory" "static" {
  organization = %[1]q
  name         = "tf-acc-inv-sync-static"
}

resource "stackweaver_ansible_schedule" "s" {
  name            = "tf-acc-inv-sync"
  type            = "inventory_sync"
  inventory_id    = stackweaver_ansible_inventory.%[4]s.id
  cron_expression = "0 4 * * *"
}
`, org, connection, repository, inventory))
}

// testAccScheduleRunNow runs the schedule now through the API.
func testAccScheduleRunNow(id string) error {
	_, status, err := testAccAPIRaw(http.MethodPost, "/ansible/schedules/"+id+"/actions/run-now", nil, os.Getenv("TFE_TOKEN"))
	if err != nil {
		return fmt.Errorf("run-now: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("run-now: status %d", status)
	}
	return nil
}

// testAccWaitInventorySynced waits, bounded, until the inventory's file sync has applied once.
func testAccWaitInventorySynced(addr string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not in state", addr)
		}
		for i := 0; i < 60; i++ {
			out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventories/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
			if err == nil && status == http.StatusOK && testAccAttribute(out, "last-sync-status") == "successful" {
				return nil
			}
			time.Sleep(5 * time.Second)
		}
		return fmt.Errorf("%s did not sync successfully within 5 minutes", addr)
	}
}

// TestAccStackweaverAnsibleSchedule_inventorySync proves AC-07 against the #1112 API, with a
// launcher on the slot and the fixture repository.
func TestAccStackweaverAnsibleSchedule_inventorySync(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	addr := "stackweaver_ansible_schedule.s"
	var scheduleID string
	var inventoryB string
	upperSchedule := fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "upper" {
  name            = %q
  type            = "inventory_sync"
  inventory_id    = upper(stackweaver_ansible_inventory.a.id)
  cron_expression = "0 6 * * *"
}
`, testAccName("inv-sync-upper"))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// The inventories first, so each has synced once before a schedule names it.
				Config: strings.SplitN(testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"), `resource "stackweaver_ansible_schedule"`, 2)[0],
				Check: resource.ComposeTestCheckFunc(
					testAccWaitInventorySynced("stackweaver_ansible_inventory.a"),
					testAccWaitInventorySynced("stackweaver_ansible_inventory.b"),
				),
			},
			{
				Config: testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "inventory_id", "stackweaver_ansible_inventory.a", "id"),
					func(s *terraform.State) error {
						scheduleID = s.RootModule().Resources[addr].Primary.ID
						_, status, err := testAccAPIRaw(http.MethodPost, "/ansible/schedules/"+scheduleID+"/actions/run-now", nil, os.Getenv("TFE_TOKEN"))
						if err != nil {
							return fmt.Errorf("run-now: %w", err)
						}
						if status != http.StatusOK {
							return fmt.Errorf("run-now: status %d", status)
						}
						return nil
					},
				),
			},
			{
				// A refresh after the run reads the work item the run requested.
				RefreshState: true,
				Check:        resource.TestCheckResourceAttrSet(addr, "last_work_item_id"),
			},
			{
				Config: testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: func(s *terraform.State) error {
					inventoryB = s.RootModule().Resources["stackweaver_ansible_inventory.b"].Primary.ID
					scheduleID = s.RootModule().Resources[addr].Primary.ID
					return testAccScheduleRunNow(scheduleID)
				},
			},
			{
				// The run on inventory b requested a sync: a work item and no reason.
				RefreshState: true,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet(addr, "last_work_item_id"),
					resource.TestCheckNoResourceAttr(addr, "last_run_error"),
				),
			},
			{
				// The target inventory is deleted out of band and the schedule run again: a refresh
				// shows no target, the API's reason, and no work item, the earlier one cleared
				// (R-8 F-01, R-12 F-05). The next plan replaces the schedule (D7), so this run through
				// the API is the reachable way to record a run that requested no work.
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodDelete, "/ansible/inventories/"+inventoryB, nil, os.Getenv("TFE_TOKEN")); err != nil || status >= 300 {
						t.Fatalf("deleting inventory b out of band: status %d, %v", status, err)
					}
					if err := testAccScheduleRunNow(scheduleID); err != nil {
						t.Fatal(err)
					}
				},
				// The configuration still names inventory b, which the next apply would recreate
				// unsynced, and Stackweaver refuses an unsynced target after the schedule was removed:
				// the plan after the refresh fails, and the schedule stays (R-29 F-01).
				RefreshState: true,
				ExpectError:  regexp.MustCompile(`wait\s+for\s+its\s+first\s+sync`),
			},
			{
				// A known, existing inventory that has never synced (noconn has no connection either)
				// fails the plan, so the schedule whose inventory was deleted keeps its run record
				// (R-31 F-02).
				// An apply, so its plan refreshes first and sees the cleared target.
				Config:      testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "noconn"),
				ExpectError: regexp.MustCompile(`not\s+yet\s+a\s+valid\s+target`),
			},
			{
				// Configuring an eligible inventory replaces the schedule; inventory b is recreated in
				// the same apply and synced before the next step.
				PreConfig: func() {
					// The refresh read no target, the API's reason and no work item (R-8 F-01, R-12
					// F-05); the schedule answers under the same id.
					doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+scheduleID, nil, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						t.Fatalf("the schedule after the refused plan answers %d, %v; want 200 under the same id", status, err)
					}
					if v := testAccAttribute(doc, "inventory-id"); v != nil && v != "" {
						t.Fatalf("inventory-id = %v after the inventory was deleted, want none", v)
					}
					if v := testAccAttribute(doc, "last-run-error"); v != "the inventory was deleted" {
						t.Fatalf("last-run-error = %v, want the inventory was deleted", v)
					}
				},
				Config: testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "inventory_id", "stackweaver_ansible_inventory.a", "id"),
					testAccWaitInventorySynced("stackweaver_ansible_inventory.b"),
				),
			},
			{
				// Once the recreated inventory b has synced, a replacement onto it succeeds (R-29 F-01).
				Config: testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttrPair(addr, "inventory_id", "stackweaver_ansible_inventory.b", "id"),
			},
			{
				// Configuring an eligible inventory replaces the schedule.
				Config: testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "inventory_id", "stackweaver_ansible_inventory.a", "id"),
					func(s *terraform.State) error {
						scheduleID = s.RootModule().Resources[addr].Primary.ID
						return nil
					},
				),
			},
			{
				// A malformed inventory_id on the existing schedule fails at plan with the API's
				// sentence, and the schedule answers under the same id (R-29 F-05).
				Config: strings.Replace(testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
					"inventory_id    = stackweaver_ansible_inventory.a.id", `inventory_id    = "not-a-uuid"`, 1),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid\s+inventory-id`),
			},
			{
				// A schedule created with the inventory id in uppercase keeps that spelling and plans
				// no change afterwards (R-16 F-02).
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+scheduleID, nil, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						t.Fatalf("the schedule after the malformed inventory_id answers %d, %v; want 200 under the same id", status, err)
					}
				},
				Config: testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a") + upperSchedule,
				Check: resource.TestCheckResourceAttrWith("stackweaver_ansible_schedule.upper", "inventory_id", func(v string) error {
					if v != strings.ToUpper(v) {
						return fmt.Errorf("inventory_id = %s, want the configured uppercase spelling", v)
					}
					return nil
				}),
			},
			{
				Config:   testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a") + upperSchedule,
				PlanOnly: true,
			},
			{
				// An empty job_template_id on an inventory_sync schedule is no target: an in-place
				// update, not a replacement, and an empty plan afterwards (R-17 F-05).
				Config: strings.Replace(testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
					`type            = "inventory_sync"`, "type            = \"inventory_sync\"\n  job_template_id = \"\"", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttrPtr(addr, "id", &scheduleID),
			},
			{
				Config: strings.Replace(testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
					`type            = "inventory_sync"`, "type            = \"inventory_sync\"\n  job_template_id = \"\"", 1),
				PlanOnly: true,
			},
			{
				// Switching the type to job_template while keeping only inventory_id fails at plan
				// with the API's sentence, so the schedule is not replaced (R-15 F-01).
				Config: strings.Replace(testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
					`type            = "inventory_sync"`, `type            = "job_template"`, 1),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`job-template-id\s+is\s+required\s+for\s+job_template\s+schedules`),
			},
			{
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+scheduleID, nil, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						t.Fatalf("the schedule after the refused type change answers %d, %v; want 200", status, err)
					}
				},
				// Back to no job_template_id: "" to null is no change of target, so an in-place update
				// that keeps the id (R-17 F-05).
				Config:           testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}},
				Check:            resource.TestCheckResourceAttrPtr(addr, "id", &scheduleID),
			},
			{
				// Every replacement reads its known new inventory, so a replacement onto a static
				// inventory fails at plan and keeps the schedule (R-18 F-02, #73).
				Config:      testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "static"),
				ExpectError: regexp.MustCompile(`not\s+yet\s+a\s+valid\s+target`),
			},
			{
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+scheduleID, nil, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						t.Fatalf("the original schedule after the refused replacement answers %d, %v; want 200", status, err)
					}
				},
				Config:      testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "noconn"),
				ExpectError: regexp.MustCompile(`not\s+yet\s+a\s+valid\s+target`),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_inventorySyncTargetRule proves through Terraform that an
// inventory_sync schedule naming another target fails at plan with the API's rule, before any
// request.
func TestAccStackweaverAnsibleSchedule_inventorySyncTargetRule(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_schedule" "s" {
  name            = "tf-acc-inv-sync-target-rule"
  type            = "inventory_sync"
  playbook_id     = "00000000-0000-0000-0000-000000000000"
  cron_expression = "0 4 * * *"
}
`, org),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`an\s+inventory_sync\s+schedule\s+takes\s+only\s+inventory-id`),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_unrelatedUpdateKeepsValues proves R-6 F-01 under AC-05: a number
// the API holds in extra_vars, written by provider 0.4.1, stays a number when an update changes only
// another attribute. Since #55 the configuration states it as the number it is (retries = 3): the
// string "3" the old string map required now plans a change to a string (D5 of
// plan/features/ansible-variable-types.md).
func TestAccStackweaverAnsibleSchedule_unrelatedUpdateKeepsValues(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	org := testAccOrganization()
	name := testAccName("sched-keep")
	addr := "stackweaver_ansible_schedule.s"
	number := map[string]any{"extra_vars": map[string]any{"retries": float64(3)}}

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "", ""),
				Check:  testAccTurnOnTemplatePrompts,
			},
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "",
					`  config = jsonencode({ extra_vars = { retries = 3 } })
`),
				Check: testAccCheckScheduleConfig(addr, number),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "", `  extra_vars  = { retries = 3 }
  description = "changed"
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckScheduleConfig(addr, number),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_extraVarsMerge proves R-7 F-03 under AC-05: a schedule's
// extra_vars override the template's key by key when the schedule launches, a template key the
// schedule leaves out still reaches the job, and a schedule without extra_vars launches with the
// template's values. The check reads the launched job's merged extra-vars through the API.
func TestAccStackweaverAnsibleSchedule_extraVarsMerge(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	name := testAccName("sched-merge")
	addr := "stackweaver_ansible_schedule.s"
	config := func(launch string) string {
		return testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], testAccScheduleTemplatePrompts+
			"  extra_vars = { tf_acc_keep = \"template\", tf_acc_over = \"template\" }\n", launch)
	}
	launched := func(want map[string]string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			rs, ok := s.RootModule().Resources[addr]
			if !ok {
				return fmt.Errorf("%s not in state", addr)
			}
			if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/schedules/"+rs.Primary.ID+"/actions/run-now", nil, os.Getenv("TFE_TOKEN")); err != nil || status != http.StatusOK {
				return fmt.Errorf("run-now: status %d: %w", status, err)
			}
			sched, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("reading the schedule: status %d: %w", status, err)
			}
			job := testAccRelationshipID(sched, "last-job")
			if job == "" {
				return fmt.Errorf("the schedule names no last job after run-now")
			}
			out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/jobs/"+job, nil, os.Getenv("TFE_TOKEN"))
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("reading job %s: status %d: %w", job, status, err)
			}
			vars, _ := testAccAttribute(out, "extra-vars").(map[string]any)
			for k, v := range want {
				if vars[k] != v {
					return fmt.Errorf("job %s extra var %s = %v, want %q (extra-vars %v)", job, k, vars[k], v, vars)
				}
			}
			return testAccEndAnsibleJob(job)
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config("  extra_vars = { tf_acc_over = \"schedule\" }\n"),
				Check:  launched(map[string]string{"tf_acc_keep": "template", "tf_acc_over": "schedule"}),
			},
			{
				Config: config(""),
				Check:  launched(map[string]string{"tf_acc_keep": "template", "tf_acc_over": "template"}),
			},
		},
	})
}

// testAccEndAnsibleJob cancels a job the test launched and waits until it has ended: Stackweaver keeps
// a job template while one of its jobs has not finished, so the destroy after the test needs it.
func testAccEndAnsibleJob(id string) error {
	// A job that ended by itself refuses the cancellation; the status read below decides.
	if _, _, err := testAccAPIRaw(http.MethodPost, "/ansible/jobs/"+id+"/actions/cancel", nil, os.Getenv("TFE_TOKEN")); err != nil {
		return fmt.Errorf("canceling job %s: %w", id, err)
	}
	var last any
	for range 60 {
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/jobs/"+id, nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading job %s: status %d: %w", id, status, err)
		}
		last = testAccAttribute(out, "status")
		switch last {
		case "successful", "failed", "canceled", "error":
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("job %s has not ended after a minute, status %v", id, last)
}

// TestAccStackweaverAnsibleSchedule_refusedAtApply proves R-12 F-02 through Terraform: the schedule's
// type comes from terraform_data, so it is unknown at plan; at apply it resolves to playbook_sync,
// and the launch value is refused with the plan-time diagnostic before any schedule is created.
func TestAccStackweaverAnsibleSchedule_refusedAtApply(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	name := testAccName("sched-late")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		CheckDestroy: func(*terraform.State) error {
			out, status, err := testAccAPIRaw(http.MethodGet, "/organizations/"+org+"/ansible/schedules?page%5Bsize%5D=100", nil, os.Getenv("TFE_TOKEN"))
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("listing schedules: status %d: %w", status, err)
			}
			if b, _ := json.Marshal(out); strings.Contains(string(b), name) {
				return fmt.Errorf("a schedule named %s exists, want none created", name)
			}
			return nil
		},
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "terraform_data" "type" {
  input = "playbook_sync"
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  type            = terraform_data.type.output
  playbook_id     = "00000000-0000-0000-0000-000000000000"
  cron_expression = "0 4 * * *"
  limit           = "web"
}
`, org, name),
			ExpectError: regexp.MustCompile(scheduleLaunchRefusalPattern),
		}},
	})
}

// TestAccStackweaverAnsibleSchedule_replacementRefusal proves what R-14 F-02 states. A replacement
// whose inputs are known and invalid fails at plan, so the schedule stays; that includes inputs from
// a resource applied in an earlier run, which is the documented procedure. A type that resolves only
// at apply is refused at plan as well, with or without create_before_destroy, so the schedule is never
// deposed or destroyed for it (#70).
func TestAccStackweaverAnsibleSchedule_replacementRefusal(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv, name := testAccName("inv-repl"), testAccName("sched-repl")
	addr := "stackweaver_ansible_schedule.s"
	base := fmt.Sprintf(`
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
}

resource "terraform_data" "type" {
  input = "playbook_sync"
}
`, org, inv)
	original := base + fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "s" {
  name                = %q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"
}
`, name)
	invalid := func(typ, lifecycle string) string {
		return base + fmt.Sprintf(`
resource "terraform_data" "late" {
  input = "playbook_sync"
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  type            = %s
  playbook_id     = "00000000-0000-0000-0000-000000000000"
  cron_expression = "0 4 * * *"
  limit           = "web"
  %s
}
`, name, typ, lifecycle)
	}
	var originalID string
	readable := func() (int, error) {
		_, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+originalID, nil, os.Getenv("TFE_TOKEN"))
		return status, err
	}
	mustExist := func(when string) func() {
		return func() {
			if status, err := readable(); err != nil || status != http.StatusOK {
				t.Fatalf("%s: the original schedule answers %d, %v; want 200", when, status, err)
			}
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: original,
				Check: func(s *terraform.State) error {
					originalID = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
			},
			{
				// A literal invalid type: refused at plan.
				Config:      invalid(`"playbook_sync"`, ""),
				ExpectError: regexp.MustCompile(scheduleLaunchRefusalPattern),
			},
			{
				// A known empty target is missing: the replacement fails at plan (R-16 F-01).
				PreConfig: mustExist("after the literal refusal"),
				Config: base + fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "s" {
  name                = %q
  type                = "inventory_source"
  inventory_source_id = ""
  cron_expression     = "0 4 * * *"
}
`, name),
				ExpectError: regexp.MustCompile(`inventory-source-id\s+is\s+required\s+for\s+inventory_source\s+schedules`),
			},
			{
				// Two known targets fail at plan even with a third target unknown (R-17 F-03).
				PreConfig: mustExist("after the empty target refusal"),
				Config: base + fmt.Sprintf(`
resource "terraform_data" "late" {
  input = "00000000-0000-0000-0000-000000000000"
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  playbook_id         = "00000000-0000-0000-0000-000000000000"
  workflow_id         = terraform_data.late.output
  cron_expression     = "0 4 * * *"
}
`, name),
				ExpectError: regexp.MustCompile(`Exactly\s+one\s+of\s+job_template_id`),
			},
			{
				// A mistyped target is refused at plan with the API's sentence, so the replacement
				// never starts (R-19 F-03).
				PreConfig: mustExist("after the two-target refusal"),
				Config: base + fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "s" {
  name                = %q
  type                = "inventory_source"
  inventory_source_id = "not-a-uuid"
  cron_expression     = "0 4 * * *"
}
`, name),
				ExpectError: regexp.MustCompile(`Invalid\s+inventory-source-id`),
			},
			{
				// The documented procedure: the type comes from terraform_data.type, applied in an
				// earlier run, so it is known at plan and the replacement is refused there.
				PreConfig:   mustExist("after the malformed target refusal"),
				Config:      invalid("terraform_data.type.output", ""),
				ExpectError: regexp.MustCompile(scheduleLaunchRefusalPattern),
			},
			{
				// Late: terraform_data.late is created in this apply, so the type is unknown at plan
				// and the replacement is refused there, with or without create_before_destroy; the
				// schedule is never deposed or destroyed (#70).
				PreConfig:   mustExist("after the known-input refusal"),
				Config:      invalid("terraform_data.late.output", "lifecycle {\n    create_before_destroy = true\n  }"),
				ExpectError: regexp.MustCompile(`type\s+must\s+be\s+known\s+at\s+plan`),
			},
			{
				PreConfig:   mustExist("after the late type with create_before_destroy"),
				Config:      invalid("terraform_data.late.output", ""),
				ExpectError: regexp.MustCompile(`type\s+must\s+be\s+known\s+at\s+plan`),
			},
			{
				PreConfig: mustExist("after the late type in the default order"),
				Config:    original,
				PlanOnly:  true,
			},
		},
	})
}

// testAccExpectDeposedDelete requires the plan to delete a deposed object of addr: the separate,
// later event the schedule page tells operators to look for after a failed create_before_destroy
// replacement (R-19 F-04).
type testAccExpectDeposedDelete struct{ addr string }

func (c testAccExpectDeposedDelete) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address == c.addr && rc.DeposedKey != "" && rc.Change.Actions.Delete() {
			return
		}
	}
	resp.Error = fmt.Errorf("the plan deletes no deposed object of %s", c.addr)
}

// TestAccStackweaverAnsibleSchedule_upgradeCorrectsRoundedNumber proves the corrective-update case of
// AC-06 (R-19 F-05): provider 0.4.1 writes extra_vars.big = 9007199254740993 as a JSON number, which
// Stackweaver stores rounded; the current provider with the original digits plans an in-place update,
// the apply stores the digits as a JSON string, and the next plan is empty.
func TestAccStackweaverAnsibleSchedule_upgradeCorrectsRoundedNumber(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	org := testAccOrganization()
	name := testAccName("sched-round")
	addr := "stackweaver_ansible_schedule.s"
	typed := testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "", `  extra_vars = { big = "9007199254740993" }
`)
	var id string

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "", ""),
				Check:  testAccTurnOnTemplatePrompts,
			},
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "", `  config = "{\"extra_vars\":{\"big\":9007199254740993}}"
`),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					out, _, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, os.Getenv("TFE_TOKEN"))
					if err != nil {
						return err
					}
					cfg, _ := testAccAttribute(out, "config").(map[string]any)
					vars, _ := cfg["extra_vars"].(map[string]any)
					if _, ok := vars["big"].(float64); !ok {
						return fmt.Errorf("0.4.1 stored big as %#v, want a JSON number", vars["big"])
					}
					return nil
				},
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   typed,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					testAccCheckScheduleConfig(addr, map[string]any{"extra_vars": map[string]any{"big": "9007199254740993"}}),
					func(s *terraform.State) error {
						if got := s.RootModule().Resources[addr].Primary.ID; got != id {
							return fmt.Errorf("schedule id %s, want %s kept (an in-place update)", got, id)
						}
						return nil
					},
				),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   typed,
				PlanOnly:                 true,
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_replacementMissingTarget proves the boundaries R-20 F-03 and R-21
// F-02 state. A known type typo fails at plan and keeps the schedule. A well-formed UUID that names no
// job template passes the plan, which checks target syntax only, and so does an invalid cron
// expression, which only Stackweaver checks; both are refused on create, and in Terraform's default
// order the original schedule was destroyed first.
func TestAccStackweaverAnsibleSchedule_replacementMissingTarget(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv, name := testAccName("inv-missing"), testAccName("sched-missing")
	addr := "stackweaver_ansible_schedule.s"
	base := fmt.Sprintf(`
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
}

resource "stackweaver_ansible_inventory_source" "src2" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "%[2]s-2"
  source_type  = "aws"
}
`, org, inv)
	schedule := func(typ, target, cron string) string {
		return base + fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  type            = %q
  %s
  cron_expression = %q
}
`, name, typ, target, cron)
	}
	original := schedule("inventory_source", "inventory_source_id = stackweaver_ansible_inventory_source.src.id", "0 4 * * *")
	var originalID string
	keep := func(s *terraform.State) error {
		originalID = s.RootModule().Resources[addr].Primary.ID
		return nil
	}
	answers := func(want int, when string) func() {
		return func() {
			_, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+originalID, nil, os.Getenv("TFE_TOKEN"))
			if err != nil || status != want {
				t.Fatalf("%s: the original schedule answers %d, %v; want %d", when, status, err, want)
			}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: original, Check: keep},
			{
				// A known type typo fails at plan (R-21 F-02).
				Config:      schedule("inventory-sync", "inventory_source_id = stackweaver_ansible_inventory_source.src.id", "0 4 * * *"),
				ExpectError: regexp.MustCompile(`value must be one of`),
			},
			{
				// An invalid cron expression in a replacement is checked only by Stackweaver on create.
				PreConfig:   answers(http.StatusOK, "after the type typo"),
				Config:      schedule("inventory_source", "inventory_source_id = stackweaver_ansible_inventory_source.src2.id", "61 * * * *"),
				ExpectError: regexp.MustCompile(`invalid\s+cron\s+expression`),
			},
			{
				PreConfig: answers(http.StatusNotFound, "after the invalid cron replacement"),
				Config:    original,
				Check:     keep,
			},
			{
				// A type change to a job template that does not exist fails at plan (#73).
				Config:      schedule("job_template", `job_template_id = "5c1e0a3e-7d42-4b8f-9a10-00000000dead"`, "0 4 * * *"),
				ExpectError: regexp.MustCompile(`dead\s+does\s+not\s+exist`),
			},
			{
				PreConfig: answers(http.StatusOK, "after the missing-target replacement"),
				Config:    base,
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_lateEmptyForeignTarget proves R-21 F-03 through Terraform: an
// inventory_source schedule gains a job_template_id that is unknown at plan and resolves to "" at
// apply; the type's own target is unchanged, so the schedule is updated in place and keeps its id.
func TestAccStackweaverAnsibleSchedule_lateEmptyForeignTarget(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv, name := testAccName("inv-late"), testAccName("sched-late")
	addr := "stackweaver_ansible_schedule.s"
	base := fmt.Sprintf(`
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
}
`, org, inv)
	schedule := func(extra string) string {
		return base + fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "s" {
  name                = %q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"
%s}
`, name, extra)
	}
	late := `
resource "terraform_data" "shared" {
  input = ""
}
` + schedule("  job_template_id     = terraform_data.shared.output\n")
	var id string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: schedule(""),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
			},
			{
				Config: late,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: func(s *terraform.State) error {
					if got := s.RootModule().Resources[addr].Primary.ID; got != id {
						return fmt.Errorf("schedule id %s, want %s kept", got, id)
					}
					return nil
				},
			},
			{Config: late, PlanOnly: true},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_upgradeEmptyPlaybookSync proves the empty-config case of AC-06
// through Terraform (R-21 F-04): provider 0.4.1 writes a playbook_sync schedule with config "{}"; the
// current provider, with no launch values configured, upgrades the state, refreshes and plans no
// change, and the schedule keeps its id.
func TestAccStackweaverAnsibleSchedule_upgradeEmptyPlaybookSync(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	org := testAccOrganization()
	name := testAccName("sched-pbs")
	addr := "stackweaver_ansible_schedule.s"
	config := func(launch string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[4]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[4]q
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %[4]q
  type            = "playbook_sync"
  playbook_id     = stackweaver_ansible_playbook.pb.id
  cron_expression = "0 3 * * *"
%[5]s}
`, org, vcs[0], vcs[1], name, launch)
	}
	var id string
	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"},
				},
				Config: config("  config = \"{}\"\n"),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					if got := s.RootModule().Resources[addr].Primary.Attributes["config"]; got != "{}" {
						return fmt.Errorf("0.4.1 stored config %q, want {}", got)
					}
					return nil
				},
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: func(s *terraform.State) error {
					if got := s.RootModule().Resources[addr].Primary.ID; got != id {
						return fmt.Errorf("schedule id %s, want %s kept", got, id)
					}
					return nil
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_nameAndTimingEdits proves R-22 F-02 and F-03. A configured empty
// name fails at plan. A name another writer emptied through the API plans an in-place update back to
// the configured name. An invalid cron expression in an in-place edit is refused by Stackweaver's
// update, and the schedule keeps its id and its stored cron expression.
func TestAccStackweaverAnsibleSchedule_nameAndTimingEdits(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv, name := testAccName("inv-edit"), testAccName("sched-edit")
	addr := "stackweaver_ansible_schedule.s"
	token := os.Getenv("TFE_TOKEN")
	schedule := func(name, cron string) string {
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
}

resource "stackweaver_ansible_inventory_source" "src2" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "%[2]s-2"
  source_type  = "aws"
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = %[4]q
}
`, org, inv, name, cron)
	}
	// withTimezone adds timezone = tz to the schedule; target "src2" also changes its target, which
	// replaces it.
	withTimezone := func(tz, target string) string {
		c := strings.Replace(schedule(name, "0 4 * * *"), "  cron_expression     = \"0 4 * * *\"\n", fmt.Sprintf("  cron_expression     = \"0 4 * * *\"\n  timezone            = %q\n", tz), 1)
		if target != "" {
			c = strings.Replace(c, "inventory_source_id = stackweaver_ansible_inventory_source.src.id", "inventory_source_id = stackweaver_ansible_inventory_source."+target+".id", 1)
		}
		return c
	}
	var id string
	read := func(key string) (any, int) {
		doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, token)
		if err != nil {
			t.Fatalf("reading the schedule: %v", err)
		}
		return testAccAttribute(doc, key), status
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: schedule(name, "0 4 * * *"),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
			},
			{
				Config:      schedule("", "0 4 * * *"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`name\s+must\s+be\s+1\s+to\s+255\s+characters`),
			},
			{
				// Another writer empties the name through the API; the configured name is restored
				// in place.
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/schedules/"+id, map[string]any{
						"data": map[string]any{"type": "schedules", "attributes": map[string]any{"name": ""}},
					}, token)
					if err != nil || status != http.StatusOK {
						t.Fatalf("emptying the name through the API: status %d, %v", status, err)
					}
					if got, _ := read("name"); got != "" {
						t.Fatalf("the API reads name %v after the PATCH, want empty", got)
					}
				},
				Config: schedule(name, "0 4 * * *"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: func(s *terraform.State) error {
					if got, _ := read("name"); got != name {
						return fmt.Errorf("the API reads name %v, want %s", got, name)
					}
					return nil
				},
			},
			{
				// A name a dependency produces as "" during an in-place apply is refused before any
				// request, and the stored name stays (R-23 F-03).
				Config: `
resource "terraform_data" "late_name" {
  input = ""
}
` + strings.Replace(schedule(name, "0 4 * * *"), fmt.Sprintf("name                = %q", name), "name                = terraform_data.late_name.output", 1),
				ExpectError: regexp.MustCompile(`name\s+must\s+be\s+1\s+to\s+255\s+characters`),
			},
			{
				PreConfig: func() {
					if got, status := read("name"); status != http.StatusOK || got != name {
						t.Fatalf("after the refused late empty name the schedule answers %d with name %v; want 200 and %s", status, got, name)
					}
				},
				Config: schedule(name, "0 4 * * *"),
			},
			{
				// An explicit empty timezone fails at plan, in place and in a replacement, and the
				// schedule keeps UTC (R-24 F-03).
				Config:      withTimezone("", ""),
				ExpectError: regexp.MustCompile(`timezone\s+must\s+not\s+be\s+empty`),
			},
			{
				Config:      withTimezone("", "src2"),
				ExpectError: regexp.MustCompile(`timezone\s+must\s+not\s+be\s+empty`),
			},
			{
				PreConfig: func() {
					tz, status := read("timezone")
					if status != http.StatusOK || tz != "UTC" {
						t.Fatalf("after the refused empty timezone the schedule answers %d with timezone %v; want 200 and UTC", status, tz)
					}
				},
				Config:   schedule(name, "0 4 * * *"),
				PlanOnly: true,
			},
			{
				// An invalid cron expression in place: Stackweaver's update refuses it.
				Config:      schedule(name, "61 * * * *"),
				ExpectError: regexp.MustCompile(`invalid\s+cron\s+expression`),
			},
			{
				PreConfig: func() {
					cron, status := read("cron-expression")
					if status != http.StatusOK || cron != "0 4 * * *" {
						t.Fatalf("after the refused edit the schedule answers %d with cron %v; want 200 and 0 4 * * *", status, cron)
					}
				},
				Config: schedule(name, "0 4 * * *"),
				Check: func(s *terraform.State) error {
					if got := s.RootModule().Resources[addr].Primary.ID; got != id {
						return fmt.Errorf("schedule id %s, want %s kept", got, id)
					}
					return nil
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_unknownOwnTarget proves R-27 F-01: an existing, disabled schedule
// whose own target comes from a value unknown at plan, which would resolve to the same inventory
// source, is refused at plan; the schedule keeps its id and stays disabled.
func TestAccStackweaverAnsibleSchedule_unknownOwnTarget(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv, name := testAccName("inv-unk"), testAccName("sched-unk")
	addr := "stackweaver_ansible_schedule.s"
	token := os.Getenv("TFE_TOKEN")
	schedule := func(target, extra string) string {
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
}
%[5]s
resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = "inventory_source"
  inventory_source_id = %[4]s
  cron_expression     = "0 4 * * *"
  # Disabled, as the test needs; since #60 the configuration says so, or the next apply enables it.
  enabled             = false
}
`, org, inv, name, target, extra)
	}
	var id string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: schedule("stackweaver_ansible_inventory_source.src.id", ""),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/schedules/"+id+"/actions/disable", nil, token); err != nil || status >= 300 {
						return fmt.Errorf("disabling the schedule: status %d, %w", status, err)
					}
					return nil
				},
			},
			{
				Config: schedule("terraform_data.src.output", `
resource "terraform_data" "src" {
  input = stackweaver_ansible_inventory_source.src.id
}
`),
				ExpectError: regexp.MustCompile(`inventory_source_id\s+must\s+be\s+known\s+at\s+plan`),
			},
			{
				PreConfig: func() {
					doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, token)
					if err != nil || status != http.StatusOK || testAccAttribute(doc, "status") != "disabled" {
						t.Fatalf("after the refused plan the schedule answers %d, %v with status %v; want 200 and disabled", status, err, testAccAttribute(doc, "status"))
					}
				},
				Config:   schedule("stackweaver_ansible_inventory_source.src.id", ""),
				PlanOnly: true,
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_recreatedTarget proves R-28 F-01: the schedule's inventory source
// is deleted out of band, so Stackweaver clears the target; the configuration keeps its reference, the
// next apply recreates the source, and the initial plan already replaces the schedule, whose new
// target is the newly created source. An inventory_sync schedule cannot show this in one apply: a VCS
// inventory created in that apply has never synced, which Stackweaver requires of a target.
func TestAccStackweaverAnsibleSchedule_recreatedTarget(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv, name := testAccName("inv-recreate"), testAccName("sched-recreate")
	addr := "stackweaver_ansible_schedule.s"
	token := os.Getenv("TFE_TOKEN")
	config := fmt.Sprintf(`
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
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"
}
`, org, inv, name)
	var oldSource, oldSchedule string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(s *terraform.State) error {
					oldSource = s.RootModule().Resources["stackweaver_ansible_inventory_source.src"].Primary.ID
					oldSchedule = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
			},
			{
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodDelete, "/ansible/inventory-sources/"+oldSource, nil, token); err != nil || status >= 300 {
						t.Fatalf("deleting the inventory source out of band: status %d, %v", status, err)
					}
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("stackweaver_ansible_inventory_source.src", plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
					},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "inventory_source_id", "stackweaver_ansible_inventory_source.src", "id"),
					func(s *terraform.State) error {
						if got := s.RootModule().Resources["stackweaver_ansible_inventory_source.src"].Primary.ID; got == oldSource {
							return fmt.Errorf("the source kept id %s, want a new one", got)
						}
						if got := s.RootModule().Resources[addr].Primary.ID; got == oldSchedule {
							return fmt.Errorf("the schedule kept id %s, want a replacement", got)
						}
						return nil
					},
				),
			},
			{Config: config, PlanOnly: true},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_staleTargetID proves R-30 F-01: a schedule whose configuration names
// its inventory source by a literal id; the source is deleted out of band, so Stackweaver clears the
// schedule's target. With the configuration unchanged, the plan reads that id, finds it missing and
// fails, and the schedule keeps its id and its last-run record.
func TestAccStackweaverAnsibleSchedule_staleTargetID(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	token := os.Getenv("TFE_TOKEN")
	addr := "stackweaver_ansible_schedule.s"
	inv := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": testAccName("inv-stale")}, nil, "/ansible/inventories/%s")
	src := testAccCreate(t, "/ansible/inventories/"+inv+"/sources", "inventory-sources",
		map[string]any{"name": testAccName("src-stale"), "source-type": "aws"}, nil, "/ansible/inventory-sources/%s")
	config := fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %q
  type                = "inventory_source"
  inventory_source_id = %q
  cron_expression     = "0 4 * * *"
}
`, org, testAccName("sched-stale"), src)
	var scheduleID string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(s *terraform.State) error {
					scheduleID = s.RootModule().Resources[addr].Primary.ID
					return testAccScheduleRunNow(scheduleID)
				},
			},
			{
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodDelete, "/ansible/inventory-sources/"+src, nil, token); err != nil || status >= 300 {
						t.Fatalf("deleting the inventory source out of band: status %d, %v", status, err)
					}
				},
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Schedule\s+target\s+not\s+found`),
			},
			{
				PreConfig: func() {
					doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+scheduleID, nil, token)
					if err != nil || status != http.StatusOK {
						t.Fatalf("after the refused plan the schedule answers %d, %v; want 200 under the same id", status, err)
					}
					if testAccAttribute(doc, "last-run-at") == nil {
						t.Fatalf("the schedule lost its last-run record: %v", doc)
					}
				},
				Config:      config,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Schedule\s+target\s+not\s+found`),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_unknownType proves #70 against a live API: an existing, disabled
// schedule whose type comes from a value unknown at plan, which would resolve to its current type, is
// refused at plan; the schedule keeps its id and stays disabled.
func TestAccStackweaverAnsibleSchedule_unknownType(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv, name := testAccName("inv-unk-type"), testAccName("sched-unk-type")
	addr := "stackweaver_ansible_schedule.s"
	token := os.Getenv("TFE_TOKEN")
	schedule := func(typ, extra string) string {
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
}
%[5]s
resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = %[4]s
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"
  # Disabled, as the test needs; since #60 the configuration says so, or the next apply enables it.
  enabled             = false
}
`, org, inv, name, typ, extra)
	}
	var id string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: schedule(`"inventory_source"`, ""),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/schedules/"+id+"/actions/disable", nil, token); err != nil || status >= 300 {
						return fmt.Errorf("disabling the schedule: status %d, %w", status, err)
					}
					return nil
				},
			},
			{
				Config: schedule("terraform_data.type.output", `
resource "terraform_data" "type" {
  input = "inventory_source"
}
`),
				ExpectError: regexp.MustCompile(`type\s+must\s+be\s+known\s+at\s+plan`),
			},
			{
				PreConfig: func() {
					doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, token)
					if err != nil || status != http.StatusOK || testAccAttribute(doc, "status") != "disabled" {
						t.Fatalf("after the refused plan the schedule answers %d, %v with status %v; want 200 and disabled", status, err, testAccAttribute(doc, "status"))
					}
				},
				Config:   schedule(`"inventory_source"`, ""),
				PlanOnly: true,
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_triggeredReplacementKeepsConfig proves #74 against a live API: a
// schedule whose stored config holds a key an older Stackweaver accepted (written straight into the
// slot database, since the current API refuses it) is not replaced through
// lifecycle.replace_triggered_by: the plan fails and the schedule keeps its id and config. Once the
// config is clean, the same trigger replaces it.
func TestAccStackweaverAnsibleSchedule_triggeredReplacementKeepsConfig(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	testAccRequireEnv(t, "STACKWEAVER_ACC_SLOT_DB")
	org := testAccOrganization()
	inv, name := testAccName("inv-trig"), testAccName("sched-trig")
	addr := "stackweaver_ansible_schedule.s"
	token := os.Getenv("TFE_TOKEN")
	config := func(trigger string) string {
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
}

resource "terraform_data" "trigger" {
  input = %[4]q
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"

  lifecycle {
    replace_triggered_by = [terraform_data.trigger]
  }
}
`, org, inv, name, trigger)
	}
	var id string
	storedConfig := func() string {
		return testAccSlotSQL(t, fmt.Sprintf("select config::text from ansible_schedules where id = '%s'", id))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: config("a"),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					testAccSlotSQL(t, fmt.Sprintf(`update ansible_schedules set config = '{"forks": 5}'::jsonb where id = '%s'`, id))
					return nil
				},
			},
			{
				Config:      config("b"),
				ExpectError: regexp.MustCompile(`(?s)unsupported key.*replace_triggered_by`),
			},
			{
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, token); err != nil || status != http.StatusOK {
						t.Fatalf("after the refused plan the schedule answers %d, %v; want 200", status, err)
					}
					if got := storedConfig(); !strings.Contains(got, `"forks": 5`) {
						t.Fatalf("after the refused plan the stored config is %s; want forks kept", got)
					}
					testAccSlotSQL(t, fmt.Sprintf(`update ansible_schedules set config = '{}'::jsonb where id = '%s'`, id))
				},
				Config: config("b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: func(s *terraform.State) error {
					if got := s.RootModule().Resources[addr].Primary.ID; got == id {
						return fmt.Errorf("schedule id = %s, want a replacement once the config is clean", got)
					}
					return nil
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_replacementTargetChecks proves #73 against a live API: each planned
// replacement reads its new own target and that target's organization through the real routes (a
// playbook and a job template through their project, an inventory source through its inventory and
// the organization's external-id), so replacements to targets of the provider's organization apply,
// and a type change to a target that does not exist fails at plan and keeps the schedule.
func TestAccStackweaverAnsibleSchedule_replacementTargetChecks(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	name := testAccName("sched-tgt")
	addr := "stackweaver_ansible_schedule.s"
	const missing = "5c1e0a3e-7d42-4b8f-9a10-00000000dead"
	config := func(target string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[4]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[4]q
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[4]q
}

resource "stackweaver_ansible_inventory_source" "src" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[4]q
  source_type  = "aws"
}

resource "stackweaver_ansible_job_template" "jt" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  playbook_id  = stackweaver_ansible_playbook.pb.id
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[4]q
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %[4]q
  cron_expression = "0 3 * * *"
%[5]s
}
`, org, vcs[0], vcs[1], name, target)
	}
	var id string
	replaced := func(s *terraform.State) error {
		got := s.RootModule().Resources[addr].Primary.ID
		if got == id {
			return fmt.Errorf("schedule id = %s, want a replacement", got)
		}
		id = got
		return nil
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config(`  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id`), Check: replaced},
			{Config: config(`  type        = "playbook_sync"
  playbook_id = stackweaver_ansible_playbook.pb.id`), Check: replaced},
			{Config: config(`  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id`), Check: replaced},
			{Config: config(`  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id`), Check: replaced},
			{
				Config: config(`  type        = "playbook_sync"
  playbook_id = "` + missing + `"`),
				ExpectError: regexp.MustCompile(regexp.QuoteMeta(missing) + `\s+does\s+not\s+exist`),
			},
			{
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, os.Getenv("TFE_TOKEN")); err != nil || status != http.StatusOK {
						t.Fatalf("after the refused plan the schedule answers %d, %v; want 200", status, err)
					}
				},
				Config: config(`  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id`),
				PlanOnly: true,
			},
		},
	})
}

// testAccWorkflowSchedule creates a workflow and a workflow schedule through the API, both deleted when
// the test ends, and returns their ids.
func testAccWorkflowSchedule(t *testing.T, org, token, name string) (wfID, schID string) {
	t.Helper()
	wf, status, err := testAccAPIRaw(http.MethodPost, "/organizations/"+org+"/ansible/workflows", map[string]any{
		"data": map[string]any{"type": "ansible-workflows", "attributes": map[string]any{"name": testAccName("wf")}},
	}, token)
	if err != nil || status >= 300 {
		t.Fatalf("creating a workflow: status %d, %v", status, err)
	}
	wfID, _ = wf["data"].(map[string]any)["id"].(string)
	t.Cleanup(func() { _, _, _ = testAccAPIRaw(http.MethodDelete, "/ansible/workflows/"+wfID, nil, token) })
	sch, status, err := testAccAPIRaw(http.MethodPost, "/organizations/"+org+"/ansible/schedules", map[string]any{
		"data": map[string]any{"type": "schedules", "attributes": map[string]any{
			"name": name, "description": "imported", "schedule-type": "workflow", "workflow-id": wfID,
			"cron-expression": "0 4 * * *", "timezone": "UTC",
		}},
	}, token)
	if err != nil || status >= 300 {
		t.Fatalf("creating a workflow schedule: status %d, %v", status, err)
	}
	schID, _ = sch["data"].(map[string]any)["id"].(string)
	t.Cleanup(func() { _, _, _ = testAccAPIRaw(http.MethodDelete, "/ansible/schedules/"+schID, nil, token) })
	return wfID, schID
}

// testAccWorkflowScheduleConfig is the configuration that matches testAccWorkflowSchedule's schedule.
func testAccWorkflowScheduleConfig(org, name, wfID string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  description     = "imported"
  type            = "workflow"
  workflow_id     = %q
  cron_expression = "0 4 * * *"
}
`, org, name, wfID)
}

// TestAccStackweaverAnsibleSchedule_windowInPlace proves AC-01, AC-02 and AC-03: each date changes and
// clears in place, the schedule keeps its id and run count, and a date changed through the API plans an
// update of that date alone.
func TestAccStackweaverAnsibleSchedule_windowInPlace(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	token := os.Getenv("TFE_TOKEN")
	inv, name := testAccName("inv-window"), testAccName("sched-window")
	addr := "stackweaver_ansible_schedule.s"
	config := func(window string) string {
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
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"
%[4]s}
`, org, inv, name, window)
	}
	var id string
	// api reads the schedule and checks its id-bound attributes: a run count of 1 and the two dates,
	// "" meaning the API returns none.
	api := func(start, end string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			if got := s.RootModule().Resources[addr].Primary.ID; got != id {
				return fmt.Errorf("schedule id %s, want %s kept", got, id)
			}
			doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, token)
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("reading the schedule: %d, %w", status, err)
			}
			if n, _ := testAccAttribute(doc, "run-count").(float64); n != 1 {
				return fmt.Errorf("run-count %v, want 1 kept", testAccAttribute(doc, "run-count"))
			}
			for key, want := range map[string]string{"start-date-time": start, "end-date-time": end} {
				if got, _ := testAccAttribute(doc, key).(string); got != want {
					return fmt.Errorf("%s %q, want %q", key, got, want)
				}
			}
			return nil
		}
	}
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config("  start_date_time     = \"2027-01-01T00:00:00Z\"\n  end_date_time       = \"2027-12-31T00:00:00Z\"\n"),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/schedules/"+id+"/actions/run-now", nil, token); err != nil || status >= 300 {
						return fmt.Errorf("running the schedule once: %d, %w", status, err)
					}
					return nil
				},
			},
			{
				Config:           config("  start_date_time     = \"2027-02-01T00:00:00Z\"\n  end_date_time       = \"2027-12-31T00:00:00Z\"\n"),
				ConfigPlanChecks: update,
				Check:            api("2027-02-01T00:00:00Z", "2027-12-31T00:00:00Z"),
			},
			{
				Config:           config("  start_date_time     = \"2027-02-01T00:00:00Z\"\n  end_date_time       = \"2027-11-30T00:00:00Z\"\n"),
				ConfigPlanChecks: update,
				Check:            api("2027-02-01T00:00:00Z", "2027-11-30T00:00:00Z"),
			},
			{
				// Removing the start clears it and keeps the end.
				Config:           config("  end_date_time       = \"2027-11-30T00:00:00Z\"\n"),
				ConfigPlanChecks: update,
				Check:            api("", "2027-11-30T00:00:00Z"),
			},
			{
				// An empty end clears it.
				Config:           config("  end_date_time       = \"\"\n"),
				ConfigPlanChecks: update,
				Check:            api("", ""),
			},
			{
				// An end set through the API is drift: the plan updates that date alone, back to none.
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/schedules/"+id, map[string]any{
						"data": map[string]any{"type": "schedules", "attributes": map[string]any{"end-date-time": "2027-10-01T00:00:00Z"}},
					}, token); err != nil || status >= 300 {
						t.Fatalf("setting the end through the API: %d, %v", status, err)
					}
				},
				Config: config("  end_date_time       = \"\"\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("end_date_time"), knownvalue.StringExact("")),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("start_date_time"), knownvalue.Null()),
				}},
				Check: api("", ""),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_upgradeEmptyDates proves AC-02's upgrade: a schedule the published
// provider created with empty dates plans no change under this provider.
func TestAccStackweaverAnsibleSchedule_upgradeEmptyDates(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	org := testAccOrganization()
	inv, name := testAccName("inv-upg"), testAccName("sched-upg")
	config := fmt.Sprintf(`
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
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"
  start_date_time     = ""
  end_date_time       = ""
}
`, org, inv, name)
	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.10.1"},
				},
				Config: config,
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				}},
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_importWorkflow proves AC-04: a workflow schedule imports by id with
// its workflow_id, and the matching configuration then plans no change.
func TestAccStackweaverAnsibleSchedule_importWorkflow(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	token := os.Getenv("TFE_TOKEN")
	name := testAccName("sched-wf")
	wfID, schID := testAccWorkflowSchedule(t, org, token, name)
	config := testAccWorkflowScheduleConfig(org, name, wfID)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config:             config,
				ResourceName:       "stackweaver_ansible_schedule.s",
				ImportState:        true,
				ImportStateId:      schID,
				ImportStatePersist: true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 || states[0].ID != schID || states[0].Attributes["workflow_id"] != wfID ||
						states[0].Attributes["type"] != "workflow" {
						return fmt.Errorf("imported %v, want schedule %s with workflow_id %s", states, schID, wfID)
					}
					return nil
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				}},
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_skippedOccurrence proves last_skipped_at and last_skip_reason
// against the scheduler: a run that waits for an approval keeps the schedule's first occurrence queued, so
// the timer skips the next one, and a refresh reads both. It takes two to three minutes, because a
// schedule fires at most once a minute.
func TestAccStackweaverAnsibleSchedule_skippedOccurrence(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org, token, name := testAccOrganization(), os.Getenv("TFE_TOKEN"), testAccName("sched-skip")
	const addr = "stackweaver_ansible_schedule.s"

	wf := testAccAPI(t, http.MethodPost, "/organizations/"+org+"/ansible/workflows", map[string]any{
		"data": map[string]any{"type": "ansible-workflows", "attributes": map[string]any{"name": name}},
	})
	wfID, _ := wf["data"].(map[string]any)["id"].(string)
	t.Cleanup(func() {
		runs, _, _ := testAccAPIRaw(http.MethodGet, "/ansible/workflows/"+wfID+"/jobs", nil, token)
		list, _ := runs["data"].([]any)
		for _, run := range list {
			_, _, _ = testAccAPIRaw(http.MethodPost, "/ansible/workflow-jobs/"+run.(map[string]any)["id"].(string)+"/actions/cancel", nil, token)
		}
		if _, status, err := testAccAPIRaw(http.MethodDelete, "/ansible/workflows/"+wfID, nil, token); err != nil || status >= 300 {
			t.Errorf("deleting the workflow: status %d, %v", status, err)
		}
	})
	testAccAPI(t, http.MethodPost, "/ansible/workflows/"+wfID+"/nodes", map[string]any{
		"data": map[string]any{"type": "ansible-workflow-nodes", "attributes": map[string]any{"node-type": "approval", "identifier": "wait"}},
	})
	testAccAPI(t, http.MethodPost, "/ansible/workflows/"+wfID+"/launch", nil)

	config := fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  type            = "workflow"
  workflow_id     = %q
  cron_expression = "* * * * *"
}
`, org, name, wfID)
	var id string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "last_skipped_at"),
					resource.TestCheckNoResourceAttr(addr, "last_skip_reason"),
					func(s *terraform.State) error {
						id = s.RootModule().Resources[addr].Primary.ID
						return nil
					}),
			},
			{
				PreConfig: func() {
					deadline := time.Now().Add(5 * time.Minute)
					for testAccAttribute(testAccAPI(t, http.MethodGet, "/ansible/schedules/"+id, nil), "last-skipped-at") == nil {
						if time.Now().After(deadline) {
							t.Fatal("the scheduler skipped no occurrence in five minutes")
						}
						time.Sleep(5 * time.Second)
					}
				},
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(addr, "last_skipped_at"),
					resource.TestCheckResourceAttr(addr, "last_skip_reason", "previous_occurrence_queued")),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_deletedWorkflow proves AC-05: after the schedule's workflow is
// deleted through the API, the plan for a configuration still naming it fails with the missing-target
// refusal, and the schedule is kept.
func TestAccStackweaverAnsibleSchedule_deletedWorkflow(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	token := os.Getenv("TFE_TOKEN")
	name := testAccName("sched-wfdel")
	wfID, schID := testAccWorkflowSchedule(t, org, token, name)
	config := testAccWorkflowScheduleConfig(org, name, wfID)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config:             config,
				ResourceName:       "stackweaver_ansible_schedule.s",
				ImportState:        true,
				ImportStateId:      schID,
				ImportStatePersist: true,
			},
			{
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodDelete, "/ansible/workflows/"+wfID, nil, token); err != nil || status >= 300 {
						t.Fatalf("deleting the workflow: %d, %v", status, err)
					}
				},
				Config:      config,
				ExpectError: regexp.MustCompile(`Schedule\s+target\s+not\s+found`),
			},
			{
				// The refused plan changed nothing: the schedule is still there. Its run count is not
				// readable once the workflow is deleted. The configuration is removed so the test's destroy leaves the schedule to its cleanup.
				Config: fmt.Sprintf("provider \"stackweaver\" {\n  organization = %q\n}\n", org),
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+schID, nil, token)
					if err != nil || status != http.StatusOK {
						t.Fatalf("the schedule after the refused plan: %d, %v; want it kept", status, err)
					}
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_clearedTargetGaps proves that after refresh clears a deleted
// target, replacing onto a readable target in another organization, changing the schedule type to a
// missing or unknown target, or changing to a VCS inventory with a stale last-sync-at and zero
// applied sync sequence (sync-schedulable false) all fail at plan while keeping the original
// schedule ID and recorded run fields unchanged.
func TestAccStackweaverAnsibleSchedule_clearedTargetGaps(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	testAccRequireEnv(t, "STACKWEAVER_ACC_SLOT_DB")
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	token := os.Getenv("TFE_TOKEN")
	addr := "stackweaver_ansible_schedule.s"
	const missingPlaybook = "5c1e0a3e-7d42-4b8f-9a10-00000000cafe"

	inv := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": testAccName("inv-gap")}, nil, "/ansible/inventories/%s")
	src := testAccCreate(t, "/ansible/inventories/"+inv+"/sources", "inventory-sources",
		map[string]any{"name": testAccName("src-gap"), "source-type": "aws"}, nil, "/ansible/inventory-sources/%s")

	// VCS inventory with a stale last-sync-at and zero applied sync sequence: sync-schedulable is
	// false even though last-sync-at is set.
	staleInv := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{
			"name":           testAccName("inv-stale-seq"),
			"inventory-type": "vcs",
			"vcs-repository": vcs[1],
			"vcs-branch":     "main",
			"inventory-path": "hosts.yml",
		},
		map[string]any{
			"vcs-connection": map[string]any{"data": map[string]any{"type": "vcs-connections", "id": vcs[0]}},
		},
		"/ansible/inventories/%s")
	if !regexpUUID.MatchString(staleInv) {
		t.Fatalf("stale inventory id %q is not a UUID", staleInv)
	}
	testAccSlotSQL(t, fmt.Sprintf(
		`UPDATE ansible_inventories SET last_sync_at = NOW() - INTERVAL '30 days', last_sync_status = 'successful', last_sync_sequence = 0, applied_sync_sequence = 0 WHERE id = '%s'`,
		staleInv,
	))
	staleDoc := testAccAPI(t, http.MethodGet, "/ansible/inventories/"+staleInv, nil)
	if testAccAttribute(staleDoc, "last-sync-at") == nil || testAccAttribute(staleDoc, "sync-schedulable") != false {
		t.Fatalf("stale inventory fixture has last-sync-at=%v sync-schedulable=%v, want non-nil timestamp and false",
			testAccAttribute(staleDoc, "last-sync-at"), testAccAttribute(staleDoc, "sync-schedulable"))
	}

	// Readable target in a second organization that the same token can read.
	otherOrg := levelAccOrganization(t)
	otherInv := testAccCreate(t, "/organizations/"+otherOrg+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": testAccName("inv-other-org")}, nil, "/ansible/inventories/%s")
	otherSrc := testAccCreate(t, "/ansible/inventories/"+otherInv+"/sources", "inventory-sources",
		map[string]any{"name": testAccName("src-other-org"), "source-type": "aws"}, nil, "/ansible/inventory-sources/%s")
	if _, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventory-sources/"+otherSrc, nil, token); err != nil || status != http.StatusOK {
		t.Fatalf("reading foreign target %s: status %d, %v; want readable target in another org", otherSrc, status, err)
	}

	name := testAccName("sched-gap")

	scheduleConfig := func(extra, typ, targetLine string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}
%s
resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  type            = %q
  %s
  cron_expression = "0 4 * * *"
}
`, org, extra, name, typ, targetLine)
	}

	type scheduleRunRecord struct {
		id             string
		lastRunAt      string
		runCount       int64
		lastRunStatus  string
		lastWorkItemID string
	}
	readRunRecord := func(id string) (scheduleRunRecord, error) {
		doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, token)
		if err != nil {
			return scheduleRunRecord{}, fmt.Errorf("reading schedule %s: %w", id, err)
		}
		if status != http.StatusOK {
			return scheduleRunRecord{}, fmt.Errorf("reading schedule %s: status %d", id, status)
		}
		rec := scheduleRunRecord{
			id:             testAccDataString(doc, "id"),
			lastWorkItemID: testAccRelationshipID(doc, "last-work-item"),
		}
		if v, ok := testAccAttribute(doc, "last-run-at").(string); ok {
			rec.lastRunAt = v
		}
		if v, ok := testAccAttribute(doc, "run-count").(float64); ok {
			rec.runCount = int64(v)
		}
		if v, ok := testAccAttribute(doc, "last-run-status").(string); ok {
			rec.lastRunStatus = v
		}
		return rec, nil
	}

	var before scheduleRunRecord
	keepScheduleAndRunRecord := func() {
		after, err := readRunRecord(before.id)
		if err != nil {
			t.Fatalf("after refused plan: %v", err)
		}
		if after != before {
			t.Fatalf("schedule or run record changed after refused plan: got %+v, want %+v", after, before)
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: scheduleConfig("", "inventory_source", fmt.Sprintf("inventory_source_id = %q", src)),
				Check: func(s *terraform.State) error {
					id := s.RootModule().Resources[addr].Primary.ID
					if err := testAccScheduleRunNow(id); err != nil {
						return err
					}
					var err error
					before, err = readRunRecord(id)
					if err != nil {
						return err
					}
					if before.id != id || before.lastRunAt == "" || before.runCount < 1 {
						return fmt.Errorf("run-now did not record a run: %+v", before)
					}
					return nil
				},
			},
			{
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodDelete, "/ansible/inventory-sources/"+src, nil, token); err != nil || status >= 300 {
						t.Fatalf("deleting the inventory source out of band: status %d, %v", status, err)
					}
				},
				Config:      scheduleConfig("", "inventory_source", fmt.Sprintf("inventory_source_id = %q", otherSrc)),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Schedule\s+target\s+in\s+another\s+organization`),
			},
			{
				PreConfig:   keepScheduleAndRunRecord,
				Config:      scheduleConfig("", "playbook_sync", fmt.Sprintf("playbook_id = %q", missingPlaybook)),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Schedule\s+target\s+not\s+found`),
			},
			{
				PreConfig: keepScheduleAndRunRecord,
				Config: scheduleConfig(`
resource "terraform_data" "late" {
  input = "`+missingPlaybook+`"
}
`, "playbook_sync", "playbook_id = terraform_data.late.output"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`playbook_id\s+must\s+be\s+known\s+at\s+plan\s+when\s+changing`),
			},
			{
				PreConfig:   keepScheduleAndRunRecord,
				Config:      scheduleConfig("", "inventory_sync", fmt.Sprintf("inventory_id = %q", staleInv)),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`not\s+yet\s+a\s+valid\s+target`),
			},
			{
				PreConfig: keepScheduleAndRunRecord,
				Config:    fmt.Sprintf("provider \"stackweaver\" {\n  organization = %q\n}\n", org),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_upgradeUnsupportedConfigRecovery proves that a v0 state holding
// an unsupported config key fails the state upgrade with recovery instructions naming terraform state
// rm and terraform import without echoing the unsupported key, and that running the documented
// terraform state rm and terraform import commands in an isolated workspace yields an empty next plan
// under the same remote schedule ID.
func TestAccStackweaverAnsibleSchedule_upgradeUnsupportedConfigRecovery(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	testAccRequireEnv(t, "STACKWEAVER_ACC_SLOT_DB")
	cli := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if cli == "" {
		var err error
		cli, err = exec.LookPath("terraform")
		if err != nil {
			t.Skip("set TF_ACC_TERRAFORM_PATH or install terraform on PATH")
		}
	}

	org := testAccOrganization()
	token := os.Getenv("TFE_TOKEN")
	name := testAccName("sched-up-err")
	related := func(jsonapiType, id string) map[string]any {
		return map[string]any{"data": map[string]any{"type": jsonapiType, "id": id}}
	}
	project := testAccCreate(t, "/organizations/"+org+"/projects", "projects", map[string]any{"name": name}, nil, "/projects/%s")
	inProject := related("projects", project)
	playbook := testAccCreate(t, "/organizations/"+org+"/ansible/playbooks", "ansible-playbooks",
		map[string]any{"name": name, "playbook-path": "site.yml"}, map[string]any{"project": inProject}, "/ansible/playbooks/%s")
	inventory := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": name, "inventory-type": "static"}, map[string]any{"project": inProject}, "/ansible/inventories/%s")
	template := testAccCreate(t, "/organizations/"+org+"/ansible/job-templates", "ansible-job-templates",
		map[string]any{"name": name, "ask-limit-on-launch": true}, map[string]any{
			"project": inProject, "playbook": related("ansible-playbooks", playbook), "inventory": related("ansible-inventories", inventory),
		}, "/ansible/job-templates/%s")

	writeFile := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tfEnv := func(rcPath string) []string {
		var env []string
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "TF_CLI_CONFIG_FILE=") {
				continue
			}
			env = append(env, kv)
		}
		return append(env, "TF_CLI_CONFIG_FILE="+rcPath, "TF_IN_AUTOMATION=1")
	}
	runRaw := func(dir, rcPath, bin string, args ...string) (string, int) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir = dir
		if rcPath != "" {
			cmd.Env = tfEnv(rcPath)
		}
		out, err := cmd.CombinedOutput()
		if err == nil {
			return string(out), 0
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return string(out), exitErr.ExitCode()
		}
		t.Fatalf("%s %s: %v\n%s", bin, strings.Join(args, " "), err, out)
		return "", -1
	}
	mustRun := func(dir, rcPath, bin string, args ...string) string {
		t.Helper()
		out, code := runRaw(dir, rcPath, bin, args...)
		if code != 0 {
			t.Fatalf("%s %s exited %d:\n%s", bin, strings.Join(args, " "), code, out)
		}
		return out
	}

	binDir := t.TempDir()
	binary := filepath.Join(binDir, "terraform-provider-stackweaver")
	mustRun("../..", "", "go", "build", "-o", binary, ".")
	directRC := filepath.Join(binDir, "direct.terraformrc")
	writeFile(directRC, "provider_installation {\n  direct {}\n}\n")
	overrideRC := filepath.Join(binDir, "override.terraformrc")
	writeFile(overrideRC, fmt.Sprintf("provider_installation {\n  dev_overrides { \"vhco-pro/stackweaver\" = %q }\n  direct {}\n}\n", binDir))

	dir := t.TempDir()
	mainTF := filepath.Join(dir, "main.tf")
	writeConfig := func(versionLine, extraAttr string) {
		writeFile(mainTF, fmt.Sprintf(`
terraform {
  required_providers {
    stackweaver = {
      source = "vhco-pro/stackweaver"
      %s
    }
  }
}

provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  type            = "job_template"
  job_template_id = %q
  cron_expression = "0 3 * * *"
  %s
}

output "schedule_id" {
  value = stackweaver_ansible_schedule.s.id
}
`, versionLine, org, name, template, extraAttr))
	}

	// Step 1: create v0 state with provider 0.4.1.
	writeConfig(`version = "0.4.1"`, "")
	mustRun(dir, directRC, cli, "init", "-input=false", "-no-color")
	mustRun(dir, directRC, cli, "apply", "-auto-approve", "-input=false", "-no-color")
	scheduleID := strings.TrimSpace(mustRun(dir, directRC, cli, "output", "-raw", "schedule_id"))
	if !regexpUUID.MatchString(scheduleID) {
		t.Fatalf("schedule_id = %q, want a UUID", scheduleID)
	}
	t.Cleanup(func() {
		_, _, _ = testAccAPIRaw(http.MethodDelete, "/ansible/schedules/"+scheduleID, nil, token)
	})

	// Step 2: store an unsupported legacy key in Stackweaver and refresh into v0 state.
	const secretKey = "secret_legacy_key"
	testAccSlotSQL(t, fmt.Sprintf(`update ansible_schedules set config = jsonb_build_object('limit', 'web', '%s', 5) where id = '%s'`, secretKey, scheduleID))
	mustRun(dir, directRC, cli, "refresh", "-input=false", "-no-color")

	// Step 3: switch to the current provider and updated configuration; plan must fail the v0
	// state upgrade with recovery instructions and without echoing the unsupported key.
	writeConfig("", `limit = "web"`)
	planOut, planCode := runRaw(dir, overrideRC, cli, "plan", "-input=false", "-no-color")
	if planCode == 0 {
		t.Fatalf("expected v0 state upgrade failure, got exit 0:\n%s", planOut)
	}
	wantErr := regexp.MustCompile(`(?s)1\s+unsupported\s+key.*Changing\s+the\s+configuration\s+does\s+not\s+get\s+past.*terraform\s+state\s+rm.*terraform\s+import`)
	if !wantErr.MatchString(planOut) || !strings.Contains(planOut, scheduleID) {
		t.Fatalf("upgrade error output did not match recovery guidance for %s:\n%s", scheduleID, planOut)
	}
	if strings.Contains(planOut, secretKey) {
		t.Fatalf("upgrade error output echoed unsupported key %q:\n%s", secretKey, planOut)
	}

	// Step 4: run the documented recovery commands (state rm + import).
	mustRun(dir, overrideRC, cli, "state", "rm", "-no-color", "stackweaver_ansible_schedule.s")
	importOut := mustRun(dir, overrideRC, cli, "import", "-input=false", "-no-color", "stackweaver_ansible_schedule.s", scheduleID)
	if !strings.Contains(importOut, "1 unsupported key") {
		t.Fatalf("import output missing unsupported-key warning:\n%s", importOut)
	}
	if strings.Contains(importOut, secretKey) {
		t.Fatalf("import output echoed unsupported key %q:\n%s", secretKey, importOut)
	}

	// Step 5: assert the user's next plan is empty (exit code 0 with -detailed-exitcode) and
	// state and Stackweaver still hold the exact same remote schedule ID.
	nextPlanOut, nextPlanCode := runRaw(dir, overrideRC, cli, "plan", "-detailed-exitcode", "-input=false", "-no-color")
	if nextPlanCode != 0 {
		t.Fatalf("expected empty plan (exit 0) after state rm + import, got exit %d:\n%s", nextPlanCode, nextPlanOut)
	}
	shown := mustRun(dir, overrideRC, cli, "state", "show", "-no-color", "stackweaver_ansible_schedule.s")
	if !strings.Contains(shown, scheduleID) || !strings.Contains(shown, `"web"`) {
		t.Fatalf("state after import missing schedule id %s or limit web:\n%s", scheduleID, shown)
	}
	doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+scheduleID, nil, token)
	if err != nil || status != http.StatusOK || testAccDataString(doc, "id") != scheduleID {
		t.Fatalf("remote schedule %s after recovery: status=%d err=%v doc=%v", scheduleID, status, err, doc)
	}

	mustRun(dir, overrideRC, cli, "destroy", "-auto-approve", "-input=false", "-no-color")
}
