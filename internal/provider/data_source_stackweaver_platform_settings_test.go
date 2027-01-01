// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const platformSettingsTestNoMirror = `{"data":{"id":"platform","type":"platform-settings","attributes":{
  "organization-creation":"everyone",
  "deployment":{"images-allowed-registries":["ghcr.io"],"hosted-default-max-concurrent-jobs":4,"run-timeout-default":3600,"sync-timeout":600,"job-log-max-bytes":10485760,"cache-size-limit":1073741824,
    "runner-rate-limit":{"rps":20,"burst":40},"job-rate-limit":{"rps":5,"burst":10},"mirror":null}}}}`

const platformSettingsTestMirror = `{"data":{"id":"platform","type":"platform-settings","attributes":{
  "organization-creation":"admins",
  "deployment":{"images-allowed-registries":[],"hosted-default-max-concurrent-jobs":0,"run-timeout-default":7200,"sync-timeout":300,"job-log-max-bytes":1,"cache-size-limit":2,
    "runner-rate-limit":{"rps":1,"burst":2},"job-rate-limit":{"rps":3,"burst":4},
    "mirror":{"tofu-releases-url":"https://mirror.example/tofu","tofu-version-index-url":"https://mirror.example/index.json","provider-network-mirror":"https://mirror.example/providers/",
      "galaxy-servers":[{"name":"internal","url":"https://galaxy.example/","has-token":true}],
      "pip-index-url":"https://pypi.example/simple","pip-trusted-host":"pypi.example","http-proxy":"","https-proxy":"http://proxy.example:3128","no-proxy":"localhost","has-ca-certificates":true}}}}}`

func TestPlatformSettingsDataSourceSchema(t *testing.T) {
	s := platformDataSourceSchema(t, NewPlatformSettingsDataSource())
	dep, ok := s.Attributes["deployment"].(dsschema.SingleNestedAttribute)
	if !ok {
		t.Fatal("deployment is not a single nested attribute")
	}
	for _, k := range []string{
		"images_allowed_registries", "hosted_default_max_concurrent_jobs", "provider_lock_mode_default",
		"run_timeout_default", "sync_timeout", "job_log_max_bytes", "cache_size_limit",
		"registry_storage_limit", "registry_max_concurrent_publishes", "registry_max_concurrent_publishes_per_organization", "storage_quota",
		"runner_rate_limit", "job_rate_limit", "mirror",
	} {
		if _, ok := dep.Attributes[k]; !ok {
			t.Errorf("deployment has no %q", k)
		}
	}
	mirror, ok := dep.Attributes["mirror"].(dsschema.SingleNestedAttribute)
	if !ok {
		t.Fatal("deployment.mirror is not a single nested attribute")
	}
	for k := range mirror.Attributes {
		if strings.Contains(k, "token") && k != "has_token" || k == "ca_certificates" {
			t.Errorf("mirror carries a secret attribute %q", k)
		}
	}
	if _, ok := mirror.Attributes["has_ca_certificates"]; !ok {
		t.Error("mirror has no has_ca_certificates")
	}
	servers, ok := mirror.Attributes["galaxy_servers"].(dsschema.ListNestedAttribute)
	if !ok {
		t.Fatal("mirror.galaxy_servers is not a list nested attribute")
	}
	if _, ok := servers.NestedObject.Attributes["has_token"]; !ok {
		t.Error("galaxy_servers has no has_token")
	}
	if _, ok := servers.NestedObject.Attributes["token"]; ok {
		t.Error("galaxy_servers carries a token")
	}
}

func TestPlatformSettingsDataSourceRead(t *testing.T) {
	body := platformSettingsTestNoMirror
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) { return 200, body })
	ds := NewPlatformSettingsDataSource()

	st, diags := platformDataSourceRead(t, ds, c, nil)
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/platform/settings" {
		t.Fatalf("requests = %v", got)
	}
	dep := path.Root("deployment")
	if v := platformStateValue[types.String](t, st, path.Root("organization_creation")); v.ValueString() != "everyone" {
		t.Errorf("organization_creation = %s", v)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("run_timeout_default")); v.ValueInt64() != 3600 {
		t.Errorf("run_timeout_default = %s", v)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("cache_size_limit")); v.ValueInt64() != 1073741824 {
		t.Errorf("cache_size_limit = %s", v)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("runner_rate_limit").AtName("burst")); v.ValueInt64() != 40 {
		t.Errorf("runner_rate_limit.burst = %s", v)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("job_rate_limit").AtName("rps")); v.ValueInt64() != 5 {
		t.Errorf("job_rate_limit.rps = %s", v)
	}
	if v := platformStateValue[types.List](t, st, dep.AtName("images_allowed_registries")); len(v.Elements()) != 1 {
		t.Errorf("images_allowed_registries = %s", v)
	}
	if v := platformStateValue[types.Object](t, st, dep.AtName("mirror")); !v.IsNull() {
		t.Fatalf("mirror = %s, want null without a mirror", v)
	}
	for _, k := range []string{"registry_storage_limit", "registry_max_concurrent_publishes", "registry_max_concurrent_publishes_per_organization", "storage_quota"} {
		if v := platformStateValue[types.Int64](t, st, dep.AtName(k)); !v.IsNull() {
			t.Errorf("%s = %s on an older API, want null", k, v)
		}
	}

	body = `{"data":{"id":"platform","type":"platform-settings","attributes":{
  "organization-creation":"everyone",
  "deployment":{"images-allowed-registries":[],"hosted-default-max-concurrent-jobs":4,"run-timeout-default":3600,"sync-timeout":600,"job-log-max-bytes":10485760,"cache-size-limit":1073741824,
    "registry-storage-limit":53687091200,"registry-max-concurrent-publishes":4,"registry-max-concurrent-publishes-per-organization":2,"storage-quota":0,
    "runner-rate-limit":{"rps":20,"burst":40},"job-rate-limit":{"rps":5,"burst":10},"mirror":null}}}}`
	st, diags = platformDataSourceRead(t, ds, c, nil)
	if diags.HasError() {
		t.Fatalf("read with registry deployment limits: %v", diags)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("registry_storage_limit")); v.ValueInt64() != 53687091200 {
		t.Errorf("registry_storage_limit = %s, want 53687091200", v)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("storage_quota")); v.IsNull() || v.ValueInt64() != 0 {
		t.Errorf("storage_quota = %s, want 0", v)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("registry_max_concurrent_publishes")); v.ValueInt64() != 4 {
		t.Errorf("registry_max_concurrent_publishes = %s, want 4", v)
	}
	if v := platformStateValue[types.Int64](t, st, dep.AtName("registry_max_concurrent_publishes_per_organization")); v.ValueInt64() != 2 {
		t.Errorf("registry_max_concurrent_publishes_per_organization = %s, want 2", v)
	}

	body = platformSettingsTestMirror
	st, diags = platformDataSourceRead(t, ds, c, nil)
	if diags.HasError() {
		t.Fatalf("read with a mirror: %v", diags)
	}
	m := dep.AtName("mirror")
	if v := platformStateValue[types.Bool](t, st, m.AtName("has_ca_certificates")); !v.ValueBool() {
		t.Error("has_ca_certificates = false")
	}
	if v := platformStateValue[types.Bool](t, st, m.AtName("galaxy_servers").AtListIndex(0).AtName("has_token")); !v.ValueBool() {
		t.Error("galaxy_servers[0].has_token = false")
	}
	if v := platformStateValue[types.String](t, st, m.AtName("https_proxy")); v.ValueString() != "http://proxy.example:3128" {
		t.Errorf("https_proxy = %s", v)
	}
	if v := platformStateValue[types.String](t, st, m.AtName("http_proxy")); v.ValueString() != "" || v.IsNull() {
		t.Errorf("http_proxy = %s, want the empty string the API sends", v)
	}
	if v := platformStateValue[types.List](t, st, dep.AtName("images_allowed_registries")); v.IsNull() || len(v.Elements()) != 0 {
		t.Errorf("images_allowed_registries = %s, want an empty list", v)
	}
}

func testAccPlatformSettingsConfig() string {
	return `data "stackweaver_platform_settings" "test" {}`
}

// TestAccStackweaverPlatformSettingsDataSource_basic proves AC-04 on a slot: run_timeout_default
// matches the API, and mirror is null unless STACKWEAVER_ACC_MIRROR=1.
func TestAccStackweaverPlatformSettingsDataSource_basic(t *testing.T) {
	testAccPlatformPreCheck(t)
	addr := "data.stackweaver_platform_settings.test"
	withMirror := os.Getenv("STACKWEAVER_ACC_MIRROR") == "1"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: testAccPlatformSettingsConfig(),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrSet(addr, "organization_creation"),
					func(s *terraform.State) error {
						out := testAccAPI(t, http.MethodGet, "/platform/settings", nil)
						deployment, _ := testAccAttribute(out, "deployment").(map[string]any)
						want, _ := deployment["run-timeout-default"].(float64)
						return tfresource.TestCheckResourceAttr(addr, "deployment.run_timeout_default", strconv.FormatInt(int64(want), 10))(s)
					},
					func(s *terraform.State) error {
						if withMirror {
							return nil
						}
						return tfresource.TestCheckNoResourceAttr(addr, "deployment.mirror.has_ca_certificates")(s)
					},
				),
			},
		},
	})
}

// platformNoSecretCheck fails when the `terraform show -json` state contains any of secrets.
type platformNoSecretCheck struct{ secrets []string }

func (c platformNoSecretCheck) CheckState(_ context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	raw, err := json.Marshal(req.State)
	if err != nil {
		resp.Error = err
		return
	}
	for _, s := range c.secrets {
		if s != "" && strings.Contains(string(raw), s) {
			resp.Error = fmt.Errorf("the state contains the secret value %q", s)
			return
		}
	}
}

// TestAccStackweaverPlatformSettingsDataSource_mirror proves the mirror half of AC-04 against a slot
// API started with STACKWEAVER_GALAXY_SERVERS, its server's STACKWEAVER_GALAXY_SERVER_<NAME>_TOKEN,
// STACKWEAVER_JOB_CA_FILE and STACKWEAVER_JOB_HTTPS_PROXY=http://user:secret@proxy.example:3128.
// The test reads the same variables to know which values must not reach the state.
func TestAccStackweaverPlatformSettingsDataSource_mirror(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_MIRROR", "STACKWEAVER_GALAXY_SERVERS", "STACKWEAVER_JOB_CA_FILE")
	if v[0] != "1" {
		t.Skip("skipping: set STACKWEAVER_ACC_MIRROR=1 against a slot API started with the mirror variables")
	}
	// STACKWEAVER_GALAXY_SERVERS holds name=url pairs; the first server's token is checked.
	name, _, _ := strings.Cut(strings.TrimSpace(strings.Split(v[1], ",")[0]), "=")
	name = strings.TrimSpace(name)
	tokenVar := "STACKWEAVER_GALAXY_SERVER_" + strings.ToUpper(name) + "_TOKEN"
	galaxyToken := testAccRequireEnv(t, tokenVar)[0]
	pem, err := os.ReadFile(v[2])
	if err != nil {
		t.Fatalf("reading STACKWEAVER_JOB_CA_FILE: %v", err)
	}
	// One line of the bundle is enough to find it in the JSON, where newlines are escaped.
	var pemLine string
	for _, line := range strings.Split(string(pem), "\n") {
		if l := strings.TrimSpace(line); len(l) > 20 && !strings.HasPrefix(l, "-----") {
			pemLine = l
			break
		}
	}
	addr := "data.stackweaver_platform_settings.test"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: testAccPlatformSettingsConfig(),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "deployment.mirror.has_ca_certificates", "true"),
					tfresource.TestCheckResourceAttr(addr, "deployment.mirror.galaxy_servers.0.has_token", "true"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					platformNoSecretCheck{secrets: []string{galaxyToken, pemLine, "secret"}},
				},
			},
		},
	})
}
