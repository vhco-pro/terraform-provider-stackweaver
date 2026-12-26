// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// TestAccStackweaverAnsibleCredential_custom creates a credential of a custom type, changes its values,
// replaces one secret and clears another by raising the version, imports it and destroys it with its type.
// After every step the state file on disk is searched for the secret values. It needs a Stackweaver version
// with custom credential types.
func TestAccStackweaverAnsibleCredential_custom(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr = "stackweaver_ansible_credential.c"
	const first, spare, second = "tf-acc-first-token", "tf-acc-spare-token", "tf-acc-second-token"
	name := testAccName("custom")
	workingDir := t.TempDir()
	config := func(typeFields, arguments string) string {
		return fmt.Sprintf(`
resource "stackweaver_ansible_credential_type" "t" {
  organization = %[1]q
  name         = %[2]q
  inputs = jsonencode({
    fields = [
      { id = "url", label = "URL" },
      { id = "region", label = "Region", choices = ["eu", "us"], default = "eu" },
      { id = "verify", label = "Verify", type = "boolean" },
      { id = "token", label = "Token", secret = true },
      { id = "spare", label = "Spare", secret = true },
      %[3]s
    ]
    required = ["url", "token"]
  })
  injectors = jsonencode({ env = { TF_ACC_TOKEN = "{{ token }}" } })
}

resource "stackweaver_ansible_credential" "c" {
  organization       = %[1]q
  name               = %[2]q
  organization_wide  = true
  credential_type    = "custom"
  credential_type_id = stackweaver_ansible_credential_type.t.id
  %[4]s
}
`, testAccOrganization(), name, typeFields, arguments)
	}
	secrets := func(version int, values string) string {
		return fmt.Sprintf("secret_inputs = { %s }\n  secret_inputs_version = %d\n", values, version)
	}
	// holds checks what the API stores, and that no state file holds a secret.
	holds := func(inputs map[string]any, set ...string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			doc := testAccAPI(t, "GET", "/ansible/credentials/"+s.RootModule().Resources[addr].Primary.ID, nil)
			attributes := doc["data"].(map[string]any)["attributes"].(map[string]any)
			var stored []string
			for _, id := range attributes["secret-inputs-set"].([]any) {
				stored = append(stored, id.(string))
			}
			if !reflect.DeepEqual(attributes["inputs"], any(inputs)) || !slices.Equal(stored, set) {
				return fmt.Errorf("the API holds %v with the secrets %v, want %v with %v", attributes["inputs"], stored, inputs, set)
			}
			states := 0
			err := filepath.WalkDir(workingDir, func(path string, _ fs.DirEntry, err error) error {
				if err != nil || !strings.Contains(filepath.Base(path), ".tfstate") {
					return err
				}
				content, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if strings.Contains(string(content), name) {
					states++
				}
				for _, secret := range []string{first, spare, second} {
					if strings.Contains(string(content), secret) {
						return fmt.Errorf("the state file %s holds a secret", path)
					}
				}
				return nil
			})
			if err == nil && states == 0 {
				return fmt.Errorf("no state file with the credential was found, so nothing was searched")
			}
			return err
		}
	}
	empty := resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
	updated := func(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, action)}, PostApplyPostRefresh: empty.PostApplyPostRefresh}
	}
	both := fmt.Sprintf("token = %q, spare = %q", first, spare)
	resource.Test(t, resource.TestCase{
		WorkingDir:               workingDir,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy:             testAccDestroyed("stackweaver_ansible_credential", "/ansible/credentials/"),
		Steps: []resource.TestStep{
			{
				Config:           config("", `inputs = { url = "https://a", verify = true }`+"\n"+secrets(1, both)),
				ConfigPlanChecks: empty,
				Check:            holds(map[string]any{"url": "https://a", "verify": true, "region": "eu"}, "spare", "token"),
			},
			{
				ResourceName: addr, ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return testAccOrganization() + "/" + s.RootModule().Resources[addr].Primary.ID, nil
				},
				// The import reads every value, the default of region too, and no secret.
				ImportStateVerifyIgnore: []string{"inputs", "secret_inputs_version"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if a := states[0].Attributes; a["inputs.url"] != "https://a" || a["inputs.verify"] != "true" || a["inputs.region"] != "eu" {
						return fmt.Errorf("the import read %v", a)
					}
					return nil
				},
			},
			{ // Other secrets under the same version are not sent.
				Config:           config("", `inputs = { url = "https://b", region = "us" }`+"\n"+secrets(1, fmt.Sprintf("token = %q", second))),
				ConfigPlanChecks: updated(plancheck.ResourceActionUpdate),
				Check:            holds(map[string]any{"url": "https://b", "region": "us"}, "spare", "token"),
			},
			{ // A raised version replaces the token and clears the spare, which is left out.
				Config:           config("", `inputs = { url = "https://b" }`+"\n"+secrets(2, fmt.Sprintf("token = %q", second))),
				ConfigPlanChecks: updated(plancheck.ResourceActionUpdate),
				Check:            holds(map[string]any{"url": "https://b", "region": "eu"}, "token"),
			},
			{
				Config:      config("", `inputs = { url = "https://b", token = "x" }`+"\n"+secrets(2, fmt.Sprintf("token = %q", second))),
				ExpectError: regexp.MustCompile(`(?s)secret\s+field`),
			},
			{ // The inputs of a type in use do not change.
				Config:      config(`{ id = "more", label = "More" },`, `inputs = { url = "https://b" }`+"\n"+secrets(2, fmt.Sprintf("token = %q", second))),
				ExpectError: regexp.MustCompile(`(?s)409|cannot\s+change`),
			},
			{
				Config:           config("", `inputs = { url = "https://b" }`+"\n"+secrets(2, fmt.Sprintf("token = %q", second))),
				ConfigPlanChecks: empty,
				Check:            holds(map[string]any{"url": "https://b", "region": "eu"}, "token"),
			},
		},
	})
}
