// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

// Acceptance harness for the native stackweaver_* surface.
//
// The muxed provider is served under the provider name "stackweaver" (the framework provider's
// type name), so configurations use stackweaver_* resource types directly. The tests read
// TFE_HOSTNAME, TFE_TOKEN and STACKWEAVER_ACC_ORGANIZATION. The provider speaks HTTPS only, so
// against a Stackweaver worktree slot TFE_HOSTNAME points at a TLS terminator in front of the
// slot's API port, with its certificate trusted through SSL_CERT_DIR.
//
// Fixtures that no resource under test provides are created through the API with testAccAPI and
// deleted with t.Cleanup; a test deletes only what it created, and restores exactly the values it
// changed on objects it did not create.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testAccStackweaverProviders serves the muxed provider under the name "stackweaver".
func testAccStackweaverProviders() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"stackweaver": testAccMuxedProviders["tfe"],
	}
}

// testAccStackweaverPreCheck skips the test, with a message naming what is missing, unless the
// connection variables every acceptance test needs are set.
func testAccStackweaverPreCheck(t *testing.T) {
	t.Helper()
	testAccRequireEnv(t, "TFE_HOSTNAME", "TFE_TOKEN", "STACKWEAVER_ACC_ORGANIZATION")
}

// testAccRequireEnv returns the values of the named environment variables, or skips the test with
// a message naming every unset one. Every test runs when evidence is recorded.
func testAccRequireEnv(t *testing.T, names ...string) []string {
	t.Helper()
	values := make([]string, len(names))
	var missing []string
	for i, name := range names {
		values[i] = strings.TrimSpace(os.Getenv(name))
		if values[i] == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		_, runner := testAccRunnerTests.Load(t.Name())
		if missingFixtureAction(os.Getenv("TF_ACC") != "", runner) == fixtureFail {
			t.Fatalf("missing fixture: set %s; a runner acceptance run does not skip a test it selected", strings.Join(missing, ", "))
		}
		t.Skipf("skipping: set %s to run this acceptance test", strings.Join(missing, ", "))
	}
	return values
}

// fixtureAction is what testAccRequireEnv does about a missing fixture.
type fixtureAction int

const (
	fixtureSkip fixtureAction = iota
	fixtureFail
)

// testAccRunnerTests holds the names of the runner acceptance tests, registered by
// testAccRunnerPreCheck.
var testAccRunnerTests sync.Map

// missingFixtureAction decides about a missing fixture: in an enabled acceptance run, a runner test
// fails, so a run cannot pass without exercising its criteria (R-17 F-04); every other case skips.
func missingFixtureAction(acc, runner bool) fixtureAction {
	if acc && runner {
		return fixtureFail
	}
	return fixtureSkip
}

// testAccOrganization is the organization the acceptance tests work in.
func testAccOrganization() string {
	return strings.TrimSpace(os.Getenv("STACKWEAVER_ACC_ORGANIZATION"))
}

// testAccRunID is short and fixed for one test process, so a configuration helper's object names stay
// the same across a test's steps and differ from an earlier, interrupted run's.
var testAccRunID = strconv.FormatInt(time.Now().UnixNano()%2176782336, 36)

// testAccRunNames makes the fixed "tf-acc-" object names in a configuration unique to this test
// process, so an object an interrupted run left behind cannot collide with a new run's (R-6 F-02).
func testAccRunNames(config string) string {
	return strings.ReplaceAll(config, `"tf-acc-`, `"tf-acc-`+testAccRunID+`-`)
}

// testAccName returns a unique name for an object a test creates.
func testAccName(prefix string) string {
	return fmt.Sprintf("tf-acc-%s-%d", prefix, time.Now().UnixNano())
}

// testAccAPI sends one JSON:API request to the Stackweaver API with the TFE_TOKEN credential and
// returns the decoded response document, failing the test on a transport error or a non-2xx
// answer. doc may be nil. path is relative to /api/v2.
func testAccAPI(t *testing.T, method, path string, doc any) map[string]any {
	t.Helper()
	out, status, err := testAccAPIRaw(method, path, doc, os.Getenv("TFE_TOKEN"))
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if status < 200 || status >= 300 {
		t.Fatalf("%s %s: status %d: %v", method, path, status, out)
	}
	return out
}

// testAccAPIRaw sends one JSON:API request with the given token and returns the decoded body and
// the status, without judging the status, for tests that expect a refusal.
func testAccAPIRaw(method, path string, doc any, token string) (map[string]any, int, error) {
	var body io.Reader
	if doc != nil {
		b, err := json.Marshal(doc)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	url := "https://" + strings.TrimSpace(os.Getenv("TFE_HOSTNAME")) + "/api/v2" + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.api+json")
	if doc != nil {
		req.Header.Set("Content-Type", "application/vnd.api+json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	out := map[string]any{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, resp.StatusCode, fmt.Errorf("decoding %q: %w", raw, err)
		}
	}
	return out, resp.StatusCode, nil
}

// testAccCreate creates an object through the API, registers its deletion at deletePath (with
// "%s" replaced by the new id) for the end of the test, and returns the new id.
func testAccCreate(t *testing.T, path, jsonapiType string, attributes, relationships map[string]any, deletePath string) string {
	t.Helper()
	data := map[string]any{"type": jsonapiType, "attributes": attributes}
	if relationships != nil {
		data["relationships"] = relationships
	}
	out := testAccAPI(t, http.MethodPost, path, map[string]any{"data": data})
	id := testAccDataString(out, "id")
	if id == "" {
		t.Fatalf("POST %s returned no id: %v", path, out)
	}
	t.Cleanup(func() {
		_, _, _ = testAccAPIRaw(http.MethodDelete, fmt.Sprintf(deletePath, id), nil, os.Getenv("TFE_TOKEN"))
	})
	return id
}

// testAccDataString reads data.<key> from a JSON:API document.
func testAccDataString(doc map[string]any, key string) string {
	data, _ := doc["data"].(map[string]any)
	v, _ := data[key].(string)
	return v
}

// testAccAttribute reads data.attributes.<key> from a JSON:API document.
func testAccAttribute(doc map[string]any, key string) any {
	data, _ := doc["data"].(map[string]any)
	attrs, _ := data["attributes"].(map[string]any)
	return attrs[key]
}

// testAccRelationshipID reads data.relationships.<name>.data.id from a JSON:API document.
func testAccRelationshipID(doc map[string]any, name string) string {
	data, _ := doc["data"].(map[string]any)
	rels, _ := data["relationships"].(map[string]any)
	rel, _ := rels[name].(map[string]any)
	inner, _ := rel["data"].(map[string]any)
	v, _ := inner["id"].(string)
	return v
}

// TestAccStackweaverHarness checks that the harness skips cleanly without TF_ACC and the
// connection variables, and that the stackweaver provider factory starts.
func TestAccStackweaverHarness(t *testing.T) {
	factories := testAccStackweaverProviders()
	server, err := factories["stackweaver"]()
	if err != nil {
		t.Fatalf("starting the stackweaver provider: %v", err)
	}
	if server == nil {
		t.Fatal("the stackweaver provider factory returned no server")
	}
	if os.Getenv("TF_ACC") == "" {
		t.Skip("skipping the live part: TF_ACC is not set")
	}
	testAccStackweaverPreCheck(t)
}

// testAccIDs collects the ids a resource address held across a test's steps, so a destroy check
// also covers the objects a replacement step left behind.
type testAccIDs struct{ ids []string }

// record is a step check that adds addr's current id.
func (c *testAccIDs) record(addr string) func(*terraform.State) error {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not in state", addr)
		}
		for _, id := range c.ids {
			if id == rs.Primary.ID {
				return nil
			}
		}
		c.ids = append(c.ids, rs.Primary.ID)
		return nil
	}
}

// gone is a CheckDestroy that reads every recorded id at prefix+id from the API and requires 404.
func (c *testAccIDs) gone(prefix string) func(*terraform.State) error {
	return func(*terraform.State) error {
		if len(c.ids) == 0 {
			return fmt.Errorf("no %s id was recorded", prefix)
		}
		for _, id := range c.ids {
			_, status, err := testAccAPIRaw(http.MethodGet, prefix+id, nil, os.Getenv("TFE_TOKEN"))
			if err != nil {
				return fmt.Errorf("reading %s%s after destroy: %w", prefix, id, err)
			}
			if status != http.StatusNotFound {
				return fmt.Errorf("%s%s answers %d after destroy, want 404", prefix, id, status)
			}
		}
		return nil
	}
}

// testAccSlotSQL runs one statement in the Stackweaver worktree slot's own database, named by
// STACKWEAVER_ACC_SLOT_DB (sw_wt_<N>, never slot 0's), through the shared Postgres container. Tests
// use it only to store a row an older Stackweaver accepted and the current API refuses, and only on
// rows they created.
func testAccSlotSQL(t *testing.T, statement string) string {
	t.Helper()
	db := testAccRequireEnv(t, "STACKWEAVER_ACC_SLOT_DB")[0]
	if !slotDBName.MatchString(db) {
		t.Fatalf("STACKWEAVER_ACC_SLOT_DB = %q, want a worktree slot database sw_wt_<N> with N >= 1", db)
	}
	out, err := exec.CommandContext(context.Background(), "docker", "exec", "-i", "postgres", "psql", "-U", "iac", "-d", db, "-tAq",
		"-v", "ON_ERROR_STOP=1", "-c", statement).CombinedOutput()
	if err != nil {
		t.Fatalf("psql in %s: %v: %s", db, err, out)
	}
	return strings.TrimSpace(string(out))
}

var slotDBName = regexp.MustCompile(`^sw_wt_[1-9]\d*$`)

// testAccProviderReleaseURL is where a released provider version's assets are published. The Terraform
// Registry serves only 0.1.0 to 0.4.1 until the owner resyncs it, so later versions come from here.
const testAccProviderReleaseURL = "https://github.com/vhco-pro/terraform-provider-stackweaver/releases/download/v%[1]s/terraform-provider-stackweaver_%[1]s_%[2]s"

// testAccVerifySum checks data against the line for name in a goreleaser SHA256SUMS file.
func testAccVerifySum(sums []byte, name string, data []byte) error {
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			want = f[0]
		}
	}
	if want == "" {
		return fmt.Errorf("SHA256SUMS has no line for %s", name)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("%s has SHA-256 %s, SHA256SUMS says %s", name, got, want)
	}
	return nil
}

// testAccDownload fetches url, failing the test on any error or a non-200 answer.
func testAccDownload(t *testing.T, url string) []byte {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec,noctx // a fixed release URL in a test helper
	if err != nil {
		t.Fatalf("downloading %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("downloading %s: status %d, %v", url, resp.StatusCode, err)
	}
	return b
}

// testAccTerraformPlatform is the platform the Terraform under test installs providers for. It differs
// from this test binary's where the host runs an amd64 Terraform on arm64. The Terraform is the one
// terraform-plugin-testing picks: TF_ACC_TERRAFORM_PATH, or the one on PATH unless
// TF_ACC_TERRAFORM_VERSION names a version. One it downloads itself has this binary's platform.
func testAccTerraformPlatform(t *testing.T) string {
	t.Helper()
	terraformPath := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if terraformPath == "" && os.Getenv("TF_ACC_TERRAFORM_VERSION") == "" {
		terraformPath, _ = exec.LookPath("terraform")
	}
	if terraformPath == "" {
		return runtime.GOOS + "_" + runtime.GOARCH
	}
	out, err := exec.CommandContext(t.Context(), terraformPath, "version", "-json").Output()
	if err != nil {
		t.Fatalf("asking %s for its platform: %v", terraformPath, err)
	}
	var version struct {
		Platform string `json:"platform"`
	}
	if err := json.Unmarshal(out, &version); err != nil || version.Platform == "" {
		t.Fatalf("%s version -json names no platform: %v: %s", terraformPath, err, out)
	}
	return version.Platform
}

// TestTerraformPlatform pins that the mirror follows Terraform and not the test binary.
func TestTerraformPlatform(t *testing.T) {
	t.Setenv("TF_ACC_TERRAFORM_VERSION", "")
	fake := filepath.Join(t.TempDir(), "terraform")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho '{\"platform\":\"plan9_mips\"}'\n"), 0o755); err != nil { //nolint:gosec // an executable
		t.Fatal(err)
	}
	t.Setenv("TF_ACC_TERRAFORM_PATH", fake)
	if got := testAccTerraformPlatform(t); got != "plan9_mips" {
		t.Errorf("platform = %s, want the one Terraform reports", got)
	}
	t.Setenv("TF_ACC_TERRAFORM_PATH", "")
	t.Setenv("TF_ACC_TERRAFORM_VERSION", "1.17.3")
	if got, want := testAccTerraformPlatform(t), runtime.GOOS+"_"+runtime.GOARCH; got != want {
		t.Errorf("platform of a downloaded Terraform = %s, want %s", got, want)
	}
}

// testAccProviderMirror builds a filesystem mirror holding the given released provider versions for
// Terraform's platform, each zip checked against its release's SHA256SUMS, and points TF_CLI_CONFIG_FILE at a CLI
// configuration that installs vhco-pro/stackweaver from that mirror or, for a version not in it, from the
// Registry, and every other provider from the Registry. A test needing an old provider calls it before
// resource.Test, and names the version in ExternalProviders.
func testAccProviderMirror(t *testing.T, versions ...string) {
	t.Helper()
	platform := testAccTerraformPlatform(t)
	root := t.TempDir()
	dir := filepath.Join(root, "registry.terraform.io", "vhco-pro", "stackweaver")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		zipName := "terraform-provider-stackweaver_" + v + "_" + platform + ".zip"
		sums := testAccDownload(t, fmt.Sprintf(testAccProviderReleaseURL, v, "SHA256SUMS"))
		data := testAccDownload(t, fmt.Sprintf(testAccProviderReleaseURL, v, platform+".zip"))
		if err := testAccVerifySum(sums, zipName, data); err != nil {
			t.Fatalf("provider %s: %v", v, err)
		}
		if err := os.WriteFile(filepath.Join(dir, zipName), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := filepath.Join(root, "terraformrc")
	body := fmt.Sprintf(`provider_installation {
  filesystem_mirror {
    path    = %q
    include = ["registry.terraform.io/vhco-pro/stackweaver"]
  }
  direct {}
}
`, root)
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TF_CLI_CONFIG_FILE", cfg)
}

// TestProviderMirrorRefusesWrongSum pins T9: a zip whose SHA-256 differs from SHA256SUMS, or one the
// file does not list, is refused.
func TestProviderMirrorRefusesWrongSum(t *testing.T) {
	data := []byte("provider zip")
	sum := sha256.Sum256(data)
	sums := []byte(hex.EncodeToString(sum[:]) + "  terraform-provider-stackweaver_0.7.2_linux_amd64.zip\n")
	if err := testAccVerifySum(sums, "terraform-provider-stackweaver_0.7.2_linux_amd64.zip", data); err != nil {
		t.Errorf("matching sum refused: %v", err)
	}
	if err := testAccVerifySum(sums, "terraform-provider-stackweaver_0.7.2_linux_amd64.zip", []byte("tampered")); err == nil {
		t.Error("a tampered zip was accepted")
	}
	if err := testAccVerifySum(sums, "terraform-provider-stackweaver_0.7.1_linux_amd64.zip", data); err == nil {
		t.Error("a zip SHA256SUMS does not list was accepted")
	}
}
