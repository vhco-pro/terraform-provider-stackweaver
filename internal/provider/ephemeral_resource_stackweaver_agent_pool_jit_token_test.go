// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	eschema "github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func jitTokenSchema(t *testing.T) eschema.Schema {
	t.Helper()
	var resp ephemeral.SchemaResponse
	NewAgentPoolJITTokenEphemeralResource().Schema(context.Background(), ephemeral.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.Schema
}

func TestAgentPoolJITTokenSchema(t *testing.T) {
	s := jitTokenSchema(t)
	pool := s.Attributes["agent_pool_id"]
	if pool == nil || !pool.IsRequired() {
		t.Error("agent_pool_id must be Required")
	}
	exp := s.Attributes["expires_in"]
	if exp == nil || !exp.IsOptional() || exp.IsComputed() {
		t.Error("expires_in must be Optional")
	}
	tok := s.Attributes["token"]
	if tok == nil || !tok.IsComputed() || !tok.IsSensitive() {
		t.Error("token must be Computed and Sensitive")
	}
	if a := s.Attributes["expires_at"]; a == nil || !a.IsComputed() {
		t.Error("expires_at must be Computed")
	}
	var r ephemeral.MetadataResponse
	NewAgentPoolJITTokenEphemeralResource().Metadata(context.Background(), ephemeral.MetadataRequest{ProviderTypeName: "stackweaver"}, &r)
	if r.TypeName != "stackweaver_agent_pool_jit_token" {
		t.Errorf("type name = %q", r.TypeName)
	}
}

func TestAgentPoolJITTokenExpiresInBounds(t *testing.T) {
	a, ok := jitTokenSchema(t).Attributes["expires_in"].(eschema.Int64Attribute)
	if !ok {
		t.Fatal("expires_in is not an int64 attribute")
	}
	check := func(v int64) bool {
		for _, val := range a.Validators {
			resp := &validator.Int64Response{}
			val.ValidateInt64(context.Background(), validator.Int64Request{Path: path.Root("expires_in"), ConfigValue: types.Int64Value(v)}, resp)
			if resp.Diagnostics.HasError() {
				return false
			}
		}
		return true
	}
	for v, want := range map[int64]bool{0: false, 1: true, 600: true, 3600: true, 3601: false, -5: false} {
		if got := check(v); got != want {
			t.Errorf("expires_in %d accepted = %v, want %v", v, got, want)
		}
	}
}

// openJITToken opens the ephemeral resource against a capture server and returns the result.
func openJITToken(t *testing.T, expiresIn *int64, status int, response string) (*seamRecorder, ephemeral.OpenResponse) {
	t.Helper()
	rec := &seamRecorder{status: status, response: response}
	meta := newSeamClient(t, rec)
	r := NewAgentPoolJITTokenEphemeralResource().(ephemeral.EphemeralResourceWithConfigure)
	var cresp ephemeral.ConfigureResponse
	r.Configure(context.Background(), ephemeral.ConfigureRequest{ProviderData: meta}, &cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatal(cresp.Diagnostics)
	}
	s := jitTokenSchema(t)
	ty := s.Type().TerraformType(context.Background())
	exp := tftypes.NewValue(tftypes.Number, nil)
	if expiresIn != nil {
		exp = tftypes.NewValue(tftypes.Number, *expiresIn)
	}
	raw := tftypes.NewValue(ty, map[string]tftypes.Value{
		"agent_pool_id": tftypes.NewValue(tftypes.String, "apool-1"),
		"expires_in":    exp,
		"token":         tftypes.NewValue(tftypes.String, nil),
		"expires_at":    tftypes.NewValue(tftypes.String, nil),
	})
	resp := ephemeral.OpenResponse{Result: tfsdk.EphemeralResultData{Schema: s, Raw: tftypes.NewValue(ty, nil)}}
	r.Open(context.Background(), ephemeral.OpenRequest{Config: tfsdk.Config{Schema: s, Raw: raw}}, &resp)
	return rec, resp
}

const jitTokenResponse = `{"data":{"id":"key-1","type":"agent-jit-tokens","attributes":{"token":"sw-jit-secret","expires-at":"2026-12-09T10:10:00Z"}}}`

func TestAgentPoolJITTokenOpen(t *testing.T) {
	n := int64(600)
	rec, resp := openJITToken(t, &n, http.StatusCreated, jitTokenResponse)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(rec.requests) != 1 || rec.requests[0] != "POST /api/v2/agent-pools/apool-1/jit-token" {
		t.Fatalf("requests = %v", rec.requests)
	}
	if want := `{"data":{"attributes":{"expires-in":600},"type":"agent-jit-tokens"}}`; rec.bodies[0] != want {
		t.Errorf("body = %s, want %s", rec.bodies[0], want)
	}
	var token, expiresAt types.String
	resp.Diagnostics.Append(resp.Result.GetAttribute(context.Background(), path.Root("token"), &token)...)
	resp.Diagnostics.Append(resp.Result.GetAttribute(context.Background(), path.Root("expires_at"), &expiresAt)...)
	if token.ValueString() != "sw-jit-secret" || expiresAt.ValueString() != "2026-12-09T10:10:00Z" {
		t.Errorf("result token %q expires_at %q", token.ValueString(), expiresAt.ValueString())
	}

	// Without expires_in the request carries no body, so the API's default lifetime applies.
	rec, resp = openJITToken(t, nil, http.StatusCreated, jitTokenResponse)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if rec.bodies[0] != "" {
		t.Errorf("a token without expires_in sent %s", rec.bodies[0])
	}
}

func TestAgentPoolJITTokenOpenRefused(t *testing.T) {
	n := int64(60)
	_, resp := openJITToken(t, &n, http.StatusForbidden,
		`{"errors":[{"status":"403","title":"Forbidden","detail":"a just-in-time token cannot mint another"}]}`)
	if !resp.Diagnostics.HasError() {
		t.Fatal("a refused mint returned no error")
	}
	if d := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(d, "a just-in-time token cannot mint another") {
		t.Errorf("error %q lost the API sentence", d)
	}
}

// --- acceptance tests ---

// TestAccStackweaverAgentPoolJITToken_basic opens the token in a terraform_data provisioner,
// starts a launcher with it, checks that a second registration with the same token is refused,
// and that neither the ephemeral resource nor the token appears in state.
func TestAccStackweaverAgentPoolJITToken_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	// STACKWEAVER_ACC_LAUNCHER is the stackweaver-launcher binary, configured through its
	// environment for the slot (driver and job images); the test adds the server, the token and
	// the pool.
	vals := testAccRequireEnv(t, "STACKWEAVER_ACC_LAUNCHER")
	launcher := vals[0]
	pool := testAccAgentPoolFixture(t)
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	logFile := filepath.Join(dir, "launcher.log")
	pidFile := filepath.Join(dir, "launcher.pid")
	address := "https://" + strings.TrimSpace(os.Getenv("TFE_HOSTNAME"))
	// A name of its own: without one the launcher takes the host's name, which the launcher of an
	// earlier run may still hold, and the API then refuses the registration.
	launcherName := testAccName("jit")

	config := fmt.Sprintf(`
ephemeral "stackweaver_agent_pool_jit_token" "test" {
  agent_pool_id = %[1]q
  expires_in    = 600
}

resource "terraform_data" "launch" {
  provisioner "local-exec" {
    command = <<-EOT
      umask 077
      printf '%%s' "$TOKEN" > %[2]q
      STACKWEAVER_TOKEN="$TOKEN" STACKWEAVER_SERVER=%[3]q RUNNER_AGENT_POOL_ID=%[1]q RUNNER_NAME=%[7]q RUNNER_HEALTH_ADDR=off nohup timeout 120 %[4]q --single > %[5]q 2>&1 &
      echo $! > %[6]q
    EOT
    environment = {
      TOKEN = ephemeral.stackweaver_agent_pool_jit_token.test.token
    }
  }
}
`, pool, tokenFile, address, launcher, logFile, pidFile, launcherName)

	// Stop only the launcher this test started, by the pid the provisioner recorded.
	stopFirst := func() {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		var pid int
		if _, err := fmt.Sscan(string(b), &pid); err != nil || pid <= 0 {
			return
		}
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Signal(os.Interrupt)
		}
	}
	t.Cleanup(stopFirst)

	// Terraform's working directory lives under workDir, so the check can read the persisted state
	// files themselves, not only the state the test framework shows.
	workDir := t.TempDir()

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		WorkingDir:               workDir,
		Steps: []tfresource.TestStep{
			{
				Config: config,
				Check: func(s *terraform.State) error {
					token, err := os.ReadFile(tokenFile)
					if err != nil || len(token) == 0 {
						return fmt.Errorf("the provisioner wrote no token: %w", err)
					}
					if err := testAccWaitLauncherRegistered(t, pool); err != nil {
						return err
					}
					// A second launcher with the same token is refused: the API answers its
					// registration with 401 "invalid or revoked API token", which the launcher logs
					// while it retries. Both launchers run without a health server, so neither can
					// fail on a port the other holds.
					ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
					defer cancel()
					second := exec.CommandContext(ctx, launcher, "--single")
					second.Env = append(os.Environ(), "STACKWEAVER_TOKEN="+string(token), "STACKWEAVER_SERVER="+address, "RUNNER_AGENT_POOL_ID="+pool, "RUNNER_NAME="+launcherName, "RUNNER_HEALTH_ADDR=off")
					out := &syncBuffer{}
					second.Stdout, second.Stderr = out, out
					if err := second.Start(); err != nil {
						return fmt.Errorf("starting a second launcher: %w", err)
					}
					exited := make(chan error, 1)
					go func() { exited <- second.Wait() }()
					refused := false
				wait:
					for {
						select {
						case <-exited:
							break wait
						case <-ctx.Done():
							break wait
						case <-time.After(500 * time.Millisecond):
							if strings.Contains(out.String(), "invalid or revoked API token") {
								refused = true
								break wait
							}
						}
					}
					cancel()
					if !refused && strings.Contains(out.String(), "invalid or revoked API token") {
						refused = true
					}
					if !refused {
						return fmt.Errorf("a second launcher with the same token was not refused within 60 seconds: %s", out.String())
					}
					stopFirst()

					// Neither the ephemeral resource nor the token is in state.
					for name, rs := range s.RootModule().Resources {
						if strings.Contains(name, "stackweaver_agent_pool_jit_token") {
							return fmt.Errorf("state holds %s", name)
						}
						for _, v := range rs.Primary.Attributes {
							if strings.Contains(v, string(token)) {
								return fmt.Errorf("state of %s holds the token", name)
							}
						}
					}
					raw, err := json.Marshal(s)
					if err != nil {
						return err
					}
					if bytes.Contains(raw, token) {
						return fmt.Errorf("the state document holds the token")
					}
					// The persisted state files, with every instance's provider-private state
					// decoded, hold neither the token nor the ephemeral resource.
					return testAccStateFilesClean(workDir, token, "stackweaver_agent_pool_jit_token")
				},
			},
		},
	})
}

// testAccStateFilesClean reports whether a Terraform state file under dir holds secret, in its
// text or in the base64 provider-private state of any instance, or stores a resource of type
// forbidden. It finds the state files by name and never prints secret.
func testAccStateFilesClean(dir string, secret []byte, forbidden string) error {
	found := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "providers" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.Contains(d.Name(), ".tfstate") {
			return nil
		}
		found++
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(raw, secret) {
			return fmt.Errorf("state file %s holds the token", p)
		}
		var doc struct {
			Resources []struct {
				Type      string `json:"type"`
				Instances []struct {
					Private string `json:"private"`
				} `json:"instances"`
			} `json:"resources"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("decoding state file %s: %w", p, err)
		}
		for _, r := range doc.Resources {
			// A resource that depends on the ephemeral one names it in its dependencies; only an
			// entry of that type would mean it was stored.
			if r.Type == forbidden {
				return fmt.Errorf("state file %s stores a %s", p, forbidden)
			}
			for _, i := range r.Instances {
				private, err := base64.StdEncoding.DecodeString(i.Private)
				if err != nil {
					return fmt.Errorf("decoding the private state in %s: %w", p, err)
				}
				if bytes.Contains(private, secret) {
					return fmt.Errorf("the private state in %s holds the token", p)
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if found == 0 {
		return fmt.Errorf("no state file under %s", dir)
	}
	return nil
}

// testAccWaitLauncherRegistered waits, bounded, until a launcher of pool appears in the
// organization's runners.
func testAccWaitLauncherRegistered(t *testing.T, pool string) error {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		doc := testAccAPI(t, http.MethodGet, "/organizations/"+testAccOrganization()+"/runners", nil)
		data, _ := doc["data"].([]any)
		for _, d := range data {
			m, _ := d.(map[string]any)
			attrs, _ := m["attributes"].(map[string]any)
			if attrs["agent-pool-id"] == pool {
				return nil
			}
		}
		time.Sleep(3 * time.Second)
	}
	return fmt.Errorf("no launcher of pool %s registered within 90 seconds", pool)
}

// syncBuffer is a bytes.Buffer safe for a process writing to it while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestAccStackweaverAgentPoolJITToken_refused proves the permission rule (R-9 F-05): a credential
// whose user may not manage the organization's agent pools cannot mint a token, and the API's
// sentence reaches the diagnostic unchanged.
func TestAccStackweaverAgentPoolJITToken_refused(t *testing.T) {
	testAccRunnerPreCheck(t)
	tokens := testAccRequireEnv(t, "STACKWEAVER_ACC_MEMBER_TOKEN", "STACKWEAVER_ACC_MEMBER_RUNNER_TOKEN")
	pool := testAccAgentPoolFixture(t)
	config := func(token string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  token = %q
}

ephemeral "stackweaver_agent_pool_jit_token" "test" {
  agent_pool_id = %q
}

resource "terraform_data" "use" {
  provisioner "local-exec" {
    command     = "true"
    environment = { TOKEN = ephemeral.stackweaver_agent_pool_jit_token.test.token }
  }
}
`, token, pool)
	}
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				// A member's own token: the user may not manage the organization's agent pools.
				Config:      config(tokens[0]),
				ExpectError: regexp.MustCompile(`You\s+do\s+not\s+have\s+permission\s+to\s+manage\s+agent\s+pools`),
			},
			{
				// The same member's organization key scoped to runner:register passes the scope
				// check and fails the owner-permission check (R-10 F-06).
				Config:      config(tokens[1]),
				ExpectError: regexp.MustCompile(`the\s+owner\s+of\s+this\s+key\s+may\s+not\s+manage\s+the\s+organization's\s+agent\s+pools`),
			},
		},
	})
}
