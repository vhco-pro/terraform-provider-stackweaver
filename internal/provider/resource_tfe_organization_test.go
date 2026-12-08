// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tfe "github.com/hashicorp/go-tfe"
	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccTFEOrganization_basic(t *testing.T) {
	org := &tfe.Organization{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					testAccCheckTFEOrganizationAttributesBasic(org, orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "name", orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "email", "admin@company.com"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "collaborator_auth_policy", "password"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "stacks_enabled", "false"),
				),
			},
		},
	})
}

func TestAccTFEOrganization_full(t *testing.T) {
	org := &tfe.Organization{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_full(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					testAccCheckTFEOrganizationAttributesFull(org, orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "name", orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "email", "admin@company.com"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "session_timeout_minutes", "30"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "session_remember_minutes", "30"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "collaborator_auth_policy", "password"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "owners_team_saml_role_id", "owners"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "cost_estimation_enabled", "false"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "send_passing_statuses_for_untriggered_speculative_plans", "false"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "aggregated_commit_status_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "assessments_enforced", "false"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "allow_force_delete_workspaces", "false"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "speculative_plan_management_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "user_tokens_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "stacks_enabled", "false"),
				),
			},
		},
	})
}

func TestAccTFEOrganization_defaultProject(t *testing.T) {
	org := &tfe.Organization{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_full(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					resource.TestCheckResourceAttrWith("tfe_organization.foobar", "default_project_id", func(value string) error {
						if value == "" {
							return errors.New("default project ID not exposed")
						}
						return nil
					}),
				),
			},
		},
	})
}

func TestAccTFEOrganization_update_costEstimation(t *testing.T) {
	t.Skip("Skipping this test until the SDK can support importing resources before applying a configuration")

	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}

	org, orgCleanup := createBusinessOrganization(t, tfeClient)
	t.Cleanup(orgCleanup)

	// First update
	costEstimationEnabledTrue := true
	assessmentsEnforcedTrue := true
	allowForceDeleteWorkspacesTrue := true
	stacksEnabledFalse := false

	// Second update
	costEstimationEnabledFalse := false
	assessmentsEnforcedFalse := false
	allowForceDeleteWorkspacesFalse := false
	updatedName := org.Name + "_foobar"
	stacksEnabledTrue := true

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_update(org.Name, org.Email, costEstimationEnabledTrue, assessmentsEnforcedTrue, allowForceDeleteWorkspacesTrue, stacksEnabledFalse),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					testAccCheckTFEOrganizationAttributesUpdated(org, org.Name, costEstimationEnabledTrue),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "name", org.Name),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "email", "admin-updated@company.com"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "session_timeout_minutes", "3600"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "session_remember_minutes", "3600"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "collaborator_auth_policy", "password"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "owners_team_saml_role_id", "owners"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "cost_estimation_enabled", strconv.FormatBool(costEstimationEnabledTrue)),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "send_passing_statuses_for_untriggered_speculative_plans", "false"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "aggregated_commit_status_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "assessments_enforced", strconv.FormatBool(assessmentsEnforcedTrue)),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "allow_force_delete_workspaces", strconv.FormatBool(allowForceDeleteWorkspacesTrue)),
				),
			},

			{
				Config: testAccTFEOrganization_update(updatedName, org.Email, costEstimationEnabledFalse, assessmentsEnforcedFalse, allowForceDeleteWorkspacesFalse, stacksEnabledTrue),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					testAccCheckTFEOrganizationAttributesUpdated(org, updatedName, costEstimationEnabledFalse),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "name", updatedName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "email", "admin-updated@company.com"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "session_timeout_minutes", "3600"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "session_remember_minutes", "3600"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "collaborator_auth_policy", "password"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "owners_team_saml_role_id", "owners"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "cost_estimation_enabled", strconv.FormatBool(costEstimationEnabledFalse)),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "assessments_enforced", strconv.FormatBool(assessmentsEnforcedFalse)),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "allow_force_delete_workspaces", strconv.FormatBool(allowForceDeleteWorkspacesFalse)),
				),
			},
		},
	})
}

func TestAccTFEOrganization_update_stacks_enabled(t *testing.T) {
	skipIfEnterprise(t)

	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)
	stacksEnabledFalse := false
	stacksEnabledTrue := true

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_update(orgName, "test@email.com", false, false, false, stacksEnabledFalse),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "stacks_enabled", "false"),
				),
			},
			{
				Config: testAccTFEOrganization_update(orgName, "test@email.com", false, false, false, stacksEnabledTrue),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "stacks_enabled", "true"),
				),
			},
		},
	})
}
func TestAccTFEOrganization_maxTTLEnabled(t *testing.T) {
	skipUnlessBeta(t)
	org := &tfe.Organization{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_maxTTLEnabled(rInt, false),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "name", orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "max_ttl_enabled", "false"),
				),
			},
			{
				Config: testAccTFEOrganization_maxTTLEnabled(rInt, true),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "name", orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "max_ttl_enabled", "true"),
				),
			},
		},
	})
}

func TestAccTFEOrganization_user_tokens_enabled(t *testing.T) {
	// this test is a bit tricky because once user tokens are disabled, we cannot use a user token to re-enable them
	// through the API.
	// Therefore, we need to create an org, generate an owners team token for that org, and then use that token
	// in the go-tfe client to test the user_tokens_enabled setting.

	org := &tfe.Organization{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)

	customClient, err := getClientUsingEnv()

	if err != nil {
		t.Error(err)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		ProtoV6ProviderFactories: muxedProvidersWithCustomClient(func() *tfe.Client { return customClient }),
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					testAccCheckTFEOrganizationAttributesBasic(org, orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "user_tokens_enabled", "true"),
					testAccCheckTFEOrganizationUserTokensEnabled(org, orgName, true),
				),
			},
			{
				PreConfig: func() {
					// create a client for the owners team in the org,
					// then update the custom client pointer, so it is picked up when the provider is reinitialized
					// during Config steps
					customClient, err = getOwnerTeamClientForOrg(orgName)
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccTFEOrganization_userTokensEnabled(rInt, false),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "user_tokens_enabled", "false"),
					testAccCheckTFEOrganizationUserTokensEnabled(org, orgName, false),
				),
			},
			{
				Config: testAccTFEOrganization_userTokensEnabled(rInt, true),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "user_tokens_enabled", "true"),
					testAccCheckTFEOrganizationUserTokensEnabled(org, orgName, true),
				),
			},
		},
	})
}

func TestAccTFEOrganization_EnforceHYOK(t *testing.T) {
	skipUnlessHYOKEnabled(t)

	t.Skip("Skipping test until HYOK configurations can be promoted to primary through the provider. Currently," +
		"even if promotion is possible, primary configurations cannot be deleted and leaves dangling resources.")

	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)
	org := &tfe.Organization{}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_updateEnforceHYOK(orgName, false),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "enforce_hyok", "false"),
				),
			},
			{
				PreConfig: func() {
					newSubscriptionUpdater(org).WithPremiumPlan().Update(t)
				},
				Config: testAccTFEOrganization_updateEnforceHYOK(orgName, true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "enforce_hyok", "true"),
				),
			},
		},
	})
}

func TestAccTFEOrganization_case(t *testing.T) {
	org := &tfe.Organization{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEOrganizationExists(
						"tfe_organization.foobar", org),
					testAccCheckTFEOrganizationAttributesBasic(org, orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "name", orgName),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "email", "admin@company.com"),
					resource.TestCheckResourceAttr(
						"tfe_organization.foobar", "collaborator_auth_policy", "password"),
				),
			},
			{
				Config: testAccTFEOrganization_title_case(rInt),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
			},
		},
	})
}

func TestAccTFEOrganization_import(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEOrganizationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEOrganization_basic(rInt),
			},

			{
				ResourceName:      "tfe_organization.foobar",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func getOwnerTeamClientForOrg(orgName string) (*tfe.Client, error) {
	ownersTeams, err := testAccConfiguredClient.Client.Teams.List(ctx, orgName, &tfe.TeamListOptions{
		Names: []string{"owners"},
	})
	if err != nil {
		return nil, err
	}
	if len(ownersTeams.Items) != 1 {
		return nil, fmt.Errorf("expected to find 1 owners team, found %d", len(ownersTeams.Items))
	}
	ownersTeam := ownersTeams.Items[0]

	teamToken, err := testAccConfiguredClient.Client.TeamTokens.Create(ctx, ownersTeam.ID)
	if err != nil {
		return nil, err
	}
	return getClientWithToken(teamToken.Token)
}

func testAccCheckTFEOrganizationExists(
	n string, org *tfe.Organization) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No instance ID is set")
		}

		o, err := testAccConfiguredClient.Client.Organizations.Read(ctx, rs.Primary.ID)
		if err != nil {
			return err
		}

		if o.Name != rs.Primary.ID {
			return fmt.Errorf("Organization not found")
		}

		*org = *o

		return nil
	}
}

func testAccCheckTFEOrganizationAttributesBasic(
	org *tfe.Organization, expectedOrgName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if org.Name != expectedOrgName {
			return fmt.Errorf("Bad name: %s", org.Name)
		}

		if org.Email != "admin@company.com" {
			return fmt.Errorf("Bad email: %s", org.Email)
		}

		if org.CollaboratorAuthPolicy != tfe.AuthPolicyPassword {
			return fmt.Errorf("Bad auth policy: %s", org.CollaboratorAuthPolicy)
		}

		return nil
	}
}

func testAccCheckTFEOrganizationAttributesFull(
	org *tfe.Organization, expectedOrgName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if org.Name != expectedOrgName {
			return fmt.Errorf("Bad name: %s", org.Name)
		}

		if org.Email != "admin@company.com" {
			return fmt.Errorf("Bad email: %s", org.Email)
		}

		if org.SessionTimeout != 30 {
			return fmt.Errorf("Bad session timeout minutes: %d", org.SessionTimeout)
		}

		if org.SessionRemember != 30 {
			return fmt.Errorf("Bad session remember minutes: %d", org.SessionRemember)
		}

		if org.CollaboratorAuthPolicy != tfe.AuthPolicyPassword {
			return fmt.Errorf("Bad auth policy: %s", org.CollaboratorAuthPolicy)
		}

		if org.OwnersTeamSAMLRoleID != "owners" {
			return fmt.Errorf("Bad owners team SAML role ID: %s", org.OwnersTeamSAMLRoleID)
		}

		if org.CostEstimationEnabled != false {
			return fmt.Errorf("Bad cost-estimation-enabled: %t", org.CostEstimationEnabled)
		}

		return nil
	}
}

func testAccCheckTFEOrganizationUserTokensEnabled(
	org *tfe.Organization, expectedOrgName string, expectedUserTokensEnabled bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if org.Name != expectedOrgName {
			return fmt.Errorf("Expected org.Name to be: %s, but received: %s", expectedOrgName, org.Name)
		}

		if org.UserTokensEnabled != nil && *org.UserTokensEnabled != expectedUserTokensEnabled {
			return fmt.Errorf("Expected org.UserTokensEnabled to be: %v, but received: %v", expectedUserTokensEnabled, *org.UserTokensEnabled)
		}
		return nil
	}
}

func testAccCheckTFEOrganizationAttributesUpdated(
	org *tfe.Organization, expectedOrgName string, expectedCostEstimationEnabled bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if org.Name != expectedOrgName {
			return fmt.Errorf("Bad name: %s", org.Name)
		}

		if org.Email != "admin-updated@company.com" {
			return fmt.Errorf("Bad email: %s", org.Email)
		}

		if org.SessionTimeout != 3600 {
			return fmt.Errorf("Bad session timeout minutes: %d", org.SessionTimeout)
		}

		if org.SessionRemember != 3600 {
			return fmt.Errorf("Bad session remember minutes: %d", org.SessionRemember)
		}

		if org.CollaboratorAuthPolicy != tfe.AuthPolicyPassword {
			return fmt.Errorf("Bad auth policy: %s", org.CollaboratorAuthPolicy)
		}

		if org.OwnersTeamSAMLRoleID != "owners" {
			return fmt.Errorf("Bad owners team SAML role ID: %s", org.OwnersTeamSAMLRoleID)
		}

		if org.CostEstimationEnabled != expectedCostEstimationEnabled {
			return fmt.Errorf("Bad cost-estimation-enabled: %t", org.CostEstimationEnabled)
		}

		return nil
	}
}

func testAccCheckTFEOrganizationDestroy(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "tfe_organization" {
			continue
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No instance ID is set")
		}

		_, err := testAccConfiguredClient.Client.Organizations.Read(ctx, rs.Primary.ID)
		if err == nil {
			return fmt.Errorf("Organization %s still exists", rs.Primary.ID)
		}
	}

	return nil
}

func testAccTFEOrganization_basic(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}`, rInt)
}

func testAccTFEOrganization_title_case(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "Tst-Terraform-%d"
  email = "admin@company.com"
}`, rInt)
}

func testAccTFEOrganization_full(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name                              = "tst-terraform-%d"
  email                             = "admin@company.com"
  session_timeout_minutes           = 30
  session_remember_minutes          = 30
  collaborator_auth_policy          = "password"
  owners_team_saml_role_id          = "owners"
  cost_estimation_enabled           = false
  assessments_enforced              = false
  allow_force_delete_workspaces     = false
  stacks_enabled                    = false
}`, rInt)
}

func testAccTFEOrganization_maxTTLEnabled(rInt int, maxTTLEnabled bool) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name            = "tst-terraform-%d"
  email           = "admin@company.com"
  max_ttl_enabled = %t
}`, rInt, maxTTLEnabled)
}

func testAccTFEOrganization_update(orgName string, orgEmail string, costEstimationEnabled bool, assessmentsEnforced bool, allowForceDeleteWorkspaces bool, stacksEnabled bool) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name                              = "%s"
  email                             = "%s"
  session_timeout_minutes           = 3600
  session_remember_minutes          = 3600
  owners_team_saml_role_id          = "owners"
  cost_estimation_enabled           = %t
  assessments_enforced              = %t
  allow_force_delete_workspaces     = %t
  stacks_enabled                    = %t
}`, orgName, orgEmail, costEstimationEnabled, assessmentsEnforced, allowForceDeleteWorkspaces, stacksEnabled)
}

func testAccTFEOrganization_userTokensEnabled(rInt int, userTokensEnabled bool) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
  user_tokens_enabled = %t
}`, rInt, userTokensEnabled)
}

func testAccTFEOrganization_updateEnforceHYOK(orgName string, enforceHYOK bool) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name         = "%s"
  email        = "admin@company.com"
  enforce_hyok = %t
}`, orgName, enforceHYOK)
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native organization settings
// ---------------------------------------------------------------------------

// orgNativeTestKeys are the native organization settings.
var orgNativeTestKeys = []string{
	"default_terraform_version", "allow_stored_vcs_credentials_on_agent_pools", "run_timeout",
	"tofu_run_image_id", "ansible_run_image_id", "identity_binding_id", "cache_size_limit",
	"ansible_job_retention_days", "ansible_adhoc_modules",
}

// orgNativeTestConfig returns the configuration of organization acme with settings.
func orgNativeTestConfig(settings map[string]any) map[string]any {
	return levelMerge(map[string]any{"name": "acme", "email": "admin@example.com"}, settings)
}

// orgNativeTestAll sets every native setting.
func orgNativeTestAll() map[string]any {
	return map[string]any{
		"default_terraform_version":                   "1.9.0",
		"allow_stored_vcs_credentials_on_agent_pools": true,
		"run_timeout":                3600,
		"tofu_run_image_id":          "ri-tofu-1",
		"ansible_run_image_id":       "ri-ansible-1",
		"identity_binding_id":        "ib-1",
		"cache_size_limit":           1048576,
		"ansible_job_retention_days": 30,
		"ansible_adhoc_modules":      "ping,setup",
	}
}

// orgNativeTestCreate creates organization acme with every native setting and returns its state,
// forgetting the requests the create sent.
func orgNativeTestCreate(t *testing.T, api *levelAPI, meta ConfiguredClient) *sdkterraform.InstanceState {
	t.Helper()
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(orgNativeTestAll()))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	return state
}

func TestOrganizationNativeSchema(t *testing.T) {
	r := resourceTFEOrganization()
	for _, k := range orgNativeTestKeys {
		a, ok := r.Schema[k]
		if !ok {
			t.Errorf("attribute %s is missing", k)
			continue
		}
		if !a.Optional || !a.Computed || a.Required || a.Default != nil || a.DefaultFunc != nil || a.ForceNew {
			t.Errorf("attribute %s must be Optional and Computed with no default and not ForceNew", k)
		}
	}
	if r.CreateContext == nil {
		t.Error("the organization create must be a CreateContext, so it can return a warning")
	}

	ranges := map[string]struct{ ok, refused []int }{
		"run_timeout":                {ok: []int{0, 86400}, refused: []int{-1, 86401}},
		"cache_size_limit":           {ok: []int{0, 1 << 40}, refused: []int{-1}},
		"ansible_job_retention_days": {ok: []int{0, 90}, refused: []int{-1}},
	}
	for _, k := range orgNativeTestKeys {
		a, ok := r.Schema[k]
		if !ok {
			continue
		}
		rg, ranged := ranges[k]
		if !ranged {
			if a.ValidateFunc != nil || a.ValidateDiagFunc != nil {
				t.Errorf("attribute %s has a validator; only the D2 ranges are checked at plan time", k)
			}
			continue
		}
		if a.ValidateFunc == nil {
			t.Errorf("attribute %s has no range validator", k)
			continue
		}
		for _, v := range rg.ok {
			if _, errs := a.ValidateFunc(v, k); len(errs) > 0 {
				t.Errorf("%s = %d refused: %v", k, v, errs)
			}
		}
		for _, v := range rg.refused {
			if _, errs := a.ValidateFunc(v, k); len(errs) == 0 {
				t.Errorf("%s = %d accepted", k, v)
			}
		}
	}
}

func TestOrganizationNativeCreateSendsConfigured(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)

	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(orgNativeTestAll()))
	if diags.HasError() {
		t.Fatal(diags)
	}
	native := levelWrites(api.take(), false)
	want := `{"data":{"attributes":{"allow-stored-vcs-credentials-on-agent-pools":true,"ansible-adhoc-modules":"ping,setup",` +
		`"ansible-job-retention-days":30,"ansible-run-image-id":"ri-ansible-1","cache-size-limit":1048576,` +
		`"default-terraform-version":"1.9.0","identity-binding-id":"ib-1","run-timeout":3600,"tofu-run-image-id":"ri-tofu-1"},"type":"organizations"}}`
	if len(native) != 1 || native[0].method != http.MethodPatch || native[0].path != "/api/v2/organizations/acme" || native[0].body != want {
		t.Fatalf("native writes = %+v\nwant one PATCH /api/v2/organizations/acme %s", native, want)
	}
	for k, v := range map[string]string{
		"default_terraform_version": "1.9.0", "allow_stored_vcs_credentials_on_agent_pools": "true",
		"run_timeout": "3600", "tofu_run_image_id": "ri-tofu-1", "ansible_run_image_id": "ri-ansible-1",
		"identity_binding_id": "ib-1", "cache_size_limit": "1048576", "ansible_job_retention_days": "30",
		"ansible_adhoc_modules": "ping,setup",
	} {
		if state.Attributes[k] != v {
			t.Errorf("state %s = %q, want %q", k, state.Attributes[k], v)
		}
	}

	// A configuration that names none of them sends no native PATCH and reads a new
	// organization's values.
	api2 := &levelAPI{}
	meta2 := startLevelAPI(t, api2)
	state, diags = levelSDKApply(t, resourceTFEOrganization(), meta2, nil, orgNativeTestConfig(nil))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api2.take(), false); len(native) != 0 {
		t.Fatalf("a create without native settings sent %+v", native)
	}
	for k, v := range map[string]string{
		"default_terraform_version": "", "allow_stored_vcs_credentials_on_agent_pools": "false",
		"run_timeout": "0", "tofu_run_image_id": "", "ansible_run_image_id": "", "identity_binding_id": "",
		"cache_size_limit": "0", "ansible_job_retention_days": "90", "ansible_adhoc_modules": "",
	} {
		if state.Attributes[k] != v {
			t.Errorf("new organization state %s = %q, want %q", k, state.Attributes[k], v)
		}
	}
}

func TestOrganizationNativePatchCarriesOnlyConfiguredChanges(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := orgNativeTestCreate(t, api, meta)

	// run_timeout changes, tofu_run_image_id is reset, ansible_adhoc_modules leaves the
	// configuration, the others stay as they are.
	settings := orgNativeTestAll()
	settings["run_timeout"] = 7200
	settings["tofu_run_image_id"] = ""
	delete(settings, "ansible_adhoc_modules")
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(settings))
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	native := levelWrites(reqs, false)
	want := `{"data":{"attributes":{"run-timeout":7200,"tofu-run-image-id":""},"type":"organizations"}}`
	if len(native) != 1 || native[0].body != want {
		t.Fatalf("native writes = %+v\nwant one PATCH %s", native, want)
	}
	if tfeWrites := levelWrites(reqs, true); len(tfeWrites) != 0 {
		t.Errorf("a native-only update sent go-tfe writes %+v", tfeWrites)
	}
	if api.orgNative["tofu-run-image-id"] != nil {
		t.Errorf("the API reads tofu-run-image-id %v, want null", api.orgNative["tofu-run-image-id"])
	}
	if state.Attributes["tofu_run_image_id"] != "" || state.Attributes["run_timeout"] != "7200" || state.Attributes["ansible_adhoc_modules"] != "ping,setup" {
		t.Errorf("state = %v", state.Attributes)
	}

	// The same configuration again plans nothing and sends nothing.
	if _, diags := levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(settings)); diags.HasError() {
		t.Fatal(diags)
	}
	if w := levelWrites(api.take(), false); len(w) != 0 {
		t.Fatalf("an unchanged configuration sent %+v", w)
	}
}

// TestOrganizationNativeOnlyUpdateSendsNoGoTFEPatch counts PATCH requests only: the reads after
// the update are not counted (D-02).
func TestOrganizationNativeOnlyUpdateSendsNoGoTFEPatch(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := orgNativeTestCreate(t, api, meta)

	settings := orgNativeTestAll()
	settings["run_timeout"] = 60
	if _, diags := levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(settings)); diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	if p := levelPatches(reqs, true); len(p) != 0 {
		t.Fatalf("go-tfe PATCHes = %+v, want none", p)
	}
	if p := levelPatches(reqs, false); len(p) != 1 || p[0].body != `{"data":{"attributes":{"run-timeout":60},"type":"organizations"}}` {
		t.Fatalf("native PATCHes = %+v, want one of run-timeout", p)
	}
}

func TestOrganizationRenameNativePatchUsesNewName(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := orgNativeTestCreate(t, api, meta)

	config := orgNativeTestConfig(orgNativeTestAll())
	config["name"] = "acme-renamed"
	config["run_timeout"] = 60
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, state, config)
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	tfePatches, nativePatches := levelPatches(reqs, true), levelPatches(reqs, false)
	if len(tfePatches) != 1 || tfePatches[0].path != "/api/v2/organizations/acme" {
		t.Fatalf("go-tfe PATCHes = %+v, want one to the old name", tfePatches)
	}
	if len(nativePatches) != 1 || nativePatches[0].path != "/api/v2/organizations/acme-renamed" {
		t.Fatalf("native PATCHes = %+v, want one to the new name", nativePatches)
	}
	if state.ID != "acme-renamed" || state.Attributes["run_timeout"] != "60" {
		t.Errorf("state id %q, run_timeout %q", state.ID, state.Attributes["run_timeout"])
	}
}

// TestOrganizationConfiguredEmptyPlansUpdate: the legacy SDK reads a configured "" over a set
// Computed string as unset; the CustomizeDiff plans it as an in-place update known after apply,
// and the update takes the "" from the raw configuration (D-04).
func TestOrganizationConfiguredEmptyPlansUpdate(t *testing.T) {
	wire := map[string]string{
		"default_terraform_version": `"default-terraform-version":null`,
		"tofu_run_image_id":         `"tofu-run-image-id":""`,
		"ansible_run_image_id":      `"ansible-run-image-id":""`,
		"identity_binding_id":       `"identity-binding-id":""`,
		"ansible_adhoc_modules":     `"ansible-adhoc-modules":""`,
	}
	for key, attr := range wire {
		t.Run(key, func(t *testing.T) {
			api := &levelAPI{}
			meta := startLevelAPI(t, api)
			state := orgNativeTestCreate(t, api, meta)
			settings := orgNativeTestAll()
			settings[key] = ""
			config := orgNativeTestConfig(settings)

			planDiff, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, config)
			if planDiff == nil || planDiff.Attributes[key] == nil {
				t.Fatalf("a configured \"\" over %q planned no change of %s", state.Attributes[key], key)
			}
			if a := planDiff.Attributes[key]; !a.NewComputed || a.RequiresNew {
				t.Errorf("%s plans %+v, want an in-place update known after apply", key, a)
			}

			state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, state, config)
			if diags.HasError() {
				t.Fatal(diags)
			}
			want := `{"data":{"attributes":{` + attr + `},"type":"organizations"}}`
			if native := levelWrites(api.take(), false); len(native) != 1 || native[0].body != want {
				t.Fatalf("native writes = %+v\nwant one PATCH %s", native, want)
			}
			if state.Attributes[key] != "" {
				t.Errorf("state %s = %q, want \"\"", key, state.Attributes[key])
			}
		})
	}
}

func TestOrganizationDefaultVersionEmptySendsNull(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := orgNativeTestCreate(t, api, meta)

	config := orgNativeTestConfig(map[string]any{"default_terraform_version": ""})
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, state, config)
	if diags.HasError() {
		t.Fatal(diags)
	}
	native := levelWrites(api.take(), false)
	if len(native) != 1 || native[0].body != `{"data":{"attributes":{"default-terraform-version":null},"type":"organizations"}}` {
		t.Fatalf("native writes = %+v, want one PATCH sending default-terraform-version null", native)
	}
	if api.orgNative["default-terraform-version"] != "" || state.Attributes["default_terraform_version"] != "" {
		t.Errorf("the API reads %v and state %q, want the version cleared", api.orgNative["default-terraform-version"], state.Attributes["default_terraform_version"])
	}
}

func TestOrganizationNativeRemovalPlansNothing(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := orgNativeTestCreate(t, api, meta)
	if d, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(nil)); d != nil {
		t.Fatalf("removing the native settings from the configuration planned %v", d.Attributes)
	}
}

func TestOrganizationCreateNativeRefusedWarns(t *testing.T) {
	const sentence = "You do not have permission to update this organization"
	api := &levelAPI{refuseStatus: http.StatusForbidden, refuseDetail: sentence}
	meta := startLevelAPI(t, api)

	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(map[string]any{"cache_size_limit": 1 << 40}))
	if diags.HasError() {
		t.Fatalf("a refused native PATCH after create returned an error, which taints the organization: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, s := range []string{"cache_size_limit", sentence} {
		if !strings.Contains(msg, s) {
			t.Errorf("warning %q does not name %q", msg, s)
		}
	}
	if state == nil || state.ID != "acme" {
		t.Fatalf("state = %+v, want the created organization", state)
	}
	if state.Attributes["cache_size_limit"] != "0" || state.Attributes["email"] != "admin@example.com" {
		t.Errorf("state = %v, want the go-tfe attributes and the read-back cache_size_limit 0", state.Attributes)
	}

	// On update a refused native PATCH is an error.
	_, diags = levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"cache_size_limit": 1 << 41}))
	if !diags.HasError() {
		t.Fatal("a refused native PATCH on update returned no error")
	}
	if !strings.Contains(fmt.Sprint(diags), sentence) {
		t.Errorf("the update error %v lost the API sentence", diags)
	}
}

// --- acceptance tests ---

// orgAccConfig is a stackweaver_organization adopting org, which the test created through the API,
// with settings.
func orgAccConfig(org, settings string) string {
	return fmt.Sprintf(`
import {
  to = stackweaver_organization.test
  id = %q
}

resource "stackweaver_organization" "test" {
  name  = %q
  email = %q
  %s
}
`, org, org, levelAccEmail, settings)
}

func orgAccPath(id string) string { return "/organizations/" + id }

func TestAccStackweaverOrganization_nativeSettings(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_organization.test"
	org := levelAccOrganization(t)
	tofuA, tofuB := levelAccRunImage(t, org, "tofu"), levelAccRunImage(t, org, "tofu")
	ansibleA, ansibleB := levelAccRunImage(t, org, "ansible"), levelAccRunImage(t, org, "ansible")
	pool := levelAccAgentPool(t, org)
	bindingA, bindingB := levelAccBinding(t, pool), levelAccBinding(t, pool)

	settings := func(version string, stored bool, timeout int, tofu, ansible, binding string, cache, retention int, modules string) string {
		return fmt.Sprintf(`
  default_terraform_version                   = %q
  allow_stored_vcs_credentials_on_agent_pools = %t
  run_timeout                                 = %d
  tofu_run_image_id                           = %q
  ansible_run_image_id                        = %q
  identity_binding_id                         = %q
  cache_size_limit                            = %d
  ansible_job_retention_days                  = %d
  ansible_adhoc_modules                       = %q
`, version, stored, timeout, tofu, ansible, binding, cache, retention, modules)
	}
	apiB := map[string]any{
		"default-terraform-version": "1.10.0", "allow-stored-vcs-credentials-on-agent-pools": false,
		"run-timeout": 7200, "tofu-run-image-id": tofuB, "ansible-run-image-id": ansibleB,
		"identity-binding-id": bindingB, "cache-size-limit": 2097152, "ansible-job-retention-days": 7,
		"ansible-adhoc-modules": "ping",
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// Set every setting.
				Config: orgAccConfig(org, settings("1.9.0", true, 3600, tofuA, ansibleA, bindingA, 1048576, 30, "ping,setup")),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "default_terraform_version", "1.9.0"),
					resource.TestCheckResourceAttr(name, "allow_stored_vcs_credentials_on_agent_pools", "true"),
					resource.TestCheckResourceAttr(name, "run_timeout", "3600"),
					resource.TestCheckResourceAttr(name, "tofu_run_image_id", tofuA),
					resource.TestCheckResourceAttr(name, "ansible_run_image_id", ansibleA),
					resource.TestCheckResourceAttr(name, "identity_binding_id", bindingA),
					resource.TestCheckResourceAttr(name, "cache_size_limit", "1048576"),
					resource.TestCheckResourceAttr(name, "ansible_job_retention_days", "30"),
					resource.TestCheckResourceAttr(name, "ansible_adhoc_modules", "ping,setup"),
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{
						"default-terraform-version": "1.9.0", "allow-stored-vcs-credentials-on-agent-pools": true,
						"run-timeout": 3600, "tofu-run-image-id": tofuA, "ansible-run-image-id": ansibleA,
						"identity-binding-id": bindingA, "cache-size-limit": 1048576, "ansible-job-retention-days": 30,
						"ansible-adhoc-modules": "ping,setup",
					}),
				),
			},
			{
				// Change each.
				Config: orgAccConfig(org, settings("1.10.0", false, 7200, tofuB, ansibleB, bindingB, 2097152, 7, "ping")),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: levelAccCheckAPI(t, name, orgAccPath, apiB),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     org,
				ImportStateVerify: true,
			},
			{
				// Removing them from the configuration plans no change and leaves the API values.
				Config: orgAccConfig(org, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: levelAccCheckAPI(t, name, orgAccPath, apiB),
			},
			{
				// The reset values; the retention and the stored credential switch have none.
				Config: orgAccConfig(org, `
  default_terraform_version = ""
  run_timeout               = 0
  tofu_run_image_id         = ""
  ansible_run_image_id      = ""
  identity_binding_id       = ""
  cache_size_limit          = 0
  ansible_adhoc_modules     = ""
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: levelAccCheckAPI(t, name, orgAccPath, map[string]any{
					"default-terraform-version": "", "run-timeout": 0, "tofu-run-image-id": nil,
					"ansible-run-image-id": nil, "identity-binding-id": nil, "cache-size-limit": 0,
					"ansible-adhoc-modules": "", "ansible-job-retention-days": 7,
					"allow-stored-vcs-credentials-on-agent-pools": false,
				}),
			},
		},
	})
}

// orgAccConfigFromState returns a configuration for r that names every TFE attribute state holds
// with its value, plus overrides, so applying it changes only what overrides change.
func orgAccConfigFromState(r *schema.Resource, state *sdkterraform.InstanceState, overrides map[string]any) map[string]any {
	config := map[string]any{}
	native := map[string]bool{}
	for _, k := range orgNativeTestKeys {
		native[k] = true
	}
	for k, s := range r.Schema {
		v, ok := state.Attributes[k]
		if !ok || native[k] || (!s.Optional && !s.Required) {
			continue
		}
		switch s.Type {
		case schema.TypeString:
			config[k] = v
		case schema.TypeBool:
			config[k] = v == "true"
		case schema.TypeInt:
			n, _ := strconv.Atoi(v)
			config[k] = n
		}
	}
	return levelMerge(config, overrides)
}

func TestAccStackweaverOrganization_storedVCSCredentials(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_organization.test"
	org := levelAccOrganization(t)
	switchConfig := func(v string) string {
		return orgAccConfig(org, "allow_stored_vcs_credentials_on_agent_pools = "+v)
	}
	apiReads := func(v bool) resource.TestCheckFunc {
		return levelAccCheckAPI(t, name, orgAccPath, map[string]any{"allow-stored-vcs-credentials-on-agent-pools": v})
	}
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// A new organization reads false.
				Config: orgAccConfig(org, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "allow_stored_vcs_credentials_on_agent_pools", "false"),
					apiReads(false),
				),
			},
			{Config: switchConfig("true"), ConfigPlanChecks: update, Check: apiReads(true)},
			{Config: switchConfig("false"), ConfigPlanChecks: update, Check: apiReads(false)},
			{Config: switchConfig("true"), ConfigPlanChecks: update, Check: apiReads(true)},
			{
				// Removal leaves the value and plans no change.
				Config: orgAccConfig(org, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: apiReads(true),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     org,
				ImportStateVerify: true,
			},
		},
	})

	t.Run("member without manage permission", func(t *testing.T) {
		token := testAccRequireEnv(t, "STACKWEAVER_ACC_MEMBER_TOKEN")[0]
		shared := testAccOrganization()
		// The member works on the shared organization; record the switch and restore it exactly
		// should the refusal not happen.
		before := testAccAttribute(testAccAPI(t, http.MethodGet, orgAccPath(shared), nil), "allow-stored-vcs-credentials-on-agent-pools")
		t.Cleanup(func() {
			after := testAccAttribute(testAccAPI(t, http.MethodGet, orgAccPath(shared), nil), "allow-stored-vcs-credentials-on-agent-pools")
			if after != before {
				testAccAPI(t, http.MethodPatch, orgAccPath(shared), map[string]any{"data": map[string]any{
					"type": "organizations", "attributes": map[string]any{"allow-stored-vcs-credentials-on-agent-pools": before},
				}})
			}
		})

		meta := levelAccLiveMeta(t, token)
		r := resourceTFEOrganization()
		d := r.Data(&sdkterraform.InstanceState{ID: shared})
		if err := resourceTFEOrganizationRead(d, meta); err != nil {
			t.Fatalf("the member reading %s: %v", shared, err)
		}
		state := d.State()
		current := state.Attributes["allow_stored_vcs_credentials_on_agent_pools"] == "true"
		config := orgAccConfigFromState(r, state, map[string]any{"allow_stored_vcs_credentials_on_agent_pools": !current})
		_, diags := levelSDKApply(t, r, meta, state, config)
		if !diags.HasError() || !strings.Contains(fmt.Sprint(diags), "You do not have permission to update this organization") {
			t.Fatalf("diagnostics = %v, want the refusal \"You do not have permission to update this organization\"", diags)
		}
	})
}

func TestAccStackweaverOrganization_cacheLimitCeiling(t *testing.T) {
	levelAccPreCheck(t)
	org := levelAccOrganization(t)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// Far above any deployment's CACHE_SIZE_LIMIT, with an owner token.
				Config:      orgAccConfig(org, fmt.Sprintf("cache_size_limit = %d", int64(1)<<62)),
				ExpectError: regexp.MustCompile(`cache-size-limit above the deployment's \d+ bytes is set by a\s+platform administrator only`),
			},
		},
	})
}

func TestAccStackweaverOrganization_defaultTofuVersion(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_organization.test"
	org := levelAccOrganization(t)
	ws := testAccCreate(t, "/organizations/"+org+"/workspaces", "workspaces",
		map[string]any{"name": testAccName("lvl-ws")}, nil, "/workspaces/%s")
	version := func(v string) string { return orgAccConfig(org, fmt.Sprintf("default_terraform_version = %q", v)) }
	effective := func(wantValue, wantLevel string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			doc := testAccAPI(t, http.MethodGet, "/workspaces/"+ws+"/effective-settings", nil)
			tv, _ := testAccAttribute(doc, "tofu-version").(map[string]any)
			if level := fmt.Sprint(tv["level"]); level != wantLevel {
				return fmt.Errorf("the workspace's OpenTofu version comes from %s, want %s (%v)", level, wantLevel, tv)
			}
			if wantValue != "" && fmt.Sprint(tv["value"]) != wantValue {
				return fmt.Errorf("the workspace's OpenTofu version is %v, want %s", tv["value"], wantValue)
			}
			return nil
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: version("1.9.0"),
				Check: resource.ComposeAggregateTestCheckFunc(
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{"default-terraform-version": "1.9.0"}),
					effective("1.9.0", "organization"),
				),
			},
			{
				Config:           version("1.10.0"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)}},
				Check:            levelAccCheckAPI(t, name, orgAccPath, map[string]any{"default-terraform-version": "1.10.0"}),
			},
			{
				// Removing it from the configuration leaves it set.
				Config:           orgAccConfig(org, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            levelAccCheckAPI(t, name, orgAccPath, map[string]any{"default-terraform-version": "1.10.0"}),
			},
			{
				// "" clears it back to the installation default.
				Config:           version(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{"default-terraform-version": ""}),
					effective("", "deployment"),
				),
			},
		},
	})
}

func TestAccStackweaverOrganization_createNativeRefused(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_organization.test"
	orgName := testAccName("lvl-org")
	config := func(limit int64) string {
		return fmt.Sprintf(`
resource "stackweaver_organization" "test" {
  name             = %q
  email            = %q
  cache_size_limit = %d
}
`, orgName, levelAccEmail, limit)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// The API refuses the limit; the create warns and keeps the organization untainted,
				// so the post-apply plan shows the in-place update of cache_size_limit.
				Config:             config(int64(1) << 62),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					levelAccNotTainted(name),
					resource.TestCheckResourceAttr(name, "cache_size_limit", "0"),
				),
			},
			{
				Config: config(1048576),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: levelAccCheckAPI(t, name, orgAccPath, map[string]any{"cache-size-limit": 1048576}),
			},
		},
	})
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
