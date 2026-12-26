// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccStackweaverAnsibleInventory_emptyConnection sets vcs_connection_id to "" on an inventory that has a
// connection: a static one loses it, and the plan of a VCS one fails. The connection is a fixture whose
// token nothing uses.
func TestAccStackweaverAnsibleInventory_emptyConnection(t *testing.T) {
	org, name := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0], testAccName("detach")
	connection := testAccCreate(t, "/organizations/"+org+"/vcs-connections", "vcs-connections", map[string]any{
		"provider": "github", "access_token": "unused", "account_name": name, "account_type": "user",
	}, nil, "/vcs-connections/%s")
	const addr = "stackweaver_ansible_inventory.i"
	config := func(typ, id string) string {
		return fmt.Sprintf(`
resource "stackweaver_ansible_inventory" "i" {
  organization      = %q
  name              = %q
  type              = %q
  vcs_connection_id = %q
}
`, org, name, typ, id)
	}
	stored := func(want string) tfresource.TestCheckFunc {
		return tfresource.ComposeAggregateTestCheckFunc(
			tfresource.TestCheckResourceAttr(addr, "vcs_connection_id", want),
			func(s *terraform.State) error {
				doc := testAccAPI(t, http.MethodGet, "/ansible/inventories/"+s.RootModule().Resources[addr].Primary.ID, nil)
				if got := testAccRelationshipID(doc, "vcs-connection"); got != want {
					return fmt.Errorf("the API reads connection %q, want %q", got, want)
				}
				return nil
			},
		)
	}
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{Config: config("static", connection), Check: stored(connection)},
			{Config: config("static", ""), Check: stored("")},
			{Config: config("vcs", connection), Check: stored(connection)},
			{Config: config("vcs", ""), PlanOnly: true, ExpectError: regexp.MustCompile("cannot detach the connection")},
			// The refusal changed nothing.
			{Config: config("vcs", connection), PlanOnly: true},
		},
	})
}
