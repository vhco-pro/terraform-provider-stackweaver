// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccStackweaverWorkspacePreparation_basic sets the generator tool of a workspace to CDK Terrain
// with a directory, imports it, changes it to a command of its own in a run image of the
// organization, removes the run image again, sees a change made outside Terraform as drift, and
// deletes the resource. Each step reads the settings back through the API, and the end checks that
// the workspace keeps no tool. The workspace and the run image are fixtures the test creates and
// removes itself, so the destroy of the resource can be checked on a workspace that still exists.
func TestAccStackweaverWorkspacePreparation_basic(t *testing.T) {
	org := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0]
	name := testAccName("prep")
	workspace := testAccCreate(t, "/organizations/"+org+"/workspaces", "workspaces", map[string]any{
		"name": name, "working-directory": "cdktn.out/stacks/app",
	}, nil, "/workspaces/%s")
	image := testAccCreate(t, "/organizations/"+org+"/run-images", "run-images", map[string]any{
		"name": name, "kind": "tofu", "image": "registry.example.com/generator:1",
	}, nil, "/run-images/%s")

	const addr = "stackweaver_workspace_preparation.p"
	config := func(body string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace_preparation" "p" {
  workspace_id = %q
%s
}
`, workspace, body)
	}
	// stored reads the preparation through the API and compares it with want.
	stored := func(tool, directory, command, runImage string) tfresource.TestCheckFunc {
		return func(*terraform.State) error {
			doc := testAccAPI(t, http.MethodGet, "/workspaces/"+workspace+"/preparation", nil)
			for key, want := range map[string]string{"tool": tool, "directory": directory, "command": command, "run-image-id": runImage} {
				if got, _ := testAccAttribute(doc, key).(string); got != want {
					return fmt.Errorf("the API reads %s %q, want %q", key, got, want)
				}
			}
			return nil
		}
	}
	importID := func(*terraform.State) (string, error) { return workspace, nil }
	step := func(body string, action plancheck.ResourceActionType, checks ...tfresource.TestCheckFunc) tfresource.TestStep {
		return tfresource.TestStep{
			Config: config(body),
			ConfigPlanChecks: tfresource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, action)},
			},
			Check: tfresource.ComposeAggregateTestCheckFunc(checks...),
		}
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy: func(*terraform.State) error {
			return stored("", "", "", "")(nil)
		},
		Steps: []tfresource.TestStep{
			// A change the API refuses shows its reason: the working directory of the workspace must not
			// be or contain the directory the tool starts in.
			{
				Config:      config("  tool      = \"cdk-terrain\"\n  directory = \"cdktn.out/stacks/app\""),
				ExpectError: regexp.MustCompile(`must\s+not\s+be\s+or\s+contain\s+the\s+prepare\s+directory`),
			},
			// Create: CDK Terrain with a directory. The command and the image stay empty.
			step(`  tool      = "cdk-terrain"
  directory = "infra"`, plancheck.ResourceActionCreate,
				tfresource.TestCheckResourceAttr(addr, "id", workspace),
				tfresource.TestCheckResourceAttr(addr, "tool", "cdk-terrain"),
				tfresource.TestCheckResourceAttr(addr, "directory", "infra"),
				tfresource.TestCheckResourceAttr(addr, "command", ""),
				tfresource.TestCheckNoResourceAttr(addr, "run_image_id"),
				stored("cdk-terrain", "infra", "", ""),
			),
			// The same configuration plans nothing.
			step(`  tool      = "cdk-terrain"
  directory = "infra"`, plancheck.ResourceActionNoop),
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importID,
			},
			// Change to a command of its own, in the run image of the organization.
			{
				Config: config(fmt.Sprintf(`  tool         = "custom"
  directory    = "infra"
  command      = "make synth"
  run_image_id = %q`, image)),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "tool", "custom"),
					tfresource.TestCheckResourceAttr(addr, "command", "make synth"),
					tfresource.TestCheckResourceAttr(addr, "run_image_id", image),
					stored("custom", "infra", "make synth", image),
				),
			},
			// Back to CDK Terrain without the run image: the image is removed, the directory stays.
			step(`  tool      = "cdk-terrain"
  directory = "infra"`, plancheck.ResourceActionUpdate,
				tfresource.TestCheckNoResourceAttr(addr, "run_image_id"),
				tfresource.TestCheckResourceAttr(addr, "command", ""),
				stored("cdk-terrain", "infra", "", ""),
			),
			// A change made outside Terraform is drift: the plan after the refresh differs.
			{
				PreConfig: func() {
					testAccAPI(t, http.MethodPatch, "/workspaces/"+workspace+"/preparation", map[string]any{"data": map[string]any{
						"id": workspace, "type": "workspace-preparation", "attributes": map[string]any{"directory": "elsewhere"},
					}})
				},
				Config: config(`  tool      = "cdk-terrain"
  directory = "infra"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			// Applying the configuration puts it right again.
			step(`  tool      = "cdk-terrain"
  directory = "infra"`, plancheck.ResourceActionUpdate,
				stored("cdk-terrain", "infra", "", ""),
			),
			// A tool removed outside Terraform removes the resource from the state, so it is created again.
			{
				PreConfig: func() {
					testAccAPI(t, http.MethodPatch, "/workspaces/"+workspace+"/preparation", map[string]any{"data": map[string]any{
						"id": workspace, "type": "workspace-preparation", "attributes": map[string]any{"tool": ""},
					}})
				},
				Config: config(`  tool      = "cdk-terrain"
  directory = "infra"`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
				Check: stored("cdk-terrain", "infra", "", ""),
			},
		},
	})
}

// A configuration the plan can refuse is refused before any request: the custom tool needs a
// command and a run image, and a directory must be written the way the API stores it.
func TestAccStackweaverWorkspacePreparation_refusedAtPlan(t *testing.T) {
	testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")
	const workspace = "ws-0000000000000000"
	config := func(body string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace_preparation" "p" {
  workspace_id = %q
%s
}
`, workspace, body)
	}
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{Config: config(`  tool = "custom"`), PlanOnly: true, ExpectError: regexp.MustCompile(`Missing\s+command`)},
			{Config: config(`  tool    = "custom"
  command = "make"`), PlanOnly: true, ExpectError: regexp.MustCompile(`Missing\s+run\s+image`)},
			{Config: config(`  tool      = "cdk-terrain"
  directory = "./infra/"`), PlanOnly: true, ExpectError: regexp.MustCompile(`Invalid\s+directory`)},
		},
	})
}
