// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccStackweaverWorkspace_ingressSubmodules turns the submodules of a workspace's repository on,
// off, on, and off again by leaving the argument out, and reads each value back from the API. The
// organization's connection is a fixture whose token nothing uses.
func TestAccStackweaverWorkspace_ingressSubmodules(t *testing.T) {
	testAccStackweaverPreCheck(t)
	org, name := testAccOrganization(), testAccName("submodules")
	const addr = "stackweaver_workspace.w"
	connection := testAccCreate(t, "/organizations/"+org+"/vcs-connections", "vcs-connections", map[string]any{
		"provider": "github", "access_token": "unused", "account_name": name, "account_type": "user",
	}, nil, "/vcs-connections/%s")

	config := func(argument string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace" "w" {
  organization = %[1]q
  name         = %[2]q
  vcs_repo {
    identifier     = "example/infrastructure"
    branch         = "main"
    oauth_token_id = %[3]q
    %[4]s
  }
}
`, org, name, connection, argument)
	}
	stored := func(want bool) tfresource.TestCheckFunc {
		return func(s *terraform.State) error {
			workspace := s.RootModule().Resources[addr].Primary.ID
			repo, _ := testAccAttribute(testAccAPI(t, http.MethodGet, "/workspaces/"+workspace, nil), "vcs-repo").(map[string]any)
			if got := repo["ingress-submodules"]; got != want {
				return fmt.Errorf("the API reads ingress-submodules %v, want %v", got, want)
			}
			return nil
		}
	}
	step := func(argument string, want bool, action plancheck.ResourceActionType) tfresource.TestStep {
		return tfresource.TestStep{
			Config: config(argument),
			ConfigPlanChecks: tfresource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, action)},
			},
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr(addr, "vcs_repo.0.ingress_submodules", fmt.Sprint(want)),
				stored(want),
			),
		}
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			step("ingress_submodules = true", true, plancheck.ResourceActionCreate),
			step("ingress_submodules = false", false, plancheck.ResourceActionUpdate),
			step("ingress_submodules = true", true, plancheck.ResourceActionUpdate),
			step("", false, plancheck.ResourceActionUpdate),
		},
	})
}
