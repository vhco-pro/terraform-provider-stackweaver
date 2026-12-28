// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty/msgpack"
	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

type workspaceAutoApplySnapshot struct {
	autoApply           bool
	autoApplyRunTrigger bool
	policy              string
}

// workspaceAutoApplyAPI serves one workspace to go-tfe and the native client, modeling
// auto-apply-policy and plan-expiry-hours on both current and older Stackweaver APIs.
type workspaceAutoApplyAPI struct {
	mu        sync.Mutex
	requests  []levelRequest
	snapshots []workspaceAutoApplySnapshot

	orgName   string
	wsID      string
	wsName    string
	tfeAttrs  map[string]any
	native    map[string]any
	olderAPI  bool
	deleted   bool
	failRead  bool
	failCode  int
	failTitle string
	failMsg   string

	refuseStatus    int
	refuseDetail    string
	refuseAttribute string
}

func newWorkspaceAutoApplyAPI() *workspaceAutoApplyAPI {
	return &workspaceAutoApplyAPI{
		orgName: "acme",
		wsID:    "ws-1",
		wsName:  "network",
		tfeAttrs: map[string]any{
			"name":                          "network",
			"description":                   "network workspace",
			"allow-destroy-plan":            true,
			"auto-apply":                    true,
			"auto-apply-run-trigger":        false,
			"file-triggers-enabled":         true,
			"global-remote-state":           false,
			"project-remote-state":          false,
			"queue-all-runs":                true,
			"speculative-enabled":           true,
			"structured-run-output-enabled": true,
			"working-directory":             "",
			"execution-mode":                "remote",
			"operations":                    true,
			"created-at":                    "2026-01-01T00:00:00Z",
			"updated-at":                    "2026-01-01T00:00:00Z",
		},
		native: map[string]any{
			"run-timeout":         int64(0),
			"run-image-id":        nil,
			"identity-binding-id": nil,
			"provider-lock-mode":  "inherit",
			"auto-apply-policy":   "all-changes",
			"plan-expiry-hours":   int64(336),
		},
	}
}

func (a *workspaceAutoApplyAPI) doc() map[string]any {
	attrs := levelMerge(map[string]any{}, a.tfeAttrs)
	for k, v := range a.native {
		if k == "run-timeout" && v == int64(0) {
			continue
		}
		if a.olderAPI && (k == "auto-apply-policy" || k == "plan-expiry-hours") {
			continue
		}
		attrs[k] = v
	}
	return map[string]any{
		"id":         a.wsID,
		"type":       "workspaces",
		"attributes": attrs,
		"relationships": map[string]any{
			"organization": map[string]any{"data": map[string]any{"id": a.orgName, "type": "organizations"}},
			"project":      map[string]any{"data": map[string]any{"id": "prj-1", "type": "projects"}},
		},
	}
}

func (a *workspaceAutoApplyAPI) recordSnapshot() {
	autoApply, _ := a.tfeAttrs["auto-apply"].(bool)
	autoApplyRunTrigger, _ := a.tfeAttrs["auto-apply-run-trigger"].(bool)
	policy := ""
	if !a.olderAPI {
		policy, _ = a.native["auto-apply-policy"].(string)
	}
	a.snapshots = append(a.snapshots, workspaceAutoApplySnapshot{
		autoApply:           autoApply,
		autoApplyRunTrigger: autoApplyRunTrigger,
		policy:              policy,
	})
}

func (a *workspaceAutoApplyAPI) takeSnapshots() []workspaceAutoApplySnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.snapshots
	a.snapshots = nil
	return out
}

func (a *workspaceAutoApplyAPI) take() []levelRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.requests
	a.requests = nil
	return out
}

func (a *workspaceAutoApplyAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	goTFE := r.Header.Get("User-Agent") == "go-tfe"
	if r.URL.Path != "/api/v2/ping" {
		a.requests = append(a.requests, levelRequest{method: r.Method, path: r.URL.Path, body: string(b), goTFE: goTFE})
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
	writeErr := func(status int, title, detail string) {
		if title == "" {
			title = http.StatusText(status)
		}
		write(status, map[string]any{"errors": []any{map[string]any{
			"status": fmt.Sprint(status), "title": title, "detail": detail,
		}}})
	}

	wsByID := "/api/v2/workspaces/" + a.wsID
	wsByName := "/api/v2/organizations/" + a.orgName + "/workspaces/" + a.wsName

	switch {
	case r.URL.Path == "/api/v2/ping":
		w.Header().Set("TFP-API-Version", "2.5")
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v2/organizations/"+a.orgName+"/workspaces":
		levelMerge(a.tfeAttrs, in.Data.Attributes)
		if name, ok := in.Data.Attributes["name"].(string); ok && name != "" {
			a.wsName = name
		}
		a.recordSnapshot()
		write(http.StatusCreated, map[string]any{"data": a.doc()})

	case r.Method == http.MethodGet && (r.URL.Path == wsByID || r.URL.Path == wsByName):
		if a.deleted {
			writeErr(http.StatusNotFound, "Not Found", "workspace not found")
			return
		}
		if !goTFE && a.failRead {
			code := a.failCode
			if code == 0 {
				code = http.StatusInternalServerError
			}
			writeErr(code, a.failTitle, a.failMsg)
			return
		}
		write(http.StatusOK, map[string]any{"data": a.doc()})

	case r.Method == http.MethodGet && r.URL.Path == wsByID+"/relationships/remote-state-consumers":
		write(http.StatusOK, map[string]any{
			"data": []any{},
			"meta": map[string]any{"pagination": map[string]any{"current-page": 1, "total-pages": 1, "total-count": 0}},
		})

	case r.Method == http.MethodPatch && r.URL.Path == wsByID && goTFE:
		levelMerge(a.tfeAttrs, in.Data.Attributes)
		a.recordSnapshot()
		write(http.StatusOK, map[string]any{"data": a.doc()})

	case r.Method == http.MethodPatch && r.URL.Path == wsByID:
		if _, selected := in.Data.Attributes[a.refuseAttribute]; a.refuseStatus != 0 && (a.refuseAttribute == "" || selected) {
			if a.refuseStatus == http.StatusNotFound {
				a.deleted = true
			}
			writeErr(a.refuseStatus, "", a.refuseDetail)
			return
		}
		tfeUpdates := map[string]any{}
		nativeUpdates := map[string]any{}
		for k, v := range in.Data.Attributes {
			switch k {
			case "auto-apply", "auto-apply-run-trigger":
				tfeUpdates[k] = v
			case "auto-apply-policy", "plan-expiry-hours":
				if !a.olderAPI {
					nativeUpdates[k] = v
				}
			default:
				nativeUpdates[k] = v
			}
		}
		levelMerge(a.tfeAttrs, tfeUpdates)
		levelApplyNative(a.native, nativeUpdates)
		a.recordSnapshot()
		write(http.StatusOK, map[string]any{"data": a.doc()})

	default:
		writeErr(http.StatusNotFound, "not found", "route not found")
	}
}

func startWorkspaceAutoApplyAPI(t *testing.T, api *workspaceAutoApplyAPI) ConfiguredClient {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := stackweaver.NewClient(stackweaver.Config{
		BaseURL:    srv.URL,
		Token:      "sw-test-bearer",
		HTTPClient: srv.Client(),
		Sleep:      func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Organization: api.orgName, Stackweaver: sw}
}

func workspaceDataSourceRead(t *testing.T, meta ConfiguredClient, config map[string]any) (*sdkterraform.InstanceState, sdkdiag.Diagnostics) {
	t.Helper()
	r := dataSourceTFEWorkspace()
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

func TestWorkspaceAutoApplyPolicySchema(t *testing.T) {
	p := Provider()
	api := newWorkspaceAutoApplyAPI()
	p.SetMeta(startWorkspaceAutoApplyAPI(t, api))
	server := p.GRPCProvider()
	for _, name := range []string{"tfe_workspace", "stackweaver_workspace"} {
		r := p.ResourcesMap[name]
		if r == nil {
			t.Fatalf("resource %s is not registered", name)
		}

		validate := func(attr string, value any, wantValid bool) {
			t.Helper()
			config := levelConfigValue(t, r, workspaceNativeTestConfig(map[string]any{attr: value}))
			raw, err := msgpack.Marshal(config, r.CoreConfigSchema().ImpliedType())
			if err != nil {
				t.Fatal(err)
			}
			resp, err := server.ValidateResourceTypeConfig(t.Context(), &tfprotov5.ValidateResourceTypeConfigRequest{
				TypeName: name,
				Config:   &tfprotov5.DynamicValue{MsgPack: raw},
			})
			if err != nil {
				t.Fatal(err)
			}
			var errors []string
			for _, diagnostic := range resp.Diagnostics {
				if diagnostic.Severity == tfprotov5.DiagnosticSeverityError {
					errors = append(errors, diagnostic.Summary)
				}
			}
			if wantValid && len(errors) != 0 || !wantValid && (len(errors) != 1 || !strings.Contains(errors[0], attr)) {
				t.Errorf("%s: validating %s = %v: valid %v, errors %v", name, attr, value, wantValid, errors)
			}
		}

		policy, ok := r.Schema["auto_apply_policy"]
		if !ok {
			t.Fatalf("%s: auto_apply_policy is missing", name)
		}
		if !policy.Optional || !policy.Computed || policy.Required || policy.Default != nil || policy.ForceNew {
			t.Errorf("%s: auto_apply_policy must be Optional and Computed with no default and not ForceNew", name)
		}
		if strings.TrimSpace(policy.Description) == "" {
			t.Errorf("%s: auto_apply_policy has no description", name)
		}
		for v, wantValid := range map[string]bool{
			"all-changes":         true,
			"creates-and-updates": true,
			"creates-only":        true,
			"":                    false,
			"none":                false,
			"ALL-CHANGES":         false,
		} {
			validate("auto_apply_policy", v, wantValid)
		}

		expiry, ok := r.Schema["plan_expiry_hours"]
		if !ok {
			t.Fatalf("%s: plan_expiry_hours is missing", name)
		}
		if !expiry.Optional || !expiry.Computed || expiry.Required || expiry.Default != nil || expiry.ForceNew {
			t.Errorf("%s: plan_expiry_hours must be Optional and Computed with no default and not ForceNew", name)
		}
		if strings.TrimSpace(expiry.Description) == "" {
			t.Errorf("%s: plan_expiry_hours has no description", name)
		}
		for v, wantValid := range map[int]bool{-1: false, 0: true, 1: true, 336: true, 8760: true, 8761: false} {
			validate("plan_expiry_hours", v, wantValid)
		}

		ds := p.DataSourcesMap[name]
		if ds == nil {
			t.Fatalf("data source %s is not registered", name)
		}
		if ds.ReadContext == nil {
			t.Errorf("data source %s must use ReadContext", name)
		}
		for _, k := range []string{"auto_apply_policy", "plan_expiry_hours"} {
			a, ok := ds.Schema[k]
			if !ok {
				t.Fatalf("data source %s: %s is missing", name, k)
			}
			if !a.Computed || a.Optional || a.Required {
				t.Errorf("data source %s: %s must be Computed only", name, k)
			}
			if strings.TrimSpace(a.Description) == "" {
				t.Errorf("data source %s: %s has no description", name, k)
			}
		}
	}
	for _, req := range api.take() {
		if req.method != http.MethodGet {
			t.Errorf("configuration validation sent a write: %s %s", req.method, req.path)
		}
	}
}

func TestWorkspaceAutoApplyPolicyCRUDAndOmission(t *testing.T) {
	r := resourceTFEWorkspace()

	t.Run("omitted on create reads server defaults and plans empty", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		meta := startWorkspaceAutoApplyAPI(t, api)

		state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(nil))
		if diags.HasError() {
			t.Fatal(diags)
		}
		if native := levelWrites(api.take(), false); len(native) != 0 {
			t.Fatalf("omitted create sent native writes: %+v", native)
		}
		if state.Attributes["auto_apply_policy"] != "all-changes" || state.Attributes["plan_expiry_hours"] != "336" {
			t.Fatalf("state = %q / %q, want all-changes / 336", state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"])
		}
		if d, _, _ := levelSDKPlan(t, r, meta, state, workspaceNativeTestConfig(nil)); d != nil {
			t.Fatalf("plan after omitted create = %v, want empty", d.Attributes)
		}
	})

	t.Run("create with explicit policy and zero expiry then update and remove", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		meta := startWorkspaceAutoApplyAPI(t, api)

		cfgCreate := workspaceNativeTestConfig(map[string]any{
			"auto_apply_policy": "creates-and-updates",
			"plan_expiry_hours": 0,
		})
		state, diags := levelSDKApply(t, r, meta, nil, cfgCreate)
		if diags.HasError() {
			t.Fatal(diags)
		}
		native := levelWrites(api.take(), false)
		wantCreate := `{"data":{"attributes":{"auto-apply-policy":"creates-and-updates","plan-expiry-hours":0},"type":"workspaces"}}`
		if len(native) != 1 || native[0].method != http.MethodPatch || native[0].path != "/api/v2/workspaces/ws-1" || native[0].body != wantCreate {
			t.Fatalf("native writes = %+v\nwant one PATCH %s", native, wantCreate)
		}
		if state.Attributes["auto_apply_policy"] != "creates-and-updates" || state.Attributes["plan_expiry_hours"] != "0" {
			t.Fatalf("state = %q / %q, want creates-and-updates / 0", state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"])
		}
		if d, _, _ := levelSDKPlan(t, r, meta, state, cfgCreate); d != nil {
			t.Fatalf("plan after create = %v, want empty", d.Attributes)
		}

		// Change both attributes in place.
		cfgUpdate := workspaceNativeTestConfig(map[string]any{
			"auto_apply_policy": "creates-only",
			"plan_expiry_hours": 48,
		})
		planDiff, _, _ := levelSDKPlan(t, r, meta, state, cfgUpdate)
		if planDiff == nil || planDiff.RequiresNew() {
			t.Fatalf("update plan = %+v, want in-place update", planDiff)
		}
		state, diags = levelSDKApply(t, r, meta, state, cfgUpdate)
		if diags.HasError() {
			t.Fatal(diags)
		}
		native = levelWrites(api.take(), false)
		wantUpdate := `{"data":{"attributes":{"auto-apply-policy":"creates-only","plan-expiry-hours":48},"type":"workspaces"}}`
		if len(native) != 1 || native[0].body != wantUpdate {
			t.Fatalf("native writes = %+v\nwant one PATCH %s", native, wantUpdate)
		}
		if state.Attributes["auto_apply_policy"] != "creates-only" || state.Attributes["plan_expiry_hours"] != "48" {
			t.Fatalf("state = %q / %q, want creates-only / 48", state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"])
		}

		// Set plan_expiry_hours back to 0 while keeping auto_apply_policy unchanged.
		cfgZero := workspaceNativeTestConfig(map[string]any{
			"auto_apply_policy": "creates-only",
			"plan_expiry_hours": 0,
		})
		planDiff, _, _ = levelSDKPlan(t, r, meta, state, cfgZero)
		if planDiff == nil || planDiff.RequiresNew() || planDiff.Attributes["plan_expiry_hours"] == nil {
			t.Fatalf("zero update plan = %+v, want in-place update of plan_expiry_hours", planDiff)
		}
		state, diags = levelSDKApply(t, r, meta, state, cfgZero)
		if diags.HasError() {
			t.Fatal(diags)
		}
		native = levelWrites(api.take(), false)
		wantZero := `{"data":{"attributes":{"plan-expiry-hours":0},"type":"workspaces"}}`
		if len(native) != 1 || native[0].body != wantZero {
			t.Fatalf("native writes = %+v\nwant one PATCH %s", native, wantZero)
		}
		if state.Attributes["plan_expiry_hours"] != "0" {
			t.Fatalf("state plan_expiry_hours = %q, want 0", state.Attributes["plan_expiry_hours"])
		}
		if d, _, _ := levelSDKPlan(t, r, meta, state, cfgZero); d != nil {
			t.Fatalf("plan after zero update = %v, want empty", d.Attributes)
		}

		// Removing both from configuration plans nothing and keeps the server's values.
		if d, _, _ := levelSDKPlan(t, r, meta, state, workspaceNativeTestConfig(nil)); d != nil {
			t.Fatalf("removing both settings planned %v, want empty", d.Attributes)
		}
		if api.native["auto-apply-policy"] != "creates-only" || api.native["plan-expiry-hours"] != int64(0) {
			t.Fatalf("server native values changed to %v", api.native)
		}
	})
}

func TestWorkspaceAutoApplyPolicyImport(t *testing.T) {
	r := resourceTFEWorkspace()
	for _, tc := range []struct {
		name     string
		importID string
		policy   string
		expiry   int64
	}{
		{"by id", "ws-1", "creates-and-updates", 72},
		{"by org and name with zero expiry", "acme/network", "creates-only", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newWorkspaceAutoApplyAPI()
			api.native["auto-apply-policy"] = tc.policy
			api.native["plan-expiry-hours"] = tc.expiry
			meta := startWorkspaceAutoApplyAPI(t, api)

			d := r.Data(nil)
			d.SetId(tc.importID)
			imported, err := resourceTFEWorkspaceImporter(context.Background(), d, meta)
			if err != nil {
				t.Fatalf("import %s: %v", tc.importID, err)
			}
			if len(imported) != 1 || imported[0].Id() != "ws-1" {
				t.Fatalf("imported = %+v, want ws-1", imported)
			}
			state, diags := r.RefreshWithoutUpgrade(context.Background(), imported[0].State(), meta)
			if diags.HasError() {
				t.Fatalf("refresh after import: %v", diags)
			}
			if state.Attributes["auto_apply_policy"] != tc.policy || state.Attributes["plan_expiry_hours"] != fmt.Sprint(tc.expiry) {
				t.Fatalf("imported state = %q / %q, want %q / %d",
					state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"], tc.policy, tc.expiry)
			}
		})
	}
}

func TestWorkspaceAutoApplyPolicyRefusals(t *testing.T) {
	r := resourceTFEWorkspace()
	for _, tc := range []struct {
		status   int
		detail   string
		wantText string
	}{
		{http.StatusForbidden, "caller may not edit workspace settings", "caller may not edit workspace settings"},
		{http.StatusNotFound, "workspace ws-1 was not found", "workspace ws-1 was not found"},
		{http.StatusConflict, "workspace is being modified by another request", "workspace is being modified by another request"},
		{http.StatusUnprocessableEntity, "auto-apply-policy must be all-changes, creates-and-updates or creates-only", "auto-apply-policy must be all-changes, creates-and-updates or creates-only"},
	} {
		t.Run(fmt.Sprintf("%d", tc.status), func(t *testing.T) {
			// On create, a refusal is a warning (unless the workspace disappeared on 404).
			if tc.status != http.StatusNotFound {
				api := newWorkspaceAutoApplyAPI()
				api.refuseStatus = tc.status
				api.refuseDetail = tc.detail
				meta := startWorkspaceAutoApplyAPI(t, api)
				cfg := workspaceNativeTestConfig(map[string]any{
					"auto_apply_policy": "creates-only",
					"plan_expiry_hours": 24,
				})
				state, diags := levelSDKApply(t, r, meta, nil, cfg)
				if diags.HasError() {
					t.Fatalf("create refusal %d returned error: %v", tc.status, diags)
				}
				if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
					t.Fatalf("create refusal %d diags = %v, want one warning", tc.status, diags)
				}
				msg := workspaceDiagText(diags)
				for _, want := range []string{"auto_apply_policy", "plan_expiry_hours", tc.detail} {
					if !strings.Contains(msg, want) {
						t.Errorf("create warning %q does not contain %q", msg, want)
					}
				}
				if state.Attributes["auto_apply_policy"] != "all-changes" || state.Attributes["plan_expiry_hours"] != "336" {
					t.Errorf("state after refused create = %q / %q, want server defaults",
						state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"])
				}
			}

			// On update, a refusal is an error carrying the API text and leaves state at the server's values.
			api := newWorkspaceAutoApplyAPI()
			meta := startWorkspaceAutoApplyAPI(t, api)
			state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(nil))
			if diags.HasError() {
				t.Fatal(diags)
			}
			api.mu.Lock()
			api.refuseStatus = tc.status
			api.refuseDetail = tc.detail
			api.mu.Unlock()
			failed, diags := levelSDKApply(t, r, meta, state, workspaceNativeTestConfig(map[string]any{
				"auto_apply_policy": "creates-only",
				"plan_expiry_hours": 24,
			}))
			if !diags.HasError() {
				t.Fatalf("update refusal %d returned no error", tc.status)
			}
			if msg := workspaceDiagText(diags); !strings.Contains(msg, tc.wantText) {
				t.Errorf("update error %q does not contain %q", msg, tc.wantText)
			}
			if tc.status != http.StatusNotFound {
				if failed == nil || failed.Attributes["auto_apply_policy"] != "all-changes" || failed.Attributes["plan_expiry_hours"] != "336" {
					t.Errorf("state after refused update = %+v, want unchanged server values", failed)
				}
			}
		})
	}
}

func TestWorkspaceAutoApplyPolicyRefusalKeepsAutoApplyDisabled(t *testing.T) {
	r := resourceTFEWorkspace()

	assertNoBroadEnable := func(t *testing.T, snaps []workspaceAutoApplySnapshot, wantPolicy string) {
		t.Helper()
		for i, s := range snaps {
			if (s.autoApply || s.autoApplyRunTrigger) && s.policy != wantPolicy {
				t.Errorf("snapshot %d had auto_apply=%v auto_apply_run_trigger=%v under policy %q (want %q)",
					i, s.autoApply, s.autoApplyRunTrigger, s.policy, wantPolicy)
			}
		}
	}

	t.Run("create refused keeps both flags disabled", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.tfeAttrs["auto-apply"] = false
		api.refuseStatus = http.StatusUnprocessableEntity
		api.refuseDetail = "auto-apply-policy is locked by policy"
		meta := startWorkspaceAutoApplyAPI(t, api)

		cfg := workspaceNativeTestConfig(map[string]any{
			"auto_apply":             true,
			"auto_apply_run_trigger": true,
			"auto_apply_policy":      "creates-only",
		})
		state, diags := levelSDKApply(t, r, meta, nil, cfg)
		if diags.HasError() {
			t.Fatalf("refused create returned error: %v", diags)
		}
		if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
			t.Fatalf("diags = %v, want one warning", diags)
		}
		msg := workspaceDiagText(diags)
		for _, want := range []string{"auto_apply_policy", "auto_apply", "auto_apply_run_trigger", "auto-apply-policy is locked by policy"} {
			if !strings.Contains(msg, want) {
				t.Errorf("warning %q does not contain %q", msg, want)
			}
		}
		assertNoBroadEnable(t, api.takeSnapshots(), "creates-only")
		if api.tfeAttrs["auto-apply"] != false || api.tfeAttrs["auto-apply-run-trigger"] != false {
			t.Fatalf("server enabled auto-apply flags after refused policy PATCH: auto-apply=%v auto-apply-run-trigger=%v",
				api.tfeAttrs["auto-apply"], api.tfeAttrs["auto-apply-run-trigger"])
		}
		if state.Attributes["auto_apply"] != "false" || state.Attributes["auto_apply_run_trigger"] != "false" || state.Attributes["auto_apply_policy"] != "all-changes" {
			t.Fatalf("state = auto_apply:%q auto_apply_run_trigger:%q policy:%q, want false / false / all-changes",
				state.Attributes["auto_apply"], state.Attributes["auto_apply_run_trigger"], state.Attributes["auto_apply_policy"])
		}
		planDiff, _, _ := levelSDKPlan(t, r, meta, state, cfg)
		if planDiff == nil || planDiff.RequiresNew() {
			t.Fatalf("next plan = %+v, want in-place update", planDiff)
		}
		for _, k := range []string{"auto_apply", "auto_apply_run_trigger", "auto_apply_policy"} {
			if planDiff.Attributes[k] == nil {
				t.Errorf("next plan missing %s: %+v", k, planDiff.Attributes)
			}
		}
	})

	t.Run("create with restrictive policy never enables under all-changes", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.tfeAttrs["auto-apply"] = false
		meta := startWorkspaceAutoApplyAPI(t, api)

		cfg := workspaceNativeTestConfig(map[string]any{
			"auto_apply":             true,
			"auto_apply_run_trigger": true,
			"auto_apply_policy":      "creates-only",
		})
		state, diags := levelSDKApply(t, r, meta, nil, cfg)
		if diags.HasError() {
			t.Fatalf("create failed: %v", diags)
		}
		if len(diags) != 0 {
			t.Fatalf("unexpected diagnostics: %v", diags)
		}
		assertNoBroadEnable(t, api.takeSnapshots(), "creates-only")
		if api.tfeAttrs["auto-apply"] != true || api.tfeAttrs["auto-apply-run-trigger"] != true || api.native["auto-apply-policy"] != "creates-only" {
			t.Fatalf("server = auto-apply:%v trigger:%v policy:%v, want true / true / creates-only",
				api.tfeAttrs["auto-apply"], api.tfeAttrs["auto-apply-run-trigger"], api.native["auto-apply-policy"])
		}
		if state.Attributes["auto_apply"] != "true" || state.Attributes["auto_apply_run_trigger"] != "true" || state.Attributes["auto_apply_policy"] != "creates-only" {
			t.Fatalf("state = auto_apply:%q trigger:%q policy:%q, want true / true / creates-only",
				state.Attributes["auto_apply"], state.Attributes["auto_apply_run_trigger"], state.Attributes["auto_apply_policy"])
		}
		if d, _, _ := levelSDKPlan(t, r, meta, state, cfg); d != nil {
			t.Fatalf("next plan = %v, want empty", d.Attributes)
		}
	})

	t.Run("update refused keeps both flags disabled", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.tfeAttrs["auto-apply"] = false
		meta := startWorkspaceAutoApplyAPI(t, api)

		baseCfg := workspaceNativeTestConfig(map[string]any{
			"auto_apply":             false,
			"auto_apply_run_trigger": false,
		})
		state, diags := levelSDKApply(t, r, meta, nil, baseCfg)
		if diags.HasError() {
			t.Fatal(diags)
		}
		api.take()
		api.takeSnapshots()

		api.mu.Lock()
		api.refuseStatus = http.StatusForbidden
		api.refuseDetail = "caller may not change auto-apply-policy"
		api.mu.Unlock()

		updateCfg := workspaceNativeTestConfig(map[string]any{
			"description":            "updated description",
			"auto_apply":             true,
			"auto_apply_run_trigger": true,
			"auto_apply_policy":      "creates-only",
		})
		failed, diags := levelSDKApply(t, r, meta, state, updateCfg)
		if !diags.HasError() {
			t.Fatal("refused update returned no error")
		}
		if msg := workspaceDiagText(diags); !strings.Contains(msg, "caller may not change auto-apply-policy") {
			t.Errorf("error %q does not contain API refusal", msg)
		}
		assertNoBroadEnable(t, api.takeSnapshots(), "creates-only")
		if api.tfeAttrs["auto-apply"] != false || api.tfeAttrs["auto-apply-run-trigger"] != false || api.native["auto-apply-policy"] != "all-changes" {
			t.Fatalf("server = auto-apply:%v trigger:%v policy:%v, want false / false / all-changes",
				api.tfeAttrs["auto-apply"], api.tfeAttrs["auto-apply-run-trigger"], api.native["auto-apply-policy"])
		}
		if failed == nil || failed.Attributes["auto_apply"] != "false" || failed.Attributes["auto_apply_run_trigger"] != "false" || failed.Attributes["auto_apply_policy"] != "all-changes" {
			t.Fatalf("state after refused update = %+v, want false / false / all-changes", failed)
		}
	})

	t.Run("update enabling flags with creates-and-updates never enables under all-changes", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.tfeAttrs["auto-apply"] = false
		meta := startWorkspaceAutoApplyAPI(t, api)

		baseCfg := workspaceNativeTestConfig(map[string]any{
			"auto_apply":             false,
			"auto_apply_run_trigger": false,
		})
		state, diags := levelSDKApply(t, r, meta, nil, baseCfg)
		if diags.HasError() {
			t.Fatal(diags)
		}
		api.take()
		api.takeSnapshots()

		updateCfg := workspaceNativeTestConfig(map[string]any{
			"auto_apply":             true,
			"auto_apply_run_trigger": true,
			"auto_apply_policy":      "creates-and-updates",
		})
		state, diags = levelSDKApply(t, r, meta, state, updateCfg)
		if diags.HasError() {
			t.Fatalf("update failed: %v", diags)
		}
		assertNoBroadEnable(t, api.takeSnapshots(), "creates-and-updates")
		if state.Attributes["auto_apply"] != "true" || state.Attributes["auto_apply_run_trigger"] != "true" || state.Attributes["auto_apply_policy"] != "creates-and-updates" {
			t.Fatalf("state = auto_apply:%q trigger:%q policy:%q, want true / true / creates-and-updates",
				state.Attributes["auto_apply"], state.Attributes["auto_apply_run_trigger"], state.Attributes["auto_apply_policy"])
		}
		if d, _, _ := levelSDKPlan(t, r, meta, state, updateCfg); d != nil {
			t.Fatalf("next plan = %v, want empty", d.Attributes)
		}
	})

	t.Run("older API ignoring restrictive policy leaves both flags disabled", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.tfeAttrs["auto-apply"] = false
		api.olderAPI = true
		meta := startWorkspaceAutoApplyAPI(t, api)

		cfg := workspaceNativeTestConfig(map[string]any{
			"auto_apply":             true,
			"auto_apply_run_trigger": true,
			"auto_apply_policy":      "creates-only",
		})
		state, diags := levelSDKApply(t, r, meta, nil, cfg)
		if diags.HasError() {
			t.Fatalf("create on older API returned error: %v", diags)
		}
		if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
			t.Fatalf("create diags = %v, want one warning", diags)
		}
		assertNoBroadEnable(t, api.takeSnapshots(), "creates-only")
		if api.tfeAttrs["auto-apply"] != false || api.tfeAttrs["auto-apply-run-trigger"] != false {
			t.Fatalf("older API enabled flags without confirming policy: auto-apply=%v trigger=%v",
				api.tfeAttrs["auto-apply"], api.tfeAttrs["auto-apply-run-trigger"])
		}
		if state.Attributes["auto_apply"] != "false" || state.Attributes["auto_apply_run_trigger"] != "false" {
			t.Fatalf("state = auto_apply:%q trigger:%q, want false / false",
				state.Attributes["auto_apply"], state.Attributes["auto_apply_run_trigger"])
		}

		// Retrying as an update on the older API errors and keeps both flags disabled.
		failed, diags := levelSDKApply(t, r, meta, state, cfg)
		if !diags.HasError() {
			t.Fatal("update on older API returned no error")
		}
		assertNoBroadEnable(t, api.takeSnapshots(), "creates-only")
		if api.tfeAttrs["auto-apply"] != false || api.tfeAttrs["auto-apply-run-trigger"] != false {
			t.Fatalf("older API enabled flags on update: auto-apply=%v trigger=%v",
				api.tfeAttrs["auto-apply"], api.tfeAttrs["auto-apply-run-trigger"])
		}
		if failed == nil || failed.Attributes["auto_apply"] != "false" || failed.Attributes["auto_apply_run_trigger"] != "false" {
			t.Fatalf("state after update on older API = %+v, want false / false", failed)
		}
	})

	t.Run("create inheriting then move refused keeps both flags disabled", func(t *testing.T) {
		api := &levelAPI{
			bindingPools: map[string]string{"ib-a": "apool-a", "ib-b": "apool-b"},
			projectPool:  "apool-a",
			refuseStatus: http.StatusUnprocessableEntity,
			refuseDetail: "auto-apply-policy refused during move",
		}
		meta := startLevelAPI(t, api)
		api.projectNative = levelMerge(levelNewProjectNative(), map[string]any{"identity-binding-id": "ib-a"})

		cfg := workspaceNativeTestConfig(map[string]any{
			"execution_mode":         "agent",
			"agent_pool_id":          "apool-b",
			"identity_binding_id":    "ib-b",
			"auto_apply":             true,
			"auto_apply_run_trigger": true,
			"auto_apply_policy":      "creates-only",
		})
		state, diags := levelSDKApply(t, r, meta, nil, cfg)
		if diags.HasError() {
			t.Fatalf("refused inheriting create returned error: %v", diags)
		}
		if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
			t.Fatalf("diags = %v, want one warning", diags)
		}
		msg := workspaceDiagText(diags)
		for _, want := range []string{"auto_apply_policy", "auto_apply", "auto_apply_run_trigger", "auto-apply-policy refused during move"} {
			if !strings.Contains(msg, want) {
				t.Errorf("warning %q does not contain %q", msg, want)
			}
		}
		if api.workspaceTFE["auto-apply"] != false || api.workspaceTFE["auto-apply-run-trigger"] != false {
			t.Fatalf("server enabled flags on refused inheriting create: auto-apply=%v trigger=%v",
				api.workspaceTFE["auto-apply"], api.workspaceTFE["auto-apply-run-trigger"])
		}
		if state.Attributes["auto_apply"] != "false" || state.Attributes["auto_apply_run_trigger"] != "false" {
			t.Fatalf("state = auto_apply:%q trigger:%q, want false / false",
				state.Attributes["auto_apply"], state.Attributes["auto_apply_run_trigger"])
		}
	})
}

func TestWorkspaceAutoApplyEnableRefusalAfterPolicyConfirmation(t *testing.T) {
	api := newWorkspaceAutoApplyAPI()
	api.tfeAttrs["auto-apply"] = false
	api.refuseStatus = http.StatusForbidden
	api.refuseAttribute = "auto-apply"
	api.refuseDetail = "enabling auto-apply was refused"
	meta := startWorkspaceAutoApplyAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
		"auto_apply": false, "auto_apply_run_trigger": false,
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	cfg := workspaceNativeTestConfig(map[string]any{
		"auto_apply": true, "auto_apply_run_trigger": true, "auto_apply_policy": "creates-only",
	})
	failed, diags := levelSDKApply(t, r, meta, state, cfg)
	msg := workspaceDiagText(diags)
	if !diags.HasError() || !strings.Contains(msg, api.refuseDetail) ||
		!strings.Contains(msg, `after confirming auto_apply_policy "creates-only"`) {
		t.Errorf("diagnostics = %v, want the enable refusal after policy confirmation", diags)
	}
	if failed == nil || failed.ID != state.ID || failed.Attributes["auto_apply_policy"] != "creates-only" ||
		failed.Attributes["auto_apply"] != "false" || failed.Attributes["auto_apply_run_trigger"] != "false" {
		t.Fatalf("state after refused enable = %+v, want restrictive policy with both flags disabled", failed)
	}
	native := levelWrites(api.take(), false)
	if len(native) != 2 || !strings.Contains(native[0].body, `"auto-apply-policy":"creates-only"`) ||
		!strings.Contains(native[1].body, `"auto-apply":true,"auto-apply-run-trigger":true`) {
		t.Fatalf("native writes = %+v, want policy followed by flag enablement", native)
	}

	api.mu.Lock()
	api.refuseStatus = 0
	api.mu.Unlock()
	finished, diags := levelSDKApply(t, r, meta, failed, cfg)
	if diags.HasError() || finished.ID != state.ID || finished.Attributes["auto_apply_policy"] != "creates-only" ||
		finished.Attributes["auto_apply"] != "true" || finished.Attributes["auto_apply_run_trigger"] != "true" {
		t.Fatalf("retry = %+v, diagnostics %v, want restrictive policy with both flags enabled", finished, diags)
	}
	// Retrying still confirms the unchanged policy before enabling the flags.
	if native := levelWrites(api.take(), false); len(native) != 1 ||
		native[0].body != `{"data":{"attributes":{"auto-apply":true,"auto-apply-run-trigger":true},"type":"workspaces"}}` {
		t.Errorf("retry sent native writes %+v, want only the flag enablement PATCH", native)
	}
	if diff, _, _ := levelSDKPlan(t, r, meta, finished, cfg); diff != nil {
		t.Errorf("plan after retry = %+v, want empty", diff.Attributes)
	}
}

func TestWorkspaceAutoApplyPolicyOlderAPI(t *testing.T) {
	r := resourceTFEWorkspace()

	t.Run("resource omitted plans empty", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.olderAPI = true
		meta := startWorkspaceAutoApplyAPI(t, api)

		state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(nil))
		if diags.HasError() {
			t.Fatal(diags)
		}
		if d, _, _ := levelSDKPlan(t, r, meta, state, workspaceNativeTestConfig(nil)); d != nil {
			t.Fatalf("omitted config on older API planned %v, want empty", d.Attributes)
		}
	})

	t.Run("resource configured shows again when older API ignores attributes", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.olderAPI = true
		meta := startWorkspaceAutoApplyAPI(t, api)
		cfg := workspaceNativeTestConfig(map[string]any{
			"auto_apply_policy": "creates-only",
			"plan_expiry_hours": 48,
		})
		state, diags := levelSDKApply(t, r, meta, nil, cfg)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if state.Attributes["auto_apply_policy"] != "" || state.Attributes["plan_expiry_hours"] != "0" {
			t.Fatalf("state on older API = %q / %q, want empty / 0",
				state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"])
		}
		planDiff, _, _ := levelSDKPlan(t, r, meta, state, cfg)
		if planDiff == nil || planDiff.Attributes["auto_apply_policy"] == nil || planDiff.Attributes["plan_expiry_hours"] == nil {
			t.Fatalf("next plan on older API = %+v, want both attributes shown again", planDiff)
		}
	})

	t.Run("data source leaves absent attributes unset", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.olderAPI = true
		meta := startWorkspaceAutoApplyAPI(t, api)

		state, diags := workspaceDataSourceRead(t, meta, map[string]any{"name": "network", "organization": "acme"})
		if len(diags) != 0 {
			t.Fatalf("diagnostics = %v, want none", diags)
		}
		if state.Attributes["id"] != "ws-1" {
			t.Fatalf("id = %q, want ws-1", state.Attributes["id"])
		}
		for _, k := range []string{"auto_apply_policy", "plan_expiry_hours"} {
			if v, ok := state.Attributes[k]; ok {
				t.Errorf("data source %s = %q on older API, want unset", k, v)
			}
		}
	})
}

func TestWorkspaceDataSourceAutoApplyPolicy(t *testing.T) {
	t.Run("reads policy and non-zero expiry", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.native["auto-apply-policy"] = "creates-and-updates"
		api.native["plan-expiry-hours"] = int64(48)
		meta := startWorkspaceAutoApplyAPI(t, api)

		state, diags := workspaceDataSourceRead(t, meta, map[string]any{"name": "network", "organization": "acme"})
		if len(diags) != 0 {
			t.Fatalf("diagnostics = %v, want none", diags)
		}
		if state.Attributes["auto_apply_policy"] != "creates-and-updates" || state.Attributes["plan_expiry_hours"] != "48" {
			t.Fatalf("data source state = %q / %q, want creates-and-updates / 48",
				state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"])
		}
	})

	t.Run("reads zero expiry", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.native["auto-apply-policy"] = "creates-only"
		api.native["plan-expiry-hours"] = int64(0)
		meta := startWorkspaceAutoApplyAPI(t, api)

		state, diags := workspaceDataSourceRead(t, meta, map[string]any{"name": "network", "organization": "acme"})
		if len(diags) != 0 {
			t.Fatalf("diagnostics = %v, want none", diags)
		}
		if state.Attributes["auto_apply_policy"] != "creates-only" || state.Attributes["plan_expiry_hours"] != "0" {
			t.Fatalf("data source state = %q / %q, want creates-only / 0",
				state.Attributes["auto_apply_policy"], state.Attributes["plan_expiry_hours"])
		}
	})

	t.Run("native read failure warns and keeps workspace", func(t *testing.T) {
		api := newWorkspaceAutoApplyAPI()
		api.failRead = true
		api.failCode = http.StatusServiceUnavailable
		api.failMsg = "the API is restarting"
		meta := startWorkspaceAutoApplyAPI(t, api)

		state, diags := workspaceDataSourceRead(t, meta, map[string]any{"name": "network", "organization": "acme"})
		if diags.HasError() {
			t.Fatalf("native read failure failed the lookup: %v", diags)
		}
		if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
			t.Fatalf("diagnostics = %v, want one warning", diags)
		}
		if msg := workspaceDiagText(diags); !strings.Contains(msg, "the API is restarting") {
			t.Errorf("warning %q does not carry API detail", msg)
		}
		if state.Attributes["id"] != "ws-1" || state.Attributes["name"] != "network" {
			t.Fatalf("workspace was not kept: %v", state.Attributes)
		}
		for _, k := range []string{"auto_apply_policy", "plan_expiry_hours"} {
			if v, ok := state.Attributes[k]; ok {
				t.Errorf("%s = %q, want unset when native read failed", k, v)
			}
		}
	})
}

// --- acceptance tests ---

func TestAccStackweaverWorkspace_autoApplyPolicy(t *testing.T) {
	levelAccPreCheck(t)
	const (
		resName = "stackweaver_workspace.test"
		dsName  = "data.stackweaver_workspace.test"
	)
	org := testAccOrganization()
	wsName := testAccName("ws-policy")
	config := func(lines string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace" "test" {
  name         = %q
  organization = %q
  auto_apply   = true
  %s
}

data "stackweaver_workspace" "test" {
  name         = stackweaver_workspace.test.name
  organization = stackweaver_workspace.test.organization
  depends_on   = [stackweaver_workspace.test]
}
`, wsName, org, lines)
	}
	update := tfresource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resName, plancheck.ResourceActionUpdate)},
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(resName, "auto_apply_policy", "all-changes"),
					tfresource.TestCheckResourceAttr(resName, "plan_expiry_hours", "336"),
					tfresource.TestCheckResourceAttr(dsName, "auto_apply_policy", "all-changes"),
					tfresource.TestCheckResourceAttr(dsName, "plan_expiry_hours", "336"),
				),
			},
			{
				Config:           config(""),
				ConfigPlanChecks: expectEmptyPlan(),
			},
			{
				Config:           config("auto_apply_policy = \"creates-and-updates\"\n  plan_expiry_hours = 48"),
				ConfigPlanChecks: update,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(resName, "auto_apply_policy", "creates-and-updates"),
					tfresource.TestCheckResourceAttr(resName, "plan_expiry_hours", "48"),
					tfresource.TestCheckResourceAttr(dsName, "auto_apply_policy", "creates-and-updates"),
					tfresource.TestCheckResourceAttr(dsName, "plan_expiry_hours", "48"),
				),
			},
			{
				Config:           config("auto_apply_policy = \"creates-only\"\n  plan_expiry_hours = 0"),
				ConfigPlanChecks: update,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(resName, "auto_apply_policy", "creates-only"),
					tfresource.TestCheckResourceAttr(resName, "plan_expiry_hours", "0"),
					tfresource.TestCheckResourceAttr(dsName, "auto_apply_policy", "creates-only"),
					tfresource.TestCheckResourceAttr(dsName, "plan_expiry_hours", "0"),
				),
			},
			{
				Config:           config("auto_apply_policy = \"creates-only\"\n  plan_expiry_hours = 0"),
				ConfigPlanChecks: expectEmptyPlan(),
			},
			{
				ResourceName:            resName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_delete"},
			},
			{
				Config:           config(""),
				ConfigPlanChecks: expectEmptyPlan(),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(resName, "auto_apply_policy", "creates-only"),
					tfresource.TestCheckResourceAttr(resName, "plan_expiry_hours", "0"),
				),
			},
			{
				Config:      config(`auto_apply_policy = "invalid"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`expected auto_apply_policy to be one of`),
			},
			{
				Config:      config(`plan_expiry_hours = 8761`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`expected plan_expiry_hours to be in the range`),
			},
			{
				// The destroy after the test uses the last configuration, which must be valid.
				Config:           config(""),
				ConfigPlanChecks: expectEmptyPlan(),
			},
		},
	})
}
