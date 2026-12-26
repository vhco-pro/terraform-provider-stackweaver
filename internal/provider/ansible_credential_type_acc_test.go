// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testAccDestroyed checks through the API that every resource of a type is gone.
func testAccDestroyed(resourceType, path string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != resourceType {
				continue
			}
			_, status, err := testAccAPIRaw("GET", path+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
			if err != nil {
				return err
			}
			if status != 404 {
				return fmt.Errorf("%s answers %d after the destroy, want 404", name, status)
			}
		}
		return nil
	}
}

// TestAccStackweaverAnsibleCredentialType_basic creates, changes, imports and destroys a credential type
// whose documents are written as AWX shows them, and reads it by name. It needs a Stackweaver version with
// custom credential types.
func TestAccStackweaverAnsibleCredentialType_basic(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr, data = "stackweaver_ansible_credential_type.t", "data.stackweaver_ansible_credential_type.t"
	name := testAccName("type")
	config := func(name, arguments string) string {
		return fmt.Sprintf(`
resource "stackweaver_ansible_credential_type" "t" {
  organization = %q
  name         = %q
  %s
}

data "stackweaver_ansible_credential_type" "t" {
  organization = stackweaver_ansible_credential_type.t.organization
  name         = stackweaver_ansible_credential_type.t.name
}
`, testAccOrganization(), name, arguments)
	}
	const inputs = `inputs = jsonencode({
    required = ["token"]
    fields   = [{ label = "API token", id = "token", type = "string", secret = true }]
  })
`
	noop := resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy:             testAccDestroyed("stackweaver_ansible_credential_type", "/ansible/credential-types/"),
		Steps: []resource.TestStep{
			{
				Config:           config(name, inputs+`injectors = "{\"env\": {\"SERVICE_TOKEN\": \"{{ token }}\"}}"`),
				ConfigPlanChecks: noop,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(addr, "id"),
					resource.TestCheckResourceAttr(addr, "description", ""),
					resource.TestCheckResourceAttrPair(data, "id", addr, "id"),
					resource.TestCheckResourceAttr(data, "credential_count", "0"),
					resource.TestMatchResourceAttr(data, "injectors", regexp.MustCompile("SERVICE_TOKEN")),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: func(s *terraform.State) (string, error) {
				return testAccOrganization() + "/" + s.RootModule().Resources[addr].Primary.ID, nil
			}, ImportStateVerifyIgnore: []string{"injectors"}},
			{
				Config:      config(name+"-2", `inputs = jsonencode({ fields = [{ id = "a", label = "A", secret = true, default = "x" }] })`),
				ExpectError: regexp.MustCompile(`(?s)secret\s+field\s+has\s+no\s+default`),
			},
			{Config: config(name+"-2", `inputs = "[]"`), ExpectError: regexp.MustCompile("JSON object")},
			{
				Config:           config(name+"-2", inputs+`description = "changed"`),
				ConfigPlanChecks: noop,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", name+"-2"),
					resource.TestCheckResourceAttr(addr, "description", "changed"),
					resource.TestCheckResourceAttr(addr, "injectors", "{}"),
				),
			},
		},
	})
}
