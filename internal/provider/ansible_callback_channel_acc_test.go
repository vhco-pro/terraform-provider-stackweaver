// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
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
	step := func(arguments string, check func(key string) error) resource.TestStep {
		return resource.TestStep{
			Config: testAccRemovedArgumentsConfig(name, map[string]string{"job_template": arguments}),
			Check: func(s *terraform.State) error {
				return check(s.RootModule().Resources["stackweaver_ansible_job_template.t"].Primary.Attributes["host_config_key"])
			},
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			step(`allow_callbacks = true`, func(key string) error {
				if keys["first"] = key; key == "" {
					return fmt.Errorf("no key after callbacks were turned on")
				}
				return nil
			}),
			step("allow_callbacks = true\n  description = \"edited\"", func(key string) error {
				if key != keys["first"] {
					return fmt.Errorf("an unrelated edit changed the key")
				}
				return nil
			}),
			step(`allow_callbacks = false`, func(key string) error {
				if key != "" {
					return fmt.Errorf("a key remains after callbacks were turned off")
				}
				return nil
			}),
			step(`allow_callbacks = true`, func(key string) error {
				if key == "" || key == keys["first"] {
					return fmt.Errorf("callbacks turned on again have no new key")
				}
				return nil
			}),
		},
	})
}

// TestAccStackweaverAnsibleNotificationTemplate_changedDestination changes a channel's address while its
// secret stays the same: the update carries the secret, which Stackweaver asks for then.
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
