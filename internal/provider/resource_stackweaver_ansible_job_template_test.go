// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestLevelRefForUpdate pins D1: a set value is sent, a removed value is cleared with "", and an
// attribute that stays unset is not sent.
func TestLevelRefForUpdate(t *testing.T) {
	cases := []struct {
		name        string
		plan, state types.String
		want        *string
	}{
		{"set", types.StringValue("img-2"), types.StringValue("img-1"), strPtr("img-2")},
		{"first set", types.StringValue("img-1"), types.StringNull(), strPtr("img-1")},
		{"removed", types.StringNull(), types.StringValue("img-1"), strPtr("")},
		{"stays unset", types.StringNull(), types.StringNull(), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := levelRefForUpdate(tc.plan, tc.state)
			switch {
			case tc.want == nil && got != nil:
				t.Errorf("got %q, want not sent", *got)
			case tc.want != nil && (got == nil || *got != *tc.want):
				t.Errorf("got %v, want %q", got, *tc.want)
			}
		})
	}
}

func strPtr(s string) *string { return &s }

// testAccRunSettingsFixtures creates, through the API, two Ansible run images, an agent pool and
// two reference identity bindings on that pool, and returns their ids.
func testAccRunSettingsFixtures(t *testing.T) (images [2]string, pool string, bindings [2]string) {
	t.Helper()
	org := testAccOrganization()
	ref := os.Getenv("STACKWEAVER_ACC_RUN_IMAGE_REF")
	if ref == "" {
		ref = "ghcr.io/vhco-pro/stackweaver-ansible-runner:latest"
	}
	for i := range images {
		images[i] = testAccCreate(t, "/organizations/"+org+"/run-images", "run-images",
			map[string]any{"name": testAccName(fmt.Sprintf("img%d", i)), "kind": "ansible", "image": ref}, nil, "/run-images/%s")
	}
	pool = testAccCreate(t, "/organizations/"+org+"/agent-pools", "agent-pools",
		map[string]any{"name": testAccName("pool")}, nil, "/agent-pools/%s")
	for i := range bindings {
		bindings[i] = testAccCreate(t, "/agent-pools/"+pool+"/identity-bindings", "identity-bindings",
			map[string]any{"name": testAccName(fmt.Sprintf("bind%d", i)), "mechanism": "gcp-workload-identity",
				"service-account": fmt.Sprintf("sw-acc-%d", i), "reference": true}, nil, "/identity-bindings/%s")
	}
	return images, pool, bindings
}

func testAccJobTemplateRunSettingsConfig(org, connection, repository, pool, image, binding string) string {
	settings := ""
	if image != "" {
		settings += fmt.Sprintf("  run_image_id        = %q\n", image)
	}
	if binding != "" {
		settings += fmt.Sprintf("  identity_binding_id = %q\n", binding)
	}
	return testAccRunNames(fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = "tf-acc-jt-run-settings"
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = "tf-acc-jt-run-settings"
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = "tf-acc-jt-run-settings"
}

resource "stackweaver_ansible_job_template" "jt" {
  organization  = %[1]q
  project_id    = stackweaver_project.p.id
  playbook_id   = stackweaver_ansible_playbook.pb.id
  inventory_id  = stackweaver_ansible_inventory.inv.id
  agent_pool_id = %[4]q
  name          = "tf-acc-jt-run-settings"
  forks         = 5
%[5]s}
`, org, connection, repository, pool, settings))
}

// TestAccStackweaverAnsibleJobTemplate_runSettings proves AC-01 for job templates: set, change and
// clear run_image_id and identity_binding_id, with the template on the pool that offers the
// bindings.
func TestAccStackweaverAnsibleJobTemplate_runSettings(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	images, pool, bindings := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_job_template.jt"
	withRetentionOf := func(days int) string {
		return strings.Replace(testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
			`resource "stackweaver_ansible_job_template" "jt" {`, fmt.Sprintf("resource \"stackweaver_ansible_job_template\" \"jt\" {\n  retention_days = %d", days), 1)
	}
	withRetention := withRetentionOf(30)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, images[0], bindings[0]),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("run_image_id"), knownvalue.StringExact(images[0])),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.StringExact(bindings[0])),
				},
			},
			{
				Config: testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, images[1], bindings[1]),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("run_image_id"), knownvalue.StringExact(images[1])),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.StringExact(bindings[1])),
				},
			},
			{
				// Uppercase ids name the same image and binding: the apply succeeds, state keeps the
				// configured spelling, and the next plan is empty (R-16 F-02).
				Config: testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, strings.ToUpper(images[1]), strings.ToUpper(bindings[1])),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("run_image_id"), knownvalue.StringExact(strings.ToUpper(images[1]))),
				},
			},
			{
				Config:   testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, strings.ToUpper(images[1]), strings.ToUpper(bindings[1])),
				PlanOnly: true,
			},
			{
				Config: testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
				Check:  testAccCheckLevelRefsCleared(addr, "/ansible/job-templates/%s"),
			},
			{
				Config: testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// A retention override applies ... (R-16 F-04)
				Config: withRetention,
				Check:  testAccCheckJobTemplateRetention(addr, float64(30)),
			},
			{
				// ... -1 clears it: the API reads null and the next plan is empty (R-18 F-01).
				Config: withRetentionOf(-1),
				Check:  testAccCheckJobTemplateRetention(addr, nil),
			},
			{
				Config:   withRetentionOf(-1),
				PlanOnly: true,
			},
			{
				// Leaving the argument out keeps what Stackweaver holds: no change is planned.
				Config:   testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
				PlanOnly: true,
			},
		},
	})
}

// testAccCheckLevelRefsCleared reads the object through the API and checks that it reports
// run-image-id and identity-binding-id as null, that is inheriting.
func testAccCheckLevelRefsCleared(addr, pathFormat string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not in state", addr)
		}
		out, status, err := testAccAPIRaw(http.MethodGet, fmt.Sprintf(pathFormat, rs.Primary.ID), nil, os.Getenv("TFE_TOKEN"))
		if err != nil {
			return fmt.Errorf("reading %s: %w", rs.Primary.ID, err)
		}
		if status != http.StatusOK {
			return fmt.Errorf("reading %s: status %d", rs.Primary.ID, status)
		}
		for _, k := range []string{"run-image-id", "identity-binding-id"} {
			if v := testAccAttribute(out, k); v != nil {
				return fmt.Errorf("%s = %v after clearing, want null", k, v)
			}
		}
		return nil
	}
}

// testAccCheckJobTemplateRetention reads the template's retention-days from the API; want nil means
// the API holds no override.
func testAccCheckJobTemplateRetention(addr string, want any) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id := s.RootModule().Resources[addr].Primary.ID
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/job-templates/"+id, nil, os.Getenv("TFE_TOKEN"))
		if err != nil {
			return fmt.Errorf("reading the template: %w", err)
		}
		if status != http.StatusOK {
			return fmt.Errorf("reading the template: status %d", status)
		}
		if got := testAccAttribute(out, "retention-days"); got != want {
			return fmt.Errorf("API retention-days = %v, want %v", got, want)
		}
		return nil
	}
}

// TestAccStackweaverAnsibleJobTemplate_upgradeNegativeRetention proves R-17 F-01 under R-18's rule:
// provider 0.4.1 stored a negative override as it was, which keeps jobs forever. A stored -1 with -1
// still configured plans no change, so the history stays (Scope, Not handled). Another stored
// negative value is refused at plan with the advice; setting 0 keeps the history explicitly.
func TestAccStackweaverAnsibleJobTemplate_upgradeNegativeRetention(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	_, pool, _ := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_job_template.jt"
	with := func(days int) string {
		return strings.Replace(testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
			`resource "stackweaver_ansible_job_template" "jt" {`, fmt.Sprintf("resource \"stackweaver_ansible_job_template\" \"jt\" {\n  retention_days = %d", days), 1)
	}
	old := map[string]resource.ExternalProvider{"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"}}

	t.Run("stored -1", func(t *testing.T) {
		resource.Test(t, resource.TestCase{
			Steps: []resource.TestStep{
				{ExternalProviders: old, Config: with(-1), Check: testAccCheckJobTemplateRetention(addr, float64(-1))},
				// An apply that plans nothing, not a plan-only step: it stores the state the new provider
				// upgraded, which Terraform's state JSON needs once a resource's schema version has moved (#55).
				{
					ProtoV6ProviderFactories: testAccStackweaverProviders(),
					Config:                   with(-1),
					ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				},
				{
					ProtoV6ProviderFactories: testAccStackweaverProviders(),
					Config:                   with(-1),
					PlanOnly:                 true,
					Check:                    testAccCheckJobTemplateRetention(addr, float64(-1)),
				},
			},
		})
	})
	t.Run("stored -5", func(t *testing.T) {
		resource.Test(t, resource.TestCase{
			Steps: []resource.TestStep{
				{ExternalProviders: old, Config: with(-5), Check: testAccCheckJobTemplateRetention(addr, float64(-5))},
				{
					ProtoV6ProviderFactories: testAccStackweaverProviders(),
					Config:                   with(-5),
					PlanOnly:                 true,
					ExpectError:              regexp.MustCompile(`retention_days\s+must\s+be\s+0\s+or\s+more,\s+or\s+-1\s+to\s+inherit`),
				},
				{
					ProtoV6ProviderFactories: testAccStackweaverProviders(),
					Config:                   with(0),
					Check:                    testAccCheckJobTemplateRetention(addr, float64(0)),
				},
				{ProtoV6ProviderFactories: testAccStackweaverProviders(), Config: with(0), PlanOnly: true},
			},
		})
	})
}

// TestAccStackweaverAnsibleJobTemplate_upgradeKeepsAPIRetention proves R-18 F-01: a template managed by
// provider 0.4.1 without retention_days gets retention 0 (keep forever) through the API; after the
// upgrade, with the configuration unchanged, the plan is empty and the override survives an apply.
func TestAccStackweaverAnsibleJobTemplate_upgradeKeepsAPIRetention(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	_, pool, _ := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_job_template.jt"
	config := testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", "")
	var id string

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.4.1"}},
				Config:            config,
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
			},
			{
				PreConfig: func() {
					_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/job-templates/"+id, map[string]any{
						"data": map[string]any{"type": "ansible-job-templates", "attributes": map[string]any{"retention-days": 0}},
					}, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						t.Fatalf("setting retention 0 through the API: status %d, %v", status, err)
					}
				},
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckJobTemplateRetention(addr, float64(0)),
			},
		},
	})
}

// testAccJobTemplatePatch is a PreApply plan check that writes attrs to the job template through the
// API after the plan is saved and before it is applied, as another writer would.
type testAccJobTemplatePatch struct {
	addr  string
	attrs map[string]any
}

func (c testAccJobTemplatePatch) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.addr {
			continue
		}
		before, _ := rc.Change.Before.(map[string]any)
		id, _ := before["id"].(string)
		_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/job-templates/"+id, map[string]any{
			"data": map[string]any{"type": "ansible-job-templates", "attributes": c.attrs},
		}, os.Getenv("TFE_TOKEN"))
		if err != nil {
			resp.Error = fmt.Errorf("writing %v: %w", c.attrs, err)
		} else if status != http.StatusOK {
			resp.Error = fmt.Errorf("writing %v: status %d", c.attrs, status)
		}
		return
	}
	resp.Error = fmt.Errorf("%s not in the plan", c.addr)
}

// TestAccStackweaverAnsibleJobTemplate_omittedRetentionNotSent proves R-19 F-01: with retention_days
// left out of the configuration, an update never sends retention-days, so an override another writer
// sets between plan and apply (0, keeping jobs forever) survives an unrelated edit.
func TestAccStackweaverAnsibleJobTemplate_omittedRetentionNotSent(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	_, pool, _ := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_job_template.jt"
	base := testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", "")
	head := `resource "stackweaver_ansible_job_template" "jt" {`
	with := func(line string) string { return strings.Replace(base, head, head+"\n  "+line, 1) }

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: with("retention_days = 30"),
				Check:  testAccCheckJobTemplateRetention(addr, float64(30)),
			},
			{
				// retention_days leaves the configuration and the description changes; another
				// writer sets 0 after the plan is saved.
				Config: with(`description = "edited"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
						testAccJobTemplatePatch{addr, map[string]any{"retention-days": 0}},
					},
				},
				Check: resource.ComposeTestCheckFunc(
					testAccCheckJobTemplateRetention(addr, float64(0)),
					resource.TestCheckResourceAttr(addr, "retention_days", "0"),
				),
			},
			{
				Config:   with(`description = "edited"`),
				PlanOnly: true,
			},
		},
	})
}

// TestJobTemplateExtraVarsRead pins AC-02 for job templates: a stored object reads as an object and a
// null as a null, not as Go's map[a:1] notation and "".
func TestJobTemplateExtraVarsRead(t *testing.T) {
	tpl := &stackweaver.AnsibleJobTemplate{ID: "jt1", Name: "jt", ExtraVars: map[string]any{
		"obj": map[string]any{"a": json.Number("1")}, "n": nil,
	}}
	m, err := modelFromJobTemplate(tpl, "org", types.DynamicNull())
	if err != nil {
		t.Fatal(err)
	}
	want := types.DynamicValue(testObject(t, map[string]attr.Value{
		"obj": testObject(t, map[string]attr.Value{"a": testNumber(t, "1")}),
		"n":   types.DynamicNull(),
	}))
	if !m.ExtraVars.Equal(want) {
		t.Errorf("extra_vars = %s, want %s", m.ExtraVars, want)
	}
}

// A template's job type and its two ask-on-launch flags read into state; a Stackweaver that has no
// template job type reports none, which is a run template.
func TestJobTemplateJobTypeRead(t *testing.T) {
	m, err := modelFromJobTemplate(&stackweaver.AnsibleJobTemplate{ID: "jt1", JobType: "check", AskJobTypeOnLaunch: true}, "org", types.DynamicNull())
	if err != nil {
		t.Fatal(err)
	}
	if m.JobType.ValueString() != "check" || !m.AskJobTypeOnLaunch.ValueBool() || m.AskDiffModeOnLaunch.ValueBool() {
		t.Errorf("state = %s, %s, %s; want check, true, false", m.JobType, m.AskJobTypeOnLaunch, m.AskDiffModeOnLaunch)
	}
	m, err = modelFromJobTemplate(&stackweaver.AnsibleJobTemplate{ID: "jt1"}, "org", types.DynamicNull())
	if err != nil {
		t.Fatal(err)
	}
	if m.JobType.ValueString() != "run" {
		t.Errorf("a template with no job type reads as %s, want run", m.JobType)
	}
}

// TestAccStackweaverAnsibleJobTemplate_jobType sets a check template with both prompts on, reads it
// back, imports it and plans nothing, then turns it back into a run template with the job type prompt
// off and leaves the diff mode prompt as configured (#1376).
func TestAccStackweaverAnsibleJobTemplate_jobType(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	_, pool, _ := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_job_template.jt"
	withJobType := func(jobType string, askType, askDiff bool) string {
		return strings.Replace(testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
			`resource "stackweaver_ansible_job_template" "jt" {`,
			fmt.Sprintf("resource \"stackweaver_ansible_job_template\" \"jt\" {\n  job_type = %q\n  ask_job_type_on_launch = %t\n  ask_diff_mode_on_launch = %t", jobType, askType, askDiff), 1)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: withJobType("check", true, true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("job_type"), knownvalue.StringExact("check")),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ask_job_type_on_launch"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ask_diff_mode_on_launch"), knownvalue.Bool(true)),
				},
			},
			{
				Config:   withJobType("check", true, true),
				PlanOnly: true,
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       testAccJobTemplateImportID(addr),
				ImportStateVerifyIgnore: []string{"extra_vars"},
			},
			{
				Config: withJobType("run", false, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("job_type"), knownvalue.StringExact("run")),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ask_job_type_on_launch"), knownvalue.Bool(false)),
				},
			},
			{
				Config:   withJobType("run", false, true),
				PlanOnly: true,
			},
		},
	})
}

// The prompt-on-launch flags for launch values and the playbook source read into state.
func TestJobTemplateLaunchPromptsRead(t *testing.T) {
	on := true
	m, err := modelFromJobTemplate(&stackweaver.AnsibleJobTemplate{ID: "jt1", AskVariablesOnLaunch: true, AskTagsOnLaunch: true, AskSourceModeOnLaunch: &on}, "org", types.DynamicNull())
	if err != nil {
		t.Fatal(err)
	}
	if !m.AskVariablesOnLaunch.ValueBool() || !m.AskLimitOnLaunch.Equal(types.BoolValue(false)) ||
		!m.AskTagsOnLaunch.ValueBool() || !m.AskSkipTagsOnLaunch.Equal(types.BoolValue(false)) ||
		!m.AskSourceModeOnLaunch.ValueBool() {
		t.Errorf("state = %s, %s, %s, %s, %s; want true, false, true, false, true",
			m.AskVariablesOnLaunch, m.AskLimitOnLaunch, m.AskTagsOnLaunch, m.AskSkipTagsOnLaunch, m.AskSourceModeOnLaunch)
	}
}

// TestAccStackweaverAnsibleJobTemplate_launchPrompts creates a template without the five flags, which
// Stackweaver starts with off, turns them on through the API as an upgrade does and plans nothing,
// sets and changes them in place, imports, drops them again without a change, and creates one with
// flags set (#105).
func TestAccStackweaverAnsibleJobTemplate_launchPrompts(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	playbook := testAccCreate(t, "/organizations/"+org+"/ansible/playbooks", "ansible-playbooks",
		map[string]any{"name": testAccName("prompts"), "playbook-path": "site.yml"}, nil, "/ansible/playbooks/%s")
	const addr = "stackweaver_ansible_job_template.jt"
	config := func(name, flags string) string {
		return testAccRunNames(fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = "tf-acc-jt-launch-prompts"
  type         = "static"
}

resource "stackweaver_ansible_job_template" "jt" {
  organization = %[1]q
  name         = "tf-acc-%[3]s"
  playbook_id  = %[2]q
  inventory_id = stackweaver_ansible_inventory.inv.id
%[4]s
}
`, org, playbook, name, flags))
	}
	flags := []string{"ask_variables_on_launch", "ask_limit_on_launch", "ask_tags_on_launch", "ask_skip_tags_on_launch", "ask_source_mode_on_launch"}
	expect := func(want ...bool) []statecheck.StateCheck {
		checks := make([]statecheck.StateCheck, len(flags))
		for i, flag := range flags {
			checks[i] = statecheck.ExpectKnownValue(addr, tfjsonpath.New(flag), knownvalue.Bool(want[i]))
		}
		return checks
	}
	action := func(want plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, want)}}
	}
	const some = "  ask_variables_on_launch = true\n  ask_limit_on_launch = false\n  ask_tags_on_launch = true"
	var id string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config:            config("jt-launch-prompts", ""),
				ConfigStateChecks: expect(false, false, false, false, false),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
			},
			{
				PreConfig: func() {
					testAccAPI(t, http.MethodPatch, "/ansible/job-templates/"+id, map[string]any{"data": map[string]any{
						"type": "ansible-job-templates", "attributes": map[string]any{
							"ask-variables-on-launch": true, "ask-limit-on-launch": true,
							"ask-tags-on-launch": true, "ask-skip-tags-on-launch": true,
							"ask-source-mode-on-launch": true,
						},
					}})
				},
				Config:            config("jt-launch-prompts", ""),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				ConfigStateChecks: expect(true, true, true, true, true),
			},
			{
				// The flag left out keeps what Stackweaver holds, also in an update of the others.
				Config:            config("jt-launch-prompts", some),
				ConfigPlanChecks:  action(plancheck.ResourceActionUpdate),
				ConfigStateChecks: expect(true, false, true, true, true),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       testAccJobTemplateImportID(addr),
				ImportStateVerifyIgnore: []string{"extra_vars"},
			},
			{
				Config:            config("jt-launch-prompts", ""),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				ConfigStateChecks: expect(true, false, true, true, true),
			},
			{
				// A replaced template is a new one: a flag left out starts off.
				Taint:             []string{addr},
				Config:            config("jt-launch-prompts-2", some),
				ConfigPlanChecks:  action(plancheck.ResourceActionReplace),
				ConfigStateChecks: expect(true, false, true, false, false),
			},
		},
	})
}

// testAccJobTemplateImportID imports the template at addr as <organization>/<id>.
func testAccJobTemplateImportID(addr string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return "", fmt.Errorf("%s not in state", addr)
		}
		return rs.Primary.Attributes["organization"] + "/" + rs.Primary.ID, nil
	}
}
