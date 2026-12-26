// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// TestCredentialVaultIDNeedsAVaultCredential refuses a vault ID on every other type before a plan, and
// waits for the values that are not known yet.
func TestCredentialVaultIDNeedsAVaultCredential(t *testing.T) {
	unknown := updateUnknown{}
	for name, tc := range map[string]struct {
		typ, vaultID any
		refused      bool
	}{
		"vault":                {"vault", "prod", false},
		"vault without one":    {"vault", nil, false},
		"ssh":                  {"ssh", "prod", true},
		"machine-ssh":          {"machine-ssh", "prod", true},
		"aws":                  {"aws", "prod", true},
		"ssh without one":      {"ssh", nil, false},
		"type known later":     {unknown, "prod", false},
		"vault ID known later": {"ssh", unknown, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := credentialScopeSchema(t)
			resp := &fwresource.ValidateConfigResponse{}
			(&resourceStackweaverAnsibleCredential{}).ValidateConfig(t.Context(), fwresource.ValidateConfigRequest{Config: tfsdk.Config{
				Schema: s, Raw: updateValue(t, s, map[string]any{"organization": "acme", "name": "n", "credential_type": tc.typ, "vault_id": tc.vaultID}),
			}}, resp)
			if resp.Diagnostics.HasError() != tc.refused {
				t.Fatalf("validation = %v, want it refused %t", resp.Diagnostics, tc.refused)
			}
		})
	}
}

// A vault ID that Stackweaver refuses is refused before a plan.
func TestCredentialVaultIDValidation(t *testing.T) {
	s := credentialScopeSchema(t)
	for value, refused := range map[string]bool{
		"prod": false, "a": false, "-a,b/c d": false, "~!": false, strings.Repeat("a", 100): false,
		"": true, strings.Repeat("a", 101): true, "a@b": true, "a;b": true, "a\tb": true, "a\x7f": true, "pr\u00f6d": true, " prod": true, "prod ": true, " ": true,
	} {
		if diags := validateString(t, s, "vault_id", types.StringValue(value)); diags.HasError() != refused {
			t.Errorf("%q: %v, want it refused %t", value, diags, refused)
		}
	}
}

// A changed vault ID makes a new credential, so the first plan call must not hold it to the scope of the
// old one, as it does for an update.
func TestCredentialVaultIDReplacementPlansTheScopeAnew(t *testing.T) {
	s := credentialScopeSchema(t)
	raw := func(vaultID string, wide any) tfsdk.State {
		return tfsdk.State{Schema: s, Raw: updateValue(t, s, map[string]any{
			"organization": "acme", "name": "n", "credential_type": "vault", "vault_id": vaultID, "organization_wide": wide,
		})}
	}
	for vaultID, wantUnknown := range map[string]bool{"prod": false, "stage": true} {
		config := raw(vaultID, nil)
		planned := raw(vaultID, true)
		resp := &fwresource.ModifyPlanResponse{Plan: tfsdk.Plan(planned)}
		(&resourceStackweaverAnsibleCredential{}).ModifyPlan(t.Context(),
			fwresource.ModifyPlanRequest{Config: tfsdk.Config(config), Plan: tfsdk.Plan(planned), State: raw("prod", true)}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		var wide types.Bool
		if diags := resp.Plan.GetAttribute(t.Context(), path.Root("organization_wide"), &wide); diags.HasError() {
			t.Fatal(diags)
		}
		if wide.IsUnknown() != wantUnknown {
			t.Errorf("vault ID prod to %s planned organization_wide = %s, want it unknown %t", vaultID, wide, wantUnknown)
		}
	}
}

// TestAccStackweaverAnsibleCredential_vaultID creates a vault credential with a vault ID, reads it back
// after a refresh and an import, and replaces the credential when the vault ID changes or goes. It needs a
// Stackweaver version whose credentials have a vault ID.
func TestAccStackweaverAnsibleCredential_vaultID(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr = "stackweaver_ansible_credential.v"
	name := testAccName("vault-id")
	config := func(typ, arguments string) string {
		return fmt.Sprintf(`
resource "stackweaver_ansible_credential" "v" {
  organization    = %q
  name            = %q
  credential_type = %q
  %s
}
`, testAccOrganization(), name, typ, arguments)
	}
	const password = "\n  vault_password = \"tf-acc-not-a-secret\""
	// step applies a vault credential, expects action, and wants the API to hold vaultID.
	step := func(arguments string, action plancheck.ResourceActionType, vaultID string) resource.TestStep {
		var inState knownvalue.Check = knownvalue.Null()
		if vaultID != "" {
			inState = knownvalue.StringExact(vaultID)
		}
		return resource.TestStep{
			Config:            config("vault", arguments+password),
			ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, action)}},
			ConfigStateChecks: []statecheck.StateCheck{statecheck.ExpectKnownValue(addr, tfjsonpath.New("vault_id"), inState)},
			Check: func(s *terraform.State) error {
				doc := testAccAPI(t, "GET", "/ansible/credentials/"+s.RootModule().Resources[addr].Primary.ID, nil)
				data, _ := doc["data"].(map[string]any)
				attributes, _ := data["attributes"].(map[string]any)
				if attributes["vault-id"] != vaultID {
					return fmt.Errorf("the API holds vault-id %v, want %q", attributes["vault-id"], vaultID)
				}
				return nil
			},
		}
	}
	const prod, stage = `vault_id = "prod"`, `vault_id = "stage"`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config("ssh", prod), PlanOnly: true, ExpectError: regexp.MustCompile(`vault_id applies only to a credential of type vault`)},
			{Config: config("vault", `vault_id = ""`), PlanOnly: true, ExpectError: regexp.MustCompile("vault_id")},
			{Config: config("vault", `vault_id = "a;b"`), PlanOnly: true, ExpectError: regexp.MustCompile("semicolon")},
			step(prod, plancheck.ResourceActionCreate, "prod"),
			{RefreshState: true, Check: resource.TestCheckResourceAttr(addr, "vault_id", "prod")},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateIdFunc:       testAccImportOrgID(addr),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"vault_password"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 || states[0].Attributes["vault_id"] != "prod" {
						return fmt.Errorf("imported %v, want one credential with vault_id prod", states)
					}
					return nil
				},
			},
			step(prod, plancheck.ResourceActionNoop, "prod"),
			step(prod+"\n  description = \"changed\"", plancheck.ResourceActionUpdate, "prod"),
			step(stage, plancheck.ResourceActionReplace, "stage"),
			step("", plancheck.ResourceActionReplace, ""),
			step("", plancheck.ResourceActionNoop, ""),
		},
	})
}
