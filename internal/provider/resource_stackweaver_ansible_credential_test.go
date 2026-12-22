// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// testAccImportOrgID returns the <organization>/<id> import ID of addr.
func testAccImportOrgID(addr string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return "", fmt.Errorf("%s not in state", addr)
		}
		return testAccOrganization() + "/" + rs.Primary.ID, nil
	}
}

// stackweaverCredentialTypes are the types the credential API accepts
// (backend/internal/api/v2/handlers/ansible/credentials.go at d3c04fd82).
var stackweaverCredentialTypes = []string{"ssh", "vault", "machine-ssh", "aws", "azure", "gcp", "vmware", "registry"}

// TestCredentialTypeDescriptionMatchesAPI pins D4: the documented types are exactly the API's.
func TestCredentialTypeDescriptionMatchesAPI(t *testing.T) {
	var resp fwresource.SchemaResponse
	NewAnsibleCredentialResource().Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
	attr, ok := resp.Schema.Attributes["credential_type"].(schema.StringAttribute)
	if !ok {
		t.Fatal("credential_type is missing")
	}
	m := regexp.MustCompile(`one of ([a-z, -]+)\.`).FindStringSubmatch(attr.Description)
	if m == nil {
		t.Fatalf("description %q does not list the types as \"one of a, b, c.\"", attr.Description)
	}
	var got []string
	for _, v := range strings.Split(m[1], ",") {
		got = append(got, strings.TrimSpace(v))
	}
	want := slices.Clone(stackweaverCredentialTypes)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("documented types = %v, want %v", got, want)
	}
}

// TestAccStackweaverAnsibleCredential_registry proves AC-04: a registry credential with a username
// and password applies, refreshes and imports.
func TestAccStackweaverAnsibleCredential_registry(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	addr := "stackweaver_ansible_credential.reg"
	config := fmt.Sprintf(`
resource "stackweaver_ansible_credential" "reg" {
  organization    = %q
  name            = %q
  credential_type = "registry"
  username        = "robot"
  password        = "tf-acc-registry-token"
}
`, testAccOrganization(), testAccName("registry"))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("credential_type"), knownvalue.StringExact("registry")),
				},
			},
			{
				// The API's create response reports has-password false; a read reports it, so the
				// check runs after a refresh.
				RefreshState: true,
				Check:        resource.TestCheckResourceAttr(addr, "has_password", "true"),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateIdFunc:       testAccImportOrgID(addr),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"password", "project_id"},
			},
		},
	})
}

// TestAccStackweaverAnsibleCredential_azureSubscription applies an Azure credential with a
// subscription ID, changes it, imports it, and clears it each way a configuration can: without the
// attribute, with null and with an empty string. The framework fails a step whose next plan is not
// empty.
func TestAccStackweaverAnsibleCredential_azureSubscription(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	addr := "stackweaver_ansible_credential.az"
	name := testAccName("azure")
	step := func(argument, want string) resource.TestStep {
		return resource.TestStep{
			Config: fmt.Sprintf(`
resource "stackweaver_ansible_credential" "az" {
  organization        = %q
  name                = %q
  credential_type     = "azure"
  azure_tenant_id     = "22222222-2222-2222-2222-222222222222"
  azure_client_id     = "11111111-1111-1111-1111-111111111111"
  azure_client_secret = "tf-acc-not-a-secret"
  %s
}
`, testAccOrganization(), name, argument),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("azure_subscription_id"), knownvalue.StringExact(want)),
			},
		}
	}
	set := func(id string) resource.TestStep {
		return step(fmt.Sprintf("azure_subscription_id = %q", id), id)
	}
	const first, second = "33333333-3333-3333-3333-333333333333", "44444444-4444-4444-4444-444444444444"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			set(first),
			set(second),
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateIdFunc:       testAccImportOrgID(addr),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"azure_client_secret", "project_id"},
			},
			step("", ""),
			set(first),
			step("azure_subscription_id = null", ""),
			set(second),
			step(`azure_subscription_id = ""`, ""),
		},
	})
}

// TestAccStackweaverAnsibleCredential_removedArguments sets every readable optional argument, then
// removes them all from the configuration: each returns to its documented default.
func TestAccStackweaverAnsibleCredential_removedArguments(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	addr := "stackweaver_ansible_credential.az"
	name := testAccName("removed")
	step := func(arguments string, want map[string]knownvalue.Check) resource.TestStep {
		var checks []statecheck.StateCheck
		for attribute, value := range want {
			checks = append(checks, statecheck.ExpectKnownValue(addr, tfjsonpath.New(attribute), value))
		}
		return resource.TestStep{
			Config: fmt.Sprintf(`
resource "stackweaver_ansible_credential" "az" {
  organization        = %q
  name                = %q
  credential_type     = "azure"
  azure_client_secret = "tf-acc-not-a-secret"
  %s
}
`, testAccOrganization(), name, arguments),
			ConfigStateChecks: checks,
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			step(`
  description     = "set"
  username        = "deploy"
  azure_tenant_id = "22222222-2222-2222-2222-222222222222"
  azure_client_id = "11111111-1111-1111-1111-111111111111"
  ssh_port        = 2222
  ssh_become_user = "admin"
`, map[string]knownvalue.Check{
				"description":     knownvalue.StringExact("set"),
				"username":        knownvalue.StringExact("deploy"),
				"azure_tenant_id": knownvalue.StringExact("22222222-2222-2222-2222-222222222222"),
				"azure_client_id": knownvalue.StringExact("11111111-1111-1111-1111-111111111111"),
				"ssh_port":        knownvalue.Int64Exact(2222),
				"ssh_become_user": knownvalue.StringExact("admin"),
			}),
			step("", map[string]knownvalue.Check{
				"description":     knownvalue.StringExact(""),
				"username":        knownvalue.StringExact(""),
				"azure_tenant_id": knownvalue.StringExact(""),
				"azure_client_id": knownvalue.StringExact(""),
				"ssh_port":        knownvalue.Int64Exact(22),
				"ssh_become_user": knownvalue.StringExact("root"),
			}),
		},
	})
}

// TestAccStackweaverAnsibleCredential_adoptExisting imports a credential whose optional values were
// set outside Terraform. The plan after the import resets each value the configuration leaves out,
// and changes nothing when the configuration names them all.
func TestAccStackweaverAnsibleCredential_adoptExisting(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	const addr = "stackweaver_ansible_credential.adopted"
	reset := []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}
	for attribute, value := range map[string]knownvalue.Check{
		"description":           knownvalue.StringExact(""),
		"username":              knownvalue.StringExact(""),
		"azure_tenant_id":       knownvalue.StringExact(""),
		"azure_client_id":       knownvalue.StringExact(""),
		"azure_subscription_id": knownvalue.StringExact(""),
		"ssh_port":              knownvalue.Int64Exact(22),
		"ssh_become_user":       knownvalue.StringExact("root"),
	} {
		reset = append(reset, plancheck.ExpectKnownValue(addr, tfjsonpath.New(attribute), value))
	}
	for name, tc := range map[string]struct {
		arguments string
		checks    []plancheck.PlanCheck
	}{
		"omitted": {checks: reset},
		"configured": {
			arguments: `
  description           = "set outside Terraform"
  username              = "deploy"
  azure_tenant_id       = "22222222-2222-2222-2222-222222222222"
  azure_client_id       = "11111111-1111-1111-1111-111111111111"
  azure_subscription_id = "33333333-3333-3333-3333-333333333333"
  ssh_port              = 2222
  ssh_become_user       = "admin"
`,
			checks: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			org, credential := testAccOrganization(), testAccName("adopt-"+name)
			id := testAccCreate(t, "/organizations/"+org+"/ansible/credentials", "ansible-credentials", map[string]any{
				"name":                  credential,
				"credential-type":       "machine-ssh",
				"password":              "tf-acc-not-a-secret",
				"description":           "set outside Terraform",
				"username":              "deploy",
				"azure-tenant-id":       "22222222-2222-2222-2222-222222222222",
				"azure-client-id":       "11111111-1111-1111-1111-111111111111",
				"azure-subscription-id": "33333333-3333-3333-3333-333333333333",
				"ssh-port":              2222,
				"ssh-become-user":       "admin",
			}, nil, "/ansible/credentials/%s")
			config := fmt.Sprintf(`
resource "stackweaver_ansible_credential" "adopted" {
  organization    = %q
  name            = %q
  credential_type = "machine-ssh"
  %s
}
`, org, credential, tc.arguments)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Steps: []resource.TestStep{
					{
						Config:             config,
						ResourceName:       addr,
						ImportState:        true,
						ImportStateId:      org + "/" + id,
						ImportStatePersist: true,
					},
					{
						Config:           config,
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: tc.checks},
					},
				},
			})
		})
	}
}

// TestCredentialIndexRowDescribesState pins R-18 F-05: the native resource index in spec/README.md
// describes the credential secrets as sensitive values Terraform keeps in state, which credential
// responses omit, and does not call them write-only.
func TestCredentialIndexRowDescribesState(t *testing.T) {
	src, err := os.ReadFile("../../spec/README.md")
	if err != nil {
		t.Fatal(err)
	}
	var row string
	for _, line := range strings.Split(string(src), "\n") {
		if strings.HasPrefix(line, "| `stackweaver_ansible_credential` |") {
			row = line
		}
	}
	if row == "" {
		t.Fatal("spec/README.md has no stackweaver_ansible_credential row")
	}
	for _, want := range []string{"in state", "responses omit"} {
		if !strings.Contains(row, want) {
			t.Errorf("the credential row does not say %q: %s", want, row)
		}
	}
	if strings.Contains(strings.ToLower(row), "write-only") {
		t.Errorf("the credential row calls the secrets write-only: %s", row)
	}
}

// TestCredentialSpecDescribesPassword pins R-19 F-06: the credential spec's overview, secret
// section and wire contract limit the no-readback statement to credential CRUD responses, say
// Terraform keeps the sensitive value and that authorized launchers can receive a registry
// password, and call no secret attribute list write-only (the other secrets' schema rows are D-08).
func TestCredentialSpecDescribesPassword(t *testing.T) {
	raw, err := os.ReadFile("../../spec/resources/stackweaver_ansible_credential.md")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	section := func(from, to string) string {
		i := strings.Index(src, from)
		j := strings.Index(src[i+1:], to)
		if i < 0 || j < 0 {
			t.Fatalf("the spec has no section from %q to %q", from, to)
		}
		return src[i : i+1+j]
	}
	overview := section("# stackweaver_ansible_credential", "## Client approach")
	secrets := section("## Secret", "## Schema")
	wire := section("## Wire contract", "## Acceptance criteria")
	for name, text := range map[string]string{"overview": overview, "secret section": secrets, "wire contract": wire} {
		lower := strings.ToLower(text)
		if strings.Contains(lower, "write-only") {
			t.Errorf("the %s still says write-only", name)
		}
		if strings.Contains(lower, "never returned by the api") || strings.Contains(lower, "never echoed on read") {
			t.Errorf("the %s states an unlimited no-readback", name)
		}
	}
	for _, want := range []string{"credential CRUD responses", "Terraform keeps", "launcher"} {
		if !strings.Contains(overview, want) {
			t.Errorf("the overview does not say %q", want)
		}
	}
	if !strings.Contains(wire, "credential CRUD responses") {
		t.Error("the wire contract does not limit the no-readback statement to credential CRUD responses")
	}
}
