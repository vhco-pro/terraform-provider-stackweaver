// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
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
// the schedule resource takes from the provider configuration. name is unique per test, so an
// object a failed earlier run left behind does not collide.
func testAccScheduleJobTemplateConfig(org, name, connection, repository, launch string) string {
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
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %[5]q
  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id
  cron_expression = "0 3 * * *"
%[4]s}
`, org, connection, repository, launch, name)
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

// scheduleLaunchRefusalPattern matches the plan-time refusal of launch values on a playbook_sync
// schedule as Terraform prints it, wrapped or not (R-10 F-08).
var scheduleLaunchRefusalPattern = strings.Join(strings.Fields(
	"extra_vars, limit, tags and skip_tags apply only a job_template schedule's launch; a playbook_sync schedule takes none"), `\s+`)

// TestScheduleLaunchRefusalPattern lists the pattern's must-pass and must-fail examples (AC-05).
func TestScheduleLaunchRefusalPattern(t *testing.T) {
	re := regexp.MustCompile(scheduleLaunchRefusalPattern)
	for _, v := range []string{
		scheduleLaunchValuesConfigError(types.StringValue("playbook_sync"), true),
		"Error: Invalid launch values\n\n  extra_vars, limit, tags and skip_tags apply only a job_template\n  schedule's launch; a playbook_sync schedule takes none",
	} {
		if !re.MatchString(v) {
			t.Errorf("pattern does not match %q", v)
		}
	}
	for _, v := range []string{
		"only a job_template schedule",
		"extra_vars, limit, tags and skip_tags apply only a job_template schedule's launch; a workflow schedule takes none",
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
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], all),
				Check: testAccCheckScheduleConfig(addr, map[string]any{
					"extra_vars": map[string]any{"reboot": "false"}, "limit": "web", "tags": "deploy", "skip_tags": "slow",
				}),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], changed),
				Check: testAccCheckScheduleConfig(addr, map[string]any{
					"extra_vars": map[string]any{"reboot": "true"}, "limit": "db", "tags": "patch", "skip_tags": "",
				}),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], ""),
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
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1],
					`  config = jsonencode({ limit = "web", extra_vars = { a = "1" } })
`),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], `  limit      = "web"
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
	sch := scheduleSchema(1)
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
					return nil
				},
			},
			{
				// The target inventory is deleted out of band: a refresh shows the schedule has no
				// target any more (R-8 F-01).
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodDelete, "/ansible/inventories/"+inventoryB, nil, os.Getenv("TFE_TOKEN")); err != nil || status >= 300 {
						t.Fatalf("deleting inventory b out of band: status %d, %v", status, err)
					}
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check:              resource.TestCheckNoResourceAttr(addr, "inventory_id"),
			},
			{
				// Configuring an eligible inventory replaces the schedule.
				Config: testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttrPair(addr, "inventory_id", "stackweaver_ansible_inventory.a", "id"),
			},
			{
				Config:      testAccScheduleInventorySyncConfig(org, vcs[0], vcs[1], "static"),
				ExpectError: regexp.MustCompile(`only\s+a\s+VCS\s+inventory\s+with\s+a\s+repository\s+and\s+path`),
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
// another attribute.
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
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1],
					`  config = jsonencode({ extra_vars = { retries = 3 } })
`),
				Check: testAccCheckScheduleConfig(addr, number),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], `  extra_vars  = { retries = "3" }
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
		return strings.Replace(testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], launch),
			"  name         = "+fmt.Sprintf("%q", name)+"\n}\n\nresource \"stackweaver_ansible_schedule\"",
			"  name         = "+fmt.Sprintf("%q", name)+"\n  extra_vars   = { tf_acc_keep = \"template\", tf_acc_over = \"template\" }\n}\n\nresource \"stackweaver_ansible_schedule\"", 1)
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
			return nil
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

// testAccCheckScheduleStatus reads the schedule's status from the API.
func testAccCheckScheduleStatus(addr, want string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not in state", addr)
		}
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading schedule: status %d: %w", status, err)
		}
		if got := testAccAttribute(out, "status"); got != want {
			return fmt.Errorf("API status = %v, want %s", got, want)
		}
		return nil
	}
}

// TestAccStackweaverAnsibleSchedule_enabled proves the enabled argument against a live API: a
// schedule created with enabled = false is disabled, enabling and disabling it in place change the
// API's status, and each step plans no change afterwards.
func TestAccStackweaverAnsibleSchedule_enabled(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	name := testAccName("sched-enabled")
	addr := "stackweaver_ansible_schedule.s"
	step := func(enabled, want string) resource.TestStep {
		return resource.TestStep{
			Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "  enabled = "+enabled+"\n"),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "enabled", enabled),
				resource.TestCheckResourceAttr(addr, "status", want),
				testAccCheckScheduleStatus(addr, want),
			),
		}
	}
	update := func(enabled, want string) resource.TestStep {
		s := step(enabled, want)
		s.ConfigPlanChecks = resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
		}
		return s
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			step("false", "disabled"),
			update("true", "enabled"),
			update("false", "disabled"),
		},
	})
}

// testAccScheduleDisableThroughAPI is a PreApply plan check that disables the schedule through the
// API after the plan is saved and before it is applied, as another operator would; action "enable"
// enables it instead.
type testAccScheduleDisableThroughAPI struct{ addr, action string }

func (c testAccScheduleDisableThroughAPI) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.addr {
			continue
		}
		before, _ := rc.Change.Before.(map[string]any)
		id, _ := before["id"].(string)
		action := c.action
		if action == "" {
			action = "disable"
		}
		_, status, err := testAccAPIRaw(http.MethodPost, "/ansible/schedules/"+id+"/actions/"+action, nil, os.Getenv("TFE_TOKEN"))
		if err != nil {
			resp.Error = fmt.Errorf("disabling the schedule: %w", err)
		} else if status != http.StatusOK {
			resp.Error = fmt.Errorf("disabling the schedule: status %d", status)
		}
		return
	}
	resp.Error = fmt.Errorf("%s not in the plan", c.addr)
}

// TestAccStackweaverAnsibleSchedule_externalDisableKept proves R-9 F-02 against a live API: with
// enabled left out, someone disables the schedule between the plan and the apply of an unrelated
// edit; the edit succeeds, the schedule stays disabled, and state records it.
func TestAccStackweaverAnsibleSchedule_externalDisableKept(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	name := testAccName("sched-ext")
	addr := "stackweaver_ansible_schedule.s"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], ""),
				Check:  testAccCheckScheduleStatus(addr, "enabled"),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "  description = \"edited\"\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{testAccScheduleDisableThroughAPI{addr: addr}},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "description", "edited"),
					resource.TestCheckResourceAttr(addr, "enabled", "false"),
					testAccCheckScheduleStatus(addr, "disabled"),
				),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_enableRefused proves R-9 F-04 against a live API: an
// inventory_sync schedule is created disabled; its inventory then loses its path outside Terraform;
// enabling it together with a description edit fails with the API's sentence, and state keeps the
// edit the PATCH applied and enabled = false, so the next plan proposes only the enable again.
func TestAccStackweaverAnsibleSchedule_enableRefused(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	inv, sched := testAccName("inv-refuse"), testAccName("sched-refuse")
	addr := "stackweaver_ansible_schedule.s"
	config := func(withSchedule bool, enabled, description string) string {
		c := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization      = %[1]q
  name              = %[2]q
  type              = "vcs"
  vcs_connection_id = %[3]q
  vcs_repository    = %[4]q
  vcs_branch        = "main"
  inventory_path    = "ansible-examples/inventory/test.ini"

  # The test removes the path outside Terraform; keep Terraform from restoring it.
  lifecycle {
    ignore_changes = [inventory_path]
  }
}
`, org, inv, vcs[0], vcs[1])
		if withSchedule {
			c += fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "s" {
  name            = %q
  type            = "inventory_sync"
  inventory_id    = stackweaver_ansible_inventory.inv.id
  cron_expression = "0 4 * * *"
  enabled         = %s
  description     = %q
}
`, sched, enabled, description)
		}
		return c
	}
	var inventoryID string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(false, "", ""),
				Check: resource.ComposeTestCheckFunc(
					testAccWaitInventorySynced("stackweaver_ansible_inventory.inv"),
					func(s *terraform.State) error {
						inventoryID = s.RootModule().Resources["stackweaver_ansible_inventory.inv"].Primary.ID
						return nil
					},
				),
			},
			{
				Config: config(true, "false", "first"),
				Check:  testAccCheckScheduleStatus(addr, "disabled"),
			},
			{
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/inventories/"+inventoryID, map[string]any{
						"data": map[string]any{"type": "ansible-inventories", "attributes": map[string]any{"inventory_path": ""}},
					}, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						t.Fatalf("removing the inventory path: status %d, %v", status, err)
					}
				},
				Config:      config(true, "true", "second"),
				ExpectError: regexp.MustCompile(`only\s+a\s+VCS\s+inventory\s+with\s+a\s+repository\s+and\s+path\s+can\s+be\s+synced\s+on\s+a\s+schedule`),
			},
			{
				// State kept the PATCH's description and enabled = false, which is what Stackweaver
				// holds: a configuration of exactly that plans no change.
				Config: config(true, "false", "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckScheduleStatus(addr, "disabled"),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_externalEnableReconciled proves R-10 F-05 against a live API:
// with enabled = false configured, someone enables the schedule between the plan and the apply of a
// description edit; the apply disables it again, so the result matches the plan.
func TestAccStackweaverAnsibleSchedule_externalEnableReconciled(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	name := testAccName("sched-reen")
	addr := "stackweaver_ansible_schedule.s"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "  enabled = false\n"),
				Check:  testAccCheckScheduleStatus(addr, "disabled"),
			},
			{
				Config: testAccScheduleJobTemplateConfig(org, name, vcs[0], vcs[1], "  enabled     = false\n  description = \"edited\"\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{testAccScheduleDisableThroughAPI{addr: addr, action: "enable"}},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "enabled", "false"),
					resource.TestCheckResourceAttr(addr, "description", "edited"),
					testAccCheckScheduleStatus(addr, "disabled"),
				),
			},
		},
	})
}
