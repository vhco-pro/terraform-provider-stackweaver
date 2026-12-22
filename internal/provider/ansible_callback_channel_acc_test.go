// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// TestAccStackweaverAnsibleJobTemplate_callbackKey turns callbacks on, off and on again: every apply ends
// with the key Stackweaver then holds, and an unrelated edit keeps it. A Stackweaver version that keeps the
// key when callbacks are turned off fails the last two steps.
func TestAccStackweaverAnsibleJobTemplate_callbackKey(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("callback")
	keys := map[string]string{}
	addr := "stackweaver_ansible_job_template.t"
	step := func(arguments string, planned plancheck.PlanCheck, check func(key string) error) resource.TestStep {
		return resource.TestStep{
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{planned}},
			Config: testAccRemovedArgumentsConfig(name, map[string]string{"job_template": arguments}),
			Check: func(s *terraform.State) error {
				return check(s.RootModule().Resources[addr].Primary.Attributes["host_config_key"])
			},
		}
	}
	unknown := plancheck.ExpectUnknownValue(addr, tfjsonpath.New("host_config_key"))
	known := plancheck.ExpectKnownValue(addr, tfjsonpath.New("host_config_key"), knownvalue.NotNull())
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			step(`allow_callbacks = true`, unknown, func(key string) error {
				if keys["first"] = key; key == "" {
					return fmt.Errorf("no key after callbacks were turned on")
				}
				return nil
			}),
			step("allow_callbacks = true\n  description = \"edited\"", known, func(key string) error {
				if key != keys["first"] {
					return fmt.Errorf("an unrelated edit changed the key")
				}
				return nil
			}),
			step(`allow_callbacks = false`, unknown, func(key string) error {
				if key != "" {
					return fmt.Errorf("a key remains after callbacks were turned off")
				}
				return nil
			}),
			step(`allow_callbacks = true`, unknown, func(key string) error {
				if key == "" || key == keys["first"] {
					return fmt.Errorf("callbacks turned on again have no new key")
				}
				return nil
			}),
		},
	})
}

// TestAccStackweaverAnsibleNotificationTemplate_changedDestination changes a channel's address while its
// secret stays the same: Stackweaver asks for the secret, and the update then carries it.
func TestAccStackweaverAnsibleNotificationTemplate_changedDestination(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("destination")
	config := func(url string) string {
		return fmt.Sprintf(`
resource "stackweaver_ansible_notification_template" "t" {
  name   = %q
  type   = "webhook"
  config = jsonencode({ url = %q })
  secret = "tf-acc-not-a-secret"
}
`, name, url)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config("https://hooks.example.com/a")},
			{Config: config("https://hooks.example.com/b")},
		},
	})
}
