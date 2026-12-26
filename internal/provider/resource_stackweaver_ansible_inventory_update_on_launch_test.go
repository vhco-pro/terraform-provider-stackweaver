// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestInventoryUpdateOnLaunchError pins the plan-time rule: only a vcs inventory turns update on launch
// on or has a cache timeout. Another type may name the values it always has, and an unknown value is
// not judged at plan.
func TestInventoryUpdateOnLaunchError(t *testing.T) {
	vcs, static := types.StringValue("vcs"), types.StringValue("static")
	on, off, unset := types.BoolValue(true), types.BoolValue(false), types.BoolNull()
	for _, tc := range []struct {
		name    string
		typ     types.String
		enabled types.Bool
		timeout types.Int64
		wantErr bool
	}{
		{"vcs with both", vcs, on, types.Int64Value(300), false},
		{"static with the flag", static, on, types.Int64Null(), true},
		{"static with a timeout", static, unset, types.Int64Value(300), true},
		{"static with false and 0", static, off, types.Int64Value(0), false},
		{"static with neither", static, unset, types.Int64Null(), false},
		{"unknown type", types.StringUnknown(), on, types.Int64Value(300), false},
		{"static with unknown values", static, types.BoolUnknown(), types.Int64Unknown(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := inventoryUpdateOnLaunchError(tc.typ, tc.enabled, tc.timeout) != ""; got != tc.wantErr {
				t.Errorf("refused = %v, want %v", got, tc.wantErr)
			}
		})
	}
}

const testAccInvLaunchAddr = "stackweaver_ansible_inventory.launch"

func testAccInvLaunchConfig(org, name, typ, arguments string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "launch" {
  organization = %[1]q
  name         = %[2]q
  type         = %[3]q
%[4]s
}
`, org, name, typ, arguments)
}

// testAccInvLaunchAPI checks the two attributes as the API holds them.
func testAccInvLaunchAPI(enabled bool, timeout float64) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[testAccInvLaunchAddr]
		if !ok {
			return fmt.Errorf("%s not in state", testAccInvLaunchAddr)
		}
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventories/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading inventory %s: status %d, error %w", rs.Primary.ID, status, err)
		}
		data, _ := out["data"].(map[string]any)
		attrs, _ := data["attributes"].(map[string]any)
		if attrs["update-on-launch"] != enabled || attrs["update-cache-timeout"] != timeout {
			return fmt.Errorf("the API holds update-on-launch %v and update-cache-timeout %v, want %v and %v",
				attrs["update-on-launch"], attrs["update-cache-timeout"], enabled, timeout)
		}
		return nil
	}
}

// TestAccStackweaverAnsibleInventory_updateOnLaunch proves both attributes on a VCS inventory: set and
// read back, kept through an import into fresh state, changed one at a time, reset when the arguments
// are removed, and refused at plan where they do not apply.
func TestAccStackweaverAnsibleInventory_updateOnLaunch(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org, name := testAccOrganization(), testAccName("inv-launch")
	both := func(timeout int) string {
		return testAccInvLaunchConfig(org, name, "vcs", fmt.Sprintf("  update_on_launch     = true\n  update_cache_timeout = %d", timeout))
	}
	state := func(enabled, timeout string) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(testAccInvLaunchAddr, "update_on_launch", enabled),
			resource.TestCheckResourceAttr(testAccInvLaunchAddr, "update_cache_timeout", timeout))
	}
	emptyPlan := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: both(300), Check: resource.ComposeAggregateTestCheckFunc(state("true", "300"), testAccInvLaunchAPI(true, 300))},
			{Config: both(300), ConfigPlanChecks: emptyPlan},
			{
				Config: both(300), ResourceName: testAccInvLaunchAddr, ImportState: true,
				ImportStateVerify: true,
				// The import by id reads the organization's name from the provider configuration.
				ImportStateVerifyIgnore: []string{"last_sync_at", "updated_at"},
			},
			{Config: both(600), Check: resource.ComposeAggregateTestCheckFunc(state("true", "600"), testAccInvLaunchAPI(true, 600))},
			// The refusals stand before the last step, whose configuration the destroy uses.
			{
				Config:      testAccInvLaunchConfig(org, name, "static", "  update_on_launch = true"),
				PlanOnly:    true,
				ExpectError: regexpWS("update-on-launch and update-cache-timeout apply only to VCS inventories"),
			},
			{
				Config:      testAccInvLaunchConfig(org, name, "vcs", "  update_cache_timeout = -1"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`must be between 0 and 2147483647`),
			},
			{
				// Removing the arguments resets both.
				Config: testAccInvLaunchConfig(org, name, "vcs", ""),
				Check:  resource.ComposeAggregateTestCheckFunc(state("false", "0"), testAccInvLaunchAPI(false, 0)),
			},
		},
	})
}

// afterPlan is a plan check that runs do once Terraform has planned, before it applies.
type afterPlan func()

func (do afterPlan) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	do()
}

// TestAccStackweaverAnsibleInventory_updateOnLaunchTimeoutOnly proves that a change of the timeout alone
// sends only the timeout: a flag another client turned off between the plan and the apply stays off, and
// the next plan shows it.
func TestAccStackweaverAnsibleInventory_updateOnLaunchTimeoutOnly(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org, name := testAccOrganization(), testAccName("inv-launch-one")
	config := func(timeout int) string {
		return testAccInvLaunchConfig(org, name, "vcs", fmt.Sprintf("  update_on_launch     = true\n  update_cache_timeout = %d", timeout))
	}
	var id string
	var once sync.Once
	turnOff := afterPlan(func() {
		once.Do(func() {
			testAccAPI(t, http.MethodPatch, "/ansible/inventories/"+id, map[string]any{"data": map[string]any{
				"type": "ansible-inventories", "id": id, "attributes": map[string]any{"update-on-launch": false},
			}})
		})
	})
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(300),
				Check: resource.ComposeAggregateTestCheckFunc(testAccInvLaunchAPI(true, 300), func(s *terraform.State) error {
					id = s.RootModule().Resources[testAccInvLaunchAddr].Primary.ID
					return nil
				}),
			},
			{
				Config:             config(600),
				ConfigPlanChecks:   resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{turnOff}},
				Check:              testAccInvLaunchAPI(false, 600),
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestInventoryUpdateOnLaunchIgnored pins that an API without the setting fails the apply that sets it,
// and only that one.
func TestInventoryUpdateOnLaunchIgnored(t *testing.T) {
	on, zero := true, int64(0)
	reported := &stackweaver.AnsibleInventory{UpdateOnLaunch: &on, UpdateCacheTimeout: &zero}
	older := &stackweaver.AnsibleInventory{}
	set := modelStackweaverAnsibleInventory{UpdateOnLaunch: types.BoolValue(true), UpdateCacheTimeout: types.Int64Value(0)}
	unset := modelStackweaverAnsibleInventory{UpdateOnLaunch: types.BoolValue(false), UpdateCacheTimeout: types.Int64Value(0)}
	for _, tc := range []struct {
		name string
		plan modelStackweaverAnsibleInventory
		inv  *stackweaver.AnsibleInventory
		want bool
	}{
		{"set and reported", set, reported, false},
		{"set and not reported", set, older, true},
		{"left out and not reported", unset, older, false},
	} {
		if got := inventoryUpdateOnLaunchIgnored(tc.plan, tc.inv).HasError(); got != tc.want {
			t.Errorf("%s: error = %v, want %v", tc.name, got, tc.want)
		}
	}
}
