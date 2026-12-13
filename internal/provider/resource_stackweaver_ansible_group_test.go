// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestGroupParentRemovalRefused pins R-7 F-01: the API cannot detach a group from its parent in
// place, so removing an existing parent_id fails at plan with what to do instead; setting,
// keeping and changing a parent pass.
func TestGroupParentRemovalRefused(t *testing.T) {
	set, other, null := types.StringValue("grp-parent"), types.StringValue("grp-other"), types.StringNull()
	if msg := groupParentRemovalError(set, null); !strings.Contains(msg, "cannot detach") || !strings.Contains(msg, "-replace") {
		t.Errorf("removing a parent: %q, want the refusal with its alternatives", msg)
	}
	for _, c := range []struct {
		name        string
		state, plan types.String
	}{
		{"set", null, set}, {"kept", set, set}, {"changed", set, other}, {"never set", null, null},
		{"unknown plan", set, types.StringUnknown()},
	} {
		if msg := groupParentRemovalError(c.state, c.plan); msg != "" {
			t.Errorf("%s: %q, want no error", c.name, msg)
		}
	}
}

// TestAccStackweaverAnsibleGroup_parentRemovalRefused proves R-7 F-01 against a live API: removing
// an existing parent_id fails at plan, and the group stays under its parent on the server.
func TestAccStackweaverAnsibleGroup_parentRemovalRefused(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv := testAccName("grp-parent")
	config := func(parent string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_group" "parent" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "parent"
}

resource "stackweaver_ansible_group" "child" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "child"
  %[3]s
}
`, org, inv, parent)
	}
	withParent := config(`parent_id = stackweaver_ansible_group.parent.id`)
	stillUnderParent := func(s *terraform.State) error {
		child, parent := s.RootModule().Resources["stackweaver_ansible_group.child"], s.RootModule().Resources["stackweaver_ansible_group.parent"]
		if child == nil || parent == nil {
			return fmt.Errorf("groups not in state")
		}
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+child.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading the child group: status %d: %w", status, err)
		}
		if got := testAccRelationshipID(out, "parent"); got != parent.Primary.ID {
			return fmt.Errorf("child parent = %q, want %q", got, parent.Primary.ID)
		}
		return nil
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: withParent, Check: stillUnderParent},
			{Config: config(""), ExpectError: regexp.MustCompile(`cannot\s+detach\s+a\s+group\s+from\s+its\s+parent\s+in\s+place`)},
			{Config: withParent, PlanOnly: true},
			{Config: withParent, Check: stillUnderParent},
		},
	})
}
