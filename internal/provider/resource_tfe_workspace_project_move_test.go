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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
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

	refuseMoveStatus int
	refuseMoveErrors []map[string]any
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

	case r.Method == http.MethodPatch && r.URL.Path == wsByID && goTFE:
		targetProject := ""
		if in.Data.Relationships.Project != nil && in.Data.Relationships.Project.Data != nil {
			targetProject = in.Data.Relationships.Project.Data.ID
		}
		if targetProject != "" && targetProject != a.projectID && a.refuseMoveStatus != 0 {
			write(a.refuseMoveStatus, map[string]any{"errors": a.refuseMoveErrors})
			return
		}
		if targetProject != "" {
			a.projectID = targetProject
		}
		if tags := in.Data.Relationships.TagBindings; tags != nil && tags.Data != nil && len(tags.Data) == 0 {
			a.tagBound = false
		}
		levelMerge(a.tfeAttrs, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.doc()})

	default:
		write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "Not Found"}}})
	}
}

func startWorkspaceProjectMoveAPI(t *testing.T, api *workspaceProjectMoveAPI) ConfiguredClient {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := stackweaver.NewClient(stackweaver.Config{
		BaseURL:    srv.URL,
		Token:      "t",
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

	config := func(target string) string {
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
  organization = %[1]q
  name         = %[4]q
  project_id   = stackweaver_project.%[5]s.id
}

data "stackweaver_workspace" "test" {
  organization = stackweaver_workspace.test.organization
  name         = stackweaver_workspace.test.name
  depends_on   = [stackweaver_workspace.test]
}
`, org, prjAName, prjBName, wsName, target)
	}

	var originalID string
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config("a"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(wsAddr, "project_id", "stackweaver_project.a", "id"),
					tfresource.TestCheckResourceAttrPair(dsAddr, "project_id", "stackweaver_project.a", "id"),
					func(s *terraform.State) error {
						id, err := testAccStateID(s, wsAddr)
						if err != nil {
							return err
						}
						originalID = id
						return nil
					},
				),
			},
			{
				Config: config("b"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(wsAddr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(wsAddr, "project_id", "stackweaver_project.b", "id"),
					tfresource.TestCheckResourceAttrPair(dsAddr, "project_id", "stackweaver_project.b", "id"),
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
				Config:           config("b"),
				ConfigPlanChecks: expectEmptyPlan(),
			},
		},
	})
}
