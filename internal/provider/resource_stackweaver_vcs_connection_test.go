// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
	cryptossh "golang.org/x/crypto/ssh"
)

func TestVCSConnectionConfigErrors(t *testing.T) {
	str, yes := types.StringValue, types.BoolValue(true)
	https, ssh := str("https://git.example.com"), str("ssh://git@git.example.com")
	repo := str("team/infra.git")
	for name, tc := range map[string]struct {
		m    modelStackweaverVCSConnectionResource
		want []string
	}{
		"token":                    {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("token"), Token: str("t"), TestRepository: repo}, nil},
		"unknown token":            {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("token"), Token: types.StringUnknown(), TestRepository: repo}, nil},
		"token missing":            {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("token"), TestRepository: repo}, []string{"token"}},
		"public":                   {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("none"), TestRepository: repo}, nil},
		"public with a token":      {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("none"), Token: str("t"), TestRepository: repo}, []string{"token"}},
		"no test repository":       {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("none")}, []string{"test_repository"}},
		"own key":                  {modelStackweaverVCSConnectionResource{URL: ssh, AuthMethod: str("ssh_key"), PrivateKey: str("k"), Passphrase: str("p"), TestRepository: repo}, nil},
		"generated key":            {modelStackweaverVCSConnectionResource{URL: ssh, AuthMethod: str("ssh_key"), GenerateKey: yes}, nil},
		"no key":                   {modelStackweaverVCSConnectionResource{URL: ssh, AuthMethod: str("ssh_key"), TestRepository: repo}, []string{"private_key"}},
		"both keys":                {modelStackweaverVCSConnectionResource{URL: ssh, AuthMethod: str("ssh_key"), GenerateKey: yes, PrivateKey: str("k")}, []string{"private_key"}},
		"passphrase alone":         {modelStackweaverVCSConnectionResource{URL: ssh, AuthMethod: str("ssh_key"), GenerateKey: yes, Passphrase: str("p")}, []string{"passphrase"}},
		"authority with ssh":       {modelStackweaverVCSConnectionResource{URL: ssh, AuthMethod: str("ssh_key"), GenerateKey: yes, CACertificate: str("c")}, []string{"ca_certificate"}},
		"token with an ssh server": {modelStackweaverVCSConnectionResource{URL: ssh, AuthMethod: str("token"), Token: str("t"), TestRepository: repo}, []string{"auth_method"}},
		"key with https":           {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("ssh_key"), GenerateKey: yes}, []string{"auth_method"}},
		"host keys with https":     {modelStackweaverVCSConnectionResource{URL: https, AuthMethod: str("none"), KnownHosts: str("h"), TestRepository: repo}, []string{"known_hosts"}},
	} {
		if got := slices.Sorted(maps.Keys(vcsConnectionConfigErrors(tc.m))); !slices.Equal(got, tc.want) {
			t.Errorf("%s: errors on %v, want %v", name, got, tc.want)
		}
	}
}

func TestVCSConnectionKeepsEquivalentSpelling(t *testing.T) {
	server := "git.example.com ssh-ed25519 AAAA\n@revoked git.example.com ssh-rsa BBBB\n"
	written := "# our server\n@revoked  git.example.com ssh-rsa BBBB old\ngit.example.com ssh-ed25519 AAAA admin@host"
	m := modelStackweaverVCSConnectionResource{KnownHosts: types.StringValue(written), URL: types.StringValue("https://git.example.com/")}
	m.applyServer(&stackweaver.VCSGitConnection{KnownHosts: server, URL: "https://git.example.com"})
	if m.KnownHosts.ValueString() != written || m.URL.ValueString() != "https://git.example.com/" {
		t.Errorf("known_hosts = %s, url = %s: want the configured spelling", m.KnownHosts, m.URL)
	}
	for _, other := range []string{
		"git.example.com ssh-ed25519 CCCC\n@revoked git.example.com ssh-rsa BBBB\n",
		"git.example.com ssh-ed25519 AAAA\ngit.example.com ssh-rsa BBBB\n",
	} {
		m.KnownHosts = types.StringValue(written)
		m.applyServer(&stackweaver.VCSGitConnection{KnownHosts: other})
		if m.KnownHosts.ValueString() != other {
			t.Errorf("known_hosts kept %s although the server trusts %s", m.KnownHosts, other)
		}
	}
}

func TestVCSConnectionPlanAfterImport(t *testing.T) {
	const answer = `{"data":{"type":"vcs-connections","id":"c-1","attributes":{"provider":"git","account_name":"example","url":"ssh://git@git.example.com/team","auth-method":"ssh_key","known-hosts":"git.example.com ssh-ed25519 old-key\ngit.example.com ssh-rsa another-key"}}}`
	p := newResourceProtocol(t, "stackweaver_vcs_connection", answer)
	imported, err := p.server.ImportResourceState(t.Context(), &tfprotov6.ImportResourceStateRequest{
		TypeName: p.name, ID: "demo/c-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	p.diagnostics(imported.Diagnostics)
	read, err := p.server.ReadResource(t.Context(), &tfprotov6.ReadResourceRequest{
		TypeName: p.name, CurrentState: imported.ImportedResources[0].State,
	})
	if err != nil {
		t.Fatal(err)
	}
	p.diagnostics(read.Diagnostics)
	prior := p.value(read.NewState)

	for _, tc := range []struct {
		name        string
		change      func(map[string]tftypes.Value)
		wantReplace bool
		wantError   string
	}{
		{name: "unchanged"},
		{name: "trailing slash", change: func(c map[string]tftypes.Value) {
			c["url"] = tftypes.NewValue(tftypes.String, "ssh://git@git.example.com/team/")
		}},
		{name: "different prefix", wantReplace: true, change: func(c map[string]tftypes.Value) {
			c["url"] = tftypes.NewValue(tftypes.String, "ssh://git@git.example.com/other")
		}},
		{name: "different prefix and host keys", wantReplace: true, change: func(c map[string]tftypes.Value) {
			c["url"] = tftypes.NewValue(tftypes.String, "ssh://git@git.example.com/other")
			c["known_hosts"] = tftypes.NewValue(tftypes.String, "git.example.com ssh-ed25519 new-key")
		}},
		{name: "equivalent host keys without test repository", change: func(c map[string]tftypes.Value) {
			c["known_hosts"] = tftypes.NewValue(tftypes.String, "# Pinned keys\ngit.example.com ssh-rsa another-key\ngit.example.com ssh-ed25519 old-key")
		}},
		{name: "host keys without test repository", wantError: "Set test_repository", change: func(c map[string]tftypes.Value) {
			c["known_hosts"] = tftypes.NewValue(tftypes.String, "git.example.com ssh-ed25519 new-key\ngit.example.com ssh-rsa another-key")
		}},
		{name: "own key without credential version", wantError: "Set credential_version", change: func(c map[string]tftypes.Value) {
			c["generate_key"] = tftypes.NewValue(tftypes.Bool, false)
			c["private_key"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
			c["test_repository"] = tftypes.NewValue(tftypes.String, "infra.git")
		}},
		{name: "own key with a credential version", change: func(c map[string]tftypes.Value) {
			c["generate_key"] = tftypes.NewValue(tftypes.Bool, false)
			c["private_key"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
			c["credential_version"] = tftypes.NewValue(tftypes.Number, 1)
			c["test_repository"] = tftypes.NewValue(tftypes.String, "infra.git")
		}},
		{name: "own key with a version that resolves to null", change: func(c map[string]tftypes.Value) {
			c["generate_key"] = tftypes.NewValue(tftypes.Bool, false)
			c["private_key"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
			c["credential_version"] = tftypes.NewValue(tftypes.Number, tftypes.UnknownValue)
			c["test_repository"] = tftypes.NewValue(tftypes.String, "infra.git")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := p.full(map[string]string{
				"organization": "demo", "vcs_provider": "git", "name": "example",
				"url": "ssh://git@git.example.com/team", "auth_method": "ssh_key",
			})
			config["generate_key"] = tftypes.NewValue(tftypes.Bool, true)
			if tc.change != nil {
				tc.change(config)
			}
			plan := p.plan(config, prior)
			if tc.wantError != "" {
				if got := protocolError(plan.Diagnostics); !strings.Contains(got, tc.wantError) {
					t.Errorf("plan diagnostics = %q, want %q", got, tc.wantError)
				}
				return
			}
			if got := protocolError(plan.Diagnostics); got != "" {
				t.Fatal(got)
			}
			if got := len(plan.RequiresReplace) > 0; got != tc.wantReplace {
				t.Fatalf("plan requires replacement at %v, want replacement = %t", plan.RequiresReplace, tc.wantReplace)
			}
			switch tc.name {
			case "trailing slash", "equivalent host keys without test repository":
				applied := p.apply(config, prior, plan.PlannedState)
				if got := protocolError(applied.Diagnostics); got != "" {
					t.Fatal(got)
				}
				state := p.value(applied.NewState)
				if p.writes != 0 || !state["id"].Equal(prior["id"]) || !state["url"].Equal(config["url"]) ||
					(!config["known_hosts"].IsNull() && !state["known_hosts"].Equal(config["known_hosts"])) {
					t.Error("a spelling-only edit should keep the connection ID and save the configured spelling without an API write")
				}
			case "own key with a version that resolves to null":
				resolved := p.value(plan.PlannedState)
				resolved["credential_version"] = tftypes.NewValue(tftypes.Number, nil)
				config["credential_version"] = resolved["credential_version"]
				config["private_key"] = tftypes.NewValue(tftypes.String, "example-private-key")
				applied := p.apply(config, prior, p.dynamic(p.object, tftypes.NewValue(p.object, resolved)))
				if got := protocolError(applied.Diagnostics); !strings.Contains(got, "Set credential_version") {
					t.Errorf("apply diagnostics = %q, want a credential version error", got)
				}
				if p.writes != 0 {
					t.Errorf("apply made %d API writes with a missing credential version", p.writes)
				}
			}
		})
	}
}

func TestVCSConnectionWriteErrorsRedactCredentials(t *testing.T) {
	const token = "example-test-token"
	const passphrase = "example-test-passphrase"
	const key = "-----BEGIN OPENSSH PRIVATE KEY-----\r\nexample-key-part-one\r\nexample-key-part-two\r\n-----END OPENSSH PRIVATE KEY-----\r\n"
	for _, tc := range []struct {
		name     string
		method   string
		fixtures []string
	}{
		{"token", "token", []string{token + "\n", token, token}},
		{"ssh key and passphrase", "ssh_key", append([]string{key, passphrase + "\n", passphrase}, strings.Split(strings.TrimSpace(strings.ReplaceAll(key, "\r", "")), "\n")...)},
	} {
		for _, method := range []string{http.MethodPost, http.MethodPatch} {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				detail := "The Git server refused the connection's credential: " + strings.Join(tc.fixtures, " | ") + ". Check repository permissions."
				body, err := json.Marshal(map[string]any{"errors": []map[string]string{{"detail": detail}}})
				if err != nil {
					t.Fatal(err)
				}
				client, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
					return http.StatusUnprocessableEntity, string(body)
				})
				r := resourceStackweaverVCSConnection{config: ConfiguredClient{Stackweaver: client}}
				var schema resource.SchemaResponse
				r.Schema(t.Context(), resource.SchemaRequest{}, &schema)
				raw := func(m modelStackweaverVCSConnectionResource) tftypes.Value {
					t.Helper()
					state := tfsdk.State{Schema: schema.Schema}
					if d := state.Set(t.Context(), m); d.HasError() {
						t.Fatalf("encoding test values: %v", d)
					}
					return state.Raw
				}
				plan := modelStackweaverVCSConnectionResource{
					ID: types.StringValue("c-1"), Organization: types.StringValue("demo"), Name: types.StringValue("example"),
					URL: types.StringValue("https://git.example.com"), AuthMethod: types.StringValue(tc.method),
					TestRepository: types.StringValue("infra.git"), CredentialVersion: types.Int64Value(2),
					Capabilities: types.ListNull(types.StringType),
				}
				if tc.method == "ssh_key" {
					plan.URL = types.StringValue("ssh://git@git.example.com")
				}
				config := plan
				if tc.method == "token" {
					config.Token = types.StringValue(token + "\n")
				} else {
					config.PrivateKey, config.Passphrase = types.StringValue(key), types.StringValue(passphrase+"\n")
				}
				reqPlan := tfsdk.Plan{Schema: schema.Schema, Raw: raw(plan)}
				reqConfig := tfsdk.Config{Schema: schema.Schema, Raw: raw(config)}
				var diags diag.Diagnostics
				if method == http.MethodPost {
					var resp resource.CreateResponse
					r.Create(t.Context(), resource.CreateRequest{Config: reqConfig, Plan: reqPlan}, &resp)
					diags = resp.Diagnostics
				} else {
					prior := plan
					prior.CredentialVersion = types.Int64Value(1)
					var resp resource.UpdateResponse
					r.Update(t.Context(), resource.UpdateRequest{
						Config: reqConfig, Plan: reqPlan, State: tfsdk.State{Schema: schema.Schema, Raw: raw(prior)},
					}, &resp)
					diags = resp.Diagnostics
				}
				if seen := api.seen(); len(seen) != 1 || !strings.HasPrefix(seen[0], method+" ") {
					t.Fatalf("API requests = %v, want one %s", seen, method)
				}
				if len(diags) != 1 || !diags.HasError() ||
					!strings.Contains(diags[0].Detail(), "The Git server refused the connection's credential") ||
					!strings.HasSuffix(diags[0].Detail(), "Check repository permissions.") {
					t.Fatalf("expected the API refusal in the diagnostics")
				}
				for _, secret := range tc.fixtures {
					if strings.Contains(diags[0].Detail(), secret) {
						t.Error("API diagnostic exposed a submitted credential or key line")
						break
					}
				}
			})
		}
	}
}

// vcsGitTestAPI fakes the routes of one Generic Git connection and keeps what was sent.
type vcsGitTestAPI struct {
	attrs map[string]any
	sent  []map[string]any
}

func (a *vcsGitTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/vnd.api+json")
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		var doc struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &doc)
		in := doc.Data.Attributes
		a.sent = append(a.sent, in)
		if r.Method == http.MethodPost {
			a.attrs = map[string]any{"provider": in["provider"], "account_name": in["account_name"], "url": in["url"], "auth-method": in["auth-method"], "username": "git", "capabilities": []string{"branch-listing"}}
			w.WriteHeader(http.StatusCreated)
		}
		for _, k := range []string{"username", "ca-certificate"} {
			if v, ok := in[k]; ok {
				a.attrs[k] = v
			}
		}
		a.attrs["verified-at"] = fmt.Sprintf("2026-12-27T10:00:%02dZ", len(a.sent))
	}
	switch {
	case r.Method == http.MethodDelete:
		a.attrs = nil
		w.WriteHeader(http.StatusNoContent)
	case a.attrs == nil:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errors":[{"status":"404","title":"Not Found"}]}`)
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "c-1", "type": "vcs-connections", "attributes": a.attrs}})
	}
}

func TestVCSConnectionUsernameDocs(t *testing.T) {
	for _, doc := range []struct{ file, prefix string }{
		{"../../website/docs/r/vcs_connection.html.markdown", "\n* `username` - (Optional)"},
		{"../../spec/resources/stackweaver_vcs_connection.md", "\n| `username` |"},
	} {
		src, err := os.ReadFile(doc.file)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, found := strings.Cut(string(src), doc.prefix)
		if !found {
			t.Errorf("%s has no username argument", doc.file)
			continue
		}
		line, _, _ := strings.Cut(rest, "\n")
		for _, want := range []string{"`git` on create", "keeps the stored value", "set `username = \"git\"`"} {
			if !strings.Contains(line, want) {
				t.Errorf("%s username argument does not say %q", doc.file, want)
			}
		}
	}
}

// TestVCSConnectionUpdateOptions checks what an update sends for each kind of change.
func TestVCSConnectionUpdateOptions(t *testing.T) {
	str, num := types.StringValue, types.Int64Value
	state := modelStackweaverVCSConnectionResource{Username: str("git"), CredentialVersion: num(1), GenerateKey: types.BoolValue(false), CACertificate: str("pem"), TestRepository: str("a.git")}
	config := modelStackweaverVCSConnectionResource{Token: str("new-token")}
	for name, tc := range map[string]struct {
		change func(*modelStackweaverVCSConnectionResource)
		want   string
	}{
		"only the test repository": {func(m *modelStackweaverVCSConnectionResource) { m.TestRepository = str("b.git") }, ""},
		"credential version":       {func(m *modelStackweaverVCSConnectionResource) { m.CredentialVersion = num(2) }, `{"test-repository":"a.git","token":"new-token"}`},
		"user name":                {func(m *modelStackweaverVCSConnectionResource) { m.Username = str("bot") }, `{"test-repository":"a.git","username":"bot"}`},
		"authority removed":        {func(m *modelStackweaverVCSConnectionResource) { m.CACertificate = types.StringNull() }, `{"ca-certificate":null,"test-repository":"a.git"}`},
	} {
		plan := state
		tc.change(&plan)
		o, changed := vcsConnectionUpdateOptions(plan, state, config)
		if changed != (tc.want != "") {
			t.Errorf("%s: changed = %t", name, changed)
			continue
		}
		if !changed {
			continue
		}
		api := &vcsGitTestAPI{attrs: map[string]any{"provider": "git"}}
		srv := httptest.NewServer(api)
		c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
		if err != nil {
			t.Fatal(err)
		}
		_, err = stackweaver.NewVCSGitConnectionsService(c).Update(t.Context(), "c-1", o)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(api.sent[0]); string(got) != tc.want {
			t.Errorf("%s: sent %s, want %s", name, got, tc.want)
		}
	}
}

// --- acceptance tests, against a Git server that the slot's API may reach ---

// testAccGitServer is the fixture of the Generic Git acceptance tests: an HTTPS server with a token
// and a private authority, and an SSH server with a key, both serving one repository.
type testAccGitServer struct {
	https, ssh, username, token, ca, privateKey, knownHosts, repository string
}

func testAccGitServerFixture(t *testing.T) testAccGitServer {
	t.Helper()
	testAccGitCredentialPreCheck(t)
	v := testAccRequireEnv(t, "STACKWEAVER_ACC_GIT_HTTPS_URL", "STACKWEAVER_ACC_GIT_SSH_URL", "STACKWEAVER_ACC_GIT_USERNAME",
		"STACKWEAVER_ACC_GIT_TOKEN_FILE", "STACKWEAVER_ACC_GIT_CA_FILE", "STACKWEAVER_ACC_GIT_PRIVATE_KEY_FILE",
		"STACKWEAVER_ACC_GIT_KNOWN_HOSTS_FILE", "STACKWEAVER_ACC_GIT_REPOSITORY")
	file := func(name string) string {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return testAccGitServer{https: v[0], ssh: v[1], username: v[2], token: strings.TrimSpace(file(v[3])), ca: file(v[4]), privateKey: file(v[5]), knownHosts: file(v[6]), repository: v[7]}
}

func (g testAccGitServer) resource(name, arguments string) string {
	return fmt.Sprintf(`
resource "stackweaver_vcs_connection" "test" {
  organization = %q
  vcs_provider = "git"
  name         = %q
%s
}
`, testAccOrganization(), name, arguments)
}

// noSecretInState fails when a value of the state holds one of secrets.
func noSecretInState(secrets ...string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, m := range s.Modules {
			for addr, r := range m.Resources {
				for key, value := range r.Primary.Attributes {
					for _, secret := range secrets {
						if strings.Contains(value, strings.TrimSpace(secret)) {
							return fmt.Errorf("%s.%s holds a secret", addr, key)
						}
					}
				}
			}
		}
		return nil
	}
}

var writeOnlyVersions = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)}

// TestAccStackweaverVCSConnection_token creates a connection over HTTPS with a token and a private
// authority, uses it for a workspace, replaces the token, keeps the connection on a refused one, reads
// it through the data source and imports it.
func TestAccStackweaverVCSConnection_token(t *testing.T) {
	g := testAccGitServerFixture(t)
	const addr, data = "stackweaver_vcs_connection.test", "data.stackweaver_vcs_connection.test"
	name := testAccName("git-token")
	config := func(token string, version int) string {
		return g.resource(name, fmt.Sprintf(`
  url                = %q
  auth_method        = "token"
  username           = %q
  token              = %q
  credential_version = %d
  ca_certificate     = %q
  test_repository    = %q
`, g.https, g.username, token, version, g.ca, g.repository)) + fmt.Sprintf(`
data "stackweaver_vcs_connection" "test" {
  organization = %[1]q
  vcs_provider = "git"
  account_name = stackweaver_vcs_connection.test.name
}

resource "stackweaver_workspace" "test" {
  organization     = %[1]q
  name             = %[2]q
  trigger_patterns = ["infra/**"]

  vcs_repo {
    identifier     = %[3]q
    branch         = "main"
    oauth_token_id = stackweaver_vcs_connection.test.id
  }
}
`, testAccOrganization(), name, g.repository)
	}
	tfresource.Test(t, tfresource.TestCase{
		TerraformVersionChecks:   writeOnlyVersions,
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(g.token, 1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrSet(addr, "verified_at"),
					tfresource.TestCheckResourceAttr(addr, "capabilities.0", "branch-listing"),
					tfresource.TestCheckResourceAttrPair(data, "id", addr, "id"),
					tfresource.TestCheckResourceAttr(data, "url", g.https),
					tfresource.TestCheckResourceAttrPair(data, "verified_at", addr, "verified_at"),
					tfresource.TestCheckResourceAttr(data, "capabilities.#", "1"),
					noSecretInState(g.token)),
			},
			{Config: config(g.token, 1), ConfigPlanChecks: expectEmptyPlan()},
			{
				Config:           strings.Replace(config(g.token, 1), fmt.Sprintf("  username           = %q\n", g.username), "", 1),
				ConfigPlanChecks: expectEmptyPlan(),
				Check:            tfresource.TestCheckResourceAttr(addr, "username", g.username),
			},
			{
				Config:           config(g.token+"-replacement", 2),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}},
				Check:            noSecretInState(g.token),
			},
			{Config: config(g.token+"-replacement", 2), ConfigPlanChecks: expectEmptyPlan()},
			{Config: config("refused", 3), ExpectError: regexp.MustCompile(`(?s)refused\s+the\s+connection's\s+credential`)},
			{Config: config(g.token, 4)},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       vcsConnectionImportID(addr),
				ImportStateVerifyIgnore: []string{"credential_version", "generate_key", "test_repository"},
			},
		},
	})
}

func vcsConnectionImportID(addr string) tfresource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		id, err := testAccStateID(s, addr)
		return testAccOrganization() + "/" + id, err
	}
}

// TestAccStackweaverVCSConnection_sshKey connects over SSH with a key of its own and pinned host keys,
// then replaces the connection to have Stackweaver generate the key.
func TestAccStackweaverVCSConnection_sshKey(t *testing.T) {
	g := testAccGitServerFixture(t)
	const addr = "stackweaver_vcs_connection.test"
	name := testAccName("git-ssh")
	own := g.resource(name, fmt.Sprintf(`
  url                = %q
  auth_method        = "ssh_key"
  generate_key       = false
  private_key        = %q
  credential_version = 1
  known_hosts        = %q
  test_repository    = %q
`, g.ssh, g.privateKey, "# pinned\n"+g.knownHosts, g.repository))
	generated := g.resource(name, fmt.Sprintf(`
  url          = %q
  auth_method  = "ssh_key"
  generate_key = true
  known_hosts  = %q
`, g.ssh, g.knownHosts))
	withHostKeys := func(keys string) string {
		return strings.Replace(generated, fmt.Sprintf("known_hosts  = %q", g.knownHosts),
			fmt.Sprintf("known_hosts  = %q", keys), 1)
	}
	_, hosts, _, _, _, err := cryptossh.ParseKnownHosts([]byte(g.knownHosts))
	if err != nil {
		t.Fatalf("reading the fixture host key: %v", err)
	}
	_, otherHostKey := testAccSSHKeyPair(t, strings.Join(hosts, ","))
	trailingSlash := g.resource(name, fmt.Sprintf(`
  url          = %q
  auth_method  = "ssh_key"
  generate_key = true
`, strings.TrimSuffix(g.ssh, "/")+"/"))
	ownWithoutVersion := strings.Replace(own, "  credential_version = 1\n", "", 1)
	tfresource.Test(t, tfresource.TestCase{
		TerraformVersionChecks:   writeOnlyVersions,
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{Config: own, Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttrSet(addr, "verified_at"),
				tfresource.TestMatchResourceAttr(addr, "public_key", regexp.MustCompile(`^ssh-ed25519 `)),
				noSecretInState(g.privateKey))},
			{Config: own, ConfigPlanChecks: expectEmptyPlan()},
			{
				Config:           generated,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)}},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckNoResourceAttr(addr, "verified_at"),
					tfresource.TestMatchResourceAttr(addr, "public_key", regexp.MustCompile(`^ssh-ed25519 `))),
			},
			{Config: generated, ConfigPlanChecks: expectEmptyPlan()},
			{Config: withHostKeys("# pinned\n" + g.knownHosts)},
			{Config: withHostKeys(otherHostKey), PlanOnly: true, ExpectError: regexp.MustCompile(`Set test_repository`)},
			{
				ResourceName: addr, ImportState: true, ImportStateIdFunc: vcsConnectionImportID(addr), ImportStateVerify: true,
				ImportStatePersist: true,
				// The import reads the lines as the server spells them, without the comment.
				ImportStateVerifyIgnore: []string{"generate_key", "known_hosts"},
			},
			{Config: ownWithoutVersion, PlanOnly: true, ExpectError: regexp.MustCompile(`Set credential_version`)},
			{
				Config:           trailingSlash,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}},
			},
			{Config: trailingSlash, ConfigPlanChecks: expectEmptyPlan()},
			{
				Config:           own,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}},
				Check:            tfresource.TestCheckResourceAttrSet(addr, "verified_at"),
			},
		},
	})
}

// TestAccStackweaverVCSConnection_public connects without a credential to the public repository of
// STACKWEAVER_ACC_GIT_PUBLIC_URL and STACKWEAVER_ACC_GIT_PUBLIC_REPOSITORY.
func TestAccStackweaverVCSConnection_public(t *testing.T) {
	g := testAccGitServerFixture(t)
	v := testAccRequireEnv(t, "STACKWEAVER_ACC_GIT_PUBLIC_URL", "STACKWEAVER_ACC_GIT_PUBLIC_REPOSITORY")
	name := testAccName("git-public")
	config := func(repository string) string {
		return g.resource(name, fmt.Sprintf(`
  url             = %q
  auth_method     = "none"
  test_repository = %q
`, v[0], repository))
	}
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{Config: config("no/such-repository.git"), ExpectError: regexp.MustCompile(`(?s)Error creating VCS connection`)},
			{Config: config(v[1]), Check: tfresource.TestCheckResourceAttrSet("stackweaver_vcs_connection.test", "verified_at")},
			{Config: config(v[1]), ConfigPlanChecks: expectEmptyPlan()},
		},
	})
}
