// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// agentPoolDataSourceRead reads the forked agent pool data source with config, the way
// Terraform's plan drives an SDKv2 data source.
func agentPoolDataSourceRead(t *testing.T, meta ConfiguredClient, config map[string]any) (*sdkterraform.InstanceState, diag.Diagnostics) {
	t.Helper()
	r := dataSourceTFEAgentPool()
	raw := ctyConfigOf(t, r.CoreConfigSchema().ImpliedType(), config)
	d, err := r.Diff(context.Background(), &sdkterraform.InstanceState{RawConfig: raw}, sdkterraform.NewResourceConfigRaw(config), meta)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if d == nil {
		d = &sdkterraform.InstanceDiff{}
	}
	d.RawConfig = raw
	return r.ReadDataApply(context.Background(), d, meta)
}

func TestAgentPoolDataSourceNativeSchema(t *testing.T) {
	s := dataSourceTFEAgentPool().Schema
	for _, k := range []string{
		"keep_failed_jobs_for", "cpu_limit", "memory_limit", "limits_required", "local_readthrough",
		"pending_by_engine", "capacity", "in_flight", "headroom",
	} {
		a, ok := s[k]
		if !ok {
			t.Errorf("attribute %s is missing", k)
			continue
		}
		if !a.Computed || a.Optional || a.Required {
			t.Errorf("attribute %s must be Computed only", k)
		}
	}
	if dataSourceTFEAgentPool().ReadContext == nil {
		t.Error("the agent pool data source read must be a ReadContext, so it can return a warning")
	}
}

func TestAgentPoolDataSourceReadsNativeSettingsAndQueueDepth(t *testing.T) {
	api := &agentPoolAPI{name: "pool-a", orgScoped: true, native: map[string]any{
		"keep-failed-jobs-for": 3600, "cpu-limit": "500m", "memory-limit": "1Gi",
		"limits-required": true, "local-readthrough": false,
	}}
	meta := startAgentPoolAPI(t, api)

	state, diags := agentPoolDataSourceRead(t, meta, map[string]any{"name": "pool-a", "organization": "acme"})
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v, want none", diags)
	}
	want := map[string]string{
		"id": "apool-1", "keep_failed_jobs_for": "3600", "cpu_limit": "500m", "memory_limit": "1Gi",
		"limits_required": "true", "local_readthrough": "false",
		"pending_by_engine.%": "3", "pending_by_engine.tofu": "1", "pending_by_engine.ansible": "2",
		"pending_by_engine.any": "1", "capacity": "6", "in_flight": "2", "headroom": "4",
	}
	for k, v := range want {
		if state.Attributes[k] != v {
			t.Errorf("%s = %q, want %q", k, state.Attributes[k], v)
		}
	}
	var paths []string
	for _, r := range api.take() {
		paths = append(paths, r.method+" "+r.path)
	}
	if !strings.Contains(strings.Join(paths, ","), "GET /api/v2/agent-pools/apool-1/queue-depth") {
		t.Errorf("requests %v did not read the queue depth", paths)
	}
}

func TestAgentPoolDataSourceQueueDepthForbidden(t *testing.T) {
	api := &agentPoolAPI{name: "pool-a", orgScoped: true, queueDepthStatus: http.StatusForbidden, native: map[string]any{
		"keep-failed-jobs-for": 3600, "cpu-limit": "500m", "memory-limit": "",
		"limits-required": false, "local-readthrough": true,
	}}
	meta := startAgentPoolAPI(t, api)

	state, diags := agentPoolDataSourceRead(t, meta, map[string]any{"name": "pool-a", "organization": "acme"})
	if diags.HasError() {
		t.Fatalf("a refused queue-depth read failed the lookup: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	if msg := diags[0].Summary + " " + diags[0].Detail; !strings.Contains(msg, "runner:register") {
		t.Errorf("warning %q does not name runner:register", msg)
	}
	if state.Attributes["id"] != "apool-1" || state.Attributes["cpu_limit"] != "500m" || state.Attributes["keep_failed_jobs_for"] != "3600" {
		t.Errorf("the pool and its settings were not kept: %v", state.Attributes)
	}
	for _, k := range []string{"capacity", "in_flight", "headroom", "pending_by_engine.%", "pending_by_engine.tofu"} {
		if v, ok := state.Attributes[k]; ok {
			t.Errorf("%s = %q, want null", k, v)
		}
	}
}

// TestAgentPoolDataSourceQueueDepthUnavailableWarns pins R-15 F-03: a queue-depth read that fails
// for any reason, a 5xx or a lost response included, keeps the pool and its settings, leaves the
// queue depth null and warns with the reason, so a configuration that uses only the pool's id still
// plans. A failure of the pool lookup or the native settings read still fails it.
func TestAgentPoolDataSourceQueueDepthUnavailableWarns(t *testing.T) {
	for _, c := range []struct {
		name   string
		api    *agentPoolAPI
		reason string
	}{
		{"500", &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative(), queueDepthStatus: http.StatusInternalServerError, queueDepthDetail: "the queue depth could not be computed"}, "the queue depth could not be computed"},
		{"lost response", &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative(), queueDepthDrop: true}, "EOF"},
	} {
		t.Run(c.name, func(t *testing.T) {
			meta := startAgentPoolAPI(t, c.api)
			state, diags := agentPoolDataSourceRead(t, meta, map[string]any{"name": "pool-a", "organization": "acme"})
			if diags.HasError() {
				t.Fatalf("an unavailable queue depth failed the lookup: %v", diags)
			}
			if len(diags) != 1 || diags[0].Severity != diag.Warning {
				t.Fatalf("diagnostics = %v, want one warning", diags)
			}
			if msg := diags[0].Summary + " " + diags[0].Detail; !strings.Contains(msg, c.reason) {
				t.Errorf("warning %q does not carry %q", msg, c.reason)
			}
			if state.Attributes["id"] != "apool-1" || state.Attributes["local_readthrough"] != "true" {
				t.Errorf("the pool and its settings were not kept: %v", state.Attributes)
			}
			for _, k := range []string{"capacity", "in_flight", "headroom", "pending_by_engine.tofu"} {
				if v, ok := state.Attributes[k]; ok {
					t.Errorf("queue-depth attribute %s = %q, want null", k, v)
				}
			}
		})
	}
}

// --- acceptance tests ---

func TestAccStackweaverAgentPoolDataSource_native(t *testing.T) {
	testAccRunnerPreCheck(t)
	poolID := testAccAgentPoolFixture(t)
	doc := testAccAPI(t, http.MethodGet, "/agent-pools/"+poolID, nil)
	poolName, _ := testAccAttribute(doc, "name").(string)
	testAccAPI(t, http.MethodPatch, "/agent-pools/"+poolID, map[string]any{"data": map[string]any{
		"type": "agent-pools", "attributes": map[string]any{"cpu-limit": "500m", "keep-failed-jobs-for": 3600},
	}})
	const name = "data.stackweaver_agent_pool.test"

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: `
data "stackweaver_agent_pool" "test" {
  name         = "` + poolName + `"
  organization = "` + testAccOrganization() + `"
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(name, "id", poolID),
					tfresource.TestCheckResourceAttr(name, "cpu_limit", "500m"),
					tfresource.TestCheckResourceAttr(name, "keep_failed_jobs_for", "3600"),
					tfresource.TestCheckResourceAttr(name, "local_readthrough", "true"),
					tfresource.TestCheckResourceAttrSet(name, "capacity"),
					tfresource.TestCheckResourceAttrSet(name, "headroom"),
					tfresource.TestCheckResourceAttrSet(name, "pending_by_engine.tofu"),
				),
			},
		},
	})
}

// TestAgentPoolDataSourceQueueDepthRefusalReason pins R-10 F-06: a queue-depth read refused for
// another reason than the scope keeps the API's reason, and the warning states the whole rule
// instead of naming the runner:register scope as what is missing.
func TestAgentPoolDataSourceQueueDepthRefusalReason(t *testing.T) {
	const reason = "the key owner may not manage the organization's agent pools"
	api := &agentPoolAPI{name: "pool-a", orgScoped: true, queueDepthStatus: http.StatusForbidden, queueDepthDetail: reason, native: newPoolNative()}
	meta := startAgentPoolAPI(t, api)

	_, diags := agentPoolDataSourceRead(t, meta, map[string]any{"name": "pool-a", "organization": "acme"})
	if diags.HasError() || len(diags) != 1 {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, want := range []string{reason, "may manage the organization's agent pools", "runner:register", "must belong to the pool"} {
		if !strings.Contains(msg, want) {
			t.Errorf("warning %q does not contain %q", msg, want)
		}
	}
	if strings.Contains(msg, "Reading it needs the runner:register scope on an organization API key;") {
		t.Errorf("warning %q names the scope as the only requirement", msg)
	}
}

// TestAccStackweaverAgentPoolDataSource_scopedReadKey proves AC-05's credential path on a slot (R-14
// F-05): an organization key scoped to read, whose owner may manage the organization's agent pools,
// reads the pool and its native settings, while the queue depth is refused for want of
// runner:register; the queue-depth outputs stay null and the warning carries the API's reason.
func TestAccStackweaverAgentPoolDataSource_scopedReadKey(t *testing.T) {
	testAccRunnerPreCheck(t)
	token := testAccRequireEnv(t, "STACKWEAVER_ACC_OWNER_READ_TOKEN")[0]
	pool := testAccAgentPoolFixture(t)
	name, _ := testAccAttribute(testAccAPI(t, http.MethodGet, "/agent-pools/"+pool, nil), "name").(string)
	meta := levelAccLiveMeta(t, token)

	state, diags := agentPoolDataSourceRead(t, meta, map[string]any{"name": name, "organization": testAccOrganization()})
	if diags.HasError() {
		t.Fatalf("the lookup with a read key failed: %v", diags)
	}
	if state == nil || state.Attributes["id"] != pool || state.Attributes["local_readthrough"] != "true" {
		t.Fatalf("state = %+v, want pool %s with its native settings", state, pool)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	const reason = "API key does not have the launcher registration scope (runner:register) for this organization"
	if msg := diags[0].Summary + " " + diags[0].Detail; !strings.Contains(msg, reason) {
		t.Errorf("warning %q does not carry the API's reason %q", msg, reason)
	}
	for _, k := range []string{"capacity", "in_flight", "headroom", "pending_by_engine.tofu", "pending_by_engine.ansible", "pending_by_engine.any"} {
		if v, ok := state.Attributes[k]; ok {
			t.Errorf("queue-depth attribute %s = %q, want null", k, v)
		}
	}
}

// TestAgentPoolDataSourceNativeReadFailureKeepsPool pins R-16 F-02: a lookup whose pool go-tfe found
// but whose native settings read fails keeps the pool, leaves the settings and the queue depth null
// and warns with the reason, so a configuration that uses only the pool's id still plans.
func TestAgentPoolDataSourceNativeReadFailureKeepsPool(t *testing.T) {
	api := &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative(), failNativeRead: true}
	meta := startAgentPoolAPI(t, api)
	state, diags := agentPoolDataSourceRead(t, meta, map[string]any{"name": "pool-a", "organization": "acme"})
	if diags.HasError() {
		t.Fatalf("a failed settings read failed the lookup: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning || !strings.Contains(diags[0].Summary+" "+diags[0].Detail, "the API is restarting") {
		t.Fatalf("diagnostics = %v, want one warning with the reason", diags)
	}
	if state.Attributes["id"] != "apool-1" {
		t.Fatalf("the pool was not kept: %v", state.Attributes)
	}
	for _, k := range []string{"cpu_limit", "local_readthrough", "keep_failed_jobs_for", "capacity", "headroom"} {
		if v, ok := state.Attributes[k]; ok && v != "" {
			t.Errorf("%s = %q, want null when the settings were not read", k, v)
		}
	}
}
