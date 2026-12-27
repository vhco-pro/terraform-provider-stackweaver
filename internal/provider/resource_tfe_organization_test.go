// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	fwattr "github.com/hashicorp/terraform-plugin-framework/attr"
	fwdiag "github.com/hashicorp/terraform-plugin-framework/diag"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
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

// Test harness for the native settings of the organization, project and workspace resources:
// a fake Stackweaver API that serves one organization, one project and one workspace to go-tfe
// and to the native client, an SDKv2 plan-and-apply driver, a framework driver for the project,
// and the go-tfe request goldens captured from the resources at 2238b26, before the native seam.

// Level settings harness (organization, project and workspace native settings).
// --- the fake API ---

// levelRequest is one request the fake API received; goTFE marks go-tfe's requests by their
// User-Agent.
type levelRequest struct {
	method, path, body string
	goTFE              bool
}

// levelAPI serves organization orgName, project prj-1 and workspace ws-1 to go-tfe and the native
// client. Each object keeps the attributes go-tfe wrote (echoed back on reads) apart from its
// native settings, which follow the API's PATCH rules. A native PATCH answers refuseStatus with
// refuseDetail when refuseStatus is set.
type levelAPI struct {
	mu       sync.Mutex
	requests []levelRequest

	orgName   string
	orgTFE    map[string]any
	orgNative map[string]any

	projectTFE    map[string]any
	projectNative map[string]any

	workspaceTFE    map[string]any
	workspaceNative map[string]any

	refuseStatus int
	refuseDetail string

	// failWorkspaceUpdate, when set, refuses go-tfe's workspace update (a PATCH carrying
	// attributes) with this detail, as the API does when a pool policy changed meanwhile.
	failWorkspaceUpdate string
	// failVCSDetach, when set, refuses go-tfe's removal of the workspace's VCS connection with
	// this detail.
	failVCSDetach string
	// failWorkspaceRead makes every read of the workspace answer 503.
	failWorkspaceRead bool
	// dropNativeWorkspaceResponse applies the next native workspace PATCH and then closes the
	// connection without answering, so the client cannot tell whether it applied.
	dropNativeWorkspaceResponse bool
	// bindingPools, when set, makes every workspace write check the identity binding the workspace
	// resolves against its pool the way Stackweaver does (checkIdentityBindingOffered): a binding
	// must be offered by its own pool, named here. A workspace without its own binding inherits the
	// project's, and one without an execution mode inherits agent mode on projectPool.
	bindingPools map[string]string
	projectPool  string
}

// workspaceBindingRefusal answers the refusal Stackweaver gives a workspace write that would leave
// the workspace a binding its pool does not offer, or "" when bindingPools is unset or the binding
// is offered. attrs are the workspace's attributes after the write.
func (a *levelAPI) workspaceBindingRefusal(attrs map[string]any) string {
	if a.bindingPools == nil {
		return ""
	}
	pool := ""
	switch mode, _ := attrs["execution-mode"].(string); mode {
	case "":
		pool = a.projectPool
	case "agent":
		pool, _ = attrs["agent-pool-id"].(string)
	}
	binding, _ := attrs["identity-binding-id"].(string)
	if binding == "" {
		binding, _ = a.projectNative["identity-binding-id"].(string)
	}
	if binding == "" || a.bindingPools[binding] == pool {
		return ""
	}
	return fmt.Sprintf("identity binding not offered by the pool: identity binding %q belongs to another pool than the one the job runs on", binding)
}

// refuseBinding writes the binding refusal for a workspace write whose resulting attributes are
// attrs, and reports whether it did.
func (a *levelAPI) refuseBinding(w http.ResponseWriter, attrs map[string]any) bool {
	detail := a.workspaceBindingRefusal(attrs)
	if detail == "" {
		return false
	}
	w.WriteHeader(http.StatusUnprocessableEntity)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{
		"status": "422", "title": "Unprocessable Entity", "detail": detail,
	}}})
	return true
}

// levelNewOrgNative returns the native settings of a new organization.
func levelNewOrgNative() map[string]any {
	return map[string]any{
		"default-terraform-version":                   "",
		"run-timeout":                                 int64(0),
		"tofu-run-image-id":                           nil,
		"ansible-run-image-id":                        nil,
		"identity-binding-id":                         nil,
		"cache-size-limit":                            int64(0),
		"ansible-job-retention-days":                  int64(90),
		"ansible-adhoc-modules":                       "",
		"allow-stored-vcs-credentials-on-agent-pools": false,
	}
}

// levelNewProjectNative returns the native settings of a new project.
func levelNewProjectNative() map[string]any {
	return map[string]any{
		"tofu-version":         "",
		"run-timeout":          int64(0),
		"tofu-run-image-id":    nil,
		"ansible-run-image-id": nil,
		"identity-binding-id":  nil,

		"ansible-image-collections": []any{},
	}
}

// levelNewWorkspaceNative returns the native settings of a new workspace.
func levelNewWorkspaceNative() map[string]any {
	return map[string]any{
		"run-timeout":         int64(0),
		"run-image-id":        nil,
		"identity-binding-id": nil,
		// The plan security scan defaults a new workspace reads.
		"plan-scan-mode":               "advisory",
		"plan-scan-scanners":           []any{"trivy"},
		"plan-scan-severity-threshold": "high",
		"plan-scan-checkov-severity":   "high",
		"plan-scan-ignored-rules":      []any{},
	}
}

func levelMerge(dst map[string]any, srcs ...map[string]any) map[string]any {
	for _, src := range srcs {
		for k, v := range src {
			dst[k] = v
		}
	}
	return dst
}

func (a *levelAPI) orgDoc() map[string]any {
	attrs := levelMerge(map[string]any{
		"name": a.orgName, "collaborator-auth-policy": "password",
		"speculative-plan-management-enabled": true, "user-tokens-enabled": true,
	}, a.orgTFE, a.orgNative)
	attrs["name"] = a.orgName
	return map[string]any{"id": a.orgName, "type": "organizations", "attributes": attrs}
}

func (a *levelAPI) projectDoc() map[string]any {
	attrs := levelMerge(map[string]any{"description": ""}, a.projectTFE, a.projectNative)
	return map[string]any{
		"id": "prj-1", "type": "projects", "attributes": attrs,
		"relationships": map[string]any{
			"organization": map[string]any{"data": map[string]any{"id": a.orgName, "type": "organizations"}},
		},
	}
}

func (a *levelAPI) workspaceDoc() map[string]any {
	attrs := levelMerge(map[string]any{}, a.workspaceTFE)
	for k, v := range a.workspaceNative {
		// The API omits a workspace's run-timeout of 0 (workspace_types.go, omitempty).
		if k == "run-timeout" && v == int64(0) {
			continue
		}
		attrs[k] = v
	}
	rels := map[string]any{
		"organization": map[string]any{"data": map[string]any{"id": a.orgName, "type": "organizations"}},
		"project":      map[string]any{"data": map[string]any{"id": "prj-1", "type": "projects"}},
	}
	// The workspace's pool, set by go-tfe or by a native PATCH, reads back as the agent-pool
	// relationship, as the API answers it.
	if pool, _ := attrs["agent-pool-id"].(string); pool != "" {
		rels["agent-pool"] = map[string]any{"data": map[string]any{"id": pool, "type": "agent-pools"}}
	}
	delete(attrs, "agent-pool-id")
	return map[string]any{"id": "ws-1", "type": "workspaces", "attributes": attrs, "relationships": rels}
}

// levelApplyNative applies a native PATCH's attributes to native the way the API does: numbers are
// integers, a run image or binding id of "" clears it (reads back null), and the organization's
// default-terraform-version clears on null and keeps its value on "".
func levelApplyNative(native, attrs map[string]any) {
	for k, v := range attrs {
		switch {
		case k == "default-terraform-version":
			if v == nil {
				native[k] = ""
			} else if s, _ := v.(string); s != "" {
				native[k] = s
			}
			continue
		case strings.HasSuffix(k, "-id") && v == "":
			v = nil
		}
		if f, ok := v.(float64); ok {
			v = int64(f)
		}
		native[k] = v
	}
}

func (a *levelAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	goTFE := r.Header.Get("User-Agent") == "go-tfe"
	if r.URL.Path != "/api/v2/ping" {
		a.requests = append(a.requests, levelRequest{method: r.Method, path: r.URL.Path, body: string(b), goTFE: goTFE})
	}
	w.Header().Set("Content-Type", "application/vnd.api+json")
	var in struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &in)
	write := func(status int, doc any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(doc)
	}
	refuse := func() bool {
		if a.refuseStatus == 0 {
			return false
		}
		write(a.refuseStatus, map[string]any{"errors": []any{map[string]any{
			"status": fmt.Sprint(a.refuseStatus), "title": http.StatusText(a.refuseStatus), "detail": a.refuseDetail,
		}}})
		return true
	}
	orgPath := "/api/v2/organizations/" + a.orgName
	switch {
	case r.URL.Path == "/api/v2/ping":
		w.Header().Set("TFP-API-Version", "2.5")
		w.WriteHeader(http.StatusNoContent)

	// Organizations.
	case r.Method == http.MethodPost && r.URL.Path == "/api/v2/organizations":
		a.orgName, _ = in.Data.Attributes["name"].(string)
		a.orgTFE = levelMerge(map[string]any{}, in.Data.Attributes)
		a.orgNative = levelNewOrgNative()
		write(http.StatusCreated, map[string]any{"data": a.orgDoc()})
	case r.Method == http.MethodGet && r.URL.Path == orgPath:
		write(http.StatusOK, map[string]any{"data": a.orgDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == orgPath && goTFE:
		levelMerge(a.orgTFE, in.Data.Attributes)
		if v, ok := in.Data.Attributes["name"].(string); ok {
			a.orgName = v
		}
		write(http.StatusOK, map[string]any{"data": a.orgDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == orgPath:
		if refuse() {
			return
		}
		levelApplyNative(a.orgNative, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.orgDoc()})

	// Projects.
	case r.Method == http.MethodPost && r.URL.Path == orgPath+"/projects":
		a.projectTFE = levelMerge(map[string]any{}, in.Data.Attributes)
		a.projectNative = levelNewProjectNative()
		write(http.StatusCreated, map[string]any{"data": a.projectDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/projects/prj-1":
		write(http.StatusOK, map[string]any{"data": a.projectDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/projects/prj-1" && goTFE:
		levelMerge(a.projectTFE, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.projectDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/projects/prj-1":
		if refuse() {
			return
		}
		levelApplyNative(a.projectNative, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.projectDoc()})

	// Workspaces.
	case r.Method == http.MethodPost && r.URL.Path == orgPath+"/workspaces":
		if a.refuseBinding(w, levelMerge(map[string]any{}, in.Data.Attributes)) {
			return
		}
		a.workspaceTFE = levelMerge(map[string]any{}, in.Data.Attributes)
		a.workspaceNative = levelNewWorkspaceNative()
		write(http.StatusCreated, map[string]any{"data": a.workspaceDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/workspaces/ws-1":
		if a.failWorkspaceRead {
			write(http.StatusServiceUnavailable, map[string]any{"errors": []any{map[string]any{
				"status": "503", "title": "Service Unavailable", "detail": "the API is restarting",
			}}})
			return
		}
		write(http.StatusOK, map[string]any{"data": a.workspaceDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/workspaces/ws-1/relationships/remote-state-consumers":
		write(http.StatusOK, map[string]any{
			"data": []any{},
			"meta": map[string]any{"pagination": map[string]any{"current-page": 1, "total-pages": 1, "total-count": 0}},
		})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/workspaces/ws-1" && goTFE:
		if v, ok := in.Data.Attributes["vcs-repo"]; ok && v == nil && a.failVCSDetach != "" {
			write(http.StatusUnprocessableEntity, map[string]any{"errors": []any{map[string]any{
				"status": "422", "title": "Unprocessable Entity", "detail": a.failVCSDetach,
			}}})
			return
		}
		if a.failWorkspaceUpdate != "" && len(in.Data.Attributes) > 0 {
			write(http.StatusUnprocessableEntity, map[string]any{"errors": []any{map[string]any{
				"status": "422", "title": "Unprocessable Entity", "detail": a.failWorkspaceUpdate,
			}}})
			return
		}
		if a.refuseBinding(w, levelMerge(map[string]any{}, a.workspaceTFE, a.workspaceNative, in.Data.Attributes)) {
			return
		}
		levelMerge(a.workspaceTFE, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.workspaceDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/workspaces/ws-1":
		if refuse() {
			return
		}
		next := levelMerge(map[string]any{}, a.workspaceNative)
		levelApplyNative(next, in.Data.Attributes)
		if a.refuseBinding(w, levelMerge(map[string]any{}, a.workspaceTFE, next)) {
			return
		}
		levelApplyNative(a.workspaceNative, in.Data.Attributes)
		if a.dropNativeWorkspaceResponse {
			a.dropNativeWorkspaceResponse = false
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		write(http.StatusOK, map[string]any{"data": a.workspaceDoc()})

	default:
		write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "not found"}}})
	}
}

// startLevelAPI starts the fake API and returns a provider meta pointing both clients at it.
func startLevelAPI(t *testing.T, api *levelAPI) ConfiguredClient {
	t.Helper()
	if api.orgName == "" {
		api.orgName = "acme"
	}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client(),
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Organization: "acme", Stackweaver: sw}
}

// take returns and forgets the requests received since the last call.
func (a *levelAPI) take() []levelRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.requests
	a.requests = nil
	return out
}

// levelWrites returns the POST, PATCH and DELETE requests among reqs, by go-tfe when goTFE is set,
// by the native client otherwise.
func levelWrites(reqs []levelRequest, goTFE bool) []levelRequest {
	var out []levelRequest
	for _, r := range reqs {
		if r.method != http.MethodGet && r.goTFE == goTFE {
			out = append(out, r)
		}
	}
	return out
}

// levelPatches returns the PATCH requests among reqs, by go-tfe when goTFE is set, by the native
// client otherwise.
func levelPatches(reqs []levelRequest, goTFE bool) []levelRequest {
	var out []levelRequest
	for _, r := range levelWrites(reqs, goTFE) {
		if r.method == http.MethodPatch {
			out = append(out, r)
		}
	}
	return out
}

// levelFormatWrites renders requests as the golden files hold them: one "METHOD path" line, then
// the body, for each request in order.
func levelFormatWrites(reqs []levelRequest) string {
	var b strings.Builder
	for _, r := range reqs {
		fmt.Fprintf(&b, "%s %s\n%s", r.method, r.path, r.body)
		if !strings.HasSuffix(r.body, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// levelCheckGolden compares got with testdata/name. With LEVEL_SETTINGS_WRITE_GOLDEN=1 it writes
// got instead; the goldens were written that way from the resources at 2238b26.
func levelCheckGolden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if os.Getenv("LEVEL_SETTINGS_WRITE_GOLDEN") == "1" {
		if err := os.WriteFile(p, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("go-tfe requests differ from %s\n got:\n%s\nwant:\n%s", p, got, want)
	}
}

// --- the SDKv2 driver ---

// levelConfigValue builds the raw configuration value of an SDKv2 resource from config; every
// attribute config does not name is null and every block empty.
func levelConfigValue(t *testing.T, r *schema.Resource, config map[string]any) cty.Value {
	t.Helper()
	block := r.CoreConfigSchema()
	vals := map[string]cty.Value{}
	for name, at := range block.ImpliedType().AttributeTypes() {
		if nb, ok := block.BlockTypes[name]; ok {
			if at.IsSetType() {
				vals[name] = cty.SetValEmpty(nb.ImpliedType())
			} else {
				vals[name] = cty.ListValEmpty(nb.ImpliedType())
			}
			continue
		}
		v, ok := config[name]
		if !ok {
			vals[name] = cty.NullVal(at)
			continue
		}
		switch at {
		case cty.String:
			vals[name] = cty.StringVal(v.(string))
		case cty.Bool:
			vals[name] = cty.BoolVal(v.(bool))
		case cty.Number:
			switch n := v.(type) {
			case int:
				vals[name] = cty.NumberIntVal(int64(n))
			case int64:
				vals[name] = cty.NumberIntVal(n)
			default:
				t.Fatalf("attribute %s: unsupported number %T", name, v)
			}
		case cty.Set(cty.String), cty.List(cty.String):
			items, ok := v.([]any)
			if !ok {
				t.Fatalf("attribute %s: want []any for a %s", name, at.FriendlyName())
			}
			if len(items) == 0 {
				if at.IsSetType() {
					vals[name] = cty.SetValEmpty(cty.String)
				} else {
					vals[name] = cty.ListValEmpty(cty.String)
				}
				continue
			}
			elems := make([]cty.Value, 0, len(items))
			for _, item := range items {
				elems = append(elems, cty.StringVal(item.(string)))
			}
			if at.IsSetType() {
				vals[name] = cty.SetVal(elems)
			} else {
				vals[name] = cty.ListVal(elems)
			}
		default:
			t.Fatalf("attribute %s has a type the test does not build: %s", name, at.FriendlyName())
		}
	}
	for name := range config {
		if _, ok := vals[name]; !ok {
			t.Fatalf("the resource has no attribute %s", name)
		}
	}
	return cty.ObjectVal(vals)
}

// levelSDKPlan plans config against prior (nil to create) the way PlanResourceChange does: the
// proposed new state (the configuration, with prior values for unset Computed attributes and
// unknown ones on create) diffed with CustomizeDiff. It returns the planned diff, nil when no
// change is planned.
func levelSDKPlan(t *testing.T, r *schema.Resource, meta ConfiguredClient, prior *sdkterraform.InstanceState, config map[string]any) (*sdkterraform.InstanceDiff, *sdkterraform.InstanceState, cty.Value) {
	t.Helper()
	ctx := context.Background()
	block := r.CoreConfigSchema()
	ty := block.ImpliedType()
	configVal := levelConfigValue(t, r, config)

	planState := &sdkterraform.InstanceState{RawConfig: configVal}
	priorVal := cty.NullVal(ty)
	if prior != nil {
		planState = prior.DeepCopy()
		planState.RawConfig = configVal
		v, err := planState.AttrsAsObjectValue(ty)
		if err != nil {
			t.Fatal(err)
		}
		priorVal = v
	}
	proposed := map[string]cty.Value{}
	for name, at := range ty.AttributeTypes() {
		attr := block.Attributes[name]
		c := configVal.GetAttr(name)
		switch {
		case attr == nil || !c.IsNull():
			proposed[name] = c
		case !priorVal.IsNull() && attr.Computed:
			proposed[name] = priorVal.GetAttr(name)
		case attr.Computed:
			proposed[name] = cty.UnknownVal(at)
		default:
			proposed[name] = cty.NullVal(at)
		}
	}
	planDiff, err := r.SimpleDiff(ctx, planState, sdkterraform.NewResourceConfigShimmed(cty.ObjectVal(proposed), block), meta)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if planDiff == nil || len(planDiff.Attributes) == 0 {
		return nil, planState, configVal
	}
	return planDiff, planState, configVal
}

// levelSDKApply plans config against prior (nil to create) and applies the plan in the two phases
// Terraform drives an SDKv2 resource through: levelSDKPlan, then the apply as
// ApplyResourceChange builds it (DiffFromValues of the prior and planned values, without
// CustomizeDiff). When nothing is planned it returns prior unchanged.
func levelSDKApply(t *testing.T, r *schema.Resource, meta ConfiguredClient, prior *sdkterraform.InstanceState, config map[string]any) (*sdkterraform.InstanceState, sdkdiag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	ty := r.CoreConfigSchema().ImpliedType()
	planDiff, planState, configVal := levelSDKPlan(t, r, meta, prior, config)
	if planDiff == nil {
		return prior, nil
	}
	priorVal := cty.NullVal(ty)
	if prior != nil {
		v, err := prior.AttrsAsObjectValue(ty)
		if err != nil {
			t.Fatal(err)
		}
		priorVal = v
	}
	plannedState := planState.MergeDiff(planDiff)
	plannedVal, err := plannedState.AttrsAsObjectValue(ty)
	if err != nil {
		t.Fatalf("planned value: %v", err)
	}
	// Attributes the plan marks computed are unknown in the planned value.
	m := plannedVal.AsValueMap()
	for k, a := range planDiff.Attributes {
		if a.NewComputed && !strings.Contains(k, ".") {
			m[k] = cty.UnknownVal(ty.AttributeType(k))
		}
	}
	if prior == nil {
		m["id"] = cty.UnknownVal(cty.String)
	}
	plannedVal = cty.ObjectVal(m)

	applyState, err := r.ShimInstanceStateFromValue(priorVal)
	if err != nil {
		t.Fatal(err)
	}
	d, err := schema.DiffFromValues(ctx, priorVal, plannedVal, configVal, r)
	if err != nil {
		t.Fatalf("apply diff: %v", err)
	}
	if d == nil {
		d = &sdkterraform.InstanceDiff{Attributes: map[string]*sdkterraform.ResourceAttrDiff{}, RawConfig: configVal, RawPlan: plannedVal, RawState: priorVal}
	}
	for k, a := range d.Attributes {
		a.RequiresNew = false
		if _, ok := applyState.Attributes[k]; a.NewRemoved && !ok {
			delete(d.Attributes, k)
		}
	}
	state, diags := r.Apply(ctx, applyState, d, meta)
	if state != nil {
		state.RawConfig = configVal
	}
	return state, diags
}

// --- the framework driver for the project ---

// levelUnknown marks an unknown value in a framework value map.
type levelUnknownValue struct{}

var levelUnknown = levelUnknownValue{}

func levelProjectResource(meta ConfiguredClient) (*resourceTFEProject, fwschema.Schema, tftypes.Object) {
	ctx := context.Background()
	r := &resourceTFEProject{config: meta}
	var sresp fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &sresp)
	return r, sresp.Schema, sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
}

// levelTFValue builds a tftypes value of type ty from v (nil for null, levelUnknown, a string, an
// int, an int64, a bool, a map of strings or, for a set, a list of strings).
func levelTFValue(t *testing.T, ty tftypes.Type, v any) tftypes.Value {
	t.Helper()
	switch x := v.(type) {
	case nil:
		return tftypes.NewValue(ty, nil)
	case levelUnknownValue:
		return tftypes.NewValue(ty, tftypes.UnknownValue)
	case string, bool:
		return tftypes.NewValue(ty, x)
	case int:
		return tftypes.NewValue(ty, new(big.Float).SetInt64(int64(x)))
	case int64:
		return tftypes.NewValue(ty, new(big.Float).SetInt64(x))
	case map[string]string:
		elems := map[string]tftypes.Value{}
		for k, e := range x {
			elems[k] = tftypes.NewValue(tftypes.String, e)
		}
		return tftypes.NewValue(ty, elems)
	case []string:
		elems := make([]tftypes.Value, 0, len(x))
		for _, e := range x {
			elems = append(elems, tftypes.NewValue(tftypes.String, e))
		}
		return tftypes.NewValue(ty, elems)
	default:
		t.Fatalf("unsupported value %T", v)
		return tftypes.Value{}
	}
}

func levelTFObject(t *testing.T, ty tftypes.Object, vals map[string]any) tftypes.Value {
	t.Helper()
	out := map[string]tftypes.Value{}
	for name, at := range ty.AttributeTypes {
		out[name] = levelTFValue(t, at, vals[name])
	}
	for name := range vals {
		if _, ok := ty.AttributeTypes[name]; !ok {
			t.Fatalf("the project has no attribute %s", name)
		}
	}
	return tftypes.NewValue(ty, out)
}

// levelTFMap converts an object value back to a value map.
func levelTFMap(t *testing.T, v tftypes.Value) map[string]any {
	t.Helper()
	var attrs map[string]tftypes.Value
	if err := v.As(&attrs); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for name, a := range attrs {
		switch {
		case !a.IsKnown():
			out[name] = levelUnknown
		case a.IsNull():
			out[name] = nil
		case a.Type().Is(tftypes.String):
			var s string
			_ = a.As(&s)
			out[name] = s
		case a.Type().Is(tftypes.Bool):
			var b bool
			_ = a.As(&b)
			out[name] = b
		case a.Type().Is(tftypes.Number):
			var f big.Float
			_ = a.As(&f)
			n, _ := f.Int64()
			out[name] = n
		case a.Type().Is(tftypes.Set{ElementType: tftypes.String}):
			var elems []tftypes.Value
			_ = a.As(&elems)
			l := make([]string, 0, len(elems))
			for _, e := range elems {
				var s string
				_ = e.As(&s)
				l = append(l, s)
			}
			sort.Strings(l)
			out[name] = l
		default:
			var elems map[string]tftypes.Value
			if err := a.As(&elems); err != nil {
				t.Fatal(err)
			}
			m := map[string]string{}
			for k, e := range elems {
				var s string
				_ = e.As(&s)
				m[k] = s
			}
			out[name] = m
		}
	}
	return out
}

// levelFrameworkValue converts a value map entry to the framework value of attribute a.
func levelFrameworkString(v any) types.String {
	switch x := v.(type) {
	case nil:
		return types.StringNull()
	case levelUnknownValue:
		return types.StringUnknown()
	default:
		return types.StringValue(x.(string))
	}
}

func levelFrameworkInt64(v any) types.Int64 {
	switch x := v.(type) {
	case nil:
		return types.Int64Null()
	case levelUnknownValue:
		return types.Int64Unknown()
	case int:
		return types.Int64Value(int64(x))
	default:
		return types.Int64Value(x.(int64))
	}
}

func levelFrameworkSet(v any) types.Set {
	switch x := v.(type) {
	case nil:
		return types.SetNull(types.StringType)
	case levelUnknownValue:
		return types.SetUnknown(types.StringType)
	default:
		elems := make([]fwattr.Value, 0, len(x.([]string)))
		for _, e := range x.([]string) {
			elems = append(elems, types.StringValue(e))
		}
		return types.SetValueMust(types.StringType, elems)
	}
}

func levelFromSet(v types.Set) any {
	switch {
	case v.IsUnknown():
		return levelUnknown
	case v.IsNull():
		return nil
	}
	out := make([]string, 0, len(v.Elements()))
	for _, e := range v.Elements() {
		out = append(out, e.(types.String).ValueString())
	}
	sort.Strings(out)
	return out
}

func levelFromString(v types.String) any {
	switch {
	case v.IsUnknown():
		return levelUnknown
	case v.IsNull():
		return nil
	default:
		return v.ValueString()
	}
}

func levelFromInt64(v types.Int64) any {
	switch {
	case v.IsUnknown():
		return levelUnknown
	case v.IsNull():
		return nil
	default:
		return v.ValueInt64()
	}
}

// levelProjectPlan plans config against prior (nil to create) the way the framework does: the
// configuration, with prior values for unset Computed attributes (unknown on create); when that
// differs from prior every unset Computed attribute becomes unknown; then the attributes' string,
// int64 and set plan modifiers run.
func levelProjectPlan(t *testing.T, sch fwschema.Schema, prior, config map[string]any) map[string]any {
	t.Helper()
	ctx := context.Background()
	plan := map[string]any{}
	for name, a := range sch.Attributes {
		c, configured := config[name]
		switch {
		case configured:
			plan[name] = c
		case a.IsComputed() && prior == nil:
			plan[name] = levelUnknown
		case a.IsComputed():
			plan[name] = prior[name]
		default:
			plan[name] = nil
		}
	}
	if prior != nil && fmt.Sprint(levelSorted(plan)) != fmt.Sprint(levelSorted(prior)) {
		for name, a := range sch.Attributes {
			if _, configured := config[name]; !configured && a.IsComputed() {
				plan[name] = levelUnknown
			}
		}
	}
	for name, a := range sch.Attributes {
		var stateV any
		if prior != nil {
			stateV = prior[name]
		}
		switch at := a.(type) {
		case fwschema.StringAttribute:
			for _, m := range at.PlanModifiers {
				req := planmodifier.StringRequest{ConfigValue: levelFrameworkString(config[name]), StateValue: levelFrameworkString(stateV), PlanValue: levelFrameworkString(plan[name])}
				resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
				m.PlanModifyString(ctx, req, resp)
				plan[name] = levelFromString(resp.PlanValue)
			}
		case fwschema.Int64Attribute:
			for _, m := range at.PlanModifiers {
				req := planmodifier.Int64Request{ConfigValue: levelFrameworkInt64(config[name]), StateValue: levelFrameworkInt64(stateV), PlanValue: levelFrameworkInt64(plan[name])}
				resp := &planmodifier.Int64Response{PlanValue: req.PlanValue}
				m.PlanModifyInt64(ctx, req, resp)
				plan[name] = levelFromInt64(resp.PlanValue)
			}
		case fwschema.SetAttribute:
			for _, m := range at.PlanModifiers {
				req := planmodifier.SetRequest{ConfigValue: levelFrameworkSet(config[name]), StateValue: levelFrameworkSet(stateV), PlanValue: levelFrameworkSet(plan[name])}
				resp := &planmodifier.SetResponse{PlanValue: req.PlanValue}
				m.PlanModifySet(ctx, req, resp)
				plan[name] = levelFromSet(resp.PlanValue)
			}
		}
	}
	return plan
}

func levelSorted(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(out)
	return out
}

// levelProjectApply plans config against prior (nil to create) and calls the project's Create or
// Update with that plan, returning the state it saved and its diagnostics.
func levelProjectApply(t *testing.T, meta ConfiguredClient, prior, config map[string]any) (map[string]any, fwdiag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	r, sch, ty := levelProjectResource(meta)
	plan := levelProjectPlan(t, sch, prior, config)
	configRaw := levelTFObject(t, ty, config)
	planRaw := levelTFObject(t, ty, plan)

	var isresp fwresource.IdentitySchemaResponse
	r.IdentitySchema(ctx, fwresource.IdentitySchemaRequest{}, &isresp)
	idType := isresp.IdentitySchema.Type().TerraformType(ctx)
	identity := &tfsdk.ResourceIdentity{Schema: isresp.IdentitySchema, Raw: tftypes.NewValue(idType, nil)}

	var stateRaw tftypes.Value
	var diags fwdiag.Diagnostics
	if prior == nil {
		resp := &fwresource.CreateResponse{State: tfsdk.State{Schema: sch, Raw: tftypes.NewValue(ty, nil)}, Identity: identity}
		r.Create(ctx, fwresource.CreateRequest{
			Config: tfsdk.Config{Schema: sch, Raw: configRaw},
			Plan:   tfsdk.Plan{Schema: sch, Raw: planRaw},
		}, resp)
		stateRaw, diags = resp.State.Raw, resp.Diagnostics
	} else {
		resp := &fwresource.UpdateResponse{State: tfsdk.State{Schema: sch, Raw: planRaw}, Identity: identity}
		r.Update(ctx, fwresource.UpdateRequest{
			Config:   tfsdk.Config{Schema: sch, Raw: configRaw},
			Plan:     tfsdk.Plan{Schema: sch, Raw: planRaw},
			State:    tfsdk.State{Schema: sch, Raw: levelTFObject(t, ty, prior)},
			Identity: identity,
		}, resp)
		stateRaw, diags = resp.State.Raw, resp.Diagnostics
	}
	if stateRaw.IsNull() {
		return nil, diags
	}
	return levelTFMap(t, stateRaw), diags
}

// levelProjectRead refreshes prior with the project's Read.
func levelProjectRead(t *testing.T, meta ConfiguredClient, prior map[string]any) map[string]any {
	t.Helper()
	ctx := context.Background()
	r, sch, ty := levelProjectResource(meta)
	var isresp fwresource.IdentitySchemaResponse
	r.IdentitySchema(ctx, fwresource.IdentitySchemaRequest{}, &isresp)
	idType := isresp.IdentitySchema.Type().TerraformType(ctx)
	raw := levelTFObject(t, ty, prior)
	resp := &fwresource.ReadResponse{
		State:    tfsdk.State{Schema: sch, Raw: raw},
		Identity: &tfsdk.ResourceIdentity{Schema: isresp.IdentitySchema, Raw: tftypes.NewValue(idType, nil)},
	}
	r.Read(ctx, fwresource.ReadRequest{State: tfsdk.State{Schema: sch, Raw: raw}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	return levelTFMap(t, resp.State.Raw)
}

// levelNoUnknowns fails the test when state holds an unknown value, which Terraform refuses after
// apply ("Provider returned invalid result object after apply").
func levelNoUnknowns(t *testing.T, state map[string]any) {
	t.Helper()
	for k, v := range state {
		if v == levelUnknown {
			t.Errorf("state %s is unknown after apply", k)
		}
	}
}

// --- go-tfe request goldens (AC-04) ---

// TestLevelSettingsGoTFERequestsMatchGolden compares the go-tfe requests of the organization,
// project and workspace create and update with the goldens captured from the resources at 2238b26,
// before the native seam.
func TestLevelSettingsGoTFERequestsMatchGolden(t *testing.T) {
	t.Run("organization", func(t *testing.T) {
		api := &levelAPI{}
		meta := startLevelAPI(t, api)
		r := resourceTFEOrganization()
		// The native settings in the configuration change none of go-tfe's bytes.
		state, diags := levelSDKApply(t, r, meta, nil, map[string]any{
			"name": "acme", "email": "admin@example.com", "session_timeout_minutes": 20,
			"run_timeout": 3600, "tofu_run_image_id": "ri-1", "default_terraform_version": "1.9.0",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "organization_gotfe_create.golden", levelFormatWrites(levelWrites(api.take(), true)))

		_, diags = levelSDKApply(t, r, meta, state, map[string]any{
			"name": "acme", "email": "ops@example.com", "session_timeout_minutes": 30,
			"run_timeout": 7200, "tofu_run_image_id": "", "default_terraform_version": "",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "organization_gotfe_update.golden", levelFormatWrites(levelWrites(api.take(), true)))
	})

	t.Run("project", func(t *testing.T) {
		api := &levelAPI{}
		meta := startLevelAPI(t, api)
		state, diags := levelProjectApply(t, meta, nil, map[string]any{
			"name": "core", "organization": "acme", "description": "first",
			"run_timeout": 3600, "tofu_run_image_id": "ri-1", "tofu_version": "1.9.0",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "project_gotfe_create.golden", levelFormatWrites(levelWrites(api.take(), true)))

		_, diags = levelProjectApply(t, meta, state, map[string]any{
			"name": "core", "organization": "acme", "description": "second",
			"run_timeout": 7200, "tofu_run_image_id": "", "tofu_version": "",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "project_gotfe_update.golden", levelFormatWrites(levelWrites(api.take(), true)))
	})

	t.Run("workspace", func(t *testing.T) {
		api := &levelAPI{}
		meta := startLevelAPI(t, api)
		r := resourceTFEWorkspace()
		state, diags := levelSDKApply(t, r, meta, nil, map[string]any{
			"name": "network", "organization": "acme", "description": "first", "terraform_version": "1.9.0",
			"run_timeout": 3600, "run_image_id": "ri-1", "identity_binding_id": "ib-1",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "workspace_gotfe_create.golden", levelFormatWrites(levelWrites(api.take(), true)))

		_, diags = levelSDKApply(t, r, meta, state, map[string]any{
			"name": "network", "organization": "acme", "description": "second", "terraform_version": "1.10.0",
			"run_timeout": 0, "run_image_id": "", "identity_binding_id": "ib-2",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "workspace_gotfe_update.golden", levelFormatWrites(levelWrites(api.take(), true)))
	})
}

// --- acceptance fixtures ---

// levelAccPreCheck skips an acceptance test that creates fixtures in its body unless TF_ACC and
// the connection variables are set.
func levelAccPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("skipping: set TF_ACC to run this acceptance test")
	}
	testAccStackweaverPreCheck(t)
}

// levelAccOrganization creates an organization through the API, deleted at the end of the test,
// and returns its name. The test owns it, so it may change every setting.
func levelAccOrganization(t *testing.T) string {
	t.Helper()
	name := testAccName("lvl-org")
	return testAccCreate(t, "/organizations", "organizations",
		map[string]any{"name": name, "email": levelAccEmail}, nil, "/organizations/%s")
}

// levelAccEmail is the email of the organizations the tests create.
const levelAccEmail = "tf-acc@example.com"

// levelAccRunImage creates a run image of kind ("tofu" or "ansible") in org and returns its id.
func levelAccRunImage(t *testing.T, org, kind string) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+org+"/run-images", "run-images", map[string]any{
		"name": testAccName("image-" + kind), "kind": kind, "image": "ghcr.io/example/" + kind + ":1",
	}, nil, "/run-images/%s")
}

// levelAccAgentPool creates an agent pool in org and returns its id.
func levelAccAgentPool(t *testing.T, org string) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+org+"/agent-pools", "agent-pools",
		map[string]any{"name": testAccName("pool")}, nil, "/agent-pools/%s")
}

// levelAccBinding creates an identity binding on agent pool pool and returns its id.
func levelAccBinding(t *testing.T, pool string) string {
	t.Helper()
	return testAccCreate(t, "/agent-pools/"+pool+"/identity-bindings", "identity-bindings", map[string]any{
		"name": testAccName("binding"), "mechanism": "azure-workload-identity", "service-account": "sw-acc-level",
		"annotations": map[string]any{"azure.workload.identity/client-id": "11111111-1111-1111-1111-111111111111"},
	}, nil, "/identity-bindings/%s")
}

// levelAccStateID reads the id of resource name from the state.
func levelAccStateID(s *terraform.State, name string) (string, error) {
	rs, ok := s.RootModule().Resources[name]
	if !ok {
		return "", fmt.Errorf("resource %s not found in state", name)
	}
	return rs.Primary.ID, nil
}

// levelAccValue normalizes an attribute the API answered for comparison: JSON numbers are integers.
func levelAccValue(v any) string {
	if f, ok := v.(float64); ok {
		return fmt.Sprint(int64(f))
	}
	return fmt.Sprint(v)
}

// levelAccCheckAPI compares the attributes the API reads at pathOf(id) with want (nil for null),
// id being resource name's id in state.
func levelAccCheckAPI(t *testing.T, name string, pathOf func(id string) string, want map[string]any) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := levelAccStateID(s, name)
		if err != nil {
			return err
		}
		doc := testAccAPI(t, http.MethodGet, pathOf(id), nil)
		for k, v := range want {
			if got := levelAccValue(testAccAttribute(doc, k)); got != levelAccValue(v) {
				return fmt.Errorf("the API reads %s = %s, want %s", k, got, levelAccValue(v))
			}
		}
		return nil
	}
}

// levelAccNotTainted checks that resource name is in state and not tainted.
func levelAccNotTainted(name string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s is not in state", name)
		}
		if rs.Primary.Tainted {
			return fmt.Errorf("%s is tainted", name)
		}
		return nil
	}
}

// levelAccLiveMeta returns a provider meta for the live API authenticated with token, for tests
// that drive a resource's functions directly.
func levelAccLiveMeta(t *testing.T, token string) ConfiguredClient {
	t.Helper()
	host := strings.TrimSpace(os.Getenv("TFE_HOSTNAME"))
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: "https://" + host, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := stackweaver.NewClient(stackweaver.Config{BaseURL: "https://" + host, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Organization: testAccOrganization(), Stackweaver: sw}
}
