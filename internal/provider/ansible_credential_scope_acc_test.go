// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const credentialScopeAddr = "stackweaver_ansible_credential.t"

func credentialScopeConfig(name, arguments string) string {
	if !strings.Contains(arguments, "credential_type") {
		arguments += credentialScopeType("vault")
	}
	return fmt.Sprintf(`
resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[2]q
}
resource "stackweaver_ansible_credential" "t" {
  organization    = %[1]q
  name            = %[2]q
  %[3]s
}
`, testAccOrganization(), name, arguments)
}

// credentialScopeType is the type and secret of the credential; another type replaces it.
func credentialScopeType(typ string) string {
	return fmt.Sprintf("\n  credential_type = %q\n  %s = \"tf-acc-not-a-secret\"", typ, map[string]string{"vault": "vault_password", "ssh": "password"}[typ])
}

// credentialScopeStep applies arguments, expects action and wants the credential organization-wide or not.
// The API has the last word: its project relationship is compared with state.
func credentialScopeStep(t *testing.T, name, arguments string, action plancheck.ResourceActionType, wide bool) resource.TestStep {
	t.Helper()
	var project knownvalue.Check = knownvalue.NotNull()
	if wide {
		project = knownvalue.Null()
	}
	return resource.TestStep{
		Config:           credentialScopeConfig(name, arguments),
		ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(credentialScopeAddr, action)}},
		ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectKnownValue(credentialScopeAddr, tfjsonpath.New("organization_wide"), knownvalue.Bool(wide)),
			statecheck.ExpectKnownValue(credentialScopeAddr, tfjsonpath.New("project_id"), project),
		},
		Check: func(s *terraform.State) error {
			credential := s.RootModule().Resources[credentialScopeAddr].Primary
			doc := testAccAPI(t, "GET", "/ansible/credentials/"+credential.ID, nil)
			data, _ := doc["data"].(map[string]any)
			relationships, _ := data["relationships"].(map[string]any)
			relationship, _ := relationships["project"].(map[string]any)
			ref, _ := relationship["data"].(map[string]any)
			id, _ := ref["id"].(string)
			if id != credential.Attributes["project_id"] {
				return fmt.Errorf("the API has project %q, state %q", id, credential.Attributes["project_id"])
			}
			return nil
		},
	}
}

// TestAccStackweaverAnsibleCredential_scope moves a credential between the default project, the whole
// organization and a project. Removing an argument moves nothing. It needs a Stackweaver version with
// organization-wide credentials and a token that may manage Ansible in the organization.
func TestAccStackweaverAnsibleCredential_scope(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("scope")
	const project = "project_id = stackweaver_project.p.id"
	var id string
	step := func(arguments string, action plancheck.ResourceActionType, wide bool) resource.TestStep {
		return credentialScopeStep(t, name, arguments, action, wide)
	}
	first := step("", plancheck.ResourceActionCreate, false)
	check := first.Check
	first.Check = func(s *terraform.State) error {
		id = s.RootModule().Resources[credentialScopeAddr].Primary.ID
		return check(s)
	}
	// Stackweaver's upgrade makes some credentials organization-wide. A configuration that names a project
	// moves the credential back, and one that names nothing leaves it.
	widened := func(s resource.TestStep) resource.TestStep {
		s.PreConfig = func() {
			testAccAPI(t, "PATCH", "/ansible/credentials/"+id, map[string]any{"data": map[string]any{
				"type": "ansible-credentials", "attributes": map[string]any{}, "relationships": map[string]any{"project": map[string]any{"data": nil}},
			}})
		}
		return s
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			first,
			step("organization_wide = true", plancheck.ResourceActionUpdate, true),
			step("", plancheck.ResourceActionNoop, true),
			step("description = \"edited\"", plancheck.ResourceActionUpdate, true),
			step(project, plancheck.ResourceActionUpdate, false),
			step("", plancheck.ResourceActionNoop, false),
			step(project, plancheck.ResourceActionNoop, false),
			widened(step(project, plancheck.ResourceActionUpdate, false)),
			step("", plancheck.ResourceActionNoop, false),
			widened(step("", plancheck.ResourceActionNoop, true)),
			{
				ResourceName: credentialScopeAddr, ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc:       testAccImportOrgID(credentialScopeAddr),
				ImportStateVerifyIgnore: []string{"vault_password"},
			},
		},
	})
}

// TestAccStackweaverAnsibleCredential_scopeUpgrade upgrades the provider with neither argument set: the first
// plan changes nothing.
func TestAccStackweaverAnsibleCredential_scopeUpgrade(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	// An SSH credential: the earlier provider sends its become user and port for every type, which a
	// Stackweaver version with connection settings refuses for any other.
	config := credentialScopeConfig(testAccName("scope-upgrade"), credentialScopeType("ssh"))
	var id string
	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.12.0"}},
				Config:            config,
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[credentialScopeAddr].Primary.ID
					return nil
				},
			},
			{
				PreConfig:                func() { testAccClearConnectionDefaults(t, id) },
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config,
				ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(credentialScopeAddr, plancheck.ResourceActionNoop)}},
			},
		},
	})
}

// TestAccStackweaverAnsibleCredential_scopeReplacement replaces a credential whose scope arguments were
// deleted: the plan refuses to move it to the default project, and one that was there is replaced. A project
// ID that turns out empty at apply is refused.
func TestAccStackweaverAnsibleCredential_scopeReplacement(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("scope-replace")
	const project = "project_id = stackweaver_project.p.id"
	step := func(arguments, typ string, action plancheck.ResourceActionType, wide bool) resource.TestStep {
		return credentialScopeStep(t, name, arguments+credentialScopeType(typ), action, wide)
	}
	inProject := func(s resource.TestStep) resource.TestStep {
		s.ConfigStateChecks = append(s.ConfigStateChecks, statecheck.CompareValuePairs(
			credentialScopeAddr, tfjsonpath.New("project_id"), "stackweaver_project.p", tfjsonpath.New("id"), compare.ValuesSame()))
		return s
	}
	refused := func(typ string) resource.TestStep {
		return resource.TestStep{Config: credentialScopeConfig(name, credentialScopeType(typ)), ExpectError: regexp.MustCompile("Set the scope of the new credential")}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			inProject(step(project, "vault", plancheck.ResourceActionCreate, false)),
			inProject(step("", "vault", plancheck.ResourceActionNoop, false)),
			refused("ssh"),
			inProject(step(project, "ssh", plancheck.ResourceActionReplace, false)),
			step("organization_wide = true", "ssh", plancheck.ResourceActionUpdate, true),
			refused("vault"),
			step("organization_wide = true", "vault", plancheck.ResourceActionReplace, true),
			step("organization_wide = false", "ssh", plancheck.ResourceActionReplace, false),
			step("", "vault", plancheck.ResourceActionReplace, false),
			{
				Config: credentialScopeConfig(name, "project_id = terraform_data.empty.output"+credentialScopeType("ssh")) + `
resource "terraform_data" "empty" {
  input = ""
}
`,
				ExpectError: regexp.MustCompile("(?i)project_id"),
			},
		},
	})
}

// TestAccStackweaverAnsibleCredential_destroyWithProject destroys a project together with a credential that
// refers to it. Stackweaver refuses to delete a project with credentials, so the order matters.
func TestAccStackweaverAnsibleCredential_destroyWithProject(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			credentialScopeStep(t, testAccName("scope-destroy"), "project_id = stackweaver_project.p.id", plancheck.ResourceActionCreate, false),
		},
	})
}
