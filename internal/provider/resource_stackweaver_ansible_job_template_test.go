// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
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
	withRetention := strings.Replace(testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
		`resource "stackweaver_ansible_job_template" "jt" {`, "resource \"stackweaver_ansible_job_template\" \"jt\" {\n  retention_days = 30", 1)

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
				// ... and removing it clears it: the API reads null and the next plan is empty.
				Config: testAccJobTemplateRunSettingsConfig(org, vcs[0], vcs[1], pool, "", ""),
				Check:  testAccCheckJobTemplateRetention(addr, nil),
			},
			{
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
