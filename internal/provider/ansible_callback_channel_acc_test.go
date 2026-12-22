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
			Config:           testAccRemovedArgumentsConfig(name, map[string]string{"job_template": arguments}),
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

// TestAccStackweaverAnsibleNotificationTemplate_replacementUnknownSecret replaces a channel whose secret
// Terraform does not know and ignores. Terraform plans the new channel from the configuration, not from
// what it ignored, so the marker in state does not become the new channel's secret.
func TestAccStackweaverAnsibleNotificationTemplate_replacementUnknownSecret(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("unknown-secret")
	addr := "stackweaver_ansible_notification_template.t"
	config := func(typ, trigger string) string {
		return fmt.Sprintf(`
resource "terraform_data" "trigger" {
  input = %[3]q
}
resource "stackweaver_ansible_notification_template" "t" {
  name   = %[1]q
  type   = %[2]q
  config = jsonencode({ url = "https://hooks.example.com/a" })
  lifecycle {
    ignore_changes       = [secret]
    replace_triggered_by = [terraform_data.trigger]
  }
}
`, name, typ, trigger)
	}
	var id string
	setSecret := func() {
		testAccAPI(t, "PATCH", "/ansible/notification-templates/"+id, map[string]any{"data": map[string]any{
			"type": "ansible-notification-templates", "attributes": map[string]any{"secret": "set-elsewhere"},
		}})
	}
	// check records the channel's id and compares its secret flag and the secret in state.
	check := func(replaced, hasSecret bool) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			channel := s.RootModule().Resources[addr].Primary
			if id != "" && (channel.ID != id) != replaced {
				return fmt.Errorf("channel %s after %s, want it replaced %t", channel.ID, id, replaced)
			}
			id = channel.ID
			if marked := channel.Attributes["secret"] == notificationSecretUnknown; marked != hasSecret {
				return fmt.Errorf("secret marker in state = %t, want %t", marked, hasSecret)
			}
			doc := testAccAPI(t, "GET", "/organizations/"+testAccOrganization()+"/ansible/notification-templates", nil)
			list, _ := doc["data"].([]any)
			for _, item := range list {
				o, _ := item.(map[string]any)
				if attrs, _ := o["attributes"].(map[string]any); o["id"] == id {
					if attrs["has-secret"] != hasSecret {
						return fmt.Errorf("has-secret = %v, want %t", attrs["has-secret"], hasSecret)
					}
					return nil
				}
			}
			return fmt.Errorf("channel %s is not listed", id)
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config("webhook", "a"), Check: check(false, false)},
			{PreConfig: setSecret, RefreshState: true},
			{Config: config("webhook", "a"), Check: check(false, true)},
			{Config: config("teams", "a"), Check: check(true, false)},
			{PreConfig: setSecret, RefreshState: true},
			{Config: config("teams", "b"), Check: check(true, false)},
		},
	})
}
