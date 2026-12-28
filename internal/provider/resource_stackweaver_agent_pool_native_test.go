// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// --- a fake Stackweaver agent pool API for the forked resource and data source ---

// poolRequest is one request the fake API received; goTFE marks go-tfe's requests by their
// User-Agent.
type poolRequest struct {
	method, path, body string
	goTFE              bool
}

// agentPoolAPI serves one agent pool, apool-1 in organization acme, to go-tfe and the native
// client. A native PATCH answers 422 with refuseNative when it is set; the queue depth answers
// queueDepthStatus when it is set.
type agentPoolAPI struct {
	mu             sync.Mutex
	requests       []poolRequest
	name           string
	orgScoped      bool
	native         map[string]any
	refuseNative   string
	failNativeRead bool
	// nativeReadStatus, when set, answers the native GET of the pool with this status.
	nativeReadStatus int
	// stockReadNotFound answers go-tfe's GET of the pool with 404.
	stockReadNotFound bool
	// refuseRename answers go-tfe's PATCH of the pool with 409.
	refuseRename     bool
	queueDepthDetail string
	queueDepthDrop   bool
	// nativePatchStatus answers the native PATCH with this status without applying it: a 5xx with an error
	// document, a 4xx without one, as a gateway does.
	nativePatchStatus int
	queueDepthStatus  int
}

// queueDepthRefusal is the detail of a refused queue-depth read.
func (a *agentPoolAPI) queueDepthRefusal() string {
	if a.queueDepthDetail != "" {
		return a.queueDepthDetail
	}
	return "This API key lacks the runner:register scope"
}

// newPoolNative returns the native settings of a new pool.
func newPoolNative() map[string]any {
	return map[string]any{
		"keep-failed-jobs-for": 0, "cpu-limit": "", "memory-limit": "",
		"limits-required": false, "local-readthrough": true,
	}
}

func (a *agentPoolAPI) poolDoc() map[string]any {
	attrs := map[string]any{"name": a.name, "organization-scoped": a.orgScoped, "agent-count": 0}
	for k, v := range a.native {
		attrs[k] = v
	}
	return map[string]any{
		"id": "apool-1", "type": "agent-pools", "attributes": attrs,
		"relationships": map[string]any{
			"organization": map[string]any{"data": map[string]any{"id": "acme", "type": "organizations"}},
		},
	}
}

func (a *agentPoolAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	goTFE := r.Header.Get("User-Agent") == "go-tfe"
	if r.URL.Path != "/api/v2/ping" {
		a.requests = append(a.requests, poolRequest{method: r.Method, path: r.URL.Path, body: string(b), goTFE: goTFE})
	}
	w.Header().Set("Content-Type", "application/vnd.api+json")
	var in struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &in)
	write := func(status int, doc any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(doc)
	}
	switch {
	case r.URL.Path == "/api/v2/ping":
		w.Header().Set("TFP-API-Version", "2.5")
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v2/organizations/acme/agent-pools":
		a.name, _ = in.Data.Attributes["name"].(string)
		a.orgScoped, _ = in.Data.Attributes["organization-scoped"].(bool)
		a.native = newPoolNative()
		write(http.StatusCreated, map[string]any{"data": a.poolDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/organizations/acme/agent-pools":
		write(http.StatusOK, map[string]any{
			"data": []any{a.poolDoc()},
			"meta": map[string]any{"pagination": map[string]any{"current-page": 1, "total-pages": 1, "total-count": 1}},
		})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/agent-pools/apool-1":
		if a.stockReadNotFound && goTFE {
			write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "not found"}}})
			return
		}
		if a.nativeReadStatus != 0 && !goTFE {
			write(a.nativeReadStatus, map[string]any{"errors": []any{map[string]any{
				"status": fmt.Sprint(a.nativeReadStatus), "title": http.StatusText(a.nativeReadStatus), "detail": "the pool settings are unavailable",
			}}})
			return
		}
		if a.failNativeRead && !goTFE {
			write(http.StatusServiceUnavailable, map[string]any{"errors": []any{map[string]any{
				"status": "503", "title": "Service Unavailable", "detail": "the API is restarting",
			}}})
			return
		}
		write(http.StatusOK, map[string]any{"data": a.poolDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/agent-pools/apool-1" && goTFE && a.refuseRename:
		write(http.StatusConflict, map[string]any{"errors": []any{map[string]any{
			"status": "409", "title": "Conflict", "detail": "an agent pool named pool-b already exists",
		}}})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/agent-pools/apool-1" && goTFE:
		if v, ok := in.Data.Attributes["name"].(string); ok {
			a.name = v
		}
		if v, ok := in.Data.Attributes["organization-scoped"].(bool); ok {
			a.orgScoped = v
		}
		write(http.StatusOK, map[string]any{"data": a.poolDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/agent-pools/apool-1" && !goTFE && a.nativePatchStatus != 0:
		if a.nativePatchStatus < 500 {
			write(a.nativePatchStatus, map[string]any{"message": "no route"})
			return
		}
		write(a.nativePatchStatus, map[string]any{"errors": []any{map[string]any{
			"status": fmt.Sprint(a.nativePatchStatus), "title": http.StatusText(a.nativePatchStatus), "detail": "the API timed out",
		}}})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/agent-pools/apool-1":
		if a.refuseNative != "" {
			write(http.StatusUnprocessableEntity, map[string]any{"errors": []any{map[string]any{
				"status": "422", "title": "Unprocessable Entity", "detail": a.refuseNative,
			}}})
			return
		}
		for k, v := range in.Data.Attributes {
			if f, ok := v.(float64); ok {
				v = int(f)
			}
			a.native[k] = v
		}
		write(http.StatusOK, map[string]any{"data": a.poolDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/agent-pools/apool-1/queue-depth":
		if a.queueDepthDrop {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		if a.queueDepthStatus != 0 {
			write(a.queueDepthStatus, map[string]any{"errors": []any{map[string]any{
				"status": fmt.Sprint(a.queueDepthStatus), "title": "Forbidden",
				"detail": a.queueDepthRefusal(),
			}}})
			return
		}
		write(http.StatusOK, map[string]any{"data": map[string]any{
			"id": "apool-1", "type": "queue-depths", "attributes": map[string]any{
				"total-pending": 4, "pending-by-engine": map[string]any{"tofu": 1, "ansible": 2, "any": 1},
				"capacity": 6, "in-flight": 2, "headroom": 4,
			},
		}})
	default:
		write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "not found"}}})
	}
}

// startAgentPoolAPI starts the fake API and returns it with a provider meta pointing both clients
// at it.
func startAgentPoolAPI(t *testing.T, api *agentPoolAPI) ConfiguredClient {
	t.Helper()
	if api.native == nil {
		api.native = newPoolNative()
	}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client(),
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Organization: "acme", Stackweaver: sw}
}

func (a *agentPoolAPI) take() []poolRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.requests
	a.requests = nil
	return out
}

// writes returns the POST and PATCH requests among reqs.
func writes(reqs []poolRequest) []poolRequest {
	var out []poolRequest
	for _, r := range reqs {
		if r.method == http.MethodPost || r.method == http.MethodPatch {
			out = append(out, r)
		}
	}
	return out
}

// ctyConfigOf builds the raw configuration value of the resource or data source schema from
// config, every attribute config does not name being null.
func ctyConfigOf(t *testing.T, ty cty.Type, config map[string]any) cty.Value {
	t.Helper()
	vals := map[string]cty.Value{}
	for name, at := range ty.AttributeTypes() {
		v, ok := config[name]
		if !ok {
			vals[name] = cty.NullVal(at)
			continue
		}
		switch at {
		case cty.String:
			vals[name] = cty.StringVal(v.(string))
		case cty.Bool:
			vals[name] = cty.BoolVal(v.(bool))
		case cty.Number:
			vals[name] = cty.NumberVal(new(big.Float).SetInt64(int64(v.(int))))
		default:
			t.Fatalf("attribute %s has a type the test does not build: %s", name, at.FriendlyName())
		}
	}
	return cty.ObjectVal(vals)
}

// agentPoolPlan plans config against prior (nil to create) without clearing replacement flags.
func agentPoolPlan(t *testing.T, meta ConfiguredClient, prior map[string]string, config map[string]any) (*sdkterraform.InstanceDiff, error) {
	t.Helper()
	built, err := agentPoolBuildPlan(t, meta, prior, config)
	return built.diff, err
}

// agentPoolBuiltPlan is a plan with the values its apply needs.
type agentPoolBuiltPlan struct {
	resource         *schema.Resource
	ty               cty.Type
	config, priorVal cty.Value
	state            *sdkterraform.InstanceState
	diff             *sdkterraform.InstanceDiff
}

func agentPoolBuildPlan(t *testing.T, meta ConfiguredClient, prior map[string]string, config map[string]any) (agentPoolBuiltPlan, error) {
	t.Helper()
	ctx := context.Background()
	r := resourceTFEAgentPool()
	block := r.CoreConfigSchema()
	ty := block.ImpliedType()
	configVal := ctyConfigOf(t, ty, config)

	planState := &sdkterraform.InstanceState{RawConfig: configVal}
	priorVal := cty.NullVal(ty)
	if prior != nil {
		planState.ID = prior["id"]
		planState.Attributes = prior
		v, err := planState.AttrsAsObjectValue(ty)
		if err != nil {
			t.Fatal(err)
		}
		priorVal = v
	}
	proposed := map[string]cty.Value{}
	for name, at := range ty.AttributeTypes() {
		attr := block.Attributes[name]
		switch c := configVal.GetAttr(name); {
		case !c.IsNull():
			proposed[name] = c
		case !priorVal.IsNull() && attr.Computed:
			proposed[name] = priorVal.GetAttr(name)
		case attr.Computed:
			proposed[name] = cty.UnknownVal(at)
		default:
			proposed[name] = cty.NullVal(at)
		}
	}
	planDiff, err := r.SimpleDiff(ctx, planState, sdkterraform.NewResourceConfigShimmed(cty.ObjectVal(proposed), block), meta)
	if err != nil {
		return agentPoolBuiltPlan{}, fmt.Errorf("plan: %w", err)
	}
	return agentPoolBuiltPlan{resource: r, ty: ty, config: configVal, priorVal: priorVal, state: planState, diff: planDiff}, nil
}

// agentPoolApply plans config against prior (nil to create) and applies the plan with the forked
// agent pool resource in the two phases Terraform drives an SDKv2 resource through: the plan as
// PlanResourceChange builds it (the proposed new state diffed with CustomizeDiff), then the apply
// as ApplyResourceChange builds it (DiffFromValues of the prior and planned values, without
// CustomizeDiff). For updates (prior != nil), a planned replacement fails before any replacement
// flags are cleared.
func agentPoolApply(t *testing.T, meta ConfiguredClient, prior map[string]string, config map[string]any) (*sdkterraform.InstanceState, diag.Diagnostics) {
	t.Helper()
	state, diags, err := agentPoolApplyE(t, meta, prior, config)
	if err != nil {
		t.Fatal(err)
	}
	return state, diags
}

func agentPoolApplyE(t *testing.T, meta ConfiguredClient, prior map[string]string, config map[string]any) (*sdkterraform.InstanceState, diag.Diagnostics, error) {
	t.Helper()
	ctx := context.Background()
	built, err := agentPoolBuildPlan(t, meta, prior, config)
	if err != nil {
		return nil, nil, err
	}
	r, ty, configVal, priorVal, planState, planDiff := built.resource, built.ty, built.config, built.priorVal, built.state, built.diff
	if planDiff == nil || len(planDiff.Attributes) == 0 {
		// No change planned: Terraform does not apply.
		return planState, nil, nil
	}
	if prior != nil && planDiff.RequiresNew() {
		return nil, nil, fmt.Errorf("plan requires replacement: %+v", planDiff)
	}
	plannedState := planState.MergeDiff(planDiff)
	plannedVal, err := plannedState.AttrsAsObjectValue(ty)
	if err != nil {
		return nil, nil, fmt.Errorf("planned value: %w", err)
	}
	if prior == nil {
		m := plannedVal.AsValueMap()
		m["id"] = cty.UnknownVal(cty.String)
		plannedVal = cty.ObjectVal(m)
	}

	// Apply.
	applyState, err := r.ShimInstanceStateFromValue(priorVal)
	if err != nil {
		t.Fatal(err)
	}
	d, err := schema.DiffFromValues(ctx, priorVal, plannedVal, configVal, r)
	if err != nil {
		return nil, nil, fmt.Errorf("apply diff: %w", err)
	}
	if d == nil {
		d = &sdkterraform.InstanceDiff{Attributes: map[string]*sdkterraform.ResourceAttrDiff{}, RawConfig: configVal, RawPlan: plannedVal, RawState: priorVal}
	}
	if prior != nil && d.RequiresNew() {
		return nil, nil, fmt.Errorf("apply diff requires replacement: %+v", d)
	}
	for k, a := range d.Attributes {
		if prior == nil {
			a.RequiresNew = false
		}
		if _, ok := applyState.Attributes[k]; a.NewRemoved && !ok {
			delete(d.Attributes, k)
		}
	}
	state, diags := r.Apply(ctx, applyState, d, meta)
	return state, diags, nil
}

// agentPoolPrior is a state of apool-1 with the given native settings.
func agentPoolPrior(native map[string]string) map[string]string {
	s := map[string]string{"id": "apool-1", "name": "pool-a", "organization": "acme", "organization_scoped": "true"}
	for k, v := range native {
		s[k] = v
	}
	return s
}

func readGolden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// --- unit tests ---

func TestAgentPoolNativeSchema(t *testing.T) {
	s := resourceTFEAgentPool().Schema
	for _, k := range []string{"keep_failed_jobs_for", "cpu_limit", "memory_limit", "limits_required", "local_readthrough"} {
		a, ok := s[k]
		if !ok {
			t.Errorf("attribute %s is missing", k)
			continue
		}
		if !a.Optional || !a.Computed || a.Required || a.Default != nil || a.ForceNew {
			t.Errorf("attribute %s must be Optional and Computed with no default: %+v", k, a)
		}
	}
	if resourceTFEAgentPool().CreateContext == nil {
		t.Error("the agent pool create must be a CreateContext, so it can return a warning")
	}
}

// TestAgentPoolGoTFERequestsMatchGolden compares go-tfe's create and update requests with the
// goldens captured from the resource at 2238b26, before the native seam: the native settings in
// the configuration change none of go-tfe's bytes.
func TestAgentPoolGoTFERequestsMatchGolden(t *testing.T) {
	api := &agentPoolAPI{}
	meta := startAgentPoolAPI(t, api)

	_, diags := agentPoolApply(t, meta, nil, map[string]any{
		"name": "pool-a", "organization": "acme", "organization_scoped": true,
		"cpu_limit": "500m", "memory_limit": "1Gi", "keep_failed_jobs_for": 3600,
		"limits_required": true, "local_readthrough": false,
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	var tfeWrites []poolRequest
	for _, r := range writes(api.take()) {
		if r.goTFE {
			tfeWrites = append(tfeWrites, r)
		}
	}
	if len(tfeWrites) != 1 || tfeWrites[0].method != http.MethodPost || tfeWrites[0].path != "/api/v2/organizations/acme/agent-pools" {
		t.Fatalf("go-tfe create writes = %+v", tfeWrites)
	}
	if got, want := tfeWrites[0].body, readGolden(t, "agent_pool_gotfe_create.golden"); got != want {
		t.Fatalf("go-tfe create body\n got: %s\nwant: %s", got, want)
	}

	_, diags = agentPoolApply(t, meta, agentPoolPrior(map[string]string{
		"cpu_limit": "500m", "memory_limit": "1Gi", "keep_failed_jobs_for": "3600",
		"limits_required": "true", "local_readthrough": "false",
	}), map[string]any{
		"name": "pool-b", "organization": "acme", "organization_scoped": false,
		"cpu_limit": "250m",
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	tfeWrites = nil
	for _, r := range writes(api.take()) {
		if r.goTFE {
			tfeWrites = append(tfeWrites, r)
		}
	}
	if len(tfeWrites) != 1 || tfeWrites[0].method != http.MethodPatch || tfeWrites[0].path != "/api/v2/agent-pools/apool-1" {
		t.Fatalf("go-tfe update writes = %+v", tfeWrites)
	}
	if got, want := tfeWrites[0].body, readGolden(t, "agent_pool_gotfe_update.golden"); got != want {
		t.Fatalf("go-tfe update body\n got: %s\nwant: %s", got, want)
	}
}

func TestAgentPoolNativePatchCarriesOnlyNative(t *testing.T) {
	api := &agentPoolAPI{}
	meta := startAgentPoolAPI(t, api)

	// A create naming every setting sends one native PATCH with exactly the five wire keys.
	state, diags := agentPoolApply(t, meta, nil, map[string]any{
		"name": "pool-a", "organization": "acme",
		"cpu_limit": "500m", "memory_limit": "1Gi", "keep_failed_jobs_for": 3600,
		"limits_required": true, "local_readthrough": false,
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	w := writes(api.take())
	if len(w) != 2 || w[1].goTFE || w[1].method != http.MethodPatch || w[1].path != "/api/v2/agent-pools/apool-1" {
		t.Fatalf("create writes = %+v, want the go-tfe POST and one native PATCH", w)
	}
	want := `{"data":{"attributes":{"cpu-limit":"500m","keep-failed-jobs-for":3600,"limits-required":true,"local-readthrough":false,"memory-limit":"1Gi"},"type":"agent-pools"}}`
	if w[1].body != want {
		t.Fatalf("native PATCH body\n got: %s\nwant: %s", w[1].body, want)
	}
	for k, v := range map[string]string{
		"cpu_limit": "500m", "memory_limit": "1Gi", "keep_failed_jobs_for": "3600",
		"limits_required": "true", "local_readthrough": "false",
	} {
		if state.Attributes[k] != v {
			t.Errorf("state %s = %q, want %q", k, state.Attributes[k], v)
		}
	}

	// A configuration that names none of them sends no native PATCH and reads the pool's values.
	api.native = nil
	state, diags = agentPoolApply(t, meta, nil, map[string]any{"name": "pool-a", "organization": "acme"})
	if diags.HasError() {
		t.Fatal(diags)
	}
	w = writes(api.take())
	if len(w) != 1 || !w[0].goTFE {
		t.Fatalf("create without native settings writes = %+v, want only the go-tfe POST", w)
	}
	if state.Attributes["local_readthrough"] != "true" || state.Attributes["keep_failed_jobs_for"] != "0" {
		t.Errorf("a new pool's settings read as %v", state.Attributes)
	}

	// An update that changes one native setting sends only the native PATCH, with only that key.
	_, diags = agentPoolApply(t, meta, agentPoolPrior(map[string]string{
		"cpu_limit": "", "memory_limit": "", "keep_failed_jobs_for": "0", "limits_required": "false", "local_readthrough": "true",
	}), map[string]any{"name": "pool-a", "organization": "acme", "organization_scoped": true, "cpu_limit": "500m"})
	if diags.HasError() {
		t.Fatal(diags)
	}
	w = writes(api.take())
	if len(w) != 1 || w[0].goTFE || w[0].body != `{"data":{"attributes":{"cpu-limit":"500m"},"type":"agent-pools"}}` {
		t.Fatalf("native-only update writes = %+v, want one native PATCH of cpu-limit", w)
	}
}

func TestAgentPoolCreateNativeRefusedWarns(t *testing.T) {
	api := &agentPoolAPI{refuseNative: `cpu-limit "1m" is below the minimum of 10m`}
	meta := startAgentPoolAPI(t, api)

	state, diags := agentPoolApply(t, meta, nil, map[string]any{
		"name": "pool-a", "organization": "acme", "cpu_limit": "1m",
	})
	if diags.HasError() {
		t.Fatalf("a refused native PATCH after create returned an error, which taints the pool: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, s := range []string{"cpu_limit", `cpu-limit "1m" is below the minimum of 10m`} {
		if !strings.Contains(msg, s) {
			t.Errorf("warning %q does not name %q", msg, s)
		}
	}
	if state == nil || state.ID != "apool-1" {
		t.Fatalf("state = %+v, want the created pool", state)
	}
	if state.Attributes["cpu_limit"] != "" {
		t.Errorf("state cpu_limit = %q, want the read-back value \"\"", state.Attributes["cpu_limit"])
	}

	// On update a refused native PATCH is an error.
	_, diags = agentPoolApply(t, meta, agentPoolPrior(map[string]string{"cpu_limit": ""}),
		map[string]any{"name": "pool-a", "organization": "acme", "organization_scoped": true, "cpu_limit": "2m"})
	if !diags.HasError() {
		t.Fatal("a refused native PATCH on update returned no error")
	}
}

// TestAgentPoolCreateReadBackFailureKeepsPool pins R-8 F-03: when the native PATCH after a create
// is refused and the read-back then fails too, the create still saves the pool untainted with
// warnings, and the next refresh reads the server's values so the plan shows an in-place update.
func TestAgentPoolCreateReadBackFailureKeepsPool(t *testing.T) {
	api := &agentPoolAPI{refuseNative: `cpu-limit "1m" is below the minimum of 10m`, failNativeRead: true}
	meta := startAgentPoolAPI(t, api)

	state, diags := agentPoolApply(t, meta, nil, map[string]any{
		"name": "pool-a", "organization": "acme", "cpu_limit": "1m",
	})
	if diags.HasError() {
		t.Fatalf("a failed read-back after create returned an error, which taints the pool: %v", diags)
	}
	if state == nil || state.ID != "apool-1" {
		t.Fatalf("state = %+v, want the created pool", state)
	}
	var msgs []string
	for _, d := range diags {
		msgs = append(msgs, d.Summary+" "+d.Detail)
	}
	all := strings.Join(msgs, "\n")
	for _, s := range []string{"cpu_limit", "the API is restarting"} {
		if !strings.Contains(all, s) {
			t.Errorf("warnings %q do not name %q", all, s)
		}
	}

	// The next refresh, with the API back, reads the server's value into the state the create
	// saved; the real plan then updates the same pool in place, and the apply sends only the
	// native PATCH.
	api.mu.Lock()
	api.refuseNative, api.failNativeRead = "", false
	api.mu.Unlock()
	api.take()
	ctx := context.Background()
	r := resourceTFEAgentPool()
	refreshed, diags := r.RefreshWithoutUpgrade(ctx, state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if refreshed == nil || refreshed.ID != "apool-1" || refreshed.Attributes["cpu_limit"] != "" {
		t.Fatalf("refreshed state = %+v, want pool apool-1 with the server's cpu_limit \"\"", refreshed)
	}
	block := r.CoreConfigSchema()
	config := map[string]any{"name": "pool-a", "organization": "acme", "organization_scoped": true, "cpu_limit": "20m"}
	configVal := ctyConfigOf(t, block.ImpliedType(), config)
	proposed := configVal.AsValueMap()
	priorState := &sdkterraform.InstanceState{ID: refreshed.ID, Attributes: refreshed.Attributes, RawConfig: configVal}
	priorVal, err := priorState.AttrsAsObjectValue(block.ImpliedType())
	if err != nil {
		t.Fatal(err)
	}
	for name, attr := range block.Attributes {
		if proposed[name].IsNull() && attr.Computed {
			proposed[name] = priorVal.GetAttr(name)
		}
	}
	plan, err := r.SimpleDiff(ctx, priorState, sdkterraform.NewResourceConfigShimmed(cty.ObjectVal(proposed), block), meta)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan == nil || plan.RequiresNew() || plan.Attributes["cpu_limit"] == nil {
		t.Fatalf("plan = %+v, want an in-place update of cpu_limit", plan)
	}
	updated, diags := agentPoolApply(t, meta, refreshed.Attributes, config)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if updated == nil || updated.ID != "apool-1" || updated.Attributes["cpu_limit"] != "20m" {
		t.Fatalf("state after the update = %+v, want pool apool-1 with cpu_limit 20m", updated)
	}
	w := writes(api.take())
	if len(w) != 1 || w[0].goTFE || w[0].body != `{"data":{"attributes":{"cpu-limit":"20m"},"type":"agent-pools"}}` {
		t.Fatalf("update writes = %+v, want one native PATCH of cpu-limit", w)
	}
}

func TestAgentPoolResetValuesReadLikeANewPool(t *testing.T) {
	api := &agentPoolAPI{native: map[string]any{
		"keep-failed-jobs-for": 3600, "cpu-limit": "500m", "memory-limit": "1Gi",
		"limits-required": true, "local-readthrough": false,
	}}
	meta := startAgentPoolAPI(t, api)

	state, diags := agentPoolApply(t, meta, agentPoolPrior(map[string]string{
		"cpu_limit": "500m", "memory_limit": "1Gi", "keep_failed_jobs_for": "3600",
		"limits_required": "true", "local_readthrough": "false",
	}), map[string]any{
		"name": "pool-a", "organization": "acme", "organization_scoped": true,
		"cpu_limit": "", "memory_limit": "", "keep_failed_jobs_for": 0,
		"limits_required": false, "local_readthrough": true,
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	w := writes(api.take())
	want := `{"data":{"attributes":{"cpu-limit":"","keep-failed-jobs-for":0,"limits-required":false,"local-readthrough":true,"memory-limit":""},"type":"agent-pools"}}`
	if len(w) != 1 || w[0].goTFE || w[0].body != want {
		t.Fatalf("reset writes = %+v\nwant one native PATCH %s", w, want)
	}
	if fmt.Sprint(api.native) != fmt.Sprint(newPoolNative()) {
		t.Errorf("the pool reads %v, want a new pool's %v", api.native, newPoolNative())
	}
	for k, v := range map[string]string{
		"cpu_limit": "", "memory_limit": "", "keep_failed_jobs_for": "0",
		"limits_required": "false", "local_readthrough": "true",
	} {
		if state.Attributes[k] != v {
			t.Errorf("state %s = %q, want %q", k, state.Attributes[k], v)
		}
	}
}

// TestAgentPoolConfiguredEmptyLimitPlansUpdate: the legacy SDK reads a configured "" over a set
// Computed string as unset; the CustomizeDiff plans it, so clearing one limit reaches the API.
func TestAgentPoolConfiguredEmptyLimitPlansUpdate(t *testing.T) {
	api := &agentPoolAPI{native: map[string]any{
		"keep-failed-jobs-for": 0, "cpu-limit": "500m", "memory-limit": "",
		"limits-required": false, "local-readthrough": true,
	}}
	meta := startAgentPoolAPI(t, api)
	state, diags := agentPoolApply(t, meta, agentPoolPrior(map[string]string{
		"cpu_limit": "500m", "memory_limit": "", "keep_failed_jobs_for": "0",
		"limits_required": "false", "local_readthrough": "true",
	}), map[string]any{"name": "pool-a", "organization": "acme", "organization_scoped": true, "cpu_limit": ""})
	if diags.HasError() {
		t.Fatal(diags)
	}
	w := writes(api.take())
	if len(w) != 1 || w[0].goTFE || w[0].body != `{"data":{"attributes":{"cpu-limit":""},"type":"agent-pools"}}` {
		t.Fatalf("writes = %+v, want one native PATCH clearing cpu-limit", w)
	}
	if state.Attributes["cpu_limit"] != "" {
		t.Errorf("state cpu_limit = %q, want \"\"", state.Attributes["cpu_limit"])
	}
}

func TestAgentPoolNativeRemovalKeepsTheServerValue(t *testing.T) {
	api := &agentPoolAPI{}
	meta := startAgentPoolAPI(t, api)
	r := resourceTFEAgentPool()
	config := map[string]any{"name": "pool-a", "organization": "acme", "organization_scoped": true}
	raw := ctyConfigOf(t, r.CoreConfigSchema().ImpliedType(), config)
	state := &sdkterraform.InstanceState{ID: "apool-1", RawConfig: raw, Attributes: agentPoolPrior(map[string]string{
		"cpu_limit": "500m", "memory_limit": "1Gi", "keep_failed_jobs_for": "3600",
		"limits_required": "true", "local_readthrough": "false",
	})}
	d, err := r.Diff(context.Background(), state, sdkterraform.NewResourceConfigRaw(config), meta)
	if err != nil {
		t.Fatal(err)
	}
	if d != nil && len(d.Attributes) > 0 {
		t.Fatalf("removing the native settings from the configuration planned %v", d.Attributes)
	}
}

// TestAgentPoolApplyRejectsReplacementPlan verifies that the update helper rejects a ForceNew
// replacement plan instead of clearing RequiresNew and applying in place.
func TestAgentPoolApplyRejectsReplacementPlan(t *testing.T) {
	api := &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative()}
	meta := startAgentPoolAPI(t, api)
	prior := agentPoolPrior(map[string]string{
		"keep_failed_jobs_for": "0",
		"cpu_limit":            "",
		"memory_limit":         "",
		"limits_required":      "false",
		"local_readthrough":    "true",
	})

	_, _, err := agentPoolApplyE(t, meta, prior, map[string]any{
		"name":                "pool-a",
		"organization":        "other-org",
		"organization_scoped": true,
	})
	if err == nil || !strings.Contains(err.Error(), "replacement") {
		t.Fatalf("err = %v, want replacement error", err)
	}
}

// TestAgentPoolRenameWithOmittedNativeSettingsKeepsServerValues verifies that renaming a pool whose
// native settings have non-default values on the server and are left out of the configuration sends
// no native PATCH and keeps the server's values.
func TestAgentPoolRenameWithOmittedNativeSettingsKeepsServerValues(t *testing.T) {
	wantServer := map[string]any{
		"keep-failed-jobs-for": 3600,
		"cpu-limit":            "500m",
		"memory-limit":         "1Gi",
		"limits-required":      true,
		"local-readthrough":    false,
	}
	wantState := map[string]string{
		"name":                 "pool-b",
		"keep_failed_jobs_for": "3600",
		"cpu_limit":            "500m",
		"memory_limit":         "1Gi",
		"limits_required":      "true",
		"local_readthrough":    "false",
	}

	for _, tc := range []struct {
		name  string
		prior map[string]string
	}{
		{
			name: "prior state has server values",
			prior: agentPoolPrior(map[string]string{
				"keep_failed_jobs_for": "3600",
				"cpu_limit":            "500m",
				"memory_limit":         "1Gi",
				"limits_required":      "true",
				"local_readthrough":    "false",
			}),
		},
		{
			name: "prior state has default values while server has non-default values",
			prior: agentPoolPrior(map[string]string{
				"keep_failed_jobs_for": "0",
				"cpu_limit":            "",
				"memory_limit":         "",
				"limits_required":      "false",
				"local_readthrough":    "true",
			}),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &agentPoolAPI{
				name:      "pool-a",
				orgScoped: true,
				native: map[string]any{
					"keep-failed-jobs-for": 3600,
					"cpu-limit":            "500m",
					"memory-limit":         "1Gi",
					"limits-required":      true,
					"local-readthrough":    false,
				},
			}
			meta := startAgentPoolAPI(t, api)

			config := map[string]any{
				"name":                "pool-b",
				"organization":        "acme",
				"organization_scoped": true,
			}
			plan, err := agentPoolPlan(t, meta, tc.prior, config)
			if err != nil {
				t.Fatalf("plan: %v", err)
			}
			if plan == nil || plan.RequiresNew() {
				t.Fatalf("plan = %+v, want an in-place update", plan)
			}
			if len(plan.Attributes) != 1 || plan.Attributes["name"] == nil || plan.Attributes["name"].RequiresNew {
				t.Fatalf("plan attributes = %+v, want only an in-place name update", plan.Attributes)
			}

			state, diags := agentPoolApply(t, meta, tc.prior, config)
			if diags.HasError() {
				t.Fatal(diags)
			}
			w := writes(api.take())
			if len(w) != 1 || !w[0].goTFE || w[0].method != http.MethodPatch || w[0].path != "/api/v2/agent-pools/apool-1" {
				t.Fatalf("writes = %+v, want only go-tfe's PATCH and no native PATCH", w)
			}
			if got, want := strings.TrimSpace(w[0].body), `{"data":{"type":"agent-pools","attributes":{"name":"pool-b","organization-scoped":true}}}`; got != want {
				t.Fatalf("go-tfe PATCH body\n got: %s\nwant: %s", got, want)
			}
			if api.name != "pool-b" {
				t.Errorf("server name = %q, want pool-b", api.name)
			}
			for k, want := range wantServer {
				if got := api.native[k]; fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("server %s = %v, want %v", k, got, want)
				}
			}
			for k, want := range wantState {
				if got := state.Attributes[k]; got != want {
					t.Errorf("state %s = %q, want %q", k, got, want)
				}
			}
		})
	}
}

// --- acceptance tests ---

func testAccAgentPoolNativeConfig(resourceType, name, settings string) string {
	provider := ""
	if strings.HasPrefix(resourceType, "tfe_") {
		provider = "provider = stackweaver"
	}
	return fmt.Sprintf(`
resource %q "test" {
  %s
  name         = %q
  organization = %q
  %s
}
`, resourceType, provider, name, testAccOrganization(), settings)
}

// testAccCheckAgentPoolNative compares the pool's native settings, read through the API, with want.
func testAccCheckAgentPoolNative(t *testing.T, resourceName string, want map[string]any) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := testAccStateID(s, resourceName)
		if err != nil {
			return err
		}
		doc := testAccAPI(t, http.MethodGet, "/agent-pools/"+id, nil)
		for k, v := range want {
			got := testAccAttribute(doc, k)
			if f, ok := got.(float64); ok {
				got = int(f)
			}
			if fmt.Sprint(got) != fmt.Sprint(v) {
				return fmt.Errorf("the API reads %s = %v, want %v", k, got, v)
			}
		}
		return nil
	}
}

func TestAccStackweaverAgentPool_nativeSettings(t *testing.T) {
	testAccRunnerPreCheck(t)
	const name = "stackweaver_agent_pool.test"
	poolName := testAccName("pool-native")
	renamedPool := poolName + "-renamed"

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `
  keep_failed_jobs_for = 3600
  cpu_limit            = "500m"
  memory_limit         = "1Gi"
  limits_required      = true
  local_readthrough    = false
`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(name, "keep_failed_jobs_for", "3600"),
					tfresource.TestCheckResourceAttr(name, "cpu_limit", "500m"),
					tfresource.TestCheckResourceAttr(name, "memory_limit", "1Gi"),
					tfresource.TestCheckResourceAttr(name, "limits_required", "true"),
					tfresource.TestCheckResourceAttr(name, "local_readthrough", "false"),
					testAccCheckAgentPoolNative(t, name, map[string]any{
						"keep-failed-jobs-for": 3600, "cpu-limit": "500m", "memory-limit": "1Gi",
						"limits-required": true, "local-readthrough": false,
					}),
				),
			},
			{
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `
  keep_failed_jobs_for = 7200
  cpu_limit            = "250m"
  memory_limit         = "512Mi"
  limits_required      = false
  local_readthrough    = true
`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckAgentPoolNative(t, name, map[string]any{
					"keep-failed-jobs-for": 7200, "cpu-limit": "250m", "memory-limit": "512Mi",
					"limits-required": false, "local-readthrough": true,
				}),
			},
			{
				// A whitespace-only limit, Unicode whitespace included, fails at plan (R-9 F-03).
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `
  keep_failed_jobs_for = 7200
  cpu_limit            = " \u00a0"
  memory_limit         = "512Mi"
  limits_required      = false
  local_readthrough    = true
`),
				ExpectError: regexp.MustCompile(`cpu_limit\s+must\s+not\s+start\s+or\s+end\s+with\s+whitespace`),
			},
			{
				// The limit the API holds is unchanged, and the configuration converges: no change
				// is planned after the refresh.
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `
  keep_failed_jobs_for = 7200
  cpu_limit            = "250m"
  memory_limit         = "512Mi"
  limits_required      = false
  local_readthrough    = true
`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckAgentPoolNative(t, name, map[string]any{
					"keep-failed-jobs-for": 7200, "cpu-limit": "250m", "memory-limit": "512Mi",
					"limits-required": false, "local-readthrough": true,
				}),
			},
			{
				// Limits required with both limits set ...
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `
  keep_failed_jobs_for = 7200
  cpu_limit            = "250m"
  memory_limit         = "512Mi"
  limits_required      = true
  local_readthrough    = true
`),
				Check: testAccCheckAgentPoolNative(t, name, map[string]any{
					"keep-failed-jobs-for": 7200, "cpu-limit": "250m", "memory-limit": "512Mi",
					"limits-required": true, "local-readthrough": true,
				}),
			},
			{
				// ... refuse clearing the last limit while they stay required (R-12 F-05); the reset
				// step below clears the limits and limits_required together.
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `
  keep_failed_jobs_for = 7200
  cpu_limit            = ""
  memory_limit         = ""
  limits_required      = true
  local_readthrough    = true
`),
				ExpectError: regexp.MustCompile(`limits-required\s+needs\s+a\s+cpu-limit\s+or\s+a\s+memory-limit`),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", renamedPool, ""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(name, "name", renamedPool),
					testAccCheckAgentPoolNative(t, name, map[string]any{
						"keep-failed-jobs-for": 7200, "cpu-limit": "250m", "memory-limit": "512Mi",
						"limits-required": true, "local-readthrough": true,
					}),
				),
			},
			{
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", renamedPool, `
  keep_failed_jobs_for = 0
  cpu_limit            = ""
  memory_limit         = ""
  limits_required      = false
  local_readthrough    = true
`),
				Check: testAccCheckAgentPoolNative(t, name, map[string]any{
					"keep-failed-jobs-for": 0, "cpu-limit": "", "memory-limit": "",
					"limits-required": false, "local-readthrough": true,
				}),
			},
		},
	})

	// A tfe_agent_pool configuration that names none of the settings plans no change after apply.
	const tfeName = "tfe_agent_pool.test"
	tfeConfig := testAccAgentPoolNativeConfig("tfe_agent_pool", testAccName("pool-tfe"), "")
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: tfeConfig,
				Check:  tfresource.TestCheckResourceAttr(tfeName, "local_readthrough", "true"),
			},
			{
				Config: tfeConfig,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func TestAccStackweaverAgentPool_createNativeRefused(t *testing.T) {
	testAccRunnerPreCheck(t)
	const name = "stackweaver_agent_pool.test"
	poolName := testAccName("pool-refused")

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				// The API refuses a 1m CPU limit; the create warns and keeps the pool untainted,
				// so the step's post-apply plan shows the in-place update of cpu_limit.
				Config:             testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `cpu_limit = "1m"`),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: func(s *terraform.State) error {
					rs, ok := s.RootModule().Resources[name]
					if !ok {
						return fmt.Errorf("%s is not in state", name)
					}
					if rs.Primary.Tainted {
						return fmt.Errorf("%s is tainted", name)
					}
					return nil
				},
			},
			{
				Config: testAccAgentPoolNativeConfig("stackweaver_agent_pool", poolName, `cpu_limit = "500m"`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: testAccCheckAgentPoolNative(t, name, map[string]any{"cpu-limit": "500m"}),
			},
		},
	})
}

// TestAgentPoolLimitsRefuseTrimmedValues pins R-9 F-03: the API trims cpu-limit and memory-limit, so
// a whitespace-only value or one with surrounding whitespace, Unicode included, fails at plan; ""
// stays the reset value.
func TestAgentPoolLimitsRefuseTrimmedValues(t *testing.T) {
	s := resourceTFEAgentPool().Schema
	for _, k := range []string{"cpu_limit", "memory_limit"} {
		f := s[k].ValidateFunc
		if f == nil {
			t.Errorf("%s has no ValidateFunc", k)
			continue
		}
		for _, bad := range []string{" ", " 500m", "500m ", " ", "1Gi "} {
			if _, errs := f(bad, k); len(errs) == 0 {
				t.Errorf("%s accepts %q", k, bad)
			}
		}
		for _, good := range []string{"", "500m", "1Gi"} {
			if _, errs := f(good, k); len(errs) != 0 {
				t.Errorf("%s refuses %q: %v", k, good, errs)
			}
		}
	}
}

// TestAgentPoolCreateNativeDiagnosticsAgreeWithState pins R-15 F-04: after a create, a native PATCH
// the API refused (4xx) is reported apart from one whose outcome is unknown (5xx or transport), and
// whether or not the read-back succeeds the create returns exactly one warning, which agrees with
// the saved state: the values Stackweaver holds when the read worked, the configured values named
// as unconfirmed, with a refresh asked for, when it failed.
func TestAgentPoolCreateNativeDiagnosticsAgreeWithState(t *testing.T) {
	for _, c := range []struct {
		name     string
		api      *agentPoolAPI
		want     []string
		cpuLimit string
	}{
		{"refused, read back", &agentPoolAPI{refuseNative: `cpu-limit "1m" is below the minimum of 10m`},
			[]string{"refused", `cpu-limit "1m" is below the minimum of 10m`, "values Stackweaver holds"}, ""},
		{"unknown, read back", &agentPoolAPI{nativePatchStatus: http.StatusServiceUnavailable},
			[]string{"unknown", "the API timed out", "values Stackweaver holds"}, ""},
		{"gateway's 404, read back", &agentPoolAPI{nativePatchStatus: http.StatusNotFound},
			[]string{"unknown", "without a readable explanation", "values Stackweaver holds"}, ""},
		{"refused, not read back", &agentPoolAPI{refuseNative: `cpu-limit "1m" is below the minimum of 10m`, failNativeRead: true},
			[]string{"refused", "the API is restarting", "configured values", "not confirmed", "refresh"}, "1m"},
		{"unknown, not read back", &agentPoolAPI{nativePatchStatus: http.StatusServiceUnavailable, failNativeRead: true},
			[]string{"unknown", "the API is restarting", "configured values", "not confirmed", "refresh"}, "1m"},
	} {
		t.Run(c.name, func(t *testing.T) {
			meta := startAgentPoolAPI(t, c.api)
			state, diags := agentPoolApply(t, meta, nil, map[string]any{"name": "pool-a", "organization": "acme", "cpu_limit": "1m"})
			if diags.HasError() {
				t.Fatalf("the create returned an error, which taints the pool: %v", diags)
			}
			if len(diags) != 1 || diags[0].Severity != diag.Warning {
				t.Fatalf("diagnostics = %v, want exactly one warning", diags)
			}
			msg := diags[0].Summary + " " + diags[0].Detail
			for _, w := range append(c.want, "cpu_limit") {
				if !strings.Contains(msg, w) {
					t.Errorf("warning %q does not contain %q", msg, w)
				}
			}
			if state == nil || state.ID != "apool-1" || state.Attributes["cpu_limit"] != c.cpuLimit {
				t.Fatalf("saved state = %+v, want pool apool-1 with cpu_limit %q, as the warning says", state, c.cpuLimit)
			}
		})
	}
}

// TestAgentPoolRefreshNativeReadFailureKeepsPool pins R-16 F-02: when go-tfe reads the pool but the
// native settings read fails (503, or 404 for a pool go-tfe found), a refresh keeps the pool and its
// prior settings and warns that they are not confirmed.
func TestAgentPoolRefreshNativeReadFailureKeepsPool(t *testing.T) {
	for _, c := range []struct {
		name   string
		api    *agentPoolAPI
		reason string
	}{
		{"503", &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative(), failNativeRead: true}, "the API is restarting"},
		{"404", &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative(), nativeReadStatus: http.StatusNotFound}, "not found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			meta := startAgentPoolAPI(t, c.api)
			r := resourceTFEAgentPool()
			prior := &sdkterraform.InstanceState{ID: "apool-1", Attributes: agentPoolPrior(map[string]string{
				"cpu_limit": "500m", "memory_limit": "", "keep_failed_jobs_for": "3600", "limits_required": "false", "local_readthrough": "true",
			})}
			state, diags := r.RefreshWithoutUpgrade(context.Background(), prior, meta)
			if diags.HasError() {
				t.Fatalf("a failed settings read failed the refresh: %v", diags)
			}
			if len(diags) != 1 || diags[0].Severity != diag.Warning {
				t.Fatalf("diagnostics = %v, want one warning", diags)
			}
			msg := diags[0].Summary + " " + diags[0].Detail
			for _, w := range []string{c.reason, "not confirmed"} {
				if !strings.Contains(msg, w) {
					t.Errorf("warning %q does not contain %q", msg, w)
				}
			}
			if state == nil || state.ID != "apool-1" || state.Attributes["cpu_limit"] != "500m" || state.Attributes["keep_failed_jobs_for"] != "3600" {
				t.Fatalf("state = %+v, want the pool with its prior settings", state)
			}
		})
	}
}

// TestAgentPoolCreateReadBack404KeepsID pins R-16 F-03: a 404 on the read-back right after a
// confirmed create keeps the id and warns, and the next refresh decides; an ordinary refresh that
// meets a 404 removes the pool from state.
func TestAgentPoolCreateReadBack404KeepsID(t *testing.T) {
	api := &agentPoolAPI{stockReadNotFound: true}
	meta := startAgentPoolAPI(t, api)
	state, diags := agentPoolApply(t, meta, nil, map[string]any{"name": "pool-a", "organization": "acme", "cpu_limit": "500m"})
	if diags.HasError() {
		t.Fatalf("the create returned an error: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, w := range []string{"apool-1", "not found", "configured values", "refresh"} {
		if !strings.Contains(msg, w) {
			t.Errorf("warning %q does not contain %q", msg, w)
		}
	}
	if state == nil || state.ID != "apool-1" || state.Attributes["cpu_limit"] != "500m" {
		t.Fatalf("state = %+v, want the created pool with its configured values, as the warning says", state)
	}

	refreshed, diags := resourceTFEAgentPool().RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if refreshed != nil && refreshed.ID != "" {
		t.Errorf("an ordinary refresh that met a 404 kept the pool: %+v", refreshed)
	}
}

// TestAgentPoolUpdateRefusedThenReadFailsKeepsPrior pins R-18 F-03: when an update's native PATCH is
// refused and the read-back fails, the saved native settings are their prior values, and a refresh
// that cannot read them either keeps those, so a refused value never becomes the last known one.
func TestAgentPoolUpdateRefusedThenReadFailsKeepsPrior(t *testing.T) {
	api := &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative(),
		refuseNative: `cpu-limit "1m" is below the minimum of 10m`, failNativeRead: true}
	api.native["cpu-limit"] = "500m"
	meta := startAgentPoolAPI(t, api)
	prior := agentPoolPrior(map[string]string{
		"cpu_limit": "500m", "memory_limit": "", "keep_failed_jobs_for": "0", "limits_required": "false", "local_readthrough": "true",
	})
	state, diags := agentPoolApply(t, meta, prior, map[string]any{"name": "pool-a", "organization": "acme", "organization_scoped": true, "cpu_limit": "1m"})
	if !diags.HasError() {
		t.Fatal("a refused update returned no error")
	}
	if state == nil || state.Attributes["cpu_limit"] != "500m" {
		t.Fatalf("saved cpu_limit = %q, want the prior 500m, never the refused 1m", state.Attributes["cpu_limit"])
	}
	refreshed, diags := resourceTFEAgentPool().RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if refreshed == nil || refreshed.Attributes["cpu_limit"] != "500m" {
		t.Fatalf("refreshed cpu_limit = %q, want the prior 500m", refreshed.Attributes["cpu_limit"])
	}
}

// TestAgentPoolUpdateRenameRefusedKeepsPrior pins R-19 F-03: when go-tfe refuses the rename of a
// mixed update (409), no native PATCH is sent, the saved state keeps the prior name and native
// settings, and a refresh that cannot read the settings keeps the prior limit.
func TestAgentPoolUpdateRenameRefusedKeepsPrior(t *testing.T) {
	api := &agentPoolAPI{name: "pool-a", orgScoped: true, native: newPoolNative(), refuseRename: true}
	api.native["cpu-limit"] = "500m"
	meta := startAgentPoolAPI(t, api)
	prior := agentPoolPrior(map[string]string{
		"cpu_limit": "500m", "memory_limit": "", "keep_failed_jobs_for": "0", "limits_required": "false", "local_readthrough": "true",
	})
	state, diags := agentPoolApply(t, meta, prior, map[string]any{"name": "pool-b", "organization": "acme", "organization_scoped": true, "cpu_limit": "1m"})
	if !diags.HasError() {
		t.Fatal("a refused rename returned no error")
	}
	for _, w := range writes(api.take()) {
		if !w.goTFE {
			t.Errorf("a native write was sent after the refused rename: %+v", w)
		}
	}
	if state == nil || state.Attributes["cpu_limit"] != "500m" || state.Attributes["name"] != "pool-a" {
		t.Fatalf("saved state = %+v, want the prior name pool-a and cpu_limit 500m", state)
	}
	api.mu.Lock()
	api.failNativeRead = true
	api.mu.Unlock()
	refreshed, diags := resourceTFEAgentPool().RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if refreshed == nil || refreshed.Attributes["cpu_limit"] != "500m" {
		t.Fatalf("refreshed cpu_limit = %q, want the prior 500m", refreshed.Attributes["cpu_limit"])
	}
}

// TestAgentPoolStockCreateReadBackFails pins R-21 F-04: a create with no native setting configured,
// whose read-back fails, keeps the pool id and asks for a refresh, and its warning describes only the
// writes that ran: no list of applied settings, since none was sent.
func TestAgentPoolStockCreateReadBackFails(t *testing.T) {
	api := &agentPoolAPI{failNativeRead: true}
	meta := startAgentPoolAPI(t, api)
	state, diags := agentPoolApply(t, meta, nil, map[string]any{"name": "pool-a", "organization": "acme"})
	if diags.HasError() {
		t.Fatalf("the create returned an error: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, w := range []string{"apool-1", "the API is restarting", "refresh"} {
		if !strings.Contains(msg, w) {
			t.Errorf("warning %q does not contain %q", msg, w)
		}
	}
	if strings.Contains(msg, "applied") {
		t.Errorf("warning %q claims applied settings, though no native setting was sent", msg)
	}
	for _, w := range writes(api.take()) {
		if !w.goTFE {
			t.Errorf("a native write was sent for a stock create: %+v", w)
		}
	}
	if state == nil || state.ID != "apool-1" {
		t.Fatalf("state = %+v, want the created pool", state)
	}
}
