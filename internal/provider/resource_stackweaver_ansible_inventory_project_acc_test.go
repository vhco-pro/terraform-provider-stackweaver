// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testAccInvProjectAddr = "stackweaver_ansible_inventory.test"

// testAccInvProjectConfig is two projects and one static inventory; project names the project_id
// expression, or "" to leave project_id out. The inventory depends on both projects, so destroy
// deletes it first: Stackweaver refuses to delete a project that still has inventories.
func testAccInvProjectConfig(org, name, project string) string {
	arg := ""
	if project != "" {
		arg = "  project_id   = " + project + "\n"
	}
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "a" {
  organization = %[1]q
  name         = "%[2]s-a"
}

resource "stackweaver_project" "b" {
  organization = %[1]q
  name         = "%[2]s-b"
}

resource "stackweaver_ansible_inventory" "test" {
  organization = %[1]q
  name         = %[2]q
%[3]s
  # Destroy removes the inventory before either project, also when project_id is left out.
  depends_on = [stackweaver_project.a, stackweaver_project.b]
}
`, org, name, arg)
}

// testAccInvProjectMatchesAPI checks that project_id in state is the project the inventory read names.
func testAccInvProjectMatchesAPI(s *terraform.State) error {
	rs, ok := s.RootModule().Resources[testAccInvProjectAddr]
	if !ok {
		return fmt.Errorf("%s not in state", testAccInvProjectAddr)
	}
	out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventories/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
	if err != nil {
		return fmt.Errorf("reading inventory %s: %w", rs.Primary.ID, err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("reading inventory %s: status %d: %v", rs.Primary.ID, status, out)
	}
	data, _ := out["data"].(map[string]any)
	rels, _ := data["relationships"].(map[string]any)
	project, ok := rels["project"].(map[string]any)
	if !ok {
		return fmt.Errorf("inventory %s read has no project relationship: %v", rs.Primary.ID, rels)
	}
	ref, _ := project["data"].(map[string]any)
	id, _ := ref["id"].(string)
	if id == "" {
		return fmt.Errorf("inventory %s has no project", rs.Primary.ID)
	}
	return resource.TestCheckResourceAttr(testAccInvProjectAddr, "project_id", id)(s)
}

// TestAccStackweaverAnsibleInventory_projectID proves #84: importing a project-scoped inventory whose
// configuration names its project plans no change; a configuration without project_id reads the project
// Stackweaver assigned and plans no change on refresh or import; naming another project replaces the
// inventory, and leaving project_id out afterwards keeps it.
func TestAccStackweaverAnsibleInventory_projectID(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	importStep := func(cfg string) resource.TestStep {
		return resource.TestStep{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config:                   cfg,
			ResourceName:             testAccInvProjectAddr,
			ImportState:              true,
			ImportStateKind:          resource.ImportBlockWithID,
		}
	}

	t.Run("configured project", func(t *testing.T) {
		name := testAccName("inv-proj")
		inA := testAccInvProjectConfig(org, name, "stackweaver_project.a.id")
		resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   inA,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(testAccInvProjectAddr, "project_id", "stackweaver_project.a", "id"),
					testAccInvProjectMatchesAPI,
				),
			},
			// The import reads the project, so the configuration naming it plans a no-op import.
			importStep(inA),
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   testAccInvProjectConfig(org, name, "stackweaver_project.b.id"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(testAccInvProjectAddr, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(testAccInvProjectAddr, "project_id", "stackweaver_project.b", "id"),
					testAccInvProjectMatchesAPI,
				),
			},
			{
				// Leaving project_id out keeps the inventory and its project.
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   testAccInvProjectConfig(org, name, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				}},
				Check: resource.TestCheckResourceAttrPair(testAccInvProjectAddr, "project_id", "stackweaver_project.b", "id"),
			},
		}})
	})

	t.Run("omitted project", func(t *testing.T) {
		name := testAccName("inv-noproj")
		cfg := testAccInvProjectConfig(org, name, "")
		resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(testAccInvProjectAddr, "project_id"),
					testAccInvProjectMatchesAPI,
				),
			},
			importStep(cfg),
		}})
	})
}

// TestAccStackweaverAnsibleInventory_projectIDUpgrade proves #84 from provider 0.10.0: an inventory it
// wrote with project_id left out (null in its state) or set plans no change with this build, which reads
// the project.
func TestAccStackweaverAnsibleInventory_projectIDUpgrade(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	testAccProviderMirror(t, "0.10.0")
	org := testAccOrganization()
	for name, project := range map[string]string{"omitted": "", "configured": "stackweaver_project.a.id"} {
		t.Run(name, func(t *testing.T) {
			cfg := testAccInvProjectConfig(org, testAccName("inv-proj-up"), project)
			resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
				{ExternalProviders: testAccOldProvider("0.10.0"), Config: cfg},
				{
					ProtoV6ProviderFactories: testAccStackweaverProviders(),
					Config:                   cfg,
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					}},
					Check: testAccInvProjectMatchesAPI,
				},
			}})
		})
	}
}
