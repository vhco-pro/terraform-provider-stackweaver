// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// workspaceRunRequest records one request the fake runs API received.
type workspaceRunRequest struct {
	method string
	path   string
	body   string
}

// workspaceRunAPI serves one workspace (ws-1 in organization acme) and its runs.
type workspaceRunAPI struct {
	mu                   sync.Mutex
	requests             []workspaceRunRequest
	nextRun              int
	applyCount           int
	runs                 map[string]*fakeRunState
	createStatus         int
	createDetail         string
	createTitle          string
	readHasDrift         bool
	redactedRead         bool
	planOutcomes         []string
	applyOutcomes        []string
	firstRunApplyStarted bool
	omitApplyTimestamp   bool
}

type fakeRunState struct {
	id           string
	status       string
	hasChanges   bool
	isDestroy    bool
	confirm      bool
	planFailed   bool
	applyStarted bool
	attrs        map[string]any
}

func (a *workspaceRunAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()

	if r.URL.Path != "/api/v2/ping" {
		a.requests = append(a.requests, workspaceRunRequest{
			method: r.Method,
			path:   r.URL.Path,
			body:   string(b),
		})
	}
	w.Header().Set("Content-Type", "application/vnd.api+json")

	write := func(status int, doc any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(doc)
	}

	switch {
	case r.URL.Path == "/api/v2/ping":
		w.Header().Set("TFP-API-Version", "2.5")
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/workspaces/ws-1":
		write(http.StatusOK, map[string]any{
			"data": map[string]any{
				"id":   "ws-1",
				"type": "workspaces",
				"attributes": map[string]any{
					"name": "app",
				},
				"relationships": map[string]any{
					"organization": map[string]any{
						"data": map[string]any{"id": "acme", "type": "organizations"},
					},
				},
			},
		})

	case r.Method == http.MethodPost && r.URL.Path == "/api/v2/runs":
		if a.createStatus != 0 {
			title := a.createTitle
			if title == "" {
				title = http.StatusText(a.createStatus)
			}
			write(a.createStatus, map[string]any{
				"errors": []any{map[string]any{
					"status": fmt.Sprint(a.createStatus),
					"title":  title,
					"detail": a.createDetail,
				}},
			})
			return
		}
		var in struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		_ = json.Unmarshal(b, &in)
		a.nextRun++
		id := fmt.Sprintf("run-%d", a.nextRun)
		isDestroy, _ := in.Data.Attributes["is-destroy"].(bool)
		refreshOnly, _ := in.Data.Attributes["refresh-only"].(bool)
		hasChanges := true
		status := string(tfe.RunPlanned)
		confirm := true
		if refreshOnly && !a.readHasDrift {
			hasChanges = false
			status = string(tfe.RunPlannedAndFinished)
			confirm = false
		}
		if idx := a.nextRun - 1; idx < len(a.planOutcomes) && a.planOutcomes[idx] != "" {
			status = a.planOutcomes[idx]
			confirm = status == string(tfe.RunPlanned)
		}
		if a.runs == nil {
			a.runs = map[string]*fakeRunState{}
		}
		applyStarted := a.nextRun == 1 && a.firstRunApplyStarted
		a.runs[id] = &fakeRunState{
			id:           id,
			status:       status,
			hasChanges:   hasChanges,
			isDestroy:    isDestroy,
			confirm:      confirm,
			planFailed:   status == string(tfe.RunErrored) && !applyStarted,
			applyStarted: applyStarted,
			attrs:        in.Data.Attributes,
		}
		created := *a.runs[id]
		if created.applyStarted {
			created.status = string(tfe.RunPending)
			created.applyStarted = false
		}
		write(http.StatusCreated, map[string]any{"data": a.runDoc(&created)})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v2/runs/") && strings.HasSuffix(r.URL.Path, "/task-stages"):
		write(http.StatusOK, map[string]any{
			"data": []any{},
			"meta": map[string]any{
				"pagination": map[string]any{
					"current-page": 1,
					"total-pages":  1,
					"total-count":  0,
				},
			},
		})

	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v2/runs/") && strings.HasSuffix(r.URL.Path, "/actions/apply"):
		id := strings.TrimPrefix(r.URL.Path, "/api/v2/runs/")
		id = strings.TrimSuffix(id, "/actions/apply")
		run, ok := a.runs[id]
		if !ok {
			write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "Not Found"}}})
			return
		}
		a.applyCount++
		run.applyStarted = true
		run.status = string(tfe.RunApplied)
		if idx := a.applyCount - 1; idx < len(a.applyOutcomes) && a.applyOutcomes[idx] != "" {
			run.status = a.applyOutcomes[idx]
		}
		run.confirm = false
		w.WriteHeader(http.StatusAccepted)

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v2/runs/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/v2/runs/")
		run, ok := a.runs[id]
		if !ok {
			write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "Not Found"}}})
			return
		}
		write(http.StatusOK, map[string]any{"data": a.runDoc(run)})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v2/plans/plan-"):
		run := a.runs[strings.TrimPrefix(r.URL.Path, "/api/v2/plans/plan-")]
		if run == nil {
			http.NotFound(w, r)
			return
		}
		status := tfe.PlanFinished
		if run.planFailed {
			status = tfe.PlanErrored
		}
		write(http.StatusOK, map[string]any{"data": map[string]any{
			"id": "plan-" + run.id, "type": "plans", "attributes": map[string]any{"status": status},
		}})

	default:
		write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "Not Found"}}})
	}
}

func (a *workspaceRunAPI) runDoc(run *fakeRunState) map[string]any {
	refresh := true
	if v, ok := run.attrs["refresh"].(bool); ok {
		refresh = v
	}
	refreshOnly, _ := run.attrs["refresh-only"].(bool)
	attrs := map[string]any{
		"status":       run.status,
		"has-changes":  run.hasChanges,
		"is-destroy":   run.isDestroy,
		"refresh":      refresh,
		"refresh-only": refreshOnly,
		"actions": map[string]any{
			"is-confirmable": run.confirm,
		},
	}
	if run.applyStarted && !a.omitApplyTimestamp {
		attrs["status-timestamps"] = map[string]string{"applying-at": "2026-01-01T00:00:00Z"}
	}
	if a.redactedRead {
		attrs["addresses-redacted"] = true
		attrs["target-addrs"] = []string{"null_resource.redacted"}
	} else if v, ok := run.attrs["target-addrs"]; ok {
		attrs["target-addrs"] = v
	}
	if v, ok := run.attrs["replace-addrs"]; ok {
		attrs["replace-addrs"] = v
	}
	// Stackweaver returns run variable keys with empty values and never returns values.
	if rawVars, ok := run.attrs["variables"].([]any); ok {
		var keysOnly []map[string]string
		for _, item := range rawVars {
			if m, ok := item.(map[string]any); ok {
				k, _ := m["key"].(string)
				keysOnly = append(keysOnly, map[string]string{"key": k, "value": ""})
			}
		}
		attrs["variables"] = keysOnly
	}
	return map[string]any{
		"id":         run.id,
		"type":       "runs",
		"attributes": attrs,
		"relationships": map[string]any{
			"plan": map[string]any{
				"data": map[string]any{"id": "plan-" + run.id, "type": "plans"},
			},
			"workspace": map[string]any{
				"data": map[string]any{"id": "ws-1", "type": "workspaces"},
			},
		},
	}
}

func (a *workspaceRunAPI) take() []workspaceRunRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.requests
	a.requests = nil
	return out
}

func (a *workspaceRunAPI) runCreates() []workspaceRunRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []workspaceRunRequest
	for _, req := range a.requests {
		if req.method == http.MethodPost && req.path == "/api/v2/runs" {
			out = append(out, req)
		}
	}
	return out
}

func startWorkspaceRunAPI(t *testing.T, api *workspaceRunAPI) ConfiguredClient {
	t.Helper()
	origMin, origMax := backoffMin, backoffMax
	backoffMin, backoffMax = 1, 2
	t.Cleanup(func() {
		backoffMin, backoffMax = origMin, origMax
	})

	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	const token = "test-token-workspace-run-options"
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: token, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	native, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: token, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Organization: "acme", Stackweaver: native}
}

// buildCtyValue converts Go maps/slices/primitives (and explicit cty.Value) into a cty.Value
// matching ty, using null for omitted attributes.
func buildCtyValue(t *testing.T, ty cty.Type, v any) cty.Value {
	t.Helper()
	if cv, ok := v.(cty.Value); ok {
		return cv
	}
	if v == nil {
		return cty.NullVal(ty)
	}
	switch {
	case ty == cty.String:
		return cty.StringVal(v.(string))
	case ty == cty.Bool:
		return cty.BoolVal(v.(bool))
	case ty == cty.Number:
		return cty.NumberVal(new(big.Float).SetInt64(int64(v.(int))))
	case ty.IsObjectType():
		m := v.(map[string]any)
		vals := map[string]cty.Value{}
		for name, at := range ty.AttributeTypes() {
			raw, ok := m[name]
			if !ok {
				vals[name] = cty.NullVal(at)
				continue
			}
			vals[name] = buildCtyValue(t, at, raw)
		}
		return cty.ObjectVal(vals)
	case ty.IsListType():
		elemTy := ty.ElementType()
		switch slice := v.(type) {
		case []string:
			if len(slice) == 0 {
				return cty.ListValEmpty(elemTy)
			}
			elems := make([]cty.Value, len(slice))
			for i, s := range slice {
				elems[i] = cty.StringVal(s)
			}
			return cty.ListVal(elems)
		case []map[string]any:
			if len(slice) == 0 {
				return cty.ListValEmpty(elemTy)
			}
			elems := make([]cty.Value, len(slice))
			for i, item := range slice {
				elems[i] = buildCtyValue(t, elemTy, item)
			}
			return cty.ListVal(elems)
		default:
			t.Fatalf("unsupported list Go value %T for %s", v, ty.FriendlyName())
		}
	case ty.IsMapType():
		elemTy := ty.ElementType()
		m := v.(map[string]string)
		if len(m) == 0 {
			return cty.MapValEmpty(elemTy)
		}
		vals := make(map[string]cty.Value, len(m))
		for k, s := range m {
			vals[k] = cty.StringVal(s)
		}
		return cty.MapVal(vals)
	default:
		t.Fatalf("unsupported cty type %s", ty.FriendlyName())
	}
	return cty.NilVal
}

// workspaceRunPlan runs SDKv2 SimpleDiff for config against prior (nil for create).
func workspaceRunPlan(t *testing.T, meta ConfiguredClient, prior *sdkterraform.InstanceState, config map[string]any) (*sdkterraform.InstanceDiff, cty.Value, error) {
	t.Helper()
	ctx := context.Background()
	r := resourceTFEWorkspaceRun()
	block := r.CoreConfigSchema()
	ty := block.ImpliedType()
	configVal := buildCtyValue(t, ty, config)

	planState := &sdkterraform.InstanceState{RawConfig: configVal}
	if prior != nil {
		planState.ID = prior.ID
		planState.Attributes = prior.Attributes
	}
	diff, err := r.SimpleDiff(ctx, planState, sdkterraform.NewResourceConfigShimmed(configVal, block), meta)
	return diff, configVal, err
}

// workspaceRunApply plans and applies config against prior (nil for create).
func workspaceRunApply(t *testing.T, meta ConfiguredClient, prior *sdkterraform.InstanceState, config map[string]any) (*sdkterraform.InstanceState, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	r := resourceTFEWorkspaceRun()
	block := r.CoreConfigSchema()
	ty := block.ImpliedType()

	planDiff, configVal, err := workspaceRunPlan(t, meta, prior, config)
	if err != nil {
		return prior, diag.FromErr(err)
	}
	if planDiff == nil || planDiff.Empty() {
		return prior, nil
	}

	priorVal := cty.NullVal(ty)
	if prior != nil {
		v, err := prior.AttrsAsObjectValue(ty)
		if err != nil {
			t.Fatal(err)
		}
		priorVal = v
	}
	planState := &sdkterraform.InstanceState{RawConfig: configVal}
	if prior != nil {
		planState.ID = prior.ID
		planState.Attributes = prior.Attributes
	}
	plannedState := planState.MergeDiff(planDiff)
	plannedVal, err := plannedState.AttrsAsObjectValue(ty)
	if err != nil {
		t.Fatalf("planned value: %v", err)
	}
	if prior == nil {
		m := plannedVal.AsValueMap()
		m["id"] = cty.UnknownVal(cty.String)
		plannedVal = cty.ObjectVal(m)
	}

	applyState, err := r.ShimInstanceStateFromValue(priorVal)
	if err != nil {
		t.Fatal(err)
	}
	d, err := schema.DiffFromValues(ctx, priorVal, plannedVal, configVal, r)
	if err != nil {
		t.Fatalf("apply diff: %v", err)
	}
	if d == nil {
		d = &sdkterraform.InstanceDiff{Attributes: map[string]*sdkterraform.ResourceAttrDiff{}, RawConfig: configVal, RawPlan: plannedVal, RawState: priorVal}
	}
	for k, a := range d.Attributes {
		a.RequiresNew = false
		if _, ok := applyState.Attributes[k]; a.NewRemoved && !ok {
			delete(d.Attributes, k)
		}
	}
	return r.Apply(ctx, applyState, d, meta)
}

// workspaceRunDestroy runs Delete on state.
func workspaceRunDestroy(t *testing.T, meta ConfiguredClient, state *sdkterraform.InstanceState) (*sdkterraform.InstanceState, diag.Diagnostics) {
	t.Helper()
	r := resourceTFEWorkspaceRun()
	return r.Apply(context.Background(), state, &sdkterraform.InstanceDiff{Destroy: true}, meta)
}

func TestWorkspaceRunOptionsSchema(t *testing.T) {
	p := Provider()
	for _, name := range []string{"stackweaver_workspace_run", "tfe_workspace_run"} {
		r, ok := p.ResourcesMap[name]
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		applyBlock := r.Schema["apply"].Elem.(*schema.Resource).Schema
		destroyBlock := r.Schema["destroy"].Elem.(*schema.Resource).Schema

		for _, blockName := range []string{"apply", "destroy"} {
			block := applyBlock
			if blockName == "destroy" {
				block = destroyBlock
			}

			ta, ok := block["target_addrs"]
			if !ok {
				t.Fatalf("%s.%s.target_addrs is missing", name, blockName)
			}
			if ta.Type != schema.TypeList || !ta.Optional || ta.Required || ta.Computed || ta.ForceNew || ta.Description == "" {
				t.Errorf("%s.%s.target_addrs schema = %+v", name, blockName, ta)
			}
			if elem, ok := ta.Elem.(*schema.Schema); !ok || elem.Type != schema.TypeString {
				t.Errorf("%s.%s.target_addrs elem = %#v, want string", name, blockName, ta.Elem)
			}

			ref, ok := block["refresh"]
			if !ok {
				t.Fatalf("%s.%s.refresh is missing", name, blockName)
			}
			if ref.Type != schema.TypeBool || !ref.Optional || ref.Required || ref.Computed || ref.ForceNew || ref.Default != true || ref.Description == "" {
				t.Errorf("%s.%s.refresh schema = %+v", name, blockName, ref)
			}

			vars, ok := block["variables"]
			if !ok {
				t.Fatalf("%s.%s.variables is missing", name, blockName)
			}
			if vars.Type != schema.TypeMap || !vars.Optional || vars.Required || vars.Computed || vars.ForceNew || !vars.Sensitive || vars.Description == "" {
				t.Errorf("%s.%s.variables schema = %+v", name, blockName, vars)
			}
			if elem, ok := vars.Elem.(*schema.Schema); !ok || elem.Type != schema.TypeString {
				t.Errorf("%s.%s.variables elem = %#v, want string", name, blockName, vars.Elem)
			}
		}

		// apply-only attributes
		ra, ok := applyBlock["replace_addrs"]
		if !ok {
			t.Fatalf("%s.apply.replace_addrs is missing", name)
		}
		if ra.Type != schema.TypeList || !ra.Optional || ra.Required || ra.Computed || ra.ForceNew || ra.Description == "" {
			t.Errorf("%s.apply.replace_addrs schema = %+v", name, ra)
		}
		if elem, ok := ra.Elem.(*schema.Schema); !ok || elem.Type != schema.TypeString {
			t.Errorf("%s.apply.replace_addrs elem = %#v, want string", name, ra.Elem)
		}

		ro, ok := applyBlock["refresh_only"]
		if !ok {
			t.Fatalf("%s.apply.refresh_only is missing", name)
		}
		if ro.Type != schema.TypeBool || !ro.Optional || ro.Required || ro.Computed || ro.ForceNew || ro.Default != false || ro.Description == "" {
			t.Errorf("%s.apply.refresh_only schema = %+v", name, ro)
		}

		if _, exists := destroyBlock["replace_addrs"]; exists {
			t.Errorf("%s.destroy must not expose replace_addrs", name)
		}
		if _, exists := destroyBlock["refresh_only"]; exists {
			t.Errorf("%s.destroy must not expose refresh_only", name)
		}
	}
}

func TestWorkspaceRunOptionsPlanAndApplyValidation(t *testing.T) {
	api := &workspaceRunAPI{}
	meta := startWorkspaceRunAPI(t, api)

	// refresh_only = true with refresh = false fails at plan time without contacting the API.
	_, _, err := workspaceRunPlan(t, meta, nil, map[string]any{
		"workspace_id": "ws-1",
		"apply": []map[string]any{{
			"manual_confirm": false,
			"refresh":        false,
			"refresh_only":   true,
		}},
	})
	if err == nil || !strings.Contains(err.Error(), "refresh_only") || !strings.Contains(err.Error(), "refresh") {
		t.Fatalf("refresh_only=true with refresh=false plan error = %v, want error naming refresh_only and refresh", err)
	}
	if reqs := api.take(); len(reqs) != 0 {
		t.Fatalf("plan refusal sent API requests: %+v", reqs)
	}

	// Valid combinations pass plan.
	validCases := []struct {
		name  string
		apply map[string]any
	}{
		{
			name:  "refresh_only with default refresh",
			apply: map[string]any{"manual_confirm": false, "refresh_only": true},
		},
		{
			name:  "refresh_only with explicit refresh true",
			apply: map[string]any{"manual_confirm": false, "refresh_only": true, "refresh": true},
		},
		{
			name:  "refresh false with default refresh_only",
			apply: map[string]any{"manual_confirm": false, "refresh": false},
		},
		{
			name:  "refresh_only with target_addrs",
			apply: map[string]any{"manual_confirm": false, "refresh_only": true, "target_addrs": []string{"null_resource.a"}},
		},
		{
			name:  "refresh_only with replace_addrs",
			apply: map[string]any{"manual_confirm": false, "refresh_only": true, "replace_addrs": []string{"null_resource.a"}},
		},
		{
			name:  "unknown refresh_only with refresh false passes plan",
			apply: map[string]any{"manual_confirm": false, "refresh": false, "refresh_only": cty.UnknownVal(cty.Bool)},
		},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := workspaceRunPlan(t, meta, nil, map[string]any{
				"workspace_id": "ws-1",
				"apply":        []map[string]any{tc.apply},
			}); err != nil {
				t.Fatalf("expected plan to pass, got: %v", err)
			}
		})
	}

	// Late-resolved invalid combination at apply time fails before any API request.
	r := resourceTFEWorkspaceRun()
	d := schema.TestResourceDataRaw(t, r.Schema, map[string]any{
		"workspace_id": "ws-1",
		"apply": []any{map[string]any{
			"manual_confirm": false,
			"refresh":        false,
			"refresh_only":   true,
			"wait_for_run":   false,
		}},
	})
	if err := resourceTFEWorkspaceRunCreate(d, meta); err == nil || !strings.Contains(err.Error(), "refresh_only") {
		t.Fatalf("apply-time refusal error = %v, want refresh_only error", err)
	}
	if reqs := api.take(); len(reqs) != 0 {
		t.Fatalf("apply-time refusal sent API requests: %+v", reqs)
	}

	// Late-resolved invalid combination at update time also refuses before saving state.
	if err := resourceTFEWorkspaceRunUpdate(d, meta); err == nil || !strings.Contains(err.Error(), "refresh_only") {
		t.Fatalf("update-time refusal error = %v, want refresh_only error", err)
	}

	// Updating an existing resource to refresh_only=true with refresh=false fails at plan time.
	prior, diags := workspaceRunApply(t, meta, nil, map[string]any{
		"workspace_id": "ws-1",
		"apply": []map[string]any{{
			"manual_confirm": false,
			"wait_for_run":   false,
		}},
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	_, _, err = workspaceRunPlan(t, meta, prior, map[string]any{
		"workspace_id": "ws-1",
		"apply": []map[string]any{{
			"manual_confirm": false,
			"wait_for_run":   false,
			"refresh":        false,
			"refresh_only":   true,
		}},
	})
	if err == nil || !strings.Contains(err.Error(), "refresh_only") || !strings.Contains(err.Error(), "refresh") {
		t.Fatalf("update plan refusal error = %v, want error naming refresh_only and refresh", err)
	}
}

func TestWorkspaceRunOptionsCollectionMembers(t *testing.T) {
	api := &workspaceRunAPI{}
	meta := startWorkspaceRunAPI(t, api)

	for _, tc := range []struct {
		name          string
		block, option string
		value         cty.Value
	}{
		{"null", "apply", "target_addrs", cty.ListVal([]cty.Value{cty.NullVal(cty.String)})},
		{"null", "apply", "replace_addrs", cty.ListVal([]cty.Value{cty.NullVal(cty.String)})},
		{"null", "apply", "variables", cty.MapVal(map[string]cty.Value{"example": cty.NullVal(cty.String)})},
		{"null", "destroy", "target_addrs", cty.ListVal([]cty.Value{cty.NullVal(cty.String)})},
		{"null", "destroy", "variables", cty.MapVal(map[string]cty.Value{"example": cty.NullVal(cty.String)})},
		{"empty string", "apply", "target_addrs", cty.ListVal([]cty.Value{cty.StringVal("")})},
		{"empty string", "apply", "replace_addrs", cty.ListVal([]cty.Value{cty.StringVal("")})},
		{"empty string", "destroy", "target_addrs", cty.ListVal([]cty.Value{cty.StringVal("")})},
	} {
		path := tc.block + ".0." + tc.option
		t.Run(path+"/"+tc.name, func(t *testing.T) {
			_, _, err := workspaceRunPlan(t, meta, nil, map[string]any{
				"workspace_id": "ws-1",
				tc.block: []map[string]any{{
					"manual_confirm": false,
					tc.option:        tc.value,
				}},
			})
			if err == nil || !strings.Contains(err.Error(), path) {
				t.Fatalf("plan error = %v, want an error naming %s", err, path)
			}
		})
	}

	t.Run("empty variable values pass plan", func(t *testing.T) {
		_, _, err := workspaceRunPlan(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm": false,
				"variables":      map[string]string{"example": ""},
			}},
			"destroy": []map[string]any{{
				"manual_confirm": false,
				"variables":      map[string]string{"example": ""},
			}},
		})
		if err != nil {
			t.Fatalf("plan with empty variable values: %v", err)
		}
	})

	t.Run("late-resolved empty destroy target fails create and update", func(t *testing.T) {
		r := resourceTFEWorkspaceRun()
		raw := buildCtyValue(t, r.CoreConfigSchema().ImpliedType(), map[string]any{
			"workspace_id": "ws-1",
			"destroy": []map[string]any{{
				"manual_confirm": false,
				"target_addrs":   []string{""},
			}},
		})
		state := &sdkterraform.InstanceState{RawConfig: raw}
		for _, action := range []struct {
			name string
			call func(*schema.ResourceData, interface{}) error
		}{
			{"create", resourceTFEWorkspaceRunCreate},
			{"update", resourceTFEWorkspaceRunUpdate},
		} {
			t.Run(action.name, func(t *testing.T) {
				err := action.call(r.Data(state), meta)
				if err == nil || !strings.Contains(err.Error(), "destroy.0.target_addrs") {
					t.Errorf("error = %v, want an error naming destroy.0.target_addrs", err)
				}
			})
		}
	})

	t.Run("unknown members can resolve after planning", func(t *testing.T) {
		_, _, err := workspaceRunPlan(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"destroy": []map[string]any{{
				"manual_confirm": false,
				"target_addrs":   cty.ListVal([]cty.Value{cty.UnknownVal(cty.String)}),
				"variables":      cty.MapVal(map[string]cty.Value{"example": cty.UnknownVal(cty.String)}),
			}},
		})
		if err != nil {
			t.Fatalf("plan with unknown members: %v", err)
		}
	})

	t.Run("legacy state with null target cannot start a destroy", func(t *testing.T) {
		r := resourceTFEWorkspaceRun()
		raw := buildCtyValue(t, r.CoreConfigSchema().ImpliedType(), map[string]any{
			"id":           "destroy-only",
			"workspace_id": "ws-1",
			"destroy": []map[string]any{{
				"manual_confirm": false,
				"wait_for_run":   false,
				"target_addrs":   cty.ListVal([]cty.Value{cty.NullVal(cty.String)}),
			}},
		})
		state, err := r.ShimInstanceStateFromValue(raw)
		if err != nil {
			t.Fatal(err)
		}
		_, diags := r.Apply(context.Background(), state, &sdkterraform.InstanceDiff{
			Destroy: true, RawState: raw,
		}, meta)
		if !diags.HasError() || !strings.Contains(fmt.Sprint(diags), "destroy.0.target_addrs") {
			t.Errorf("destroy diagnostics = %v, want an error naming destroy.0.target_addrs", diags)
		}
		if reqs := api.take(); len(reqs) != 0 {
			t.Errorf("invalid destroy sent %d API requests", len(reqs))
		}
	})
}

func TestWorkspaceRunOptionsMuxedProviderSchema(t *testing.T) {
	server, err := testAccMuxedProviders["tfe"]()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("provider schema: %s: %s", d.Summary, d.Detail)
		}
	}
	for _, resName := range []string{"stackweaver_workspace_run", "tfe_workspace_run"} {
		rs, ok := resp.ResourceSchemas[resName]
		if !ok {
			t.Fatalf("resource %s missing from muxed provider schema", resName)
		}
		blocks := map[string]*tfprotov6.SchemaNestedBlock{}
		for _, b := range rs.Block.BlockTypes {
			blocks[b.TypeName] = b
		}
		for _, blockName := range []string{"apply", "destroy"} {
			b, ok := blocks[blockName]
			if !ok {
				t.Fatalf("%s.%s block missing", resName, blockName)
			}
			attrs := map[string]*tfprotov6.SchemaAttribute{}
			for _, a := range b.Block.Attributes {
				attrs[a.Name] = a
			}
			v, ok := attrs["variables"]
			if !ok || !v.Sensitive {
				t.Errorf("%s.%s.variables must be present and sensitive in protocol schema", resName, blockName)
			}
			if _, ok := attrs["target_addrs"]; !ok {
				t.Errorf("%s.%s.target_addrs missing in protocol schema", resName, blockName)
			}
			if _, ok := attrs["refresh"]; !ok {
				t.Errorf("%s.%s.refresh missing in protocol schema", resName, blockName)
			}
			_, hasReplace := attrs["replace_addrs"]
			_, hasRefreshOnly := attrs["refresh_only"]
			wantApplyOnly := blockName == "apply"
			if hasReplace != wantApplyOnly || hasRefreshOnly != wantApplyOnly {
				t.Errorf("%s.%s replace_addrs=%v refresh_only=%v, want %v", resName, blockName, hasReplace, hasRefreshOnly, wantApplyOnly)
			}
		}
	}
}

func TestWorkspaceRunOptionsWirePayloads(t *testing.T) {
	t.Run("defaults keep stock wire bytes", func(t *testing.T) {
		api := &workspaceRunAPI{}
		meta := startWorkspaceRunAPI(t, api)
		meta.Stackweaver = nil

		state, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm": false,
				"wait_for_run":   false,
			}},
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		if state.ID != "run-1" {
			t.Fatalf("id = %q, want run-1", state.ID)
		}
		creates := api.runCreates()
		if len(creates) != 1 {
			t.Fatalf("got %d run creates, want 1", len(creates))
		}
		var doc struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(creates[0].body), &doc); err != nil {
			t.Fatal(err)
		}
		for _, omitted := range []string{"target-addrs", "replace-addrs", "refresh", "refresh-only", "variables"} {
			if _, present := doc.Data.Attributes[omitted]; present {
				t.Errorf("default create unexpectedly sent %q: %s", omitted, creates[0].body)
			}
		}
	})

	t.Run("empty lists and empty map omit wire keys", func(t *testing.T) {
		api := &workspaceRunAPI{}
		meta := startWorkspaceRunAPI(t, api)

		_, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm": false,
				"wait_for_run":   false,
				"target_addrs":   []string{},
				"replace_addrs":  []string{},
				"variables":      map[string]string{},
			}},
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		creates := api.runCreates()
		if len(creates) != 1 {
			t.Fatalf("got %d run creates, want 1", len(creates))
		}
		var doc struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(creates[0].body), &doc); err != nil {
			t.Fatal(err)
		}
		for _, omitted := range []string{"target-addrs", "replace-addrs", "refresh", "refresh-only", "variables"} {
			if _, present := doc.Data.Attributes[omitted]; present {
				t.Errorf("empty collections unexpectedly sent %q: %s", omitted, creates[0].body)
			}
		}
	})

	t.Run("apply options sent with exact wire keys", func(t *testing.T) {
		api := &workspaceRunAPI{}
		meta := startWorkspaceRunAPI(t, api)

		state, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm": false,
				"wait_for_run":   false,
				"target_addrs":   []string{"module.net", "null_resource.a"},
				"replace_addrs":  []string{"null_resource.b[0]"},
				"refresh":        false,
				"variables": map[string]string{
					"region": `"eu-west-1"`,
					"count":  "2",
				},
			}},
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		if state.ID != "run-1" {
			t.Fatalf("id = %q, want run-1", state.ID)
		}
		creates := api.runCreates()
		if len(creates) != 1 {
			t.Fatalf("got %d run creates, want 1", len(creates))
		}
		var doc struct {
			Data struct {
				Attributes struct {
					TargetAddrs  []string          `json:"target-addrs"`
					ReplaceAddrs []string          `json:"replace-addrs"`
					Refresh      *bool             `json:"refresh"`
					RefreshOnly  *bool             `json:"refresh-only"`
					Variables    []tfe.RunVariable `json:"variables"`
				} `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(creates[0].body), &doc); err != nil {
			t.Fatal(err)
		}
		attrs := doc.Data.Attributes
		if fmt.Sprint(attrs.TargetAddrs) != "[module.net null_resource.a]" {
			t.Errorf("target-addrs = %v", attrs.TargetAddrs)
		}
		if fmt.Sprint(attrs.ReplaceAddrs) != "[null_resource.b[0]]" {
			t.Errorf("replace-addrs = %v", attrs.ReplaceAddrs)
		}
		if attrs.Refresh == nil || *attrs.Refresh != false {
			t.Errorf("refresh = %v, want false", attrs.Refresh)
		}
		if attrs.RefreshOnly != nil {
			t.Errorf("refresh-only = %v, want omitted", *attrs.RefreshOnly)
		}
		wantVars := []tfe.RunVariable{
			{Key: "count", Value: "2"},
			{Key: "region", Value: `"eu-west-1"`},
		}
		if fmt.Sprint(attrs.Variables) != fmt.Sprint(wantVars) {
			t.Errorf("variables = %+v, want %+v", attrs.Variables, wantVars)
		}
	})

	t.Run("refresh_only without drift ends planned_and_finished", func(t *testing.T) {
		api := &workspaceRunAPI{readHasDrift: false}
		meta := startWorkspaceRunAPI(t, api)

		state, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm": false,
				"wait_for_run":   true,
				"refresh_only":   true,
			}},
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		if state.ID != "run-1" {
			t.Fatalf("id = %q, want run-1", state.ID)
		}
		creates := api.runCreates()
		if len(creates) != 1 {
			t.Fatalf("got %d run creates, want 1", len(creates))
		}
		var doc struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(creates[0].body), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Data.Attributes["refresh-only"] != true {
			t.Errorf("refresh-only = %v, want true", doc.Data.Attributes["refresh-only"])
		}
		if _, present := doc.Data.Attributes["refresh"]; present {
			t.Errorf("refresh should be omitted when default true: %s", creates[0].body)
		}
	})

	t.Run("refresh_only with drift confirms and applies", func(t *testing.T) {
		api := &workspaceRunAPI{readHasDrift: true}
		meta := startWorkspaceRunAPI(t, api)

		state, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm": false,
				"wait_for_run":   true,
				"refresh_only":   true,
			}},
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		if state.ID != "run-1" {
			t.Fatalf("id = %q, want run-1", state.ID)
		}
		if api.runs["run-1"].status != string(tfe.RunApplied) {
			t.Fatalf("run status = %q, want applied", api.runs["run-1"].status)
		}
		creates := api.runCreates()
		if len(creates) != 1 {
			t.Fatalf("got %d run creates, want 1", len(creates))
		}
		var doc struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(creates[0].body), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Data.Attributes["refresh-only"] != true {
			t.Errorf("refresh-only = %v, want true", doc.Data.Attributes["refresh-only"])
		}
	})

	t.Run("destroy options sent on delete", func(t *testing.T) {
		api := &workspaceRunAPI{}
		meta := startWorkspaceRunAPI(t, api)

		cfg := map[string]any{
			"workspace_id": "ws-1",
			"destroy": []map[string]any{{
				"manual_confirm": false,
				"wait_for_run":   false,
				"target_addrs":   []string{"null_resource.a"},
				"refresh":        false,
				"variables": map[string]string{
					"env": `"staging"`,
				},
			}},
		}
		state, diags := workspaceRunApply(t, meta, nil, cfg)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if creates := api.runCreates(); len(creates) != 0 {
			t.Fatalf("destroy-only create sent %d runs, want 0", len(creates))
		}

		// Refresh of destroy-only keeps configured options and contacts no API.
		r := resourceTFEWorkspaceRun()
		refreshed, rdiags := r.RefreshWithoutUpgrade(context.Background(), state, meta)
		if rdiags.HasError() {
			t.Fatal(rdiags)
		}
		if reqs := api.take(); len(reqs) != 0 {
			t.Fatalf("destroy-only refresh sent API requests: %+v", reqs)
		}
		if refreshed.Attributes["destroy.0.variables.env"] != `"staging"` {
			t.Fatalf("destroy variables after refresh = %v", refreshed.Attributes)
		}

		// Plan after refresh is empty.
		diff, _, err := workspaceRunPlan(t, meta, refreshed, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if diff != nil && !diff.Empty() {
			t.Fatalf("destroy-only re-plan is not empty: %+v", diff.Attributes)
		}

		// Delete sends the destroy run with the configured options.
		_, ddiags := workspaceRunDestroy(t, meta, refreshed)
		if ddiags.HasError() {
			t.Fatal(ddiags)
		}
		creates := api.runCreates()
		if len(creates) != 1 {
			t.Fatalf("delete sent %d runs, want 1", len(creates))
		}
		var doc struct {
			Data struct {
				Attributes struct {
					IsDestroy    *bool             `json:"is-destroy"`
					TargetAddrs  []string          `json:"target-addrs"`
					ReplaceAddrs []string          `json:"replace-addrs"`
					Refresh      *bool             `json:"refresh"`
					RefreshOnly  *bool             `json:"refresh-only"`
					Variables    []tfe.RunVariable `json:"variables"`
				} `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(creates[0].body), &doc); err != nil {
			t.Fatal(err)
		}
		attrs := doc.Data.Attributes
		if attrs.IsDestroy == nil || !*attrs.IsDestroy {
			t.Errorf("is-destroy = %v, want true", attrs.IsDestroy)
		}
		if fmt.Sprint(attrs.TargetAddrs) != "[null_resource.a]" {
			t.Errorf("target-addrs = %v", attrs.TargetAddrs)
		}
		if attrs.Refresh == nil || *attrs.Refresh != false {
			t.Errorf("refresh = %v, want false", attrs.Refresh)
		}
		if len(attrs.ReplaceAddrs) != 0 || attrs.RefreshOnly != nil {
			t.Errorf("destroy run must not send replace-addrs or refresh-only: %s", creates[0].body)
		}
		wantVars := []tfe.RunVariable{{Key: "env", Value: `"staging"`}}
		if fmt.Sprint(attrs.Variables) != fmt.Sprint(wantVars) {
			t.Errorf("variables = %+v, want %+v", attrs.Variables, wantVars)
		}
	})
}

func TestWorkspaceRunOptionsLifecycleAndNoopUpdate(t *testing.T) {
	const canary = `"secret-canary-value-99"`
	api := &workspaceRunAPI{redactedRead: true}
	meta := startWorkspaceRunAPI(t, api)

	initial := map[string]any{
		"workspace_id": "ws-1",
		"apply": []map[string]any{{
			"manual_confirm": false,
			"wait_for_run":   false,
			"target_addrs":   []string{`null_resource.a["k"]`},
			"replace_addrs":  []string{"null_resource.b[0]"},
			"refresh":        false,
			"variables": map[string]string{
				"token": canary,
			},
		}},
	}
	state, diags := workspaceRunApply(t, meta, nil, initial)
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	// Refresh reads the run (where the API redacts addresses and returns empty variable values),
	// and state preserves the configured options and variable values.
	r := resourceTFEWorkspaceRun()
	refreshed, rdiags := r.RefreshWithoutUpgrade(context.Background(), state, meta)
	if rdiags.HasError() {
		t.Fatal(rdiags)
	}
	if refreshed.Attributes["apply.0.variables.token"] != canary {
		t.Fatalf("variables.token after refresh = %q, want configured value kept", refreshed.Attributes["apply.0.variables.token"])
	}
	if refreshed.Attributes["apply.0.target_addrs.0"] != `null_resource.a["k"]` {
		t.Fatalf("target_addrs.0 after refresh = %q, want configured address kept", refreshed.Attributes["apply.0.target_addrs.0"])
	}

	// Re-plan after refresh is empty.
	diff, _, err := workspaceRunPlan(t, meta, refreshed, initial)
	if err != nil {
		t.Fatal(err)
	}
	if diff != nil && !diff.Empty() {
		t.Fatalf("re-plan after refresh is not empty: %+v", diff.Attributes)
	}

	// Changing run options alone plans an in-place update (no replacement) and starts NO new run.
	api.take()
	changed := map[string]any{
		"workspace_id": "ws-1",
		"apply": []map[string]any{{
			"manual_confirm": false,
			"wait_for_run":   false,
			"target_addrs":   []string{"null_resource.c"},
			"refresh":        true,
			"refresh_only":   true,
			"variables": map[string]string{
				"token": `"rotated-secret"`,
			},
		}},
	}
	diff, _, err = workspaceRunPlan(t, meta, refreshed, changed)
	if err != nil {
		t.Fatal(err)
	}
	if diff == nil || diff.Empty() {
		t.Fatal("expected an in-place state update diff when changing run options")
	}
	if diff.RequiresNew() {
		t.Fatalf("changing run options must not force replacement: %+v", diff.Attributes)
	}

	updated, udiags := workspaceRunApply(t, meta, refreshed, changed)
	if udiags.HasError() {
		t.Fatal(udiags)
	}
	if creates := api.runCreates(); len(creates) != 0 {
		t.Fatalf("updating run options started %d new runs, want 0", len(creates))
	}
	if updated.ID != state.ID {
		t.Fatalf("id changed from %q to %q on update", state.ID, updated.ID)
	}

	// Plan after update is empty.
	diff, _, err = workspaceRunPlan(t, meta, updated, changed)
	if err != nil {
		t.Fatal(err)
	}
	if diff != nil && !diff.Empty() {
		t.Fatalf("plan after update is not empty: %+v", diff.Attributes)
	}

	// Removing all run options plans an in-place update with no new run, then an empty plan.
	api.take()
	removed := map[string]any{
		"workspace_id": "ws-1",
		"apply": []map[string]any{{
			"manual_confirm": false,
			"wait_for_run":   false,
		}},
	}
	cleared, cdiags := workspaceRunApply(t, meta, updated, removed)
	if cdiags.HasError() {
		t.Fatal(cdiags)
	}
	if creates := api.runCreates(); len(creates) != 0 {
		t.Fatalf("removing run options started %d new runs, want 0", len(creates))
	}
	diff, _, err = workspaceRunPlan(t, meta, cleared, removed)
	if err != nil {
		t.Fatal(err)
	}
	if diff != nil && !diff.Empty() {
		t.Fatalf("plan after removing run options is not empty: %+v", diff.Attributes)
	}
}

func TestWorkspaceRunOptionsReplaceAddrsRetryPolicy(t *testing.T) {
	for _, tc := range []struct {
		name               string
		omitApplyTimestamp bool
	}{
		{"with apply timestamp", false},
		{"without apply timestamp", true},
	} {
		t.Run("apply error before first poll/"+tc.name, func(t *testing.T) {
			api := &workspaceRunAPI{
				planOutcomes:         []string{string(tfe.RunErrored), string(tfe.RunPlannedAndFinished)},
				firstRunApplyStarted: true,
				omitApplyTimestamp:   tc.omitApplyTimestamp,
			}
			meta := startWorkspaceRunAPI(t, api)

			_, diags := workspaceRunApply(t, meta, nil, map[string]any{
				"workspace_id": "ws-1",
				"apply": []map[string]any{{
					"manual_confirm":    true,
					"retry":             true,
					"retry_attempts":    1,
					"retry_backoff_min": 1,
					"retry_backoff_max": 2,
					"replace_addrs":     []string{"aws_db_instance.primary"},
				}},
			})
			if creates := api.runCreates(); len(creates) != 1 {
				t.Fatalf("queued %d runs after an early apply failure, want 1", len(creates))
			}
			if msg := fmt.Sprint(diags); !diags.HasError() || !strings.Contains(msg, "run-1") {
				t.Errorf("diagnostics = %v, want the failed run ID run-1", diags)
			}
		})
	}

	t.Run("apply error with replace_addrs does not retry and returns failed run ID", func(t *testing.T) {
		api := &workspaceRunAPI{
			applyOutcomes: []string{string(tfe.RunErrored), string(tfe.RunApplied)},
		}
		meta := startWorkspaceRunAPI(t, api)

		_, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm":    false,
				"wait_for_run":      true,
				"retry":             true,
				"retry_attempts":    3,
				"retry_backoff_min": 1,
				"retry_backoff_max": 2,
				"replace_addrs":     []string{"aws_db_instance.primary"},
			}},
		})
		if !diags.HasError() {
			t.Fatal("expected error after apply failure with replace_addrs")
		}
		if creates := api.runCreates(); len(creates) != 1 {
			t.Fatalf("queued %d runs, want 1 (must not retry apply error with replace_addrs)", len(creates))
		}
		if msg := fmt.Sprint(diags); !strings.Contains(msg, "run-1") {
			t.Errorf("error %q does not include failed run ID run-1", msg)
		}
	})

	t.Run("plan error with replace_addrs still retries", func(t *testing.T) {
		api := &workspaceRunAPI{
			planOutcomes: []string{string(tfe.RunErrored), string(tfe.RunPlanned)},
		}
		meta := startWorkspaceRunAPI(t, api)

		state, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm":    false,
				"wait_for_run":      true,
				"retry":             true,
				"retry_attempts":    3,
				"retry_backoff_min": 1,
				"retry_backoff_max": 2,
				"replace_addrs":     []string{"aws_db_instance.primary"},
			}},
		})
		if diags.HasError() {
			t.Fatalf("expected plan retry to succeed, got %v", diags)
		}
		if creates := api.runCreates(); len(creates) != 2 {
			t.Fatalf("queued %d runs, want 2 after one plan error", len(creates))
		}
		if state.ID != "run-2" {
			t.Errorf("state ID = %q, want run-2", state.ID)
		}
	})

	t.Run("plan retry followed by apply error with replace_addrs stops and returns second run ID", func(t *testing.T) {
		api := &workspaceRunAPI{
			planOutcomes:  []string{string(tfe.RunErrored), string(tfe.RunPlanned)},
			applyOutcomes: []string{string(tfe.RunErrored), string(tfe.RunApplied)},
		}
		meta := startWorkspaceRunAPI(t, api)

		_, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm":    false,
				"wait_for_run":      true,
				"retry":             true,
				"retry_attempts":    3,
				"retry_backoff_min": 1,
				"retry_backoff_max": 2,
				"replace_addrs":     []string{"aws_db_instance.primary"},
			}},
		})
		if !diags.HasError() {
			t.Fatal("expected error after apply failure with replace_addrs")
		}
		if creates := api.runCreates(); len(creates) != 2 {
			t.Fatalf("queued %d runs, want 2 (1 plan retry, 0 apply retries)", len(creates))
		}
		if msg := fmt.Sprint(diags); !strings.Contains(msg, "run-2") {
			t.Errorf("error %q does not include failed run ID run-2", msg)
		}
	})

	t.Run("apply error without replace_addrs still retries", func(t *testing.T) {
		api := &workspaceRunAPI{
			applyOutcomes: []string{string(tfe.RunErrored), string(tfe.RunApplied)},
		}
		meta := startWorkspaceRunAPI(t, api)

		state, diags := workspaceRunApply(t, meta, nil, map[string]any{
			"workspace_id": "ws-1",
			"apply": []map[string]any{{
				"manual_confirm":    false,
				"wait_for_run":      true,
				"retry":             true,
				"retry_attempts":    3,
				"retry_backoff_min": 1,
				"retry_backoff_max": 2,
			}},
		})
		if diags.HasError() {
			t.Fatalf("expected apply retry without replace_addrs to succeed, got %v", diags)
		}
		if creates := api.runCreates(); len(creates) != 2 {
			t.Fatalf("queued %d runs, want 2", len(creates))
		}
		if state.ID != "run-2" {
			t.Errorf("state ID = %q, want run-2", state.ID)
		}
	})
}

func TestWorkspaceRunOptionsAPIRefusals(t *testing.T) {
	const secretCanary = "super-secret-canary-do-not-leak"
	const safeDetail = `run creation failed. The API error could contain sensitive values for %s. Check that each value is an HCL expression, for example jsonencode(...).`

	cases := []struct {
		name                string
		status              int
		detail              string
		want                string
		expression          string
		key                 string
		notWant             string
		additionalVariables map[string]string
	}{
		{
			name:   "403 missing variable write permission",
			status: http.StatusForbidden,
			detail: "setting run variables requires permission to write workspace variables",
			want:   "setting run variables requires permission to write workspace variables",
		},
		{
			name:   "404 workspace or route not found",
			status: http.StatusNotFound,
			detail: "workspace ws-1 was not found",
			want:   "workspace ws-1 was not found",
		},
		{
			name:   "409 workspace locked",
			status: http.StatusConflict,
			detail: "workspace is locked by another run",
			want:   "workspace is locked by another run",
		},
		{
			name:   "413 request body too large",
			status: http.StatusRequestEntityTooLarge,
			detail: "request body exceeds maximum size",
			want:   "request body exceeds maximum size",
		},
		{
			name:   "422 unsupported option on older API",
			status: http.StatusUnprocessableEntity,
			detail: "No run was created, because it asks for options that are not supported yet: target-addrs (-target).",
			want:   "No run was created, because it asks for options that are not supported yet: target-addrs (-target).",
		},
		{
			name:   "422 variable error echoes the expression and its value",
			status: http.StatusUnprocessableEntity,
			detail: fmt.Sprintf("invalid run variable api_key: %q (evaluated as %s)", secretCanary, secretCanary),
			want:   "invalid run variable api_key: [redacted] (evaluated as [redacted])",
		},
		{
			name:       "422 variable error echoes a reformatted object and its password",
			status:     http.StatusUnprocessableEntity,
			expression: fmt.Sprintf(`{"password":%q,"ports":[49223]}`, secretCanary),
			detail:     fmt.Sprintf(`invalid run variable api_key: { "password": %q } (received %s on port 49223)`, secretCanary, secretCanary),
			want:       fmt.Sprintf(safeDetail, `"api_key"`),
			notWant:    "49223",
		},
		{
			name:       "422 reformatted JSON object echoes an escaped password",
			status:     http.StatusUnprocessableEntity,
			expression: `{"password":"p\u003css"}`,
			detail:     `invalid run variable api_key: { "password": "p\u003css" }`,
			want:       fmt.Sprintf(safeDetail, `"api_key"`),
			notWant:    `p\u003css`,
		},
		{
			name:       "422 error echoes part of an unquoted string",
			status:     http.StatusUnprocessableEntity,
			expression: "s3cret-pass",
			detail:     "unknown variable s3cret",
			want:       fmt.Sprintf(safeDetail, `"api_key"`),
			notWant:    "s3cret",
		},
		{
			name:       "403 valid list needs variable write permission",
			status:     http.StatusForbidden,
			key:        "tags",
			expression: `["a"]`,
			detail:     "Setting run variables requires permission to write workspace variables.",
			want:       "Check that the token has permission to queue runs and write workspace variables.",
			notWant:    "Setting run variables requires permission",
		},
		{
			name:       "422 names all variables whose values could be echoed",
			status:     http.StatusUnprocessableEntity,
			key:        "cidr",
			expression: "10.0.0.0/8",
			additionalVariables: map[string]string{
				"ami_map": `{"example":"ami-123"}`,
				"enabled": "true",
			},
			detail:  "invalid CIDR 10.0.0.0/8",
			want:    `for "ami_map", "cidr". Check that each value is an HCL expression`,
			notWant: "10.0.0.0/8",
		},
		{
			name:       "422 three-letter string matches whole tokens",
			status:     http.StatusUnprocessableEntity,
			expression: `"api"`,
			detail:     `rejected api_key value "api" (evaluated as api)`,
			want:       "rejected api_key value [redacted] (evaluated as [redacted])",
		},
		{
			name:       "422 short string with multiple tokens uses safe detail",
			status:     http.StatusUnprocessableEntity,
			expression: `"a b"`,
			detail:     "invalid variable api_key has multiple tokens",
			want:       fmt.Sprintf(safeDetail, `"api_key"`),
			notWant:    "has multiple tokens",
		},
		{
			name:       "422 short quoted string matches whole tokens",
			status:     http.StatusUnprocessableEntity,
			expression: `"1"`,
			detail:     `workspace ws-1 rejected api_key value "1" (evaluated as 1 at terraform_data.example[1])`,
			want:       "workspace ws-1 rejected api_key value [redacted] (evaluated as [redacted] at terraform_data.example[1])",
		},
		{
			name:       "422 short numeric variable matches whole tokens",
			status:     http.StatusUnprocessableEntity,
			expression: "1",
			detail:     "workspace ws-1 rejected api_key value 1 at terraform_data.example[1] (limit 10)",
			want:       "workspace ws-1 rejected api_key value [redacted] at terraform_data.example[1] (limit 10)",
		},
		{
			name:       "422 boolean variable matches whole tokens",
			status:     http.StatusUnprocessableEntity,
			expression: "true",
			detail:     "workspace ws-true rejected api_key value true for terraform_data.true_label",
			want:       "workspace ws-true rejected api_key value [redacted] for terraform_data.true_label",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := &workspaceRunAPI{
				createStatus: tc.status,
				createDetail: tc.detail,
			}
			meta := startWorkspaceRunAPI(t, api)
			expression := tc.expression
			if expression == "" {
				expression = fmt.Sprintf("%q", secretCanary)
			}
			key := tc.key
			if key == "" {
				key = "api_key"
			}
			variables := map[string]string{key: expression}
			maps.Copy(variables, tc.additionalVariables)

			_, diags := workspaceRunApply(t, meta, nil, map[string]any{
				"workspace_id": "ws-1",
				"apply": []map[string]any{{
					"manual_confirm": false,
					"wait_for_run":   false,
					"target_addrs":   []string{"null_resource.a"},
					"variables":      variables,
				}},
			})
			if !diags.HasError() {
				t.Fatalf("status %d produced no error", tc.status)
			}
			msg := fmt.Sprint(diags)
			if strings.Contains(msg, secretCanary) {
				t.Fatal("error leaked variable value")
			}
			if tc.notWant != "" && strings.Contains(msg, tc.notWant) {
				t.Errorf("error %q contains %q", msg, tc.notWant)
			}
			if !strings.Contains(msg, tc.want) {
				t.Errorf("error %q does not contain %q", msg, tc.want)
			}
			if !strings.Contains(msg, fmt.Sprintf("API error %d", tc.status)) {
				t.Errorf("error %q does not include HTTP status %d", msg, tc.status)
			}
		})
	}
}

func TestWorkspaceRunOptionsRejectsInvalidVariableKey(t *testing.T) {
	api := &workspaceRunAPI{
		createStatus: http.StatusUnprocessableEntity,
		createDetail: "variables must have valid Terraform variable keys.",
	}
	meta := startWorkspaceRunAPI(t, api)
	const invalidKey = "test-password&not-a-key"
	_, diags := workspaceRunApply(t, meta, nil, map[string]any{
		"workspace_id": "ws-1",
		"apply": []map[string]any{{
			"manual_confirm": false,
			"wait_for_run":   false,
			"variables":      map[string]string{invalidKey: `["a"]`},
		}},
	})
	msg := fmt.Sprint(diags)
	if strings.Contains(msg, invalidKey) {
		t.Error("diagnostic exposed the invalid variable key")
	}
	if !diags.HasError() || !strings.Contains(msg, "apply.0.variables must have valid Terraform variable keys") {
		t.Error("wanted a diagnostic identifying invalid Terraform variable keys in apply.0.variables")
	}
	if creates := api.runCreates(); len(creates) != 0 {
		t.Errorf("got %d run creates with an invalid variable key, want 0", len(creates))
	}
}

func TestWorkspaceRunOptionsRejectsMapCountKey(t *testing.T) {
	for _, block := range []string{"apply", "destroy"} {
		t.Run(block, func(t *testing.T) {
			_, _, err := workspaceRunPlan(t, ConfiguredClient{}, nil, map[string]any{
				"workspace_id": "ws-1",
				block: []map[string]any{{
					"manual_confirm": false,
					"variables":      map[string]string{"%": `["a"]`},
				}},
			})
			want := block + ".0.variables must have valid Terraform variable keys"
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "%") {
				t.Errorf("plan error = %v, want %q without the invalid key", err, want)
			}
		})
	}
}

func TestWorkspaceRunOptionsRejectsLateResolvedDestroyVariableKey(t *testing.T) {
	const invalidKey = "invalid&key"
	r := resourceTFEWorkspaceRun()
	raw := buildCtyValue(t, r.CoreConfigSchema().ImpliedType(), map[string]any{
		"workspace_id": "ws-1",
		"destroy": []map[string]any{{
			"manual_confirm": false,
			"variables":      map[string]string{invalidKey: `["a"]`},
		}},
	})
	state := &sdkterraform.InstanceState{RawConfig: raw}
	for _, action := range []struct {
		name string
		call func(*schema.ResourceData, interface{}) error
	}{
		{"create", resourceTFEWorkspaceRunCreate},
		{"update", resourceTFEWorkspaceRunUpdate},
	} {
		t.Run(action.name, func(t *testing.T) {
			err := action.call(r.Data(state), ConfiguredClient{})
			const want = "destroy.0.variables must have valid Terraform variable keys"
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), invalidKey) {
				t.Errorf("save error = %v, want %q without the invalid key", err, want)
			}
		})
	}
}

// --- acceptance tests ---

func TestAccStackweaverWorkspaceRun_runOptions(t *testing.T) {
	testAccStackweaverPreCheck(t)

	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}

	wsName := testAccName("ws-run-opts")
	ws, err := tfeClient.Workspaces.Create(ctx, testAccOrganization(), tfe.WorkspaceCreateOptions{
		Name: tfe.String(wsName),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tfeClient.Workspaces.DeleteByID(ctx, ws.ID); err != nil {
			t.Errorf("deleting run options workspace: %v", err)
		}
	})
	cv := createAndUploadConfigurationVersion(t, ws, tfeClient, "test-fixtures/workspace-run-options")

	const name = "stackweaver_workspace_run.test"
	const refreshName = "stackweaver_workspace_run.refresh_only"
	var firstRunID, firstTargetID, otherID string

	config := func(refresh, refreshOnly bool) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace_run" "test" {
  workspace_id = %q

  apply {
    manual_confirm = false
    refresh        = %t
    refresh_only   = %t
    target_addrs   = ["terraform_data.target"]
    variables = {
      example = jsonencode("hello")
    }
  }

  destroy {
    manual_confirm = false
    refresh        = false
    target_addrs   = ["terraform_data.target"]
    variables = {
      example = jsonencode("hello")
    }
  }
}
`, ws.ID, refresh, refreshOnly)
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy: func(_ *terraform.State) error {
			runs, err := tfeClient.Runs.List(ctx, ws.ID, &tfe.RunListOptions{Operation: string(tfe.RunOperationDestroy)})
			if err != nil {
				return err
			}
			if len(runs.Items) != 1 {
				return fmt.Errorf("wanted one destroy run, got %d", len(runs.Items))
			}
			run := runs.Items[0]
			if !run.IsDestroy || run.Status != tfe.RunApplied {
				return fmt.Errorf("destroy run %s ended with status %s", run.ID, run.Status)
			}
			ids, _, err := workspaceRunOptionsState(tfeClient, ws.ID)
			if err != nil {
				return err
			}
			if len(ids) != 1 || otherID == "" || ids["other"] != otherID {
				return fmt.Errorf("targeted destroy did not leave only the original unrelated resource")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: config(false, false),
				Check: func(s *terraform.State) error {
					var err error
					firstRunID, err = testAccStateID(s, name)
					if err != nil {
						return err
					}
					run, err := tfeClient.Runs.Read(ctx, firstRunID)
					if err != nil {
						return err
					}
					if run.Status != tfe.RunApplied || run.Refresh {
						return fmt.Errorf("targeted run %s ended with status %s and refresh=%t", run.ID, run.Status, run.Refresh)
					}
					if run.ConfigurationVersion == nil || run.ConfigurationVersion.ID != cv.ID {
						return fmt.Errorf("targeted run %s did not use the uploaded configuration", run.ID)
					}
					ids, example, err := workspaceRunOptionsState(tfeClient, ws.ID)
					if err != nil {
						return err
					}
					firstTargetID = ids["target"]
					if len(ids) != 1 || firstTargetID == "" || example != "hello" {
						return fmt.Errorf("wanted only the target in workspace state and the run variable in its output")
					}
					return nil
				},
			},
			{
				Config: config(false, false),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: config(true, false),
				Check: func(s *terraform.State) error {
					id, err := testAccStateID(s, name)
					if err != nil {
						return err
					}
					if id != firstRunID {
						return fmt.Errorf("run ID changed from %s to %s on an option-only update", firstRunID, id)
					}
					return nil
				},
			},
			{
				Config:      config(false, true),
				ExpectError: regexp.MustCompile(`refresh_only.*refresh`),
			},
			{
				Config:      strings.Replace(config(true, false), `example = jsonencode("hello")`, `"invalid key" = jsonencode(["a"])`, 1),
				ExpectError: regexp.MustCompile(`apply\.0\.variables must have valid Terraform variable keys`),
			},
			{
				Config: config(true, false) + fmt.Sprintf(`
resource "stackweaver_workspace_run" "invalid_destroy" {
  workspace_id = %q

  destroy {
    manual_confirm = false
    variables = {
      "%%" = jsonencode(["a"])
    }
  }
}
`, ws.ID),
				ExpectError: regexp.MustCompile(`destroy\.0\.variables must have valid Terraform variable keys`),
			},
			{
				Config: config(true, false) + `
resource "stackweaver_workspace_run" "replace" {
  workspace_id = stackweaver_workspace_run.test.workspace_id

  apply {
    manual_confirm = false
    replace_addrs  = ["terraform_data.target"]
    variables = {
      example = jsonencode("hello")
    }
  }
}
`,
				Check: func(_ *terraform.State) error {
					ids, _, err := workspaceRunOptionsState(tfeClient, ws.ID)
					if err != nil {
						return err
					}
					otherID = ids["other"]
					if otherID == "" || ids["target"] == "" || ids["target"] == firstTargetID {
						return fmt.Errorf("wanted a new target ID and the unrelated resource in workspace state")
					}
					return nil
				},
			},
			{
				Config: config(true, false) + `
resource "stackweaver_workspace_run" "refresh_only" {
  workspace_id = stackweaver_workspace_run.test.workspace_id

  apply {
    manual_confirm = false
    refresh_only   = true
    variables = {
      example = jsonencode("hello")
    }
  }
}
`,
				Check: func(s *terraform.State) error {
					id, err := testAccStateID(s, refreshName)
					if err != nil {
						return err
					}
					run, err := tfeClient.Runs.Read(ctx, id)
					if err != nil {
						return err
					}
					if !run.RefreshOnly || run.Status != tfe.RunPlannedAndFinished {
						return fmt.Errorf("refresh-only run %s ended with status %s and refresh-only=%t", run.ID, run.Status, run.RefreshOnly)
					}
					return nil
				},
			},
		},
	})
}

func TestAccStackweaverWorkspaceRun_forbiddenRunVariables(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC to run this acceptance test")
	}
	testAccStackweaverPreCheck(t)

	admin, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}
	org := testAccOrganization()
	ws, err := admin.Workspaces.Create(ctx, org, tfe.WorkspaceCreateOptions{
		Name: tfe.String(testAccName("ws-run-forbidden")),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Workspaces.DeleteByID(ctx, ws.ID); err != nil {
			t.Errorf("deleting run workspace: %v", err)
		}
	})
	team, err := admin.Teams.Create(ctx, org, tfe.TeamCreateOptions{
		Name: tfe.String(testAccName("run-reader")),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Teams.Delete(ctx, team.ID); err != nil {
			t.Errorf("deleting run reader team: %v", err)
		}
	})
	_, err = admin.TeamAccess.Add(ctx, tfe.TeamAccessAddOptions{
		Access: tfe.Access(tfe.AccessRead), Team: team, Workspace: ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	token, err := admin.TeamTokens.Create(ctx, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.TeamTokens.Delete(ctx, team.ID); err != nil {
			t.Errorf("revoking run reader token: %v", err)
		}
	})
	reader, err := getClientWithToken(token.Token)
	if err != nil {
		t.Fatal(err)
	}
	native := newNativeClient("", token.Token, defaultSSLSkipVerify)
	if native == nil {
		t.Fatal("could not configure the native client with the team token")
	}
	_, diags := workspaceRunApply(t, ConfiguredClient{Client: reader, Stackweaver: native}, nil, map[string]any{
		"workspace_id": ws.ID,
		"apply": []map[string]any{{
			"manual_confirm": false,
			"wait_for_run":   false,
			"variables":      map[string]string{"tags": `["a"]`},
		}},
	})
	const want = "API error 403: run creation was forbidden. Check that the token has permission to queue runs and write workspace variables."
	if !diags.HasError() || !strings.Contains(fmt.Sprint(diags), want) {
		t.Fatalf("run diagnostic = %v, want %q", diags, want)
	}
}

func workspaceRunOptionsState(client *tfe.Client, workspaceID string) (map[string]string, string, error) {
	version, err := client.StateVersions.ReadCurrent(ctx, workspaceID)
	if err != nil {
		return nil, "", err
	}
	body, err := client.StateVersions.Download(ctx, version.DownloadURL)
	if err != nil {
		return nil, "", err
	}

	var state struct {
		Outputs map[string]struct {
			Value string
		}
		Resources []struct {
			Type      string
			Name      string
			Instances []struct {
				Attributes struct {
					ID string
				}
			}
		}
	}
	if err := json.Unmarshal(body, &state); err != nil {
		return nil, "", err
	}
	ids := make(map[string]string)
	for _, resource := range state.Resources {
		if resource.Type == "terraform_data" && len(resource.Instances) == 1 {
			ids[resource.Name] = resource.Instances[0].Attributes.ID
		}
	}
	return ids, state.Outputs["example"].Value, nil
}
