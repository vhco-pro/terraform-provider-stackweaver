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

// TestInventoryCredentialIgnored pins that an API without the relationship fails the apply that names a
// credential, and only that one.
func TestInventoryCredentialIgnored(t *testing.T) {
	set, unset := modelStackweaverAnsibleInventory{CredentialID: types.StringValue("cred1")}, modelStackweaverAnsibleInventory{}
	for _, tc := range []struct {
		name     string
		plan     modelStackweaverAnsibleInventory
		reported bool
		want     bool
	}{
		{"set and reported", set, true, false},
		{"set and not reported", set, false, true},
		{"left out and not reported", unset, false, false},
	} {
		if got := inventoryCredentialIgnored(tc.plan, &stackweaver.AnsibleInventory{CredentialReported: tc.reported}).HasError(); got != tc.want {
			t.Errorf("%s: error = %v, want %v", tc.name, got, tc.want)
		}
	}
}

const testAccInvCredentialAddr = "stackweaver_ansible_inventory.credential"

// testAccInvCredentialConfig is two AWS credentials and an inventory of type typ with arguments.
func testAccInvCredentialConfig(name, typ, arguments string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_credential" "reader" {
  count                 = 2
  organization          = %[1]q
  name                  = "%[2]s-${count.index}"
  credential_type       = "aws"
  aws_access_key_id     = "tf-acc-not-a-key"
  aws_secret_access_key = "tf-acc-not-a-secret"
}

resource "stackweaver_ansible_inventory" "credential" {
  organization = %[1]q
  name         = %[2]q
  type         = %[3]q
  %[4]s
}
`, testAccOrganization(), name, typ, arguments)
}

// testAccInvCredentialStored checks the credential the API holds for the inventory: the one of the
// configuration's credential at index, or none for a negative index.
func testAccInvCredentialStored(index int) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		var want any
		if index >= 0 {
			want = s.RootModule().Resources[fmt.Sprintf("stackweaver_ansible_credential.reader.%d", index)].Primary.ID
		}
		id := s.RootModule().Resources[testAccInvCredentialAddr].Primary.ID
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/inventories/"+id, nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading inventory %s: status %d, error %w", id, status, err)
		}
		data, _ := out["data"].(map[string]any)
		relationships, _ := data["relationships"].(map[string]any)
		credential, ok := relationships["credential"].(map[string]any)
		if !ok {
			return fmt.Errorf("the API reports no credential relationship: %v", relationships)
		}
		linkage, _ := credential["data"].(map[string]any)
		if got := linkage["id"]; got != want {
			return fmt.Errorf("the API holds the credential %v, want %v", got, want)
		}
		return nil
	}
}

// TestAccStackweaverAnsibleInventory_credential proves credential_id on a VCS inventory: set and read
// back, kept through an import into fresh state, replaced and removed, each confirmed by a read of the
// API, and refused at plan beside an identity binding and on another type.
func TestAccStackweaverAnsibleInventory_credential(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("inv-credential")
	with := func(index int) string {
		return testAccInvCredentialConfig(name, "vcs", fmt.Sprintf("credential_id = stackweaver_ansible_credential.reader[%d].id", index))
	}
	inState := func(index int) resource.TestCheckFunc {
		return resource.TestCheckResourceAttrPair(testAccInvCredentialAddr, "credential_id", fmt.Sprintf("stackweaver_ansible_credential.reader.%d", index), "id")
	}
	emptyPlan := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
	const someID = "3f0f6f0e-7f0b-4c53-9a55-0d9d5b6d3c11"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: with(0), Check: resource.ComposeAggregateTestCheckFunc(inState(0), testAccInvCredentialStored(0))},
			{Config: with(0), ConfigPlanChecks: emptyPlan},
			{
				Config: with(0), ResourceName: testAccInvCredentialAddr, ImportState: true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"last_sync_at", "updated_at"},
			},
			{Config: with(1), Check: resource.ComposeAggregateTestCheckFunc(inState(1), testAccInvCredentialStored(1))},
			// The refusals stand before the last step, whose configuration the destroy uses.
			{
				Config:      testAccInvCredentialConfig(name, "vcs", fmt.Sprintf("credential_id = %[1]q\n  identity_binding_id = %[1]q", someID)),
				PlanOnly:    true,
				ExpectError: regexpWS(`Attribute "identity_binding_id" cannot be specified when "credential_id" is specified`),
			},
			{
				Config:      testAccInvCredentialConfig(name, "static", fmt.Sprintf("credential_id = %q", someID)),
				PlanOnly:    true,
				ExpectError: regexpWS("Only an inventory of type vcs has a credential"),
			},
			{
				Config: testAccInvCredentialConfig(name, "vcs", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(testAccInvCredentialAddr, "credential_id"), testAccInvCredentialStored(-1)),
			},
			{Config: testAccInvCredentialConfig(name, "vcs", ""), ConfigPlanChecks: emptyPlan},
		},
	})
}

// TestAccStackweaverAnsibleInventory_credentialRepository proves that Stackweaver approves a credential for
// a repository it can read: an inventory with a VCS connection is created with one, keeps it when its
// repository changes to one that cannot be read, because that apply fails, and drops it for such a
// repository in the same apply that removes the argument.
func TestAccStackweaverAnsibleInventory_credentialRepository(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	name := testAccName("inv-cred-repo")
	config := func(repository, credential string) string {
		return testAccInvCredentialConfig(name, "vcs", fmt.Sprintf(`vcs_connection_id = %q
  vcs_repository    = %q
  vcs_branch        = "main"
  inventory_path    = "inventory/production.aws_ec2.yml"
  %s`, vcs[0], repository, credential))
	}
	const with = "credential_id = stackweaver_ansible_credential.reader[0].id"
	missing := vcs[1] + "-does-not-exist"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config(vcs[1], with), Check: testAccInvCredentialStored(0)},
			{Config: config(missing, with), ExpectError: regexpWS("could not be read from its VCS provider")},
			{
				Config: config(vcs[1], with), Check: testAccInvCredentialStored(0),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config: config(missing, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInvCredentialStored(-1), resource.TestCheckResourceAttr(testAccInvCredentialAddr, "vcs_repository", missing)),
			},
		},
	})
}
