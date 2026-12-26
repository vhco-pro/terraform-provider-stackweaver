// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"golang.org/x/crypto/ssh"
)

// testAccProtectedKey is a new private key that passphrase opens.
func testAccProtectedKey(t *testing.T, passphrase string) string {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte(passphrase))
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

// testAccClearConnectionDefaults does to one credential what the Stackweaver upgrade does to all: the
// become user root and port 22, which earlier versions filled in, become none.
func testAccClearConnectionDefaults(t *testing.T, id string) {
	t.Helper()
	testAccAPI(t, "PATCH", "/ansible/credentials/"+id, map[string]any{"data": map[string]any{
		"type": "ansible-credentials", "attributes": map[string]any{"ssh-become-user": "", "ssh-port": nil},
	}})
}

// TestAccStackweaverAnsibleCredential_connectionSettings sets, changes and leaves out a machine
// credential's become user, become method and port, and gives it a protected key whose passphrase is in
// neither the saved plan nor the state. The passphrase is sent with the key and when its version is
// raised, and at no other time. It needs a Stackweaver version with the connection settings.
func TestAccStackweaverAnsibleCredential_connectionSettings(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr = "stackweaver_ansible_credential.c"
	const first, second = "tf-acc-first-phrase", "tf-acc-second-phrase"
	name := testAccName("connection")
	key, other := testAccProtectedKey(t, first), testAccProtectedKey(t, second)
	config := func(arguments string) string {
		return fmt.Sprintf(`
resource "stackweaver_ansible_credential" "c" {
  organization    = %q
  name            = %q
  credential_type = "machine-ssh"
  username        = "deploy"
  %s
}
`, testAccOrganization(), name, arguments)
	}
	pair := func(key, passphrase string, version int) string {
		return fmt.Sprintf("ssh_private_key = %q\n  ssh_passphrase = %q\n  ssh_passphrase_version = %d\n", key, passphrase, version)
	}
	const settings = `become_method = "su"
  ssh_become_user = "app"
  ssh_port = 2222
`
	// holds checks what the API stores, whatever the state says, and that the state holds no passphrase.
	holds := func(want map[string]any) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			credential := s.RootModule().Resources[addr].Primary
			doc := testAccAPI(t, "GET", "/ansible/credentials/"+credential.ID, nil)
			data, _ := doc["data"].(map[string]any)
			attributes, _ := data["attributes"].(map[string]any)
			for attribute, value := range want {
				if attributes[attribute] != value {
					return fmt.Errorf("the API holds %s = %v, want %v", attribute, attributes[attribute], value)
				}
			}
			state, err := json.Marshal(credential)
			if err != nil {
				return err
			}
			for _, passphrase := range []string{first, second} {
				if bytes.Contains(state, []byte(passphrase)) {
					return fmt.Errorf("the state holds the passphrase")
				}
			}
			return nil
		}
	}
	all := map[string]any{
		"become-method": "su", "ssh-become-user": "app", "ssh-port": float64(2222), "has-ssh-private-key": true, "has-ssh-passphrase": true,
	}
	noop := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop)}}
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}

	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config("ssh_become_user = \"\"\n"), ExpectError: regexp.MustCompile("ssh_become_user")},
			{Config: config("ssh_port = 0\n"), ExpectError: regexp.MustCompile("ssh_port")},
			{Config: config("become_method = \"sodu\"\n"), ExpectError: regexp.MustCompile("become_method")},
			{
				Config: config(settings + pair(key, first, 1)),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("become_method"), knownvalue.StringExact("su")),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_become_user"), knownvalue.StringExact("app")),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_port"), knownvalue.Int64Exact(2222)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("has_ssh_passphrase"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_passphrase"), knownvalue.Null()),
				},
				Check: holds(all),
			},
			{RefreshState: true},
			{Config: config(settings + pair(key, first, 1)), ConfigPlanChecks: noop, Check: holds(all)},
			// Another edit sends neither key nor passphrase, so a stored pair is never put back.
			{Config: config(settings + pair(key, first, 1) + "  description = \"edited\"\n"), ConfigPlanChecks: update, Check: holds(all)},
			// The API opens the new key with the new passphrase, so an unsent or old one fails the apply.
			{Config: config(settings + pair(other, second, 2)), ConfigPlanChecks: update, Check: holds(all)},
			// Raising the version alone sends the passphrase again; one that does not open the key is refused.
			{Config: config(settings + pair(other, first, 3)), ExpectError: regexp.MustCompile("(?s)passphrase.*does.*not.*open")},
			{Config: config(settings + pair(other, second, 4)), ConfigPlanChecks: update, Check: holds(all)},
			// Without its version, a changed passphrase is not noticed: Terraform does not keep it.
			{Config: config(settings + pair(other, first, 4)), ConfigPlanChecks: noop},
			{
				ResourceName: addr, ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc:       testAccImportOrgID(addr),
				ImportStateVerifyIgnore: []string{"ssh_private_key", "ssh_passphrase_version"},
			},
			{
				Config:           config(pair(other, second, 4)),
				ConfigPlanChecks: update,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("become_method"), knownvalue.Null()),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_become_user"), knownvalue.Null()),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_port"), knownvalue.Null()),
				},
				Check: holds(map[string]any{"become-method": "", "ssh-become-user": "", "ssh-port": nil}),
			},
			{
				Config: config("ssh_become_user = \"root\"\n  ssh_port = 22\n" + pair(other, second, 4)),
				Check:  holds(map[string]any{"ssh-become-user": "root", "ssh-port": float64(22)}),
			},
		},
	})
}

// TestAccStackweaverAnsibleCredential_becomePasswordRemoved removes a become password by removing its
// argument, and leaves one that was set outside Terraform where it is.
func TestAccStackweaverAnsibleCredential_becomePasswordRemoved(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr = "stackweaver_ansible_credential.c"
	name := testAccName("become")
	config := func(arguments string) string {
		return fmt.Sprintf(`
resource "stackweaver_ansible_credential" "c" {
  organization    = %q
  name            = %q
  credential_type = "machine-ssh"
  username        = "deploy"
  password        = "tf-acc-not-a-secret"
  %s
}
`, testAccOrganization(), name, arguments)
	}
	var id string
	stored := func(want bool) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id = s.RootModule().Resources[addr].Primary.ID
			doc := testAccAPI(t, "GET", "/ansible/credentials/"+id, nil)
			if got := testAccAttribute(doc, "has-become-password"); got != want {
				return fmt.Errorf("the API holds a become password = %v, want %v", got, want)
			}
			return resource.TestCheckResourceAttr(addr, "has_become_password", fmt.Sprint(want))(s)
		}
	}
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config(`become_password = "tf-acc-become"`), Check: stored(true)},
			{Config: config("become_password = \"tf-acc-become\"\n  description = \"edited\""), Check: stored(true)},
			{Config: config(""), Check: stored(false)},
			{
				PreConfig: func() {
					testAccAPI(t, "PATCH", "/ansible/credentials/"+id, map[string]any{"data": map[string]any{
						"type": "ansible-credentials", "attributes": map[string]any{"become-password": "tf-acc-elsewhere"},
					}})
				},
				Config: config(`description = "edited again"`),
				Check:  stored(true),
			},
		},
	})
}

// TestAccStackweaverAnsibleCredential_otherTypes creates and edits a credential of each type that no job
// connects with. The API refuses a connection setting on them, so an apply that sent one would fail.
func TestAccStackweaverAnsibleCredential_otherTypes(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr = "stackweaver_ansible_credential.c"
	for typ, secrets := range map[string]string{
		"aws":      "aws_access_key_id = \"AKIAEXAMPLE\"\n  aws_secret_access_key = \"tf-acc-not-a-secret\"",
		"azure":    "azure_client_secret = \"tf-acc-not-a-secret\"\n  azure_subscription_id = \"33333333-3333-3333-3333-333333333333\"",
		"gcp":      `gcp_service_account = "{}"`,
		"registry": `password = "tf-acc-not-a-secret"`,
		"vault":    `vault_password = "tf-acc-not-a-secret"`,
		"vmware":   `password = "tf-acc-not-a-secret"`,
	} {
		t.Run(typ, func(t *testing.T) {
			name := testAccName("type-" + typ)
			config := func(arguments string) string {
				return fmt.Sprintf(`
resource "stackweaver_ansible_credential" "c" {
  organization    = %q
  name            = %q
  credential_type = %q
  %s
  %s
}
`, testAccOrganization(), name, typ, secrets, arguments)
			}
			unset := []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_port"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_become_user"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("become_method"), knownvalue.Null()),
			}
			action := func(want plancheck.ResourceActionType) resource.ConfigPlanChecks {
				return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, want)}}
			}
			resource.Test(t, resource.TestCase{
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Steps: []resource.TestStep{
					{Config: config("ssh_port = 22"), ExpectError: regexp.MustCompile("applies only to a credential of type")},
					{Config: config(""), ConfigStateChecks: unset},
					{Config: config(""), ConfigPlanChecks: action(plancheck.ResourceActionNoop)},
					{Config: config(`description = "edited"`), ConfigPlanChecks: action(plancheck.ResourceActionUpdate), ConfigStateChecks: unset},
				},
			})
		})
	}
}

// TestAccStackweaverAnsibleCredential_savedPlanHoldsNoPassphrase reads the file terraform plan -out
// writes, and what terraform show makes of it.
func TestAccStackweaverAnsibleCredential_savedPlanHoldsNoPassphrase(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	cli := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if cli == "" {
		t.Skip("set TF_ACC_TERRAFORM_PATH to the Terraform binary that saves the plan")
	}
	const passphrase = "tf-acc-planned-phrase"
	binary := filepath.Join(t.TempDir(), "terraform-provider-stackweaver")
	run := func(dir, name string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TF_CLI_CONFIG_FILE="+filepath.Join(filepath.Dir(binary), "terraformrc"), "TF_VAR_passphrase="+passphrase)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}
		return out
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("../..", "go", "build", "-o", binary, ".")
	write(filepath.Join(filepath.Dir(binary), "terraformrc"), fmt.Sprintf(`provider_installation {
  dev_overrides { "vhco-pro/stackweaver" = %q }
  direct {}
}
`, filepath.Dir(binary)))
	dir := t.TempDir()
	write(filepath.Join(dir, "main.tf"), fmt.Sprintf(`
terraform {
  required_providers {
    stackweaver = { source = "vhco-pro/stackweaver" }
  }
}
# An ephemeral variable, because a plan keeps the literals and the ordinary variables of a configuration.
variable "passphrase" {
  type      = string
  ephemeral = true
}
resource "stackweaver_ansible_credential" "c" {
  organization           = %q
  name                   = %q
  credential_type        = "ssh"
  username               = "marker-user"
  ssh_private_key        = %q
  ssh_passphrase         = var.passphrase
  ssh_passphrase_version = 1
}
`, testAccOrganization(), testAccName("plan"), testAccProtectedKey(t, passphrase)))
	run(dir, cli, "plan", "-input=false", "-out=saved")
	shown := run(dir, cli, "show", "-json", "saved")
	if !bytes.Contains(shown, []byte("marker-user")) {
		t.Fatalf("the shown plan does not hold the credential: %s", shown)
	}
	// The plan file is a zip archive; its members are read uncompressed.
	members := run(dir, "unzip", "-p", "saved", "tfplan")
	if !bytes.Contains(members, []byte("marker-user")) {
		t.Fatal("the plan's member does not hold the credential")
	}
	for what, content := range map[string][]byte{"the saved plan": members, "terraform show": shown} {
		if bytes.Contains(content, []byte(passphrase)) {
			t.Errorf("%s holds the passphrase", what)
		}
	}
}

// TestAccStackweaverAnsibleCredential_connectionUpgrade upgrades from the provider that kept the
// passphrase in state and filled in root and 22. A stored root and 22 are none on a Stackweaver version
// with connection settings, so a configuration that leaves them out plans no change.
func TestAccStackweaverAnsibleCredential_connectionUpgrade(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr, passphrase = "stackweaver_ansible_credential.c", "tf-acc-old-phrase"
	name, key := testAccName("connection-upgrade"), testAccProtectedKey(t, passphrase)
	config := fmt.Sprintf(`
resource "stackweaver_ansible_credential" "c" {
  organization    = %q
  name            = %q
  credential_type = "ssh"
  ssh_private_key = %q
  ssh_passphrase  = %q
}
`, testAccOrganization(), name, key, passphrase)
	var id string
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.12.0"}},
				Config:            config,
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					return resource.TestCheckResourceAttr(addr, "ssh_passphrase", passphrase)(s)
				},
			},
			{
				PreConfig:                func() { testAccClearConnectionDefaults(t, id) },
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config,
				ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop)}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_passphrase"), knownvalue.Null()),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("ssh_become_user"), knownvalue.Null()),
				},
			},
		},
	})
}
