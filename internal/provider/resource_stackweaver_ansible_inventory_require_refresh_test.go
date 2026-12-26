// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestInventoryRequireRefreshIgnored pins that an API without the setting fails the apply that turns it
// on, and only that one.
func TestInventoryRequireRefreshIgnored(t *testing.T) {
	on := true
	for _, tc := range []struct {
		name string
		plan bool
		inv  *stackweaver.AnsibleInventory
		want bool
	}{
		{"set and reported", true, &stackweaver.AnsibleInventory{RequireRefresh: &on}, false},
		{"set and not reported", true, &stackweaver.AnsibleInventory{}, true},
		{"left out and not reported", false, &stackweaver.AnsibleInventory{}, false},
	} {
		plan := modelStackweaverAnsibleInventory{RequireRefresh: types.BoolValue(tc.plan)}
		if got := inventoryRequireRefreshIgnored(plan, tc.inv).HasError(); got != tc.want {
			t.Errorf("%s: error = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// testAccInvRequireRefreshAPI checks the setting as the API holds it.
func testAccInvRequireRefreshAPI(want bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[testAccInvLaunchAddr]
		if !ok {
			return fmt.Errorf("%s not in state", testAccInvLaunchAddr)
		}
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventories/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading inventory %s: status %d, error %w", rs.Primary.ID, status, err)
		}
		if got := testAccAttribute(out, "require-refresh"); got != want {
			return fmt.Errorf("the API holds require-refresh %v, want %v", got, want)
		}
		return nil
	}
}

// TestAccStackweaverAnsibleInventory_requireRefresh proves the setting on a static inventory: turned on
// and off with an explicit false, kept through an import into fresh state, and reset when the argument
// is removed, each confirmed by a read of the API.
func TestAccStackweaverAnsibleInventory_requireRefresh(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org, name := testAccOrganization(), testAccName("inv-require")
	with := func(arguments string) string { return testAccInvLaunchConfig(org, name, "static", arguments) }
	check := func(want bool) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(testAccInvLaunchAddr, "require_refresh", fmt.Sprint(want)), testAccInvRequireRefreshAPI(want))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: with("  require_refresh = true"), Check: check(true)},
			{Config: with("  require_refresh = true"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: with("  require_refresh = true"), ResourceName: testAccInvLaunchAddr, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"last_sync_at", "updated_at"},
			},
			{Config: with("  require_refresh = false"), Check: check(false)},
			{Config: with("  require_refresh = true"), Check: check(true)},
			{Config: with(""), Check: check(false)},
		},
	})
}
