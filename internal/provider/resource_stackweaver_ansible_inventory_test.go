// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// TestInventoryIdentityConfigError pins D3's plan-time rule: identity_binding_id is accepted only
// on a vcs inventory; a null type is static; an unknown type or binding is not judged at plan.
func TestInventoryIdentityConfigError(t *testing.T) {
	cases := []struct {
		name    string
		typ     types.String
		binding types.String
		wantErr bool
	}{
		{"vcs with binding", types.StringValue("vcs"), types.StringValue("b1"), false},
		{"static with binding", types.StringValue("static"), types.StringValue("b1"), true},
		{"default type with binding", types.StringNull(), types.StringValue("b1"), true},
		{"dynamic with binding", types.StringValue("dynamic"), types.StringValue("b1"), true},
		{"static without binding", types.StringValue("static"), types.StringNull(), false},
		{"unknown type", types.StringUnknown(), types.StringValue("b1"), false},
		{"unknown binding", types.StringValue("static"), types.StringUnknown(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inventoryIdentityConfigError(tc.typ, tc.binding) != ""; got != tc.wantErr {
				t.Errorf("error = %v, want %v", got, tc.wantErr)
			}
		})
	}
}

// TestInventoryIdentityForUpdate pins D3's update rule: send the value on a vcs inventory, JSON
// null when the configuration removed a value the state holds, and nothing for other types.
// TestInventoryIdentityRuleSentence pins R-8 F-08: the refusal opens with the API's exact sentence
// and names the Terraform argument separately.
func TestInventoryIdentityRuleSentence(t *testing.T) {
	const api = "identity-binding-id is set only on an inventory of type vcs; every file sync, of any inventory type, inherits the binding of its project or organization"
	msg := inventoryIdentityConfigError(types.StringValue("static"), types.StringValue("b1"))
	if !strings.HasPrefix(msg, api) {
		t.Errorf("refusal %q does not open with the API's sentence", msg)
	}
	if !strings.Contains(strings.TrimPrefix(msg, api), "identity_binding_id") {
		t.Errorf("refusal %q does not name the Terraform argument", msg)
	}
}

func TestInventoryIdentityForUpdate(t *testing.T) {
	cases := []struct {
		name        string
		typ         string
		plan, state types.String
		wantValue   *string
		wantClear   bool
	}{
		{"vcs set", "vcs", types.StringValue("b2"), types.StringValue("b1"), strPtr("b2"), false},
		{"vcs removed", "vcs", types.StringNull(), types.StringValue("b1"), nil, true},
		{"vcs stays unset", "vcs", types.StringNull(), types.StringNull(), nil, false},
		{"static", "static", types.StringNull(), types.StringNull(), nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value, clearIt := inventoryIdentityForUpdate(tc.typ, tc.plan, tc.state)
			if clearIt != tc.wantClear {
				t.Errorf("clear = %v, want %v", clearIt, tc.wantClear)
			}
			if (value == nil) != (tc.wantValue == nil) || (value != nil && *value != *tc.wantValue) {
				t.Errorf("value = %v, want %v", value, tc.wantValue)
			}
		})
	}
}

func testAccInventoryIdentityConfig(org, typ, binding string) string {
	extra := ""
	if binding != "" {
		extra = fmt.Sprintf("  identity_binding_id = %q\n", binding)
	}
	return fmt.Sprintf(`
resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = "tf-acc-inv-identity-%[2]s"
  type         = %[2]q
%[3]s}
`, org, typ, extra)
}

// TestAccStackweaverAnsibleInventory_identityBinding proves AC-03: a VCS inventory (no connection
// needed) sets, changes and clears identity_binding_id; a static inventory with it fails at plan;
// a static inventory without it applies.
func TestAccStackweaverAnsibleInventory_identityBinding(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	_, _, bindings := testAccRunSettingsFixtures(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_inventory.inv"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccInventoryIdentityConfig(org, "vcs", bindings[0]),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.StringExact(bindings[0])),
				},
			},
			{
				Config: testAccInventoryIdentityConfig(org, "vcs", bindings[1]),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.StringExact(bindings[1])),
				},
			},
			{
				Config: testAccInventoryIdentityConfig(org, "vcs", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.Null()),
				},
			},
			{
				Config: testAccInventoryIdentityConfig(org, "vcs", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config:      testAccInventoryIdentityConfig(org, "static", bindings[0]),
				ExpectError: regexp.MustCompile(`identity-binding-id\s+is\s+set\s+only\s+on\s+an\s+inventory\s+of\s+type\s+vcs`),
			},
			{
				Config: testAccInventoryIdentityConfig(org, "static", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("identity_binding_id"), knownvalue.Null()),
				},
			},
		},
	})
}
