// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

const (
	prepTestWorkspace = "ws-8f3c2a1b9d4e5f60"
	prepTestImage     = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
)

// prepTestAPI fakes GET and PATCH /api/v2/workspaces/:id/preparation with the rules of the real
// handler: an absent attribute stays, a null or empty run image clears it, an empty tool clears
// every setting, and the custom tool is refused without a command and a run image.
type prepTestAPI struct {
	mu       sync.Mutex
	tool     string
	dir      string
	command  string
	image    string
	resolved string
	requests []map[string]any
}

func (a *prepTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	if r.URL.Path != "/api/v2/workspaces/"+prepTestWorkspace+"/preparation" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errors":[{"status":"404","title":"Not Found","detail":"Workspace not found"}]}`)
		return
	}
	if r.Method == http.MethodPatch && !a.patch(w, raw) {
		return
	}
	w.WriteHeader(http.StatusOK)
	resolved := ""
	if a.tool != "" {
		resolved = a.resolved
	}
	b, _ := json.Marshal(map[string]any{"data": map[string]any{
		"id": prepTestWorkspace, "type": "workspace-preparation",
		"attributes": map[string]any{
			"tool": a.tool, "directory": a.dir, "command": a.command, "run-image-id": a.image,
			"resolved-command": resolved, "resolved-image": "", "language": "",
		},
	}})
	_, _ = w.Write(b)
}

// patch applies a PATCH body and reports false after it answered a refusal.
func (a *prepTestAPI) patch(w http.ResponseWriter, raw []byte) bool {
	var doc struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &doc)
	a.requests = append(a.requests, doc.Data.Attributes)
	at := doc.Data.Attributes
	if v, ok := at["tool"].(string); ok {
		a.tool = v
	}
	if v, ok := at["directory"].(string); ok {
		a.dir = strings.TrimPrefix(v, "/")
	}
	if v, ok := at["command"].(string); ok {
		a.command = strings.TrimSpace(v)
	}
	if v, present := at["run-image-id"]; present {
		a.image, _ = v.(string)
	}
	if a.tool == "" {
		a.dir, a.command, a.image = "", "", ""
	}
	if a.tool == "custom" && (a.command == "" || a.image == "") {
		a.tool, a.dir, a.command, a.image = "", "", "", ""
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"the tool custom needs a command and an image of your own"}]}`)
		return false
	}
	return true
}

type prepTestHarness struct {
	t   *testing.T
	api *prepTestAPI
	r   *resourceStackweaverWorkspacePreparation
	s   schema.Schema
}

func newPrepTestHarness(t *testing.T) *prepTestHarness {
	t.Helper()
	api := &prepTestAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, ok := NewWorkspacePreparationResource().(*resourceStackweaverWorkspacePreparation)
	if !ok {
		t.Fatal("NewWorkspacePreparationResource does not return *resourceStackweaverWorkspacePreparation")
	}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
	return &prepTestHarness{t: t, api: api, r: r, s: resourceSchema(t, r)}
}

func (h *prepTestHarness) raw(m modelStackweaverWorkspacePreparation) tftypes.Value {
	h.t.Helper()
	st := tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)}
	if d := st.Set(context.Background(), &m); d.HasError() {
		h.t.Fatalf("encoding test model: %v", d)
	}
	return st.Raw
}

func (h *prepTestHarness) model(raw tftypes.Value) modelStackweaverWorkspacePreparation {
	h.t.Helper()
	var m modelStackweaverWorkspacePreparation
	if d := (tfsdk.State{Schema: h.s, Raw: raw}).Get(context.Background(), &m); d.HasError() {
		h.t.Fatalf("decoding test model: %v", d)
	}
	return m
}

// config is what a configuration plans to, with the defaults applied and the computed values unknown.
func prepPlan(tool, dir, command string, image types.String) modelStackweaverWorkspacePreparation {
	return modelStackweaverWorkspacePreparation{
		ID: types.StringUnknown(), WorkspaceID: types.StringValue(prepTestWorkspace),
		Tool: types.StringValue(tool), Directory: types.StringValue(dir), Command: types.StringValue(command), RunImageID: image,
		ResolvedCommand: types.StringUnknown(), ResolvedImage: types.StringUnknown(), Language: types.StringUnknown(),
	}
}

func (h *prepTestHarness) create(plan modelStackweaverWorkspacePreparation) (modelStackweaverWorkspacePreparation, diag.Diagnostics) {
	h.t.Helper()
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)}}
	h.r.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan{Schema: h.s, Raw: h.raw(plan)}}, resp)
	if resp.Diagnostics.HasError() {
		return modelStackweaverWorkspacePreparation{}, resp.Diagnostics
	}
	return h.model(resp.State.Raw), resp.Diagnostics
}

func (h *prepTestHarness) update(plan, state modelStackweaverWorkspacePreparation) (modelStackweaverWorkspacePreparation, diag.Diagnostics) {
	h.t.Helper()
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Update(context.Background(), resource.UpdateRequest{
		Plan: tfsdk.Plan{Schema: h.s, Raw: h.raw(plan)}, State: tfsdk.State{Schema: h.s, Raw: h.raw(state)},
	}, resp)
	if resp.Diagnostics.HasError() {
		return modelStackweaverWorkspacePreparation{}, resp.Diagnostics
	}
	return h.model(resp.State.Raw), resp.Diagnostics
}

func (h *prepTestHarness) read(state modelStackweaverWorkspacePreparation) (modelStackweaverWorkspacePreparation, bool, diag.Diagnostics) {
	h.t.Helper()
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}, resp)
	if resp.Diagnostics.HasError() {
		return state, false, resp.Diagnostics
	}
	if resp.State.Raw.IsNull() {
		return modelStackweaverWorkspacePreparation{}, true, nil
	}
	return h.model(resp.State.Raw), false, nil
}

func (h *prepTestHarness) validateConfig(tool, command, image types.String) diag.Diagnostics {
	h.t.Helper()
	cfg := modelStackweaverWorkspacePreparation{
		ID: types.StringNull(), WorkspaceID: types.StringValue(prepTestWorkspace), Tool: tool,
		Directory: types.StringNull(), Command: command, RunImageID: image,
		ResolvedCommand: types.StringNull(), ResolvedImage: types.StringNull(), Language: types.StringNull(),
	}
	resp := &resource.ValidateConfigResponse{}
	h.r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: h.s, Raw: h.raw(cfg)}}, resp)
	return resp.Diagnostics
}

func TestWorkspacePreparationRegistration(t *testing.T) {
	resources := frameworkResourceTypeNames(t)
	if !resources["stackweaver_workspace_preparation"] {
		t.Error("stackweaver_workspace_preparation is not registered")
	}
	if resources["tfe_workspace_preparation"] {
		t.Error("stackweaver_workspace_preparation must not have a tfe_ alias")
	}
}

func TestWorkspacePreparationSchema(t *testing.T) {
	s := resourceSchema(t, NewWorkspacePreparationResource())
	checkMarkers(t, s, map[string]marker{
		"id":               markComputed,
		"workspace_id":     markRequired,
		"tool":             markRequired,
		"directory":        markOptionalComputed,
		"command":          markOptionalComputed,
		"run_image_id":     {optional: true},
		"resolved_command": markComputed,
		"resolved_image":   markComputed,
		"language":         markComputed,
	})
	if !stringRequiresReplace(t, s, "workspace_id") {
		t.Error("changing workspace_id must require replacement")
	}
	// What the last preparation ran changes without a change of configuration, so a plan must not
	// carry the old value forward.
	for _, name := range []string{"resolved_command", "resolved_image", "language"} {
		if a, ok := s.Attributes[name].(schema.StringAttribute); !ok || len(a.PlanModifiers) != 0 {
			t.Errorf("%s must have no plan modifier, in particular no UseStateForUnknown", name)
		}
	}
	for _, name := range []string{"directory", "command"} {
		if a, ok := s.Attributes[name].(schema.StringAttribute); !ok || a.Default == nil {
			t.Errorf("%s must default to the empty string", name)
		}
	}
}

func TestWorkspacePreparationAttributeValidation(t *testing.T) {
	s := resourceSchema(t, NewWorkspacePreparationResource())
	for dir, ok := range map[string]bool{
		"": true, "infra": true, "infra/app": true, "a/b/c": true, "dir.with.dots": true, "..hidden": true,
		"/infra": false, "./infra": false, "infra/": false, ".": false, "..": false, "../x": false,
		"a/../b": false, "a/..": false, "a//b": false, "a/./b": false, " infra": false, "infra ": false,
	} {
		d := validateString(t, s, "directory", types.StringValue(dir))
		if d.HasError() == ok {
			t.Errorf("directory %q: refused=%t, want refused=%t (%v)", dir, d.HasError(), !ok, d)
		}
	}
	for command, ok := range map[string]bool{"": true, "make synth": true, "npx cdktn synth": true, " make": false, "make ": false, "make\n": false} {
		if d := validateString(t, s, "command", types.StringValue(command)); d.HasError() == ok {
			t.Errorf("command %q: refused=%t, want refused=%t", command, d.HasError(), !ok)
		}
	}
	for tool, ok := range map[string]bool{"cdk-terrain": true, "custom": true, "": false} {
		if d := validateString(t, s, "tool", types.StringValue(tool)); d.HasError() == ok {
			t.Errorf("tool %q: refused=%t, want refused=%t", tool, d.HasError(), !ok)
		}
	}
	if d := validateString(t, s, "run_image_id", types.StringValue("not-a-uuid")); !d.HasError() {
		t.Error("a run_image_id that is no UUID was accepted")
	}
	if d := validateString(t, s, "run_image_id", types.StringValue(prepTestImage)); d.HasError() {
		t.Errorf("canonical run_image_id refused: %v", d)
	}
}

func TestWorkspacePreparationValidateConfig(t *testing.T) {
	h := newPrepTestHarness(t)
	str := types.StringValue
	cases := map[string]struct {
		tool, command, image types.String
		wantErrors           int
	}{
		"cdk-terrain alone":           {str("cdk-terrain"), types.StringNull(), types.StringNull(), 0},
		"custom with both":            {str("custom"), str("make synth"), str(prepTestImage), 0},
		"custom without a command":    {str("custom"), types.StringNull(), str(prepTestImage), 1},
		"custom with a blank command": {str("custom"), str("   "), str(prepTestImage), 1},
		"custom without an image":     {str("custom"), str("make synth"), types.StringNull(), 1},
		"custom without either":       {str("custom"), types.StringNull(), types.StringNull(), 2},
		"custom with unknown values":  {str("custom"), types.StringUnknown(), types.StringUnknown(), 0},
		"unknown tool":                {types.StringUnknown(), types.StringNull(), types.StringNull(), 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := h.validateConfig(tc.tool, tc.command, tc.image)
			if d.ErrorsCount() != tc.wantErrors {
				t.Fatalf("errors = %d, want %d: %v", d.ErrorsCount(), tc.wantErrors, d)
			}
		})
	}
}

func TestWorkspacePreparationLifecycle(t *testing.T) {
	h := newPrepTestHarness(t)
	h.api.resolved = "npx cdktn synth"

	// Create sends every argument, a missing run image as null.
	state, d := h.create(prepPlan("cdk-terrain", "infra", "", types.StringNull()))
	if d.HasError() {
		t.Fatalf("create: %v", d)
	}
	if state.ID.ValueString() != prepTestWorkspace || state.WorkspaceID.ValueString() != prepTestWorkspace ||
		state.Tool.ValueString() != "cdk-terrain" || state.Directory.ValueString() != "infra" ||
		!state.RunImageID.IsNull() || state.ResolvedCommand.ValueString() != "npx cdktn synth" {
		t.Fatalf("created state = %+v", state)
	}
	sent := h.api.requests[0]
	if len(sent) != 4 || sent["tool"] != "cdk-terrain" || sent["directory"] != "infra" || sent["command"] != "" {
		t.Fatalf("create sent %v", sent)
	}
	if v, present := sent["run-image-id"]; !present || v != nil {
		t.Fatalf("create sent run-image-id %v (present %t), want null", v, present)
	}

	// A read is the same state.
	read, removed, d := h.read(state)
	if d.HasError() || removed || !h.raw(read).Equal(h.raw(state)) {
		t.Fatalf("read = %+v, removed=%t, err=%v", read, removed, d)
	}

	// Update to custom, with a command and a run image.
	plan := prepPlan("custom", "infra", "make synth", types.StringValue(prepTestImage))
	plan.ID = state.ID
	state, d = h.update(plan, read)
	if d.HasError() {
		t.Fatalf("update: %v", d)
	}
	if state.Tool.ValueString() != "custom" || state.Command.ValueString() != "make synth" || state.RunImageID.ValueString() != prepTestImage {
		t.Fatalf("updated state = %+v", state)
	}

	// Removing the run image from the configuration sends null.
	plan = prepPlan("cdk-terrain", "infra", "", types.StringNull())
	plan.ID = state.ID
	state, d = h.update(plan, state)
	if d.HasError() {
		t.Fatalf("update without the run image: %v", d)
	}
	last := h.api.requests[len(h.api.requests)-1]
	if v, present := last["run-image-id"]; !present || v != nil {
		t.Fatalf("update sent run-image-id %v (present %t), want null", v, present)
	}
	if !state.RunImageID.IsNull() || h.api.image != "" {
		t.Fatalf("run image still set: state %v, API %q", state.RunImageID, h.api.image)
	}

	// Delete sends an empty tool and nothing else.
	resp := &resource.DeleteResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Delete(context.Background(), resource.DeleteRequest{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("delete: %v", resp.Diagnostics)
	}
	last = h.api.requests[len(h.api.requests)-1]
	if len(last) != 1 || last["tool"] != "" {
		t.Fatalf("delete sent %v, want only an empty tool", last)
	}
	if h.api.tool != "" {
		t.Fatalf("the workspace still has the tool %q", h.api.tool)
	}
}

// A workspace without a tool has nothing for the resource to manage, so a read takes it out of the
// state, which is how a tool removed outside Terraform shows up as a resource to create again.
func TestWorkspacePreparationReadWithoutToolRemovesResource(t *testing.T) {
	h := newPrepTestHarness(t)
	state, d := h.create(prepPlan("cdk-terrain", "", "", types.StringNull()))
	if d.HasError() {
		t.Fatalf("create: %v", d)
	}
	h.api.tool = ""
	if _, removed, d := h.read(state); d.HasError() || !removed {
		t.Fatalf("read of a workspace without a tool: removed=%t, err=%v", removed, d)
	}
}

// A workspace that is gone removes the resource too.
func TestWorkspacePreparationReadOfMissingWorkspaceRemovesResource(t *testing.T) {
	h := newPrepTestHarness(t)
	state, d := h.create(prepPlan("cdk-terrain", "", "", types.StringNull()))
	if d.HasError() {
		t.Fatalf("create: %v", d)
	}
	state.WorkspaceID, state.ID = types.StringValue("ws-gone"), types.StringValue("ws-gone")
	if _, removed, d := h.read(state); d.HasError() || !removed {
		t.Fatalf("read of a missing workspace: removed=%t, err=%v", removed, d)
	}
}

// A change made outside Terraform shows in the state after a read, so the next plan differs.
func TestWorkspacePreparationReadShowsDrift(t *testing.T) {
	h := newPrepTestHarness(t)
	state, d := h.create(prepPlan("cdk-terrain", "infra", "", types.StringNull()))
	if d.HasError() {
		t.Fatalf("create: %v", d)
	}
	h.api.dir, h.api.command, h.api.image = "other", "make synth", prepTestImage
	read, removed, d := h.read(state)
	if d.HasError() || removed {
		t.Fatalf("read: removed=%t, err=%v", removed, d)
	}
	if read.Directory.ValueString() != "other" || read.Command.ValueString() != "make synth" || read.RunImageID.ValueString() != prepTestImage {
		t.Fatalf("drift not read: %+v", read)
	}
}

// The reason of a refusal reaches the user.
func TestWorkspacePreparationRefusalShowsTheReason(t *testing.T) {
	h := newPrepTestHarness(t)
	_, d := h.create(prepPlan("custom", "", "", types.StringNull()))
	if !d.HasError() {
		t.Fatal("create of a custom tool without settings succeeded")
	}
	if got := d.Errors()[0].Detail(); !strings.Contains(got, "needs a command and an image of your own") {
		t.Fatalf("diagnostic detail = %q", got)
	}
}

func TestWorkspacePreparationImportByWorkspaceID(t *testing.T) {
	h := newPrepTestHarness(t)
	resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)}}
	h.r.ImportState(context.Background(), resource.ImportStateRequest{ID: prepTestWorkspace}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("import: %v", resp.Diagnostics)
	}
	var id, ws types.String
	resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root("id"), &id)...)
	resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root("workspace_id"), &ws)...)
	if id.ValueString() != prepTestWorkspace || ws.ValueString() != prepTestWorkspace {
		t.Fatalf("imported id=%q workspace_id=%q", id.ValueString(), ws.ValueString())
	}
	empty := &resource.ImportStateResponse{State: resp.State}
	h.r.ImportState(context.Background(), resource.ImportStateRequest{ID: ""}, empty)
	if !empty.Diagnostics.HasError() {
		t.Fatal("an empty import ID was accepted")
	}
}
