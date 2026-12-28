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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// workspaceProjectMoveAPI serves one workspace whose project relationship changes on PATCH,
// or is refused with a JSON:API error document.
type workspaceProjectMoveAPI struct {
	mu       sync.Mutex
	requests []levelRequest

	orgName   string
	wsID      string
	wsName    string
	projectID string
	tfeAttrs  map[string]any
	native    map[string]any
	tagBound  bool

	refuseMoveStatus   int
	refuseMoveErrors   []map[string]any
	destinationBinding string
	destinationPool    string
	refuseTagClear     bool
	refusePolicy       bool
}

func newWorkspaceProjectMoveAPI(initialProject string) *workspaceProjectMoveAPI {
	return &workspaceProjectMoveAPI{
		orgName:   "acme",
		wsID:      "ws-1",
		wsName:    "network",
		projectID: initialProject,
		tfeAttrs: map[string]any{
			"name":                          "network",
			"description":                   "original",
			"allow-destroy-plan":            true,
			"auto-apply":                    false,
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

func (a *workspaceProjectMoveAPI) doc() map[string]any {
	attrs := levelMerge(map[string]any{}, a.tfeAttrs)
	for k, v := range a.native {
		if k == "run-timeout" && v == int64(0) {
			continue
		}
		attrs[k] = v
	}
	relationships := map[string]any{
		"organization": map[string]any{"data": map[string]any{"id": a.orgName, "type": "organizations"}},
		"project":      map[string]any{"data": map[string]any{"id": a.projectID, "type": "projects"}},
	}
	if pool, ok := a.tfeAttrs["agent-pool-id"].(string); ok && pool != "" {
		relationships["agent-pool"] = map[string]any{"data": map[string]any{"id": pool, "type": "agent-pools"}}
	}
	if a.tagBound {
		relationships["effective-tag-bindings"] = map[string]any{
			"data": []any{map[string]any{"id": "tag-1", "type": "effective-tag-bindings"}},
		}
	}
	return map[string]any{
		"id":            a.wsID,
		"type":          "workspaces",
		"attributes":    attrs,
		"relationships": relationships,
	}
}

func (a *workspaceProjectMoveAPI) take() []levelRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.requests
	a.requests = nil
	return out
}

func (a *workspaceProjectMoveAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
			Attributes    map[string]any `json:"attributes"`
			Relationships struct {
				Project *struct {
					Data *struct {
						ID   string `json:"id"`
						Type string `json:"type"`
					} `json:"data"`
				} `json:"project"`
				TagBindings *struct {
					Data []json.RawMessage `json:"data"`
				} `json:"tag-bindings"`
			} `json:"relationships"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &in)

	write := func(status int, doc any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(doc)
	}

	wsByID := "/api/v2/workspaces/" + a.wsID
	switch {
	case r.URL.Path == "/api/v2/ping":
		w.Header().Set("TFP-API-Version", "2.5")
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v2/organizations/"+a.orgName+"/workspaces":
		levelMerge(a.tfeAttrs, in.Data.Attributes)
		if in.Data.Relationships.Project != nil && in.Data.Relationships.Project.Data != nil && in.Data.Relationships.Project.Data.ID != "" {
			a.projectID = in.Data.Relationships.Project.Data.ID
		}
		write(http.StatusCreated, map[string]any{"data": a.doc()})

	case r.Method == http.MethodGet && r.URL.Path == wsByID:
		doc := map[string]any{"data": a.doc()}
		if a.tagBound {
			doc["included"] = []any{map[string]any{
				"id": "tag-1", "type": "effective-tag-bindings",
				"attributes": map[string]any{"key": "environment", "value": "test"},
			}}
		}
		write(http.StatusOK, doc)

	case r.Method == http.MethodGet && r.URL.Path == wsByID+"/relationships/remote-state-consumers":
		write(http.StatusOK, map[string]any{
			"data": []any{},
			"meta": map[string]any{"pagination": map[string]any{"current-page": 1, "total-pages": 1, "total-count": 0}},
		})

	case r.Method == http.MethodPatch && r.URL.Path == wsByID:
		targetProject := ""
		if in.Data.Relationships.Project != nil && in.Data.Relationships.Project.Data != nil {
			targetProject = in.Data.Relationships.Project.Data.ID
		}
		if targetProject != "" && targetProject != a.projectID && a.refuseMoveStatus != 0 {
			write(a.refuseMoveStatus, map[string]any{"errors": a.refuseMoveErrors})
			return
		}
		if a.destinationPool != "" && in.Data.Attributes["agent-pool-id"] == a.destinationPool &&
			targetProject != "prj-dest" && a.projectID != "prj-dest" {
			write(http.StatusUnprocessableEntity, map[string]any{"errors": []any{map[string]any{
				"status": "422", "detail": "the new pool only allows the destination project",
			}}})
			return
		}
		if targetProject == "prj-dest" && a.destinationBinding != "" && in.Data.Attributes["identity-binding-id"] != a.destinationBinding {
			write(http.StatusUnprocessableEntity, map[string]any{"errors": []any{map[string]any{
				"status": "422", "detail": "the destination pool requires a different identity binding",
			}}})
			return
		}
		if in.Data.Attributes["name"] == "taken" {
			write(http.StatusConflict, map[string]any{"errors": []any{map[string]any{
				"status": "409", "title": "Conflict", "detail": "Workspace with this name already exists",
			}}})
			return
		}
		if a.refusePolicy && in.Data.Attributes["auto-apply-policy"] != nil {
			write(http.StatusForbidden, map[string]any{"errors": []any{map[string]any{
				"status": "403", "title": "Forbidden", "detail": "policy update was refused",
			}}})
			return
		}
		if tags := in.Data.Relationships.TagBindings; tags != nil && tags.Data != nil {
			if len(tags.Data) == 0 && a.refuseTagClear {
				write(http.StatusForbidden, map[string]any{"errors": []any{map[string]any{
					"status": "403", "detail": "tag removal was refused",
				}}})
				return
			}
			a.tagBound = len(tags.Data) != 0
		}
		if targetProject != "" {
			a.projectID = targetProject
		}
		for k, v := range in.Data.Attributes {
			if _, native := a.native[k]; native {
				a.native[k] = v
			} else {
				a.tfeAttrs[k] = v
			}
		}
		write(http.StatusOK, map[string]any{"data": a.doc()})

	default:
		write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "Not Found"}}})
	}
}

func startWorkspaceProjectMoveAPI(t *testing.T, api *workspaceProjectMoveAPI) ConfiguredClient {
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

func TestWorkspaceProjectMoveInPlace(t *testing.T) {
	p := Provider()
	for _, name := range []string{"tfe_workspace", "stackweaver_workspace"} {
		attr := p.ResourcesMap[name].Schema["project_id"]
		if attr == nil || !attr.Optional || !attr.Computed || attr.ForceNew {
			t.Fatalf("%s: project_id must be Optional, Computed and not ForceNew", name)
		}
	}

	api := newWorkspaceProjectMoveAPI("prj-source")
	meta := startWorkspaceProjectMoveAPI(t, api)
	r := resourceTFEWorkspace()

	cfgSource := map[string]any{
		"name":         "network",
		"organization": "acme",
		"description":  "original",
		"project_id":   "prj-source",
	}
	state, diags := levelSDKApply(t, r, meta, nil, cfgSource)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if state.ID != "ws-1" || state.Attributes["project_id"] != "prj-source" {
		t.Fatalf("created state = %s / %q, want ws-1 / prj-source", state.ID, state.Attributes["project_id"])
	}
	api.take()

	cfgDest := map[string]any{
		"name":         "network",
		"organization": "acme",
		"description":  "original",
		"project_id":   "prj-dest",
	}
	planDiff, _, _ := levelSDKPlan(t, r, meta, state, cfgDest)
	if planDiff == nil {
		t.Fatal("changing project_id planned no change")
	}
	if planDiff.RequiresNew() {
		t.Fatalf("changing project_id planned replacement: %+v", planDiff.Attributes)
	}
	if a := planDiff.Attributes["project_id"]; a == nil || a.Old != "prj-source" || a.New != "prj-dest" || a.RequiresNew {
		t.Fatalf("project_id diff = %+v, want in-place update prj-source -> prj-dest", a)
	}

	moved, diags := levelSDKApply(t, r, meta, state, cfgDest)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if moved.ID != "ws-1" || moved.Attributes["project_id"] != "prj-dest" {
		t.Fatalf("moved state = %s / %q, want ws-1 / prj-dest", moved.ID, moved.Attributes["project_id"])
	}

	writes := levelWrites(api.take(), true)
	if len(writes) == 0 {
		t.Fatal("expected go-tfe PATCH writes for the project move")
	}
	foundProjectMove := false
	for _, w := range writes {
		if w.method != http.MethodPatch || w.path != "/api/v2/workspaces/ws-1" {
			t.Fatalf("unexpected write %s %s (want only in-place PATCH /api/v2/workspaces/ws-1)", w.method, w.path)
		}
		var doc struct {
			Data struct {
				Relationships struct {
					Project *struct {
						Data *struct {
							Type string `json:"type"`
							ID   string `json:"id"`
						} `json:"data"`
					} `json:"project"`
				} `json:"relationships"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(w.body), &doc); err == nil &&
			doc.Data.Relationships.Project != nil &&
			doc.Data.Relationships.Project.Data != nil &&
			doc.Data.Relationships.Project.Data.Type == "projects" &&
			doc.Data.Relationships.Project.Data.ID == "prj-dest" {
			foundProjectMove = true
		}
	}
	if !foundProjectMove {
		t.Fatalf("go-tfe PATCH writes %+v did not carry relationships.project for prj-dest", writes)
	}

	// Next plan with the destination or with project_id omitted is empty.
	if d, _, _ := levelSDKPlan(t, r, meta, moved, cfgDest); d != nil {
		t.Fatalf("plan after move = %v, want empty", d.Attributes)
	}
	cfgOmitted := map[string]any{"name": "network", "organization": "acme", "description": "original"}
	if d, _, _ := levelSDKPlan(t, r, meta, moved, cfgOmitted); d != nil {
		t.Fatalf("plan with project_id omitted = %v, want empty", d.Attributes)
	}
}

func TestWorkspaceProjectMoveRefusalKeepsState(t *testing.T) {
	r := resourceTFEWorkspace()

	for _, tc := range []struct {
		name   string
		status int
		errors []map[string]any
		wants  []string
	}{
		{
			name:   "403 missing project admin",
			status: http.StatusForbidden,
			errors: []map[string]any{{
				"status": "403",
				"title":  "Forbidden",
				"detail": "moving a workspace requires admin permission on both the source and destination projects",
			}},
			wants: []string{"admin permission on both the source and destination projects"},
		},
		{
			name:   "409 concurrent move",
			status: http.StatusConflict,
			errors: []map[string]any{{
				"status": "409",
				"title":  "Conflict",
				"detail": "workspace was moved to another project concurrently",
			}},
			wants: []string{"moved to another project concurrently"},
		},
		{
			name:   "422 unfinished work",
			status: http.StatusUnprocessableEntity,
			errors: []map[string]any{{
				"status": "422",
				"title":  "Unprocessable Entity",
				"detail": "workspace has unfinished work and cannot be moved until active runs finish",
			}},
			wants: []string{"unfinished work"},
		},
		{
			name:   "422 multiple destination blockers",
			status: http.StatusUnprocessableEntity,
			errors: []map[string]any{
				{
					"status": "422",
					"title":  "Unprocessable Entity",
					"detail": "agent pool does not allow the destination project",
				},
				{
					"status": "422",
					"title":  "Unprocessable Entity",
					"detail": "identity binding is not offered by the resolved agent pool",
				},
			},
			wants: []string{
				"agent pool does not allow the destination project",
				"identity binding is not offered by the resolved agent pool",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newWorkspaceProjectMoveAPI("prj-source")
			api.tfeAttrs["vcs-repo"] = map[string]any{"identifier": "example/network", "oauth-token-id": "ot-1"}
			api.tagBound = true
			meta := startWorkspaceProjectMoveAPI(t, api)

			cfgSource := map[string]any{
				"name":         "network",
				"organization": "acme",
				"description":  "original",
				"project_id":   "prj-source",
			}
			state, diags := levelSDKApply(t, r, meta, nil, cfgSource)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if state.Attributes["vcs_repo.0.identifier"] != "example/network" || state.Attributes["tags.environment"] != "test" {
				t.Fatalf("prior state lacks the VCS repository or tag binding: %+v", state.Attributes)
			}
			api.take()

			api.mu.Lock()
			api.refuseMoveStatus = tc.status
			api.refuseMoveErrors = tc.errors
			api.mu.Unlock()

			cfgDest := map[string]any{
				"name":         "network",
				"organization": "acme",
				"description":  "changed alongside move",
				"project_id":   "prj-dest",
				"tags":         cty.MapValEmpty(cty.String),
			}
			planDiff, _, _ := levelSDKPlan(t, r, meta, state, cfgDest)
			if planDiff == nil || planDiff.RequiresNew() {
				t.Fatalf("plan = %+v, want in-place update", planDiff)
			}

			failed, diags := levelSDKApply(t, r, meta, state, cfgDest)
			if !diags.HasError() {
				t.Fatalf("refused move (%d) returned no error", tc.status)
			}
			msg := workspaceDiagText(diags)
			for _, want := range tc.wants {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not contain %q", msg, want)
				}
			}

			// The refused move leaves the prior state and server settings intact.
			if failed == nil || failed.ID != "ws-1" || failed.Attributes["project_id"] != "prj-source" || failed.Attributes["description"] != "original" {
				t.Fatalf("state after refused move = %+v, want ws-1 in prj-source with description original", failed)
			}
			if failed.Attributes["vcs_repo.0.identifier"] != "example/network" || failed.Attributes["tags.environment"] != "test" {
				t.Errorf("state after refused move lost the VCS repository or tag binding: %+v", failed.Attributes)
			}
			api.mu.Lock()
			if api.projectID != "prj-source" {
				t.Errorf("server project = %q, want prj-source", api.projectID)
			}
			if api.tfeAttrs["description"] != "original" {
				t.Errorf("server description = %q, want original", api.tfeAttrs["description"])
			}
			if api.tfeAttrs["vcs-repo"] == nil {
				t.Error("refused move disconnected the server's VCS repository")
			}
			if !api.tagBound {
				t.Error("refused move cleared the server's tag binding")
			}
			api.mu.Unlock()

			// A later plan is still an in-place update, never a replacement.
			retryDiff, _, _ := levelSDKPlan(t, r, meta, failed, cfgDest)
			if retryDiff == nil || retryDiff.RequiresNew() {
				t.Fatalf("retry plan = %+v, want in-place update", retryDiff)
			}

			api.mu.Lock()
			api.refuseMoveStatus = 0
			api.mu.Unlock()
			moved, diags := levelSDKApply(t, r, meta, failed, cfgDest)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if moved.ID != "ws-1" || moved.Attributes["project_id"] != "prj-dest" ||
				moved.Attributes["vcs_repo.0.identifier"] != "" || moved.Attributes["tags.environment"] != "" {
				t.Fatalf("retry did not move the workspace and remove its VCS repository and tag binding: %+v", moved.Attributes)
			}
		})
	}
}

func TestWorkspaceProjectMoveWithExecutionSettings(t *testing.T) {
	r := resourceTFEWorkspace()
	for _, tc := range []struct {
		name         string
		pool         string
		mode         string
		newPool      string
		newMode      string
		refuse       bool
		refuseRename bool
	}{
		{name: "refused pool and mode change", mode: "remote", newPool: "apool-dest", newMode: "agent", refuse: true},
		{name: "refused change out of agent mode", pool: "apool-source", mode: "agent", newMode: "remote", refuse: true},
		{name: "pool scoped to destination", mode: "remote", newPool: "apool-dest", newMode: "agent"},
		{name: "new binding with inherited pool", mode: "remote"},
		{name: "disable both auto-apply flags before refused rename", mode: "remote", refuseRename: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newWorkspaceProjectMoveAPI("prj-source")
			api.tfeAttrs["execution-mode"] = tc.mode
			if tc.pool != "" {
				api.tfeAttrs["agent-pool-id"] = tc.pool
			}
			api.native["identity-binding-id"] = "ib-source"
			api.destinationBinding = "ib-dest"
			if tc.refuse {
				api.refuseMoveStatus = http.StatusForbidden
				api.refuseMoveErrors = []map[string]any{{
					"status": "403", "title": "Forbidden", "detail": "project move was refused",
				}}
			} else {
				api.destinationPool = tc.newPool
			}
			meta := startWorkspaceProjectMoveAPI(t, api)
			cfg := workspaceNativeTestConfig(map[string]any{
				"description": "original", "project_id": "prj-source", "ignore_additional_tags": true,
				"auto_destroy_at": "2099-01-01T00:00:00Z",
			})
			if tc.refuseRename {
				cfg["auto_apply"], cfg["auto_apply_run_trigger"] = true, true
			}
			state, diags := levelSDKApply(t, r, meta, nil, cfg)
			if diags.HasError() {
				t.Fatal(diags)
			}
			api.take()
			cfg["project_id"] = "prj-dest"
			cfg["identity_binding_id"] = "ib-dest"
			if tc.newPool != "" {
				cfg["agent_pool_id"] = tc.newPool
			}
			if tc.newMode != "" {
				cfg["execution_mode"] = tc.newMode
			}
			if tc.refuseRename {
				cfg["name"] = "taken"
				cfg["auto_apply"], cfg["auto_apply_run_trigger"] = false, false
			}
			got, diags := levelSDKApply(t, r, meta, state, cfg)
			wantProject, wantBinding, wantPool, wantMode := "prj-dest", "ib-dest", tc.pool, tc.mode
			var wantError string
			switch {
			case tc.refuse:
				wantError = "project move was refused"
				wantProject, wantBinding = "prj-source", "ib-source"
			case tc.refuseRename:
				wantError = "Workspace with this name already exists"
			case tc.newPool != "":
				wantPool, wantMode = tc.newPool, tc.newMode
			}
			msg := workspaceDiagText(diags)
			if diags.HasError() != (wantError != "") || !strings.Contains(msg, wantError) {
				t.Fatalf("diagnostics = %v, want error %q", diags, wantError)
			}
			if tc.refuseRename && !strings.Contains(msg, "had already moved workspace ws-1 to project prj-dest") {
				t.Errorf("diagnostics = %v, want the destination project after the refused rename", diags)
			}
			requests := api.take()
			api.mu.Lock()
			serverProject, serverBinding, serverMode := api.projectID, api.native["identity-binding-id"], api.tfeAttrs["execution-mode"]
			serverPool, _ := api.tfeAttrs["agent-pool-id"].(string)
			serverAutoApply, serverRunTrigger := api.tfeAttrs["auto-apply"], api.tfeAttrs["auto-apply-run-trigger"]
			api.mu.Unlock()
			if serverProject != wantProject || serverBinding != wantBinding || serverPool != wantPool || serverMode != wantMode {
				t.Errorf("server project, binding, pool and mode = %s, %v, %s, %v; want %s, %s, %s, %s",
					serverProject, serverBinding, serverPool, serverMode, wantProject, wantBinding, wantPool, wantMode)
			}
			if got == nil || got.ID != state.ID || got.Attributes["project_id"] != wantProject ||
				got.Attributes["identity_binding_id"] != wantBinding || got.Attributes["agent_pool_id"] != wantPool ||
				got.Attributes["execution_mode"] != wantMode {
				t.Errorf("state after move attempt = %+v, want server values", got)
			}
			native := levelWrites(requests, false)
			stockWrites := 0
			want := []string{`"project":{"data":{"id":"prj-dest","type":"projects"}}`, `"identity-binding-id":"ib-dest"`}
			if tc.refuseRename {
				stockWrites = 1
				want = append(want, `"auto-apply":false`, `"auto-apply-run-trigger":false`)
				if serverAutoApply != false || serverRunTrigger != false {
					t.Errorf("server auto-apply flags = %v, %v after refused rename, want false, false", serverAutoApply, serverRunTrigger)
				}
				if got == nil || got.Attributes["auto_apply"] != "false" || got.Attributes["auto_apply_run_trigger"] != "false" {
					t.Errorf("state after refused rename = %+v, want both auto-apply flags off", got)
				}
			}
			if len(native) != 1 || len(levelWrites(requests, true)) != stockWrites {
				t.Fatalf("writes = %+v, want one native PATCH and %d go-tfe writes", requests, stockWrites)
			}
			if tc.newMode != "" {
				want = append(want, fmt.Sprintf(`"execution-mode":%q`, tc.newMode))
			}
			if tc.newPool != "" {
				want = append(want, fmt.Sprintf(`"agent-pool-id":%q`, tc.newPool))
			}
			for _, part := range want {
				if native[0].method != http.MethodPatch || native[0].path != "/api/v2/workspaces/ws-1" ||
					!strings.Contains(native[0].body, part) {
					t.Errorf("move PATCH = %+v, want %s", native[0], part)
				}
			}
			if !tc.refuse && !tc.refuseRename {
				if diff, _, _ := levelSDKPlan(t, r, meta, got, cfg); diff != nil {
					t.Errorf("plan after move = %+v, want empty", diff.Attributes)
				}
			}
		})
	}
}

func TestWorkspaceProjectMoveWithStockSettings(t *testing.T) {
	api := newWorkspaceProjectMoveAPI("prj-source")
	meta := startWorkspaceProjectMoveAPI(t, api)
	r := resourceTFEWorkspace()
	cfg := workspaceNativeTestConfig(map[string]any{
		"project_id": "prj-source", "execution_mode": "remote", "auto_apply": true,
		"ignore_additional_tags": true, "auto_destroy_at": "2099-01-01T00:00:00Z",
	})
	state, diags := levelSDKApply(t, r, meta, nil, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	cfg["project_id"] = "prj-dest"
	cfg["execution_mode"] = "local"
	cfg["auto_apply"] = false
	moved, diags := levelSDKApply(t, r, meta, state, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	requests := api.take()
	writes, native := levelWrites(requests, true), levelWrites(requests, false)
	if len(writes) != 1 || len(native) != 0 {
		t.Fatalf("got %d go-tfe writes and %d native writes, want one go-tfe PATCH", len(writes), len(native))
	}
	if patch := writes[0]; patch.method != http.MethodPatch || patch.path != "/api/v2/workspaces/ws-1" ||
		!strings.Contains(patch.body, `"project":{"data":{"type":"projects","id":"prj-dest"}}`) ||
		!strings.Contains(patch.body, `"execution-mode":"local"`) || !strings.Contains(patch.body, `"auto-apply":false`) {
		t.Fatalf("write = %+v, want the project, execution mode and auto-apply in the same PATCH", patch)
	}
	if moved.ID != state.ID || moved.Attributes["project_id"] != "prj-dest" ||
		moved.Attributes["execution_mode"] != "local" || moved.Attributes["auto_apply"] != "false" {
		t.Errorf("state after move = %+v, want destination project, local execution and auto-apply disabled", moved)
	}
}

func TestWorkspaceProjectMoveAutoApplyPolicy(t *testing.T) {
	for _, tc := range []struct {
		name         string
		binding      bool
		refusePolicy bool
		refuseMove   bool
		priorPolicy  string
		nextPolicy   string
		wantWrites   []string
	}{
		{
			name: "tighten with binding change", binding: true,
			priorPolicy: "all-changes", nextPolicy: "creates-only",
			wantWrites: []string{"policy and move"},
		},
		{
			name:        "tighten before stock move",
			priorPolicy: "creates-and-updates", nextPolicy: "creates-only",
			wantWrites: []string{"policy", "move"},
		},
		{
			name: "refused tightening prevents stock move", refusePolicy: true,
			priorPolicy: "creates-and-updates", nextPolicy: "creates-only",
			wantWrites: []string{"policy"},
		},
		{
			name: "tightened policy remains after refused stock move", refuseMove: true,
			priorPolicy: "all-changes", nextPolicy: "creates-only",
			wantWrites: []string{"policy", "move"},
		},
		{
			name: "loosen to a still restrictive policy after a binding change", binding: true,
			priorPolicy: "creates-only", nextPolicy: "creates-and-updates",
			wantWrites: []string{"move", "policy"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newWorkspaceProjectMoveAPI("prj-source")
			api.native["identity-binding-id"] = "ib-source"
			meta := startWorkspaceProjectMoveAPI(t, api)
			r := resourceTFEWorkspace()
			cfg := workspaceNativeTestConfig(map[string]any{
				"project_id": "prj-source", "auto_apply": true, "auto_apply_policy": tc.priorPolicy,
				"ignore_additional_tags": true, "auto_destroy_at": "2099-01-01T00:00:00Z",
			})
			state, diags := levelSDKApply(t, r, meta, nil, cfg)
			if diags.HasError() {
				t.Fatal(diags)
			}
			api.take()
			api.mu.Lock()
			api.refusePolicy = tc.refusePolicy
			if tc.refuseMove {
				api.refuseMoveStatus = http.StatusForbidden
				api.refuseMoveErrors = []map[string]any{{"status": "403", "title": "Forbidden", "detail": "project move was refused"}}
			}
			api.mu.Unlock()
			cfg["project_id"], cfg["auto_apply_policy"] = "prj-dest", tc.nextPolicy
			if tc.binding {
				cfg["identity_binding_id"] = "ib-dest"
			}
			got, diags := levelSDKApply(t, r, meta, state, cfg)
			wantProject, wantPolicy := "prj-dest", tc.nextPolicy
			var wantError string
			switch {
			case tc.refusePolicy:
				wantProject, wantPolicy = "prj-source", tc.priorPolicy
				wantError = "policy update was refused"
			case tc.refuseMove:
				wantProject = "prj-source"
				wantError = "project move was refused"
			}
			if diags.HasError() != (wantError != "") || !strings.Contains(workspaceDiagText(diags), wantError) {
				t.Errorf("diagnostics = %v, want error %q", diags, wantError)
			}
			if got == nil || got.Attributes["project_id"] != wantProject || got.Attributes["auto_apply_policy"] != wantPolicy {
				t.Errorf("state after apply = %+v, want project %s and policy %s", got, wantProject, wantPolicy)
			}
			var writes []string
			for _, req := range api.take() {
				if req.method != http.MethodPatch {
					continue
				}
				policy := strings.Contains(req.body, fmt.Sprintf(`"auto-apply-policy":%q`, tc.nextPolicy))
				move := strings.Contains(req.body, `"id":"prj-dest"`)
				switch {
				case policy && move:
					writes = append(writes, "policy and move")
				case policy:
					writes = append(writes, "policy")
				case move:
					writes = append(writes, "move")
				default:
					t.Errorf("unexpected PATCH: %s", req.body)
				}
			}
			if !slices.Equal(writes, tc.wantWrites) {
				t.Errorf("PATCH order = %v, want %v", writes, tc.wantWrites)
			}
		})
	}
}

func TestWorkspaceProjectMoveAppliesPlannedAutoApplyPolicy(t *testing.T) {
	for _, tc := range []struct {
		name        string
		priorPolicy string
		planPolicy  string
		rawPolicy   string
		livePolicy  string
	}{
		{
			name:        "ignore configured loosening",
			priorPolicy: "creates-only", planPolicy: "creates-only", rawPolicy: "all-changes",
		},
		{
			name:        "refuse stale plan before tightening",
			priorPolicy: "all-changes", planPolicy: "creates-and-updates", rawPolicy: "creates-and-updates",
			livePolicy: "creates-only",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newWorkspaceProjectMoveAPI("prj-source")
			meta := startWorkspaceProjectMoveAPI(t, api)
			r := resourceTFEWorkspace()
			cfg := workspaceNativeTestConfig(map[string]any{
				"project_id": "prj-source", "auto_apply": true, "auto_apply_policy": tc.priorPolicy,
				"ignore_additional_tags": true, "auto_destroy_at": "2099-01-01T00:00:00Z",
			})
			state, diags := levelSDKApply(t, r, meta, nil, cfg)
			if diags.HasError() {
				t.Fatal(diags)
			}
			api.take()

			cfg["project_id"], cfg["auto_apply_policy"] = "prj-dest", tc.planPolicy
			planDiff, planState, _ := levelSDKPlan(t, r, meta, state, cfg)
			if planDiff == nil {
				t.Fatal("expected a project move in the plan")
			}
			ty := r.CoreConfigSchema().ImpliedType()
			planned, err := planState.MergeDiff(planDiff).AttrsAsObjectValue(ty)
			if err != nil {
				t.Fatal(err)
			}
			prior, err := state.AttrsAsObjectValue(ty)
			if err != nil {
				t.Fatal(err)
			}
			// With ignore_changes Terraform retains the prior policy in the plan
			// and still sends the original configuration when applying it.
			cfg["auto_apply_policy"] = tc.rawPolicy
			applyCtx := context.Background()
			diff, err := schema.DiffFromValues(applyCtx, prior, planned, levelConfigValue(t, r, cfg), r)
			if err != nil {
				t.Fatal(err)
			}
			wantProject, wantPolicy := "prj-dest", tc.planPolicy
			if tc.livePolicy != "" {
				api.mu.Lock()
				api.native["auto-apply-policy"] = tc.livePolicy
				api.refuseMoveStatus = http.StatusForbidden
				api.refuseMoveErrors = []map[string]any{{"status": "403", "title": "Forbidden", "detail": "project move was refused"}}
				api.mu.Unlock()
				wantProject, wantPolicy = "prj-source", tc.livePolicy
			}

			got, diags := r.Apply(applyCtx, state, diff, meta)
			api.mu.Lock()
			project, policy := api.projectID, api.native["auto-apply-policy"]
			api.mu.Unlock()
			if project != wantProject || policy != wantPolicy {
				t.Errorf("server project and policy = %s, %q, want %s, %q", project, policy, wantProject, wantPolicy)
			}
			for _, req := range api.take() {
				if req.method == http.MethodPatch && (tc.livePolicy != "" || strings.Contains(req.body, `"auto-apply-policy"`)) {
					t.Errorf("unexpected PATCH: %s", req.body)
				}
			}
			if tc.livePolicy != "" {
				wantError := `auto_apply_policy changed from "all-changes" to "creates-only" since planning`
				if !diags.HasError() || !strings.Contains(workspaceDiagText(diags), wantError) {
					t.Errorf("diagnostics = %v, want error %q", diags, wantError)
				}
			} else if diags.HasError() {
				t.Fatal(diags)
			} else if got == nil || got.Attributes["project_id"] != wantProject || got.Attributes["auto_apply_policy"] != wantPolicy {
				t.Errorf("state after apply = %+v, want project %s and policy %s", got, wantProject, wantPolicy)
			}
		})
	}
}

func TestWorkspaceProjectMoveEnablesAutoApplyAfterStockMove(t *testing.T) {
	api := newWorkspaceProjectMoveAPI("prj-source")
	meta := startWorkspaceProjectMoveAPI(t, api)
	r := resourceTFEWorkspace()
	cfg := workspaceNativeTestConfig(map[string]any{
		"project_id": "prj-source", "auto_apply": false, "auto_apply_run_trigger": false,
		"auto_apply_policy": "creates-only", "ignore_additional_tags": true, "auto_destroy_at": "2099-01-01T00:00:00Z",
	})
	state, diags := levelSDKApply(t, r, meta, nil, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	cfg["project_id"], cfg["auto_apply_policy"] = "prj-dest", "all-changes"
	cfg["auto_apply"], cfg["auto_apply_run_trigger"] = true, true
	got, diags := levelSDKApply(t, r, meta, state, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	var patches []levelRequest
	for _, req := range api.take() {
		if req.method == http.MethodPatch {
			patches = append(patches, req)
		}
	}
	if len(patches) == 0 || !strings.Contains(patches[0].body, `"id":"prj-dest"`) ||
		strings.Contains(patches[0].body, `"auto-apply":true`) || strings.Contains(patches[0].body, `"auto-apply-run-trigger":true`) ||
		strings.Contains(patches[0].body, `"auto-apply-policy"`) {
		t.Errorf("PATCH requests = %+v, want the move before enabling either flag or loosening the policy", patches)
	}
	if got == nil || got.Attributes["project_id"] != "prj-dest" || got.Attributes["auto_apply_policy"] != "all-changes" ||
		got.Attributes["auto_apply"] != "true" || got.Attributes["auto_apply_run_trigger"] != "true" {
		t.Errorf("state after apply = %+v, want both flags enabled with all-changes in the destination", got)
	}
}

func TestWorkspaceProjectMoveConfirmsUnchangedPolicyBeforeEnablingAutoApply(t *testing.T) {
	api := newWorkspaceProjectMoveAPI("prj-source")
	meta := startWorkspaceProjectMoveAPI(t, api)
	r := resourceTFEWorkspace()
	cfg := workspaceNativeTestConfig(map[string]any{
		"project_id": "prj-source", "auto_apply": false, "auto_apply_run_trigger": false,
		"auto_apply_policy": "creates-only", "ignore_additional_tags": true, "auto_destroy_at": "2099-01-01T00:00:00Z",
	})
	state, diags := levelSDKApply(t, r, meta, nil, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	cfg["project_id"] = "prj-dest"
	cfg["auto_apply"], cfg["auto_apply_run_trigger"] = true, true
	planDiff, planState, raw := levelSDKPlan(t, r, meta, state, cfg)
	if planDiff == nil || planDiff.Attributes["auto_apply_policy"] != nil {
		t.Fatalf("plan = %+v, want a move and both flags enabled with no policy change", planDiff)
	}
	applyCtx := context.Background()
	ty := r.CoreConfigSchema().ImpliedType()
	planned, err := planState.MergeDiff(planDiff).AttrsAsObjectValue(ty)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := state.AttrsAsObjectValue(ty)
	if err != nil {
		t.Fatal(err)
	}
	diff, err := schema.DiffFromValues(applyCtx, prior, planned, raw, r)
	if err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	api.native["auto-apply-policy"] = "all-changes"
	api.mu.Unlock()

	_, diags = r.Apply(applyCtx, state, diff, meta)
	api.mu.Lock()
	autoApply, runTrigger := api.tfeAttrs["auto-apply"], api.tfeAttrs["auto-apply-run-trigger"]
	policy := api.native["auto-apply-policy"]
	api.mu.Unlock()
	if autoApply != false || runTrigger != false || policy != "all-changes" {
		t.Errorf("live auto-apply flags = %v, %v and policy = %q, want false, false and all-changes", autoApply, runTrigger, policy)
	}
	if !diags.HasError() || !strings.Contains(workspaceDiagText(diags), `did not confirm auto_apply_policy "creates-only"`) {
		t.Errorf("diagnostics = %v, want confirmation failure for creates-only", diags)
	}
}

func TestWorkspaceProjectMoveUsesPlannedNativeSettings(t *testing.T) {
	for _, tc := range []struct {
		name, key, wire string
		before, plan    any
		raw             any
	}{
		{"ignored binding", "identity_binding_id", "identity-binding-id", "ib-source", "ib-source", "ib-other"},
		{"cleared binding", "identity_binding_id", "identity-binding-id", "ib-source", "", ""},
		{"ignored expiry", "plan_expiry_hours", "plan-expiry-hours", 336, 336, 1},
		{"disabled expiry", "plan_expiry_hours", "plan-expiry-hours", 336, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newWorkspaceProjectMoveAPI("prj-source")
			meta := startWorkspaceProjectMoveAPI(t, api)
			r := resourceTFEWorkspace()
			cfg := workspaceNativeTestConfig(map[string]any{
				"project_id": "prj-source", "ignore_additional_tags": true, "auto_destroy_at": "2099-01-01T00:00:00Z",
				tc.key: tc.before,
			})
			state, diags := levelSDKApply(t, r, meta, nil, cfg)
			if diags.HasError() {
				t.Fatal(diags)
			}
			api.take()

			cfg["project_id"], cfg[tc.key] = "prj-dest", tc.plan
			planDiff, planState, _ := levelSDKPlan(t, r, meta, state, cfg)
			if planDiff == nil {
				t.Fatal("expected a project move in the plan")
			}
			ty := r.CoreConfigSchema().ImpliedType()
			planned, err := planState.MergeDiff(planDiff).AttrsAsObjectValue(ty)
			if err != nil {
				t.Fatal(err)
			}
			if attr := planDiff.Attributes[tc.key]; attr != nil && attr.NewComputed {
				attrs := planned.AsValueMap()
				attrs[tc.key] = cty.UnknownVal(ty.AttributeType(tc.key))
				planned = cty.ObjectVal(attrs)
			}
			prior, err := state.AttrsAsObjectValue(ty)
			if err != nil {
				t.Fatal(err)
			}
			cfg[tc.key] = tc.raw
			applyCtx := context.Background()
			diff, err := schema.DiffFromValues(applyCtx, prior, planned, levelConfigValue(t, r, cfg), r)
			if err != nil {
				t.Fatal(err)
			}
			got, diags := r.Apply(applyCtx, state, diff, meta)
			if diags.HasError() {
				t.Fatal(diags)
			}
			api.mu.Lock()
			project, value := api.projectID, api.native[tc.wire]
			api.mu.Unlock()
			if project != "prj-dest" || fmt.Sprint(value) != fmt.Sprint(tc.plan) {
				t.Errorf("live project and %s = %s, %q, want prj-dest, %q", tc.key, project, fmt.Sprint(value), fmt.Sprint(tc.plan))
			}
			if got == nil {
				t.Fatal("no state after apply")
			}
			if got.Attributes["project_id"] != "prj-dest" || got.Attributes[tc.key] != fmt.Sprint(tc.plan) {
				t.Errorf("state project and %s = %s, %q, want prj-dest, %q", tc.key, got.Attributes["project_id"], got.Attributes[tc.key], fmt.Sprint(tc.plan))
			}
			if tc.plan == tc.before {
				for _, req := range api.take() {
					if req.method == http.MethodPatch && strings.Contains(req.body, fmt.Sprintf("%q", tc.wire)) {
						t.Errorf("unexpected PATCH for unchanged %s: %s", tc.key, req.body)
					}
				}
			}
		})
	}
}

func TestWorkspaceTagOnlyAddition(t *testing.T) {
	api := newWorkspaceProjectMoveAPI("prj-source")
	meta := startWorkspaceProjectMoveAPI(t, api)
	r := resourceTFEWorkspace()
	cfg := workspaceNativeTestConfig(map[string]any{"description": "original", "auto_destroy_at": "2099-01-01T00:00:00Z"})
	state, diags := levelSDKApply(t, r, meta, nil, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	cfg["tags"] = cty.MapVal(map[string]cty.Value{"environment": cty.StringVal("test")})
	tagged, diags := levelSDKApply(t, r, meta, state, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	writes := levelWrites(api.take(), true)
	if len(writes) != 1 || writes[0].method != http.MethodPatch || writes[0].path != "/api/v2/workspaces/ws-1" ||
		!strings.Contains(writes[0].body, `"tag-bindings":{"data":[{"type":"tag-bindings","attributes":{"key":"environment","value":"test"}}]}`) {
		t.Fatalf("tag-only writes = %+v, want a PATCH with the environment tag binding", writes)
	}
	if tagged.Attributes["tags.environment"] != "test" {
		t.Errorf("tagged state = %+v, want environment=test", tagged.Attributes)
	}
}

func TestWorkspaceProjectMoveTagClearRefusal(t *testing.T) {
	api := newWorkspaceProjectMoveAPI("prj-source")
	api.tagBound = true
	meta := startWorkspaceProjectMoveAPI(t, api)
	r := resourceTFEWorkspace()
	cfg := workspaceNativeTestConfig(map[string]any{"description": "original", "project_id": "prj-source"})
	state, diags := levelSDKApply(t, r, meta, nil, cfg)
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	api.mu.Lock()
	api.refuseTagClear = true
	api.mu.Unlock()
	cfg["project_id"] = "prj-dest"
	cfg["tags"] = cty.MapValEmpty(cty.String)
	failed, diags := levelSDKApply(t, r, meta, state, cfg)
	msg := workspaceDiagText(diags)
	if !diags.HasError() || !strings.Contains(msg, "tag removal was refused") ||
		!strings.Contains(msg, "had already moved workspace ws-1 to project prj-dest") {
		t.Errorf("diagnostics = %v, want the tag refusal after the project move", diags)
	}
	if failed == nil || failed.ID != state.ID || failed.Attributes["project_id"] != "prj-dest" ||
		failed.Attributes["tags.environment"] != "test" {
		t.Fatalf("state after refused tag clear = %+v, want destination project with original tag", failed)
	}
	writes := levelWrites(api.take(), true)
	if len(writes) != 2 || !strings.Contains(writes[0].body, `"id":"prj-dest"`) ||
		!strings.Contains(writes[1].body, `"tag-bindings":{"data":[]}`) {
		t.Fatalf("writes = %+v, want move followed by tag clear", writes)
	}

	api.mu.Lock()
	api.refuseTagClear = false
	api.mu.Unlock()
	finished, diags := levelSDKApply(t, r, meta, failed, cfg)
	if diags.HasError() || finished.ID != state.ID || finished.Attributes["project_id"] != "prj-dest" ||
		finished.Attributes["tags.environment"] != "" {
		t.Fatalf("retry = %+v, diagnostics %v, want destination project without the tag", finished, diags)
	}
	for _, req := range levelWrites(api.take(), true) {
		if strings.Contains(req.body, `"id":"prj-dest"`) {
			t.Errorf("retry repeated the project move: %+v", req)
		}
	}
	if diff, _, _ := levelSDKPlan(t, r, meta, finished, cfg); diff != nil {
		t.Errorf("plan after retry = %+v, want empty", diff.Attributes)
	}
}

// --- acceptance tests ---

func TestAccStackweaverWorkspace_projectMove(t *testing.T) {
	levelAccPreCheck(t)
	const (
		wsAddr = "stackweaver_workspace.test"
		dsAddr = "data.stackweaver_workspace.test"
	)
	org := testAccOrganization()
	wsName := testAccName("ws-move")
	prjAName := testAccName("prj-move-a")
	prjBName := testAccName("prj-move-b")

	config := func(target, mode, policy string, autoApply, ignorePolicyAndExpiry bool) string {
		expiry, lifecycle := 336, ""
		if ignorePolicyAndExpiry {
			expiry = 1
			lifecycle = `

  lifecycle {
    ignore_changes = [auto_apply_policy, plan_expiry_hours]
  }`
		}
		return fmt.Sprintf(`
resource "stackweaver_project" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_project" "b" {
  organization = %[1]q
  name         = %[3]q
}

resource "stackweaver_workspace" "test" {
  organization           = %[1]q
  name                   = %[4]q
  project_id             = stackweaver_project.%[5]s.id
  execution_mode         = %[6]q
  auto_apply             = %[7]t
  auto_apply_run_trigger = %[7]t
  auto_apply_policy      = %[8]q
  plan_expiry_hours      = %[9]d%[10]s
}

data "stackweaver_workspace" "test" {
  organization = stackweaver_workspace.test.organization
  name         = stackweaver_workspace.test.name
  depends_on   = [stackweaver_workspace.test]
}
`, org, prjAName, prjBName, wsName, target, mode, autoApply, policy, expiry, lifecycle)
	}

	var originalID, sourceProjectID string
	setPolicy := func(policy string) {
		testAccAPI(t, http.MethodPatch, "/workspaces/"+originalID, map[string]any{
			"data": map[string]any{
				"type": "workspaces", "attributes": map[string]any{"auto-apply-policy": policy},
			},
		})
	}
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config("a", "remote", "all-changes", true, false),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(wsAddr, "project_id", "stackweaver_project.a", "id"),
					tfresource.TestCheckResourceAttrPair(dsAddr, "project_id", "stackweaver_project.a", "id"),
					tfresource.TestCheckResourceAttr(wsAddr, "execution_mode", "remote"),
					tfresource.TestCheckResourceAttr(wsAddr, "auto_apply", "true"),
					func(s *terraform.State) error {
						id, err := testAccStateID(s, wsAddr)
						if err != nil {
							return err
						}
						originalID = id
						sourceProjectID, err = testAccStateID(s, "stackweaver_project.a")
						return err
					},
				),
			},
			{
				Config: config("b", "remote", "creates-and-updates", true, false),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(wsAddr, plancheck.ResourceActionUpdate),
						afterPlan(func() { setPolicy("creates-only") }),
					},
				},
				ExpectError: regexpWS("auto_apply_policy changed"),
			},
			{
				PreConfig: func() {
					doc := testAccAPI(t, http.MethodGet, "/workspaces/"+originalID, nil)
					project, policy := testAccRelationshipID(doc, "project"), testAccAttribute(doc, "auto-apply-policy")
					if project != sourceProjectID || policy != "creates-only" {
						t.Fatalf("server project and policy after stale apply = %s, %v, want %s, creates-only", project, policy, sourceProjectID)
					}
					setPolicy("all-changes")
				},
				Config: config("b", "local", "creates-only", false, false),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(wsAddr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(wsAddr, "project_id", "stackweaver_project.b", "id"),
					tfresource.TestCheckResourceAttrPair(dsAddr, "project_id", "stackweaver_project.b", "id"),
					tfresource.TestCheckResourceAttr(wsAddr, "execution_mode", "local"),
					tfresource.TestCheckResourceAttr(wsAddr, "auto_apply", "false"),
					tfresource.TestCheckResourceAttr(wsAddr, "auto_apply_policy", "creates-only"),
					func(s *terraform.State) error {
						id, err := testAccStateID(s, wsAddr)
						if err != nil {
							return err
						}
						if id != originalID {
							return fmt.Errorf("workspace ID changed from %s to %s; want in-place move", originalID, id)
						}
						return nil
					},
				),
			},
			{
				Config:           config("b", "local", "creates-only", false, false),
				ConfigPlanChecks: expectEmptyPlan(),
			},
			{
				Config: config("a", "local", "creates-only", true, false),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(wsAddr, plancheck.ResourceActionUpdate),
						afterPlan(func() { setPolicy("all-changes") }),
					},
				},
				ExpectError: regexpWS("did not confirm auto_apply_policy"),
			},
			{
				PreConfig: func() {
					doc := testAccAPI(t, http.MethodGet, "/workspaces/"+originalID, nil)
					autoApply, runTrigger := testAccAttribute(doc, "auto-apply"), testAccAttribute(doc, "auto-apply-run-trigger")
					if autoApply != false || runTrigger != false {
						t.Fatalf("server auto-apply flags after stale apply = %v, %v, want false, false", autoApply, runTrigger)
					}
					setPolicy("creates-only")
				},
				Config: config("b", "local", "all-changes", true, true),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(wsAddr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(wsAddr, "project_id", "stackweaver_project.b", "id"),
					tfresource.TestCheckResourceAttr(wsAddr, "auto_apply", "true"),
					tfresource.TestCheckResourceAttr(wsAddr, "auto_apply_run_trigger", "true"),
					tfresource.TestCheckResourceAttr(wsAddr, "auto_apply_policy", "creates-only"),
					tfresource.TestCheckResourceAttr(dsAddr, "auto_apply_policy", "creates-only"),
					tfresource.TestCheckResourceAttr(dsAddr, "plan_expiry_hours", "336"),
				),
			},
		},
	})
}

// TestAccStackweaverWorkspace_projectMoveWithInheritedPools uses two projects with different
// default pools. The workspace must select the destination pool's binding as it moves.
func TestAccStackweaverWorkspace_projectMoveWithInheritedPools(t *testing.T) {
	levelAccPreCheck(t)
	testAccRunnerPreCheck(t)
	sourcePool, destPool := testAccAgentPoolFixture(t), testAccAgentPoolFixture(t)
	org, name := testAccOrganization(), testAccName("ws-mv")
	const ws = "stackweaver_workspace.test"
	const effective = "data.stackweaver_effective_settings.test"

	// The test framework cannot read for_each instances from state, so each project has its own blocks.
	var projects strings.Builder
	for _, key := range []string{"source", "destination"} {
		fmt.Fprintf(&projects, `
resource "stackweaver_project" "%[1]s" {
  name = "%[2]s-%[3]s"
}

resource "stackweaver_project_settings" "%[1]s" {
  project_id             = stackweaver_project.%[1]s.id
  default_execution_mode = "agent"
  default_agent_pool_id  = local.pools.%[1]s
}

resource "stackweaver_identity_binding" "%[1]s" {
  agent_pool_id   = local.pools.%[1]s
  name            = "%[2]s-%[3]s"
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-move"
  reference       = true
}
`, key, name, key[:4])
	}

	config := func(target, policy, settings string, autoApply bool) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

locals {
  pools = {
    source      = %[2]q
    destination = %[3]q
  }
}

%[9]s
resource "stackweaver_workspace" "test" {
  name                   = %[4]q
  organization           = %[1]q
  project_id             = stackweaver_project.%[5]s.id
  identity_binding_id    = stackweaver_identity_binding.%[5]s.id
  auto_apply             = %[8]t
  auto_apply_run_trigger = %[8]t
  auto_apply_policy      = %[6]q
  ignore_additional_tags = true
  %[7]s
  depends_on             = [stackweaver_project_settings.source, stackweaver_project_settings.destination]
}

data "stackweaver_effective_settings" "test" {
  object = "workspace"
  id     = stackweaver_workspace.test.id
}
`, org, sourcePool, destPool, name, target, policy, settings, autoApply, projects.String())
	}
	checkPlacement := func(target, pool string) tfresource.TestCheckFunc {
		return tfresource.ComposeAggregateTestCheckFunc(
			tfresource.TestCheckResourceAttrPair(ws, "project_id", "stackweaver_project."+target, "id"),
			tfresource.TestCheckResourceAttrPair(effective, "settings.identity_binding_id.value",
				"stackweaver_identity_binding."+target, "id"),
			tfresource.TestCheckResourceAttr(effective, "settings.agent_pool_id.value", pool),
			tfresource.TestCheckResourceAttr(effective, "settings.agent_pool_id.level", "project"),
		)
	}
	inPlace := tfresource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(ws, plancheck.ResourceActionUpdate)},
	}
	const tag = `tags = { environment = "test" }`
	var workspaceID string
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{Config: config("source", "all-changes", "", true), Check: checkPlacement("source", sourcePool)},
			{
				Config:           config("destination", "creates-only", "", false),
				ConfigPlanChecks: inPlace,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					checkPlacement("destination", destPool),
					tfresource.TestCheckResourceAttr(ws, "auto_apply", "false"),
					tfresource.TestCheckResourceAttr(ws, "auto_apply_run_trigger", "false"),
					tfresource.TestCheckResourceAttr(ws, "auto_apply_policy", "creates-only"),
					func(s *terraform.State) error {
						var err error
						workspaceID, err = testAccStateID(s, ws)
						return err
					},
				),
			},
			{
				PreConfig: func() {
					bindings, err := testAccConfiguredClient.Client.Workspaces.AddTagBindings(ctx, workspaceID, tfe.WorkspaceAddTagBindingsOptions{
						TagBindings: []*tfe.TagBinding{{Key: "outside", Value: "test"}},
					})
					if err != nil {
						t.Fatal(err)
					}
					if len(bindings) != 1 || bindings[0].Key != "outside" {
						t.Fatalf("tag bindings = %+v, want the outside tag", bindings)
					}
				},
				Config:           config("destination", "creates-only", tag, false),
				ConfigPlanChecks: inPlace,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(ws, "tags.environment", "test"),
					tfresource.TestCheckNoResourceAttr(ws, "effective_tags.outside"),
				),
			},
			{Config: config("destination", "creates-only", tag, false), ConfigPlanChecks: expectEmptyPlan()},
			{
				Config: config("source", "creates-only", tag+`
  execution_mode = "agent"
  agent_pool_id  = local.pools.destination

  lifecycle {
    ignore_changes = [identity_binding_id]
  }`, false),
				ConfigPlanChecks: inPlace,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(ws, "project_id", "stackweaver_project.source", "id"),
					tfresource.TestCheckResourceAttrPair(ws, "identity_binding_id", "stackweaver_identity_binding.destination", "id"),
					tfresource.TestCheckResourceAttrPair(effective, "settings.identity_binding_id.value", "stackweaver_identity_binding.destination", "id"),
					tfresource.TestCheckResourceAttr(effective, "settings.agent_pool_id.value", destPool),
				),
			},
		},
	})
}
