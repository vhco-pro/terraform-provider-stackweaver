// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func expectEmptyPlan() resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
}

// TestAccStackweaverProviderLockMode_levels sets, changes, keeps and resets provider_lock_mode on an
// organization, a project and a workspace, reads the effective mode of the workspace, and refuses
// update below the organization.
func TestAccStackweaverProviderLockMode_levels(t *testing.T) {
	levelAccPreCheck(t)
	name := testAccName("lock")
	config := func(org, project, workspace string) string {
		mode := func(v string) string {
			if v == "" {
				return ""
			}
			return fmt.Sprintf("provider_lock_mode = %q", v)
		}
		return fmt.Sprintf(`
resource "stackweaver_organization" "test" {
  name  = %[1]q
  email = "acceptance@example.com"
  %[2]s
}

resource "stackweaver_project" "test" {
  organization = stackweaver_organization.test.name
  name         = "lock"
  %[3]s
}

resource "stackweaver_workspace" "test" {
  organization = stackweaver_organization.test.name
  project_id   = stackweaver_project.test.id
  name         = "lock"
  %[4]s
}

data "stackweaver_effective_settings" "test" {
  object     = "workspace"
  id         = stackweaver_workspace.test.id
  depends_on = [stackweaver_organization.test, stackweaver_project.test, stackweaver_workspace.test]
}
`, name, mode(org), mode(project), mode(workspace))
	}
	is := func(org, project, workspace string) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("stackweaver_organization.test", "provider_lock_mode", org),
			resource.TestCheckResourceAttr("stackweaver_project.test", "provider_lock_mode", project),
			resource.TestCheckResourceAttr("stackweaver_workspace.test", "provider_lock_mode", workspace),
		)
	}
	effective := func(value, level string) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.stackweaver_effective_settings.test", "settings.provider_lock_mode.value", value),
			resource.TestCheckResourceAttr("data.stackweaver_effective_settings.test", "settings.provider_lock_mode.level", level),
		)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config("update", "", "readonly"), Check: resource.ComposeAggregateTestCheckFunc(is("update", "inherit", "readonly"), effective("readonly", "workspace"))},
			{Config: config("update", "", "readonly"), ConfigPlanChecks: expectEmptyPlan()},
			{Config: config("readonly", "readonly", "inherit"), Check: resource.ComposeAggregateTestCheckFunc(is("readonly", "readonly", "inherit"), effective("readonly", "organization"))},
			// Leaving them out keeps what the server holds.
			{Config: config("", "", ""), ConfigPlanChecks: expectEmptyPlan(), Check: is("readonly", "readonly", "inherit")},
			{Config: config("inherit", "inherit", "inherit"), Check: is("inherit", "inherit", "inherit")},
			{Config: config("inherit", "update", "inherit"), ExpectError: regexp.MustCompile(`provider_lock_mode`)},
			{Config: config("inherit", "inherit", "update"), ExpectError: regexp.MustCompile(`provider_lock_mode`)},
			{Config: config("inherit", "inherit", "inherit"), ConfigPlanChecks: expectEmptyPlan()},
		},
	})
}

// TestAccStackweaverWorkspace_versionRules applies a constraint, a compound constraint and latest,
// plans empty after each and after a refresh, and keeps the setting when the attribute is removed.
func TestAccStackweaverWorkspace_versionRules(t *testing.T) {
	levelAccPreCheck(t)
	name := testAccName("version")
	config := func(version string) string {
		if version != "" {
			version = fmt.Sprintf("terraform_version = %q", version)
		}
		return fmt.Sprintf(`
resource "stackweaver_workspace" "test" {
  organization = %q
  name         = %q
  %s
}
`, testAccOrganization(), name, version)
	}
	var steps []resource.TestStep
	for _, version := range []string{"~> 1.13.0", ">= 1.12, < 1.14", "latest"} {
		steps = append(steps,
			resource.TestStep{Config: config(version), Check: resource.TestCheckResourceAttr("stackweaver_workspace.test", "terraform_version", version)},
			resource.TestStep{RefreshState: true},
			resource.TestStep{Config: config(version), ConfigPlanChecks: expectEmptyPlan()})
	}
	steps = append(steps,
		resource.TestStep{Config: config("~> 9.0"), ExpectError: regexp.MustCompile(`(?s)no enabled version`)},
		// The attribute is computed: without it the workspace keeps its rule.
		resource.TestStep{Config: config(""), ConfigPlanChecks: expectEmptyPlan(), Check: resource.TestCheckResourceAttr("stackweaver_workspace.test", "terraform_version", "latest")})
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps:                    steps,
	})
}

// TestAccStackweaverWorkspace_repositoryDisconnect: on the connection of
// STACKWEAVER_ACC_VCS_CONNECTION_ID, a workspace without branch follows the default branch and plans
// empty, clearing an explicit branch converges after one apply, and removing vcs_repo disconnects.
func TestAccStackweaverWorkspace_repositoryDisconnect(t *testing.T) {
	levelAccPreCheck(t)
	v := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	const addr = "stackweaver_workspace.test"
	name := testAccName("vcs")
	config := func(repo string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace" "test" {
  organization = %q
  name         = %q
  %s
}
`, testAccOrganization(), name, repo)
	}
	repo := func(branch string) string {
		return fmt.Sprintf("vcs_repo {\n    identifier     = %q\n    oauth_token_id = %q\n    %s\n  }", v[1], v[0], branch)
	}
	api := func(check func(repo map[string]any) error) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id, err := testAccStateID(s, addr)
			if err != nil {
				return err
			}
			got, _ := testAccAttribute(testAccAPI(t, http.MethodGet, "/workspaces/"+id, nil), "vcs-repo").(map[string]any)
			return check(got)
		}
	}
	branchIs := func(want string) resource.TestCheckFunc {
		return api(func(repo map[string]any) error {
			if repo == nil || repo["branch"] != want {
				return fmt.Errorf("vcs-repo = %v, want branch %q", repo, want)
			}
			return nil
		})
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config(repo("")), Check: branchIs("")},
			{Config: config(repo("")), ConfigPlanChecks: expectEmptyPlan()},
			{Config: config(repo(`branch = "main"`)), Check: branchIs("main")},
			{Config: config(repo("")), Check: branchIs("")},
			{Config: config(repo("")), ConfigPlanChecks: expectEmptyPlan()},
			{Config: config(""), Check: api(func(repo map[string]any) error {
				if repo != nil {
					return fmt.Errorf("vcs-repo = %v, want null", repo)
				}
				return nil
			})},
			{Config: config(""), ConfigPlanChecks: expectEmptyPlan()},
		},
	})
}
