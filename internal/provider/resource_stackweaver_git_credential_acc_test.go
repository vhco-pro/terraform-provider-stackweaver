// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testAccGitCredentialPreCheck skips unless TF_ACC and the connection variables are set.
func testAccGitCredentialPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("skipping: set TF_ACC to run this acceptance test")
	}
	testAccStackweaverPreCheck(t)
}

// testAccSSHKeyPair returns a fresh unencrypted ed25519 private key as PKCS#8 PEM and a known_hosts
// line pinning its public key for host.
func testAccSSHKeyPair(t *testing.T, host string) (privateKey, knownHosts string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	wire := func(b []byte) []byte {
		out := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
		return append(out, b...)
	}
	blob := append(wire([]byte("ssh-ed25519")), wire(pub)...)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		fmt.Sprintf("%s ssh-ed25519 %s\n", host, base64.StdEncoding.EncodeToString(blob))
}

// testAccGitCredentialGrants is a project and two workspaces to grant credentials to.
func testAccGitCredentialGrants(org, name string) string {
	return fmt.Sprintf(`
resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_project" "q" {
  organization = %[1]q
  name         = "%[2]s-q"
}

resource "stackweaver_workspace" "a" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = "%[2]s-a"
}

resource "stackweaver_workspace" "b" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = "%[2]s-b"
}
`, org, name)
}

// testAccGitCredentialNoSecret checks through the API that a read of addr returns no secret and
// reports one stored.
func testAccGitCredentialNoSecret(t *testing.T, addr string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := testAccStateID(s, addr)
		if err != nil {
			return err
		}
		doc := testAccAPI(t, http.MethodGet, "/git-credentials/"+id, nil)
		for _, key := range []string{"token", "private-key"} {
			if v := testAccAttribute(doc, key); v != nil {
				return fmt.Errorf("the API returned %s", key)
			}
		}
		if set, _ := testAccAttribute(doc, "secret-set").(bool); !set {
			return fmt.Errorf("the API reports no stored secret for %s", id)
		}
		return nil
	}
}

// TestAccStackweaverGitCredential_httpsToken creates an https-token credential with grants, updates
// its name, token, global flag and grants in place, imports it and reads it through the data source.
func TestAccStackweaverGitCredential_httpsToken(t *testing.T) {
	testAccGitCredentialPreCheck(t)
	org, name := testAccOrganization(), testAccName("gitcred")
	const addr = "stackweaver_git_credential.test"
	config := func(credName, token, global, workspaces, projects string) string {
		return testAccGitCredentialGrants(org, name) + fmt.Sprintf(`
resource "stackweaver_git_credential" "test" {
  organization  = %[1]q
  name          = %[2]q
  kind          = "https-token"
  host          = "git.example.com"
  path_prefix   = "acme/modules"
  token         = %[3]q
  global        = %[4]s
  workspace_ids = %[5]s
  project_ids   = %[6]s
}
`, org, credName, token, global, workspaces, projects)
	}
	lookup := fmt.Sprintf(`
data "stackweaver_git_credential" "by_name" {
  organization = %q
  name         = stackweaver_git_credential.test.name
}
`, org)

	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy:             ids.gone("/git-credentials/"),
		Steps: []tfresource.TestStep{
			{
				Config: config(name, "token-1", "false", "[stackweaver_workspace.a.id]", "[stackweaver_project.p.id]"),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(addr),
					tfresource.TestCheckResourceAttr(addr, "kind", "https-token"),
					tfresource.TestCheckResourceAttr(addr, "host", "git.example.com"),
					tfresource.TestCheckResourceAttr(addr, "username", "git"),
					tfresource.TestCheckResourceAttr(addr, "secret_set", "true"),
					tfresource.TestCheckResourceAttr(addr, "workspace_ids.#", "1"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "workspace_ids.*", "stackweaver_workspace.a", "id"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "project_ids.*", "stackweaver_project.p", "id"),
					testAccGitCredentialNoSecret(t, addr),
				),
			},
			{
				Config: config(name+"-renamed", "token-2", "true", "[stackweaver_workspace.b.id]", "[stackweaver_project.q.id]"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(addr),
					tfresource.TestCheckResourceAttr(addr, "name", name+"-renamed"),
					tfresource.TestCheckResourceAttr(addr, "global", "true"),
					tfresource.TestCheckResourceAttr(addr, "workspace_ids.#", "1"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "workspace_ids.*", "stackweaver_workspace.b", "id"),
					tfresource.TestCheckResourceAttr(addr, "project_ids.#", "1"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "project_ids.*", "stackweaver_project.q", "id"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token"},
			},
			{
				Config: config(name+"-renamed", "token-2", "true", "[stackweaver_workspace.b.id]", "[stackweaver_project.q.id]") + lookup,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair("data.stackweaver_git_credential.by_name", "id", addr, "id"),
					tfresource.TestCheckResourceAttr("data.stackweaver_git_credential.by_name", "kind", "https-token"),
					tfresource.TestCheckResourceAttr("data.stackweaver_git_credential.by_name", "path_prefix", "acme/modules"),
					tfresource.TestCheckResourceAttr("data.stackweaver_git_credential.by_name", "secret_set", "true"),
					tfresource.TestCheckTypeSetElemAttrPair("data.stackweaver_git_credential.by_name", "workspace_ids.*", "stackweaver_workspace.b", "id"),
				),
			},
			{
				// Removing every grant revokes them.
				Config: config(name+"-renamed", "token-2", "false", "null", "null"),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(addr),
					tfresource.TestCheckNoResourceAttr(addr, "workspace_ids.#"),
					tfresource.TestCheckNoResourceAttr(addr, "project_ids.#"),
					func(s *terraform.State) error {
						id, err := testAccStateID(s, addr)
						if err != nil {
							return err
						}
						doc := testAccAPI(t, http.MethodGet, "/git-credentials/"+id, nil)
						data, _ := doc["data"].(map[string]any)
						rels, _ := data["relationships"].(map[string]any)
						for _, rel := range []string{"workspaces", "projects"} {
							r, _ := rels[rel].(map[string]any)
							if list, _ := r["data"].([]any); len(list) != 0 {
								return fmt.Errorf("the API still grants %s: %v", rel, list)
							}
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAccStackweaverGitCredential_sshKey creates an ssh-key credential with a pinned host key and a
// workspace grant, rotates its key, clears its host and imports it.
func TestAccStackweaverGitCredential_sshKey(t *testing.T) {
	testAccGitCredentialPreCheck(t)
	org, name := testAccOrganization(), testAccName("gitcred-ssh")
	const addr = "stackweaver_git_credential.test"
	key1, known1 := testAccSSHKeyPair(t, "git.example.com")
	key2, known2 := testAccSSHKeyPair(t, "git.example.com")
	config := func(key, known, host string) string {
		return testAccGitCredentialGrants(org, name) + fmt.Sprintf(`
resource "stackweaver_git_credential" "test" {
  organization  = %[1]q
  name          = %[2]q
  kind          = "ssh-key"
  host          = %[5]s
  private_key   = %[3]q
  known_hosts   = %[4]q
  workspace_ids = [stackweaver_workspace.a.id]
}
`, org, name, key, known, host)
	}

	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy:             ids.gone("/git-credentials/"),
		Steps: []tfresource.TestStep{
			{
				Config: config(key1, known1, `"git.example.com"`),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(addr),
					tfresource.TestCheckResourceAttr(addr, "kind", "ssh-key"),
					tfresource.TestCheckResourceAttr(addr, "host", "git.example.com"),
					tfresource.TestCheckResourceAttr(addr, "known_hosts", known1),
					tfresource.TestCheckNoResourceAttr(addr, "username"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "workspace_ids.*", "stackweaver_workspace.a", "id"),
					testAccGitCredentialNoSecret(t, addr),
				),
			},
			{
				Config: config(key2, known2, "null"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(addr),
					tfresource.TestCheckNoResourceAttr(addr, "host"),
					tfresource.TestCheckResourceAttr(addr, "known_hosts", known2),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"private_key"},
			},
		},
	})
}

// TestAccStackweaverGitCredential_githubApp creates a github-app credential on a GitHub App VCS
// connection, which STACKWEAVER_ACC_VCS_CONNECTION_ID must name, with a project grant, and imports it.
func TestAccStackweaverGitCredential_githubApp(t *testing.T) {
	testAccGitCredentialPreCheck(t)
	connection := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID")[0]
	org, name := testAccOrganization(), testAccName("gitcred-app")
	const addr = "stackweaver_git_credential.test"
	config := func(prefix string) string {
		return testAccGitCredentialGrants(org, name) + fmt.Sprintf(`
resource "stackweaver_git_credential" "test" {
  organization      = %[1]q
  name              = %[2]q
  kind              = "github-app"
  path_prefix       = %[3]q
  vcs_connection_id = %[4]q
  project_ids       = [stackweaver_project.p.id]
}
`, org, name, prefix, connection)
	}

	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy:             ids.gone("/git-credentials/"),
		Steps: []tfresource.TestStep{
			{
				Config: config("acme"),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(addr),
					tfresource.TestCheckResourceAttr(addr, "kind", "github-app"),
					tfresource.TestCheckResourceAttr(addr, "host", "github.com"),
					tfresource.TestCheckResourceAttr(addr, "vcs_connection_id", connection),
					tfresource.TestCheckResourceAttr(addr, "secret_set", "false"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "project_ids.*", "stackweaver_project.p", "id"),
				),
			},
			{
				Config: config("acme/modules"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(addr),
					tfresource.TestCheckResourceAttr(addr, "path_prefix", "acme/modules"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}
