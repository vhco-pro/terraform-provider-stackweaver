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
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

const (
	vcsScopeTestConn1 = "6e7f8091-a2b3-4c4d-9e5f-000000000001"
	vcsScopeTestConn2 = "6e7f8091-a2b3-4c4d-9e5f-000000000002"
	vcsScopeTestProj1 = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
	vcsScopeTestProj2 = "1c6d8b3f-4a5e-4f2b-8d9c-8e7f6a5b4c3d"
	vcsScopeTestProj3 = "2d7e9c4a-5b6f-4a3c-9e0d-9f8a7b6c5d4e"
	vcsScopeTestGone  = "00000000-0000-0000-0000-000000000099"
)

type vcsScopeTestRecord struct {
	id                 string
	organizationScoped bool
	projectIDs         []string
}

type vcsScopeTestRequest struct {
	method string
	path   string
	body   map[string]any
}

// vcsScopeTestAPI fakes GET and PATCH /api/v2/vcs-connections/:id with optional error injection
// and older-API simulation (omitScope).
type vcsScopeTestAPI struct {
	mu           sync.Mutex
	connections  map[string]*vcsScopeTestRecord
	validProjs   map[string]bool
	requests     []vcsScopeTestRequest
	omitScope    bool
	replyStatus  int
	replyBody    string
	inUseProject string
	inUseName    string
}

func newVCSScopeTestAPI() *vcsScopeTestAPI {
	return &vcsScopeTestAPI{
		connections: map[string]*vcsScopeTestRecord{
			vcsScopeTestConn1: {id: vcsScopeTestConn1, organizationScoped: true},
			vcsScopeTestConn2: {id: vcsScopeTestConn2, organizationScoped: true},
		},
		validProjs: map[string]bool{
			vcsScopeTestProj1: true,
			vcsScopeTestProj2: true,
			vcsScopeTestProj3: true,
		},
	}
}

func (a *vcsScopeTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, vcsScopeTestRequest{method: r.Method, path: r.URL.Path, body: body})
	w.Header().Set("Content-Type", "application/vnd.api+json")

	if a.replyStatus != 0 {
		w.WriteHeader(a.replyStatus)
		_, _ = io.WriteString(w, a.replyBody)
		return
	}

	id, ok := strings.CutPrefix(r.URL.Path, "/api/v2/vcs-connections/")
	if !ok || id == "" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errors":[{"status":"404","title":"Not Found","detail":"VCS connection not found"}]}`)
		return
	}
	conn := a.connections[id]
	if conn == nil {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errors":[{"status":"404","title":"Not Found","detail":"VCS connection not found"}]}`)
		return
	}

	switch r.Method {
	case http.MethodGet:
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, a.doc(conn))
	case http.MethodPatch:
		data, _ := body["data"].(map[string]any)
		nextOrgScoped := conn.organizationScoped
		nextProjects := slices.Clone(conn.projectIDs)

		if attrs, ok := data["attributes"].(map[string]any); ok {
			if v, ok := attrs["organization-scoped"].(bool); ok {
				nextOrgScoped = v
			}
		}
		if rels, ok := data["relationships"].(map[string]any); ok {
			if ap, ok := rels["allowed-projects"].(map[string]any); ok {
				ids := gitCredTestRefs(ap)
				for _, pid := range ids {
					if !a.validProjs[pid] {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = io.WriteString(w, fmt.Sprintf(`{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"project %s does not exist in this organization"}]}`, pid))
						return
					}
				}
				nextProjects = ids
			}
		}
		if a.inUseProject != "" && !nextOrgScoped && !slices.Contains(nextProjects, a.inUseProject) {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, fmt.Sprintf(`{"errors":[{"status":"409","title":"Conflict","detail":"cannot narrow VCS connection: 1 workspace outside the proposed projects still uses it"}],"meta":{"counts":{"workspaces":1},"users":[{"id":"ws-1","kind":"workspace","name":%q,"project":{"id":%q,"name":"other"}}]}}`, a.inUseName, a.inUseProject))
			return
		}
		conn.organizationScoped = nextOrgScoped
		conn.projectIDs = nextProjects
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, a.doc(conn))
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		_, _ = io.WriteString(w, `{"errors":[{"status":"405","title":"Method Not Allowed"}]}`)
	}
}

func (a *vcsScopeTestAPI) doc(c *vcsScopeTestRecord) string {
	if a.omitScope {
		return fmt.Sprintf(`{"data":{"id":%q,"type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme"}}}`, c.id)
	}
	refs := make([]string, 0, len(c.projectIDs))
	for _, pid := range c.projectIDs {
		refs = append(refs, fmt.Sprintf(`{"id":%q,"type":"projects"}`, pid))
	}
	return fmt.Sprintf(
		`{"data":{"id":%q,"type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","organization-scoped":%t},"relationships":{"allowed-projects":{"data":[%s],"meta":{"total":%d}}}}}`,
		c.id, c.organizationScoped, strings.Join(refs, ","), len(refs),
	)
}

func (a *vcsScopeTestAPI) writes() []vcsScopeTestRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []vcsScopeTestRequest
	for _, r := range a.requests {
		if r.method != http.MethodGet {
			out = append(out, r)
		}
	}
	a.requests = nil
	return out
}

type vcsScopeTestHarness struct {
	t   *testing.T
	api *vcsScopeTestAPI
	r   *resourceStackweaverVCSConnectionScope
	s   schema.Schema
}

func newVCSScopeTestHarness(t *testing.T) *vcsScopeTestHarness {
	t.Helper()
	api := newVCSScopeTestAPI()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, ok := NewVCSConnectionScopeResource().(*resourceStackweaverVCSConnectionScope)
	if !ok {
		t.Fatal("NewVCSConnectionScopeResource does not return *resourceStackweaverVCSConnectionScope")
	}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
	return &vcsScopeTestHarness{t: t, api: api, r: r, s: resourceSchema(t, r)}
}

func (h *vcsScopeTestHarness) raw(m modelStackweaverVCSConnectionScope) tftypes.Value {
	h.t.Helper()
	st := tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)}
	if d := st.Set(context.Background(), &m); d.HasError() {
		h.t.Fatalf("encoding test model: %v", d)
	}
	return st.Raw
}

func (h *vcsScopeTestHarness) null() tftypes.Value {
	return tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)
}

func (h *vcsScopeTestHarness) model(raw tftypes.Value) modelStackweaverVCSConnectionScope {
	h.t.Helper()
	var m modelStackweaverVCSConnectionScope
	if d := (tfsdk.State{Schema: h.s, Raw: raw}).Get(context.Background(), &m); d.HasError() {
		h.t.Fatalf("decoding test model: %v", d)
	}
	return m
}

func (h *vcsScopeTestHarness) plan(cfg modelStackweaverVCSConnectionScope, prior *modelStackweaverVCSConnectionScope) modelStackweaverVCSConnectionScope {
	p := cfg
	p.ID = types.StringUnknown()
	if prior != nil {
		p.ID = prior.ID
	}
	if p.OrganizationScoped.IsNull() {
		if prior != nil {
			p.OrganizationScoped = prior.OrganizationScoped
		} else {
			p.OrganizationScoped = types.BoolUnknown()
		}
	}
	if p.ProjectIDs.IsNull() {
		if prior != nil {
			p.ProjectIDs = prior.ProjectIDs
		} else {
			p.ProjectIDs = types.SetUnknown(types.StringType)
		}
	}
	return p
}

func (h *vcsScopeTestHarness) create(cfg modelStackweaverVCSConnectionScope) (modelStackweaverVCSConnectionScope, diag.Diagnostics) {
	h.t.Helper()
	plan := h.plan(cfg, nil)
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: h.s, Raw: h.null()}}
	h.r.Create(context.Background(), resource.CreateRequest{
		Config: tfsdk.Config{Schema: h.s, Raw: h.raw(cfg)},
		Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(plan)},
	}, resp)
	if resp.Diagnostics.HasError() {
		return modelStackweaverVCSConnectionScope{}, resp.Diagnostics
	}
	return h.model(resp.State.Raw), resp.Diagnostics
}

func (h *vcsScopeTestHarness) read(state modelStackweaverVCSConnectionScope) (modelStackweaverVCSConnectionScope, bool, diag.Diagnostics) {
	h.t.Helper()
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}, resp)
	if resp.Diagnostics.HasError() {
		return state, false, resp.Diagnostics
	}
	if resp.State.Raw.IsNull() {
		return modelStackweaverVCSConnectionScope{}, true, nil
	}
	return h.model(resp.State.Raw), false, nil
}

func (h *vcsScopeTestHarness) update(cfg, state modelStackweaverVCSConnectionScope) (modelStackweaverVCSConnectionScope, diag.Diagnostics) {
	h.t.Helper()
	plan := h.plan(cfg, &state)
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Update(context.Background(), resource.UpdateRequest{
		Config: tfsdk.Config{Schema: h.s, Raw: h.raw(cfg)},
		Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(plan)},
		State:  tfsdk.State{Schema: h.s, Raw: h.raw(state)},
	}, resp)
	if resp.Diagnostics.HasError() {
		return modelStackweaverVCSConnectionScope{}, resp.Diagnostics
	}
	return h.model(resp.State.Raw), resp.Diagnostics
}

func (h *vcsScopeTestHarness) delete(state modelStackweaverVCSConnectionScope) diag.Diagnostics {
	h.t.Helper()
	resp := &resource.DeleteResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Delete(context.Background(), resource.DeleteRequest{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}, resp)
	return resp.Diagnostics
}

func vcsScopeSet(ids ...string) types.Set {
	elems := make([]attr.Value, 0, len(ids))
	for _, id := range ids {
		elems = append(elems, types.StringValue(id))
	}
	return types.SetValueMust(types.StringType, elems)
}

func TestVCSConnectionScopeRegistration(t *testing.T) {
	resources := frameworkResourceTypeNames(t)
	if !resources["stackweaver_vcs_connection_scope"] {
		t.Error("stackweaver_vcs_connection_scope is not registered")
	}
	if resources["tfe_vcs_connection_scope"] {
		t.Error("stackweaver_vcs_connection_scope must not have a tfe_ alias")
	}
}

func TestVCSConnectionScopeResourceSchema(t *testing.T) {
	s := resourceSchema(t, NewVCSConnectionScopeResource())
	checkMarkers(t, s, map[string]marker{
		"id":                  markComputed,
		"vcs_connection_id":   markRequired,
		"organization_scoped": markOptionalComputed,
		"project_ids":         markOptionalComputed,
	})
	if orgAttr, ok := s.Attributes["organization_scoped"].(schema.BoolAttribute); !ok || orgAttr.Default != nil {
		t.Error("organization_scoped must not have a static Default; omitted values come from the server")
	}
	if !stringRequiresReplace(t, s, "vcs_connection_id") {
		t.Error("changing vcs_connection_id must require replacement")
	}
	if d := validateString(t, s, "vcs_connection_id", types.StringValue("not-a-uuid")); !d.HasError() {
		t.Error("non-UUID vcs_connection_id was accepted")
	}
	if d := validateString(t, s, "vcs_connection_id", types.StringValue(strings.ToUpper(vcsScopeTestConn1))); !d.HasError() {
		t.Error("uppercase UUID vcs_connection_id was accepted")
	}
	if d := validateString(t, s, "vcs_connection_id", types.StringValue(vcsScopeTestConn1)); d.HasError() {
		t.Errorf("canonical UUID vcs_connection_id refused: %v", d)
	}

	// Null elements inside project_ids must be rejected at validation time.
	projAttr, ok := s.Attributes["project_ids"].(schema.SetAttribute)
	if !ok {
		t.Fatal("project_ids is not a SetAttribute")
	}
	nullElemSet := types.SetValueMust(types.StringType, []attr.Value{types.StringNull()})
	var nullElemDiags diag.Diagnostics
	for _, v := range projAttr.Validators {
		var vResp validator.SetResponse
		v.ValidateSet(context.Background(), validator.SetRequest{
			Path:        path.Root("project_ids"),
			ConfigValue: nullElemSet,
		}, &vResp)
		nullElemDiags.Append(vResp.Diagnostics...)
	}
	if !nullElemDiags.HasError() {
		t.Error("null element inside project_ids was accepted by schema validators")
	}
}

func TestVCSConnectionScopeLifecycle(t *testing.T) {
	h := newVCSScopeTestHarness(t)

	// Create limited to two projects.
	cfg := modelStackweaverVCSConnectionScope{
		ID:                 types.StringNull(),
		VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
		OrganizationScoped: types.BoolValue(false),
		ProjectIDs:         vcsScopeSet(vcsScopeTestProj1, vcsScopeTestProj2),
	}
	state, d := h.create(cfg)
	if d.HasError() {
		t.Fatalf("create: %v", d)
	}
	if state.ID.ValueString() != vcsScopeTestConn1 || state.VCSConnectionID.ValueString() != vcsScopeTestConn1 ||
		state.OrganizationScoped.ValueBool() || !state.ProjectIDs.Equal(cfg.ProjectIDs) {
		t.Fatalf("created state = %+v", state)
	}
	if w := h.api.writes(); len(w) != 1 || w[0].method != http.MethodPatch || w[0].path != "/api/v2/vcs-connections/"+vcsScopeTestConn1 {
		t.Fatalf("create writes = %+v", w)
	}

	// Read is a no-op.
	read, removed, d := h.read(state)
	if d.HasError() || removed || !h.raw(read).Equal(h.raw(state)) {
		t.Fatalf("read after create = %+v, removed=%t, err=%v", read, removed, d)
	}

	// Update projects.
	next := cfg
	next.ProjectIDs = vcsScopeSet(vcsScopeTestProj2, vcsScopeTestProj3)
	state, d = h.update(next, read)
	if d.HasError() {
		t.Fatalf("update projects: %v", d)
	}
	if !state.ProjectIDs.Equal(next.ProjectIDs) {
		t.Fatalf("updated projects = %v, want %v", state.ProjectIDs, next.ProjectIDs)
	}
	if w := h.api.writes(); len(w) != 1 || w[0].method != http.MethodPatch {
		t.Fatalf("update writes = %+v", w)
	}

	// No-op update writes nothing.
	again, d := h.update(next, state)
	if d.HasError() {
		t.Fatalf("no-op update: %v", d)
	}
	if w := h.api.writes(); len(w) != 0 {
		t.Errorf("no-op update sent %+v", w)
	}
	if !h.raw(again).Equal(h.raw(state)) {
		t.Errorf("no-op update changed state: %+v", again)
	}

	// Switch to organization_scoped = true while omitting project_ids: preserves existing projects
	// and omits relationships from PATCH.
	widen := modelStackweaverVCSConnectionScope{
		ID:                 types.StringNull(),
		VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
		OrganizationScoped: types.BoolValue(true),
		ProjectIDs:         types.SetNull(types.StringType),
	}
	state, d = h.update(widen, state)
	if d.HasError() {
		t.Fatalf("widen update: %v", d)
	}
	if !state.OrganizationScoped.ValueBool() || !state.ProjectIDs.Equal(vcsScopeSet(vcsScopeTestProj2, vcsScopeTestProj3)) {
		t.Fatalf("widened state = %+v, want organization_scoped=true and preserved [p2, p3]", state)
	}
	if w := h.api.writes(); len(w) != 1 || w[0].method != http.MethodPatch {
		t.Fatalf("widen writes = %+v, want one PATCH", w)
	} else {
		data, _ := w[0].body["data"].(map[string]any)
		if _, hasRels := data["relationships"]; hasRels {
			t.Errorf("widen PATCH sent relationships when project_ids was omitted: %v", data)
		}
	}

	// Switch back to limited with explicit empty project_ids = [] clears allowed projects.
	emptyLimited := modelStackweaverVCSConnectionScope{
		ID:                 types.StringNull(),
		VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
		OrganizationScoped: types.BoolValue(false),
		ProjectIDs:         vcsScopeSet(),
	}
	state, d = h.update(emptyLimited, state)
	if d.HasError() {
		t.Fatalf("empty limited update: %v", d)
	}
	if state.OrganizationScoped.ValueBool() || state.ProjectIDs.IsNull() || len(state.ProjectIDs.Elements()) != 0 {
		t.Fatalf("empty limited state = %+v, want organization_scoped=false and empty set", state)
	}
	if len(h.api.connections[vcsScopeTestConn1].projectIDs) != 0 {
		t.Errorf("server projects after explicit empty clear = %v, want empty", h.api.connections[vcsScopeTestConn1].projectIDs)
	}
	h.api.writes()

	// Destroy sets organization-scoped back to true via PATCH and leaves the connection in place.
	if d := h.delete(state); d.HasError() {
		t.Fatalf("delete: %v", d)
	}
	w := h.api.writes()
	if len(w) != 1 || w[0].method != http.MethodPatch || w[0].path != "/api/v2/vcs-connections/"+vcsScopeTestConn1 {
		t.Fatalf("delete writes = %+v, want one PATCH", w)
	}
	data, _ := w[0].body["data"].(map[string]any)
	attrs, _ := data["attributes"].(map[string]any)
	if attrs["organization-scoped"] != true {
		t.Errorf("delete PATCH attributes = %v, want organization-scoped=true", attrs)
	}
	if _, hasRels := data["relationships"]; hasRels {
		t.Errorf("delete PATCH must not overwrite relationships: %v", data)
	}
	conn := h.api.connections[vcsScopeTestConn1]
	if conn == nil || !conn.organizationScoped {
		t.Fatalf("connection after destroy = %+v, want intact and organization_scoped=true", conn)
	}

	// Destroying when the connection is already gone succeeds cleanly.
	delete(h.api.connections, vcsScopeTestConn1)
	if d := h.delete(state); d.HasError() {
		t.Errorf("delete on missing connection returned error: %v", d)
	}
}

func TestVCSConnectionScopeDefaultsAndOmittedArguments(t *testing.T) {
	t.Run("adopting with only vcs_connection_id preserves existing scope without PATCH", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		h.api.connections[vcsScopeTestConn1] = &vcsScopeTestRecord{
			id:                 vcsScopeTestConn1,
			organizationScoped: false,
			projectIDs:         []string{vcsScopeTestProj1, vcsScopeTestProj2},
		}
		h.api.inUseProject = vcsScopeTestProj2
		h.api.inUseName = "prod-network"

		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolNull(),
			ProjectIDs:         types.SetNull(types.StringType),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create with omitted scope: %v", d)
		}
		if w := h.api.writes(); len(w) != 0 {
			t.Errorf("adopting with omitted fields sent writes %+v, want none", w)
		}
		if state.OrganizationScoped.ValueBool() || !state.ProjectIDs.Equal(vcsScopeSet(vcsScopeTestProj1, vcsScopeTestProj2)) {
			t.Fatalf("state = %+v, want preserved organization_scoped=false and [p1, p2]", state)
		}
	})

	t.Run("omitted organization_scoped preserves server flag and leaves attributes out of PATCH", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		h.api.connections[vcsScopeTestConn1].organizationScoped = true
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolNull(),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create: %v", d)
		}
		if !state.OrganizationScoped.ValueBool() || !state.ProjectIDs.Equal(cfg.ProjectIDs) {
			t.Fatalf("state = %+v, want preserved organization_scoped=true and [p1]", state)
		}
		w := h.api.writes()
		if len(w) != 1 || w[0].method != http.MethodPatch {
			t.Fatalf("writes = %+v, want one PATCH", w)
		}
		data, _ := w[0].body["data"].(map[string]any)
		if _, hasAttrs := data["attributes"]; hasAttrs {
			t.Errorf("PATCH included attributes when organization_scoped was omitted: %v", data)
		}
	})

	t.Run("organization_scoped true with omitted project_ids preserves pre-existing projects", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		h.api.connections[vcsScopeTestConn1].organizationScoped = false
		h.api.connections[vcsScopeTestConn1].projectIDs = []string{vcsScopeTestProj1}
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(true),
			ProjectIDs:         types.SetNull(types.StringType),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create: %v", d)
		}
		if !state.OrganizationScoped.ValueBool() || !state.ProjectIDs.Equal(vcsScopeSet(vcsScopeTestProj1)) {
			t.Fatalf("state = %+v, want organization_scoped=true and preserved [p1]", state)
		}
		w := h.api.writes()
		if len(w) != 1 || w[0].method != http.MethodPatch {
			t.Fatalf("writes = %+v, want one PATCH", w)
		}
		data, _ := w[0].body["data"].(map[string]any)
		if _, hasRels := data["relationships"]; hasRels {
			t.Errorf("PATCH included relationships when project_ids was omitted: %v", data)
		}
		if !slices.Equal(h.api.connections[vcsScopeTestConn1].projectIDs, []string{vcsScopeTestProj1}) {
			t.Errorf("server projects = %v, want preserved [p1]", h.api.connections[vcsScopeTestConn1].projectIDs)
		}
	})

	t.Run("explicit empty project_ids clears pre-existing projects without changing organization_scoped", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		h.api.connections[vcsScopeTestConn1].organizationScoped = true
		h.api.connections[vcsScopeTestConn1].projectIDs = []string{vcsScopeTestProj1}
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolNull(),
			ProjectIDs:         vcsScopeSet(),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create: %v", d)
		}
		if !state.OrganizationScoped.ValueBool() || state.ProjectIDs.IsNull() || len(state.ProjectIDs.Elements()) != 0 {
			t.Fatalf("state = %+v, want organization_scoped=true and empty project_ids", state)
		}
		if len(h.api.connections[vcsScopeTestConn1].projectIDs) != 0 {
			t.Errorf("server projects = %v, want cleared", h.api.connections[vcsScopeTestConn1].projectIDs)
		}
		w := h.api.writes()
		if len(w) != 1 || w[0].method != http.MethodPatch {
			t.Fatalf("writes = %+v, want one PATCH", w)
		}
		data, _ := w[0].body["data"].(map[string]any)
		if _, hasAttrs := data["attributes"]; hasAttrs {
			t.Errorf("PATCH included attributes when organization_scoped was omitted: %v", data)
		}
	})

	t.Run("update changing only one field omits the other from PATCH", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		h.api.connections[vcsScopeTestConn1] = &vcsScopeTestRecord{
			id:                 vcsScopeTestConn1,
			organizationScoped: false,
			projectIDs:         []string{vcsScopeTestProj1},
		}
		state := modelStackweaverVCSConnectionScope{
			ID:                 types.StringValue(vcsScopeTestConn1),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
		}
		// Change only project_ids while organization_scoped is omitted.
		onlyProjects := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolNull(),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1, vcsScopeTestProj2),
		}
		state, d := h.update(onlyProjects, state)
		if d.HasError() {
			t.Fatalf("update project_ids only: %v", d)
		}
		w := h.api.writes()
		if len(w) != 1 {
			t.Fatalf("writes = %+v, want 1", w)
		}
		data, _ := w[0].body["data"].(map[string]any)
		if _, hasAttrs := data["attributes"]; hasAttrs {
			t.Errorf("project-only update sent attributes: %v", data)
		}
		if state.OrganizationScoped.ValueBool() || !state.ProjectIDs.Equal(onlyProjects.ProjectIDs) {
			t.Fatalf("state after project-only update = %+v", state)
		}
	})
}

func TestVCSConnectionScopeOmittedProtocol(t *testing.T) {
	for name, tc := range map[string]struct {
		initialOrgScoped bool
		initialProjects  []string
		inUseProject     string
	}{
		"limited connection with in-use workspace": {
			initialOrgScoped: false,
			initialProjects:  []string{vcsScopeTestProj1, vcsScopeTestProj2},
			inUseProject:     vcsScopeTestProj2,
		},
		"organization-scoped connection with no projects": {
			initialOrgScoped: true,
			initialProjects:  nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			api := newVCSScopeTestAPI()
			api.connections[vcsScopeTestConn1] = &vcsScopeTestRecord{
				id:                 vcsScopeTestConn1,
				organizationScoped: tc.initialOrgScoped,
				projectIDs:         slices.Clone(tc.initialProjects),
			}
			api.inUseProject = tc.inUseProject
			api.inUseName = "prod-network"

			mux := http.NewServeMux()
			mux.HandleFunc("/.well-known/terraform.json", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"tfe.v2":"/api/v2/","tfe.v2.1":"/api/v2/","tfe.v2.2":"/api/v2/"}`)
			})
			mux.HandleFunc("/api/v2/ping", func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("TFP-API-Version", "2.5") })
			mux.Handle("/api/v2/", api)
			srv := httptest.NewTLSServer(mux)
			t.Cleanup(srv.Close)

			server := providerserver.NewProtocol6(NewFrameworkProvider())()
			schemas, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
			if err != nil || protocolError(schemas.Diagnostics) != "" {
				t.Fatalf("schema: %v %s", err, protocolError(schemas.Diagnostics))
			}
			resSchema := schemas.ResourceSchemas["stackweaver_vcs_connection_scope"]
			objType := resSchema.ValueType().(tftypes.Object)
			dynamic := func(typ tftypes.Type, v tftypes.Value) *tfprotov6.DynamicValue {
				d, err := tfprotov6.NewDynamicValue(typ, v)
				if err != nil {
					t.Fatal(err)
				}
				return &d
			}
			cfgType := schemas.Provider.ValueType()
			configured, err := server.ConfigureProvider(t.Context(), &tfprotov6.ConfigureProviderRequest{
				Config: dynamic(cfgType, tftypes.NewValue(cfgType, map[string]tftypes.Value{
					"hostname":        tftypes.NewValue(tftypes.String, strings.TrimPrefix(srv.URL, "https://")),
					"token":           tftypes.NewValue(tftypes.String, "t"),
					"organization":    tftypes.NewValue(tftypes.String, "demo"),
					"ssl_skip_verify": tftypes.NewValue(tftypes.Bool, true),
				})),
			})
			if err != nil || protocolError(configured.Diagnostics) != "" {
				t.Fatalf("configure: %v %s", err, protocolError(configured.Diagnostics))
			}

			// Plan create with only vcs_connection_id set.
			omittedConfig := map[string]tftypes.Value{
				"id":                  tftypes.NewValue(tftypes.String, nil),
				"vcs_connection_id":   tftypes.NewValue(tftypes.String, vcsScopeTestConn1),
				"organization_scoped": tftypes.NewValue(tftypes.Bool, nil),
				"project_ids":         tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, nil),
			}
			proposedCreate := map[string]tftypes.Value{
				"id":                  tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
				"vcs_connection_id":   omittedConfig["vcs_connection_id"],
				"organization_scoped": tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
				"project_ids":         tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, tftypes.UnknownValue),
			}
			createPlan, err := server.PlanResourceChange(t.Context(), &tfprotov6.PlanResourceChangeRequest{
				TypeName:         "stackweaver_vcs_connection_scope",
				Config:           dynamic(objType, tftypes.NewValue(objType, omittedConfig)),
				PriorState:       dynamic(objType, tftypes.NewValue(objType, nil)),
				ProposedNewState: dynamic(objType, tftypes.NewValue(objType, proposedCreate)),
			})
			if err != nil || protocolError(createPlan.Diagnostics) != "" {
				t.Fatalf("create plan: %v %s", err, protocolError(createPlan.Diagnostics))
			}

			// Apply create: must preserve server scope without sending PATCH.
			applied, err := server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
				TypeName:     "stackweaver_vcs_connection_scope",
				Config:       dynamic(objType, tftypes.NewValue(objType, omittedConfig)),
				PriorState:   dynamic(objType, tftypes.NewValue(objType, nil)),
				PlannedState: createPlan.PlannedState,
			})
			if err != nil || protocolError(applied.Diagnostics) != "" {
				t.Fatalf("create apply: %v %s", err, protocolError(applied.Diagnostics))
			}
			if w := api.writes(); len(w) != 0 {
				t.Errorf("adopt apply sent writes %+v, want none", w)
			}
			stateVal, err := applied.NewState.Unmarshal(objType)
			if err != nil {
				t.Fatal(err)
			}
			var stateMap map[string]tftypes.Value
			if err := stateVal.As(&stateMap); err != nil {
				t.Fatal(err)
			}
			if !stateMap["organization_scoped"].Equal(tftypes.NewValue(tftypes.Bool, tc.initialOrgScoped)) {
				t.Errorf("state organization_scoped = %v, want %t", stateMap["organization_scoped"], tc.initialOrgScoped)
			}

			// Follow-up plan with omitted config (ProposedNewState uses Unknown for omitted Optional+Computed,
			// as Terraform Core sends) must produce an empty plan.
			followUpProposed := map[string]tftypes.Value{
				"id":                  tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
				"vcs_connection_id":   omittedConfig["vcs_connection_id"],
				"organization_scoped": tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
				"project_ids":         tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, tftypes.UnknownValue),
			}
			followUpPlan, err := server.PlanResourceChange(t.Context(), &tfprotov6.PlanResourceChangeRequest{
				TypeName:         "stackweaver_vcs_connection_scope",
				Config:           dynamic(objType, tftypes.NewValue(objType, omittedConfig)),
				PriorState:       applied.NewState,
				ProposedNewState: dynamic(objType, tftypes.NewValue(objType, followUpProposed)),
			})
			if err != nil || protocolError(followUpPlan.Diagnostics) != "" {
				t.Fatalf("follow-up plan: %v %s", err, protocolError(followUpPlan.Diagnostics))
			}
			if len(followUpPlan.RequiresReplace) != 0 {
				t.Errorf("follow-up plan requires replace: %v", followUpPlan.RequiresReplace)
			}
			followUpVal, err := followUpPlan.PlannedState.Unmarshal(objType)
			if err != nil {
				t.Fatal(err)
			}
			if !followUpVal.Equal(stateVal) {
				t.Errorf("follow-up plan is not empty:\nplanned = %v\nprior   = %v", followUpVal, stateVal)
			}
		})
	}
}

func TestVCSConnectionScopeInvalidWriteValues(t *testing.T) {
	nullElemSet := types.SetValueMust(types.StringType, []attr.Value{types.StringValue(vcsScopeTestProj1), types.StringNull()})
	unknownElemSet := types.SetValueMust(types.StringType, []attr.Value{types.StringValue(vcsScopeTestProj1), types.StringUnknown()})

	hasAttrError := func(diags diag.Diagnostics, attrName string) bool {
		want := path.Root(attrName)
		for _, d := range diags {
			if d.Severity() != diag.SeverityError {
				continue
			}
			if ad, ok := d.(diag.DiagnosticWithPath); ok && ad.Path().Equal(want) {
				return true
			}
		}
		return false
	}

	for name, tc := range map[string]struct {
		cfg      modelStackweaverVCSConnectionScope
		plan     modelStackweaverVCSConnectionScope
		wantAttr string
		onUpdate bool
	}{
		"create with null element in project_ids": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: nullElemSet},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringUnknown(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: nullElemSet},
			wantAttr: "project_ids",
		},
		"update with null element in project_ids": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: nullElemSet},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringValue(vcsScopeTestConn1), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: nullElemSet},
			wantAttr: "project_ids",
			onUpdate: true,
		},
		"create with unknown element in project_ids": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: unknownElemSet},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringUnknown(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: unknownElemSet},
			wantAttr: "project_ids",
		},
		"update with unknown element in project_ids": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: unknownElemSet},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringValue(vcsScopeTestConn1), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: unknownElemSet},
			wantAttr: "project_ids",
			onUpdate: true,
		},
		"create with unknown configured project_ids": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: types.SetUnknown(types.StringType)},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringUnknown(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: types.SetUnknown(types.StringType)},
			wantAttr: "project_ids",
		},
		"update with unknown configured project_ids": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: types.SetUnknown(types.StringType)},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringValue(vcsScopeTestConn1), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolValue(false), ProjectIDs: types.SetUnknown(types.StringType)},
			wantAttr: "project_ids",
			onUpdate: true,
		},
		"create with unknown configured organization_scoped": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolUnknown(), ProjectIDs: vcsScopeSet(vcsScopeTestProj1)},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringUnknown(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolUnknown(), ProjectIDs: vcsScopeSet(vcsScopeTestProj1)},
			wantAttr: "organization_scoped",
		},
		"update with unknown configured organization_scoped": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolUnknown(), ProjectIDs: vcsScopeSet(vcsScopeTestProj1)},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringValue(vcsScopeTestConn1), VCSConnectionID: types.StringValue(vcsScopeTestConn1), OrganizationScoped: types.BoolUnknown(), ProjectIDs: vcsScopeSet(vcsScopeTestProj1)},
			wantAttr: "organization_scoped",
			onUpdate: true,
		},
		"create with unknown vcs_connection_id": {
			cfg:      modelStackweaverVCSConnectionScope{ID: types.StringNull(), VCSConnectionID: types.StringUnknown(), OrganizationScoped: types.BoolValue(false), ProjectIDs: vcsScopeSet(vcsScopeTestProj1)},
			plan:     modelStackweaverVCSConnectionScope{ID: types.StringUnknown(), VCSConnectionID: types.StringUnknown(), OrganizationScoped: types.BoolValue(false), ProjectIDs: vcsScopeSet(vcsScopeTestProj1)},
			wantAttr: "vcs_connection_id",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newVCSScopeTestHarness(t)
			h.api.connections[vcsScopeTestConn1].organizationScoped = false
			h.api.connections[vcsScopeTestConn1].projectIDs = []string{vcsScopeTestProj1, vcsScopeTestProj2}

			var diags diag.Diagnostics
			if tc.onUpdate {
				prior := modelStackweaverVCSConnectionScope{
					ID:                 types.StringValue(vcsScopeTestConn1),
					VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
					OrganizationScoped: types.BoolValue(false),
					ProjectIDs:         vcsScopeSet(vcsScopeTestProj1, vcsScopeTestProj2),
				}
				resp := &resource.UpdateResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(prior)}}
				h.r.Update(context.Background(), resource.UpdateRequest{
					Config: tfsdk.Config{Schema: h.s, Raw: h.raw(tc.cfg)},
					Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(tc.plan)},
					State:  tfsdk.State{Schema: h.s, Raw: h.raw(prior)},
				}, resp)
				diags = resp.Diagnostics
			} else {
				resp := &resource.CreateResponse{State: tfsdk.State{Schema: h.s, Raw: h.null()}}
				h.r.Create(context.Background(), resource.CreateRequest{
					Config: tfsdk.Config{Schema: h.s, Raw: h.raw(tc.cfg)},
					Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(tc.plan)},
				}, resp)
				diags = resp.Diagnostics
			}
			if !hasAttrError(diags, tc.wantAttr) {
				t.Errorf("diagnostics = %v, want attribute error on %q", diags, tc.wantAttr)
			}
			if w := h.api.writes(); len(w) != 0 {
				t.Errorf("invalid write sent %+v, want no PATCH", w)
			}
			if !slices.Equal(h.api.connections[vcsScopeTestConn1].projectIDs, []string{vcsScopeTestProj1, vcsScopeTestProj2}) {
				t.Errorf("server projects mutated to %v", h.api.connections[vcsScopeTestConn1].projectIDs)
			}
		})
	}
}

func TestVCSConnectionScopeImportAndPlanProtocol(t *testing.T) {
	api := newVCSScopeTestAPI()
	api.connections[vcsScopeTestConn1] = &vcsScopeTestRecord{
		id:                 vcsScopeTestConn1,
		organizationScoped: false,
		projectIDs:         []string{vcsScopeTestProj1},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/terraform.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tfe.v2":"/api/v2/","tfe.v2.1":"/api/v2/","tfe.v2.2":"/api/v2/"}`)
	})
	mux.HandleFunc("/api/v2/ping", func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("TFP-API-Version", "2.5") })
	mux.Handle("/api/v2/", api)
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)

	server := providerserver.NewProtocol6(NewFrameworkProvider())()
	schemas, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if msg := protocolError(schemas.Diagnostics); msg != "" {
		t.Fatal(msg)
	}
	resSchema := schemas.ResourceSchemas["stackweaver_vcs_connection_scope"]
	objType := resSchema.ValueType().(tftypes.Object)
	dynamic := func(typ tftypes.Type, v tftypes.Value) *tfprotov6.DynamicValue {
		d, err := tfprotov6.NewDynamicValue(typ, v)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	cfgType := schemas.Provider.ValueType()
	configured, err := server.ConfigureProvider(t.Context(), &tfprotov6.ConfigureProviderRequest{
		Config: dynamic(cfgType, tftypes.NewValue(cfgType, map[string]tftypes.Value{
			"hostname":        tftypes.NewValue(tftypes.String, strings.TrimPrefix(srv.URL, "https://")),
			"token":           tftypes.NewValue(tftypes.String, "t"),
			"organization":    tftypes.NewValue(tftypes.String, "demo"),
			"ssl_skip_verify": tftypes.NewValue(tftypes.Bool, true),
		})),
	})
	if err != nil || protocolError(configured.Diagnostics) != "" {
		t.Fatalf("configure: %v %s", err, protocolError(configured.Diagnostics))
	}

	// Empty import ID fails.
	badImport, err := server.ImportResourceState(t.Context(), &tfprotov6.ImportResourceStateRequest{
		TypeName: "stackweaver_vcs_connection_scope",
		ID:       "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if protocolError(badImport.Diagnostics) == "" {
		t.Fatal("empty import ID succeeded, want error")
	}

	// Import by connection ID, then Read.
	imported, err := server.ImportResourceState(t.Context(), &tfprotov6.ImportResourceStateRequest{
		TypeName: "stackweaver_vcs_connection_scope",
		ID:       vcsScopeTestConn1,
	})
	if err != nil || protocolError(imported.Diagnostics) != "" {
		t.Fatalf("import: %v %s", err, protocolError(imported.Diagnostics))
	}
	read, err := server.ReadResource(t.Context(), &tfprotov6.ReadResourceRequest{
		TypeName:     "stackweaver_vcs_connection_scope",
		CurrentState: imported.ImportedResources[0].State,
	})
	if err != nil || protocolError(read.Diagnostics) != "" {
		t.Fatalf("read after import: %v %s", err, protocolError(read.Diagnostics))
	}
	priorVal, err := read.NewState.Unmarshal(objType)
	if err != nil {
		t.Fatal(err)
	}
	var prior map[string]tftypes.Value
	if err := priorVal.As(&prior); err != nil {
		t.Fatal(err)
	}
	if !prior["id"].Equal(tftypes.NewValue(tftypes.String, vcsScopeTestConn1)) ||
		!prior["vcs_connection_id"].Equal(tftypes.NewValue(tftypes.String, vcsScopeTestConn1)) ||
		!prior["organization_scoped"].Equal(tftypes.NewValue(tftypes.Bool, false)) {
		t.Fatalf("imported state = %+v", prior)
	}

	// Plan with matching config produces no changes and no replacement.
	matchingConfig := map[string]tftypes.Value{
		"id":                  tftypes.NewValue(tftypes.String, nil),
		"vcs_connection_id":   tftypes.NewValue(tftypes.String, vcsScopeTestConn1),
		"organization_scoped": tftypes.NewValue(tftypes.Bool, false),
		"project_ids":         tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{tftypes.NewValue(tftypes.String, vcsScopeTestProj1)}),
	}
	proposedMatching := map[string]tftypes.Value{
		"id":                  prior["id"],
		"vcs_connection_id":   matchingConfig["vcs_connection_id"],
		"organization_scoped": matchingConfig["organization_scoped"],
		"project_ids":         matchingConfig["project_ids"],
	}
	planResp, err := server.PlanResourceChange(t.Context(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         "stackweaver_vcs_connection_scope",
		Config:           dynamic(objType, tftypes.NewValue(objType, matchingConfig)),
		PriorState:       read.NewState,
		ProposedNewState: dynamic(objType, tftypes.NewValue(objType, proposedMatching)),
	})
	if err != nil || protocolError(planResp.Diagnostics) != "" {
		t.Fatalf("plan after import: %v %s", err, protocolError(planResp.Diagnostics))
	}
	if len(planResp.RequiresReplace) != 0 {
		t.Errorf("matching plan requires replace: %v", planResp.RequiresReplace)
	}
	plannedVal, _ := planResp.PlannedState.Unmarshal(objType)
	if !plannedVal.Equal(priorVal) {
		t.Errorf("matching plan is not empty:\nplanned = %v\nprior   = %v", plannedVal, priorVal)
	}

	// Changing vcs_connection_id requires replacement.
	otherConfig := map[string]tftypes.Value{
		"id":                  tftypes.NewValue(tftypes.String, nil),
		"vcs_connection_id":   tftypes.NewValue(tftypes.String, vcsScopeTestConn2),
		"organization_scoped": tftypes.NewValue(tftypes.Bool, false),
		"project_ids":         matchingConfig["project_ids"],
	}
	otherProposed := map[string]tftypes.Value{
		"id":                  prior["id"],
		"vcs_connection_id":   otherConfig["vcs_connection_id"],
		"organization_scoped": otherConfig["organization_scoped"],
		"project_ids":         otherConfig["project_ids"],
	}
	replaceResp, err := server.PlanResourceChange(t.Context(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         "stackweaver_vcs_connection_scope",
		Config:           dynamic(objType, tftypes.NewValue(objType, otherConfig)),
		PriorState:       read.NewState,
		ProposedNewState: dynamic(objType, tftypes.NewValue(objType, otherProposed)),
	})
	if err != nil || protocolError(replaceResp.Diagnostics) != "" {
		t.Fatalf("replace plan: %v %s", err, protocolError(replaceResp.Diagnostics))
	}
	if len(replaceResp.RequiresReplace) == 0 {
		t.Error("changing vcs_connection_id did not plan a replacement")
	}
}

func TestVCSConnectionScopeProjectGone(t *testing.T) {
	t.Run("nonexistent project on create and update returns API 422 text", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		badCfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestGone),
		}
		_, d := h.create(badCfg)
		if !d.HasError() || !strings.Contains(fmt.Sprint(d), vcsScopeTestGone) {
			t.Fatalf("create with missing project diagnostics = %v, want 422 naming %s", d, vcsScopeTestGone)
		}

		goodCfg := badCfg
		goodCfg.ProjectIDs = vcsScopeSet(vcsScopeTestProj1)
		state, d := h.create(goodCfg)
		if d.HasError() {
			t.Fatalf("create valid: %v", d)
		}
		_, d = h.update(badCfg, state)
		if !d.HasError() || !strings.Contains(fmt.Sprint(d), vcsScopeTestGone) {
			t.Fatalf("update with missing project diagnostics = %v, want 422 naming %s", d, vcsScopeTestGone)
		}
	})

	t.Run("deleted project disappears on refresh and surfaces drift", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1, vcsScopeTestProj2),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create: %v", d)
		}

		// One project deleted externally.
		h.api.connections[vcsScopeTestConn1].projectIDs = []string{vcsScopeTestProj1}
		refreshed, removed, d := h.read(state)
		if d.HasError() || removed {
			t.Fatalf("read after one project deleted: removed=%t err=%v", removed, d)
		}
		if refreshed.OrganizationScoped.ValueBool() || !refreshed.ProjectIDs.Equal(vcsScopeSet(vcsScopeTestProj1)) {
			t.Fatalf("refreshed = %+v, want organization_scoped=false and [p1]", refreshed)
		}

		// Last allowed project deleted externally: connection stays limited with empty project_ids.
		h.api.connections[vcsScopeTestConn1].projectIDs = nil
		refreshed, removed, d = h.read(refreshed)
		if d.HasError() || removed {
			t.Fatalf("read after last project deleted: removed=%t err=%v", removed, d)
		}
		if refreshed.OrganizationScoped.ValueBool() || refreshed.ProjectIDs.IsNull() || len(refreshed.ProjectIDs.Elements()) != 0 {
			t.Fatalf("refreshed after last project deleted = %+v, want organization_scoped=false and empty set", refreshed)
		}
	})
}

func TestVCSConnectionScopeConnectionGone(t *testing.T) {
	t.Run("removed from state on refresh when connection returns documented 404", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create: %v", d)
		}
		delete(h.api.connections, vcsScopeTestConn1)

		_, removed, d := h.read(state)
		if d.HasError() {
			t.Fatalf("read of deleted connection errored: %v", d)
		}
		if !removed {
			t.Error("deleted connection was kept in state instead of removed")
		}
	})

	t.Run("undocumented 404 on refresh is an error and keeps resource in state", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create: %v", d)
		}
		h.api.replyStatus = http.StatusNotFound
		h.api.replyBody = `<html>gateway 404</html>`

		_, removed, d := h.read(state)
		if !d.HasError() || removed {
			t.Errorf("undocumented 404: removed=%t, err=%v; want error and kept in state", removed, d)
		}
	})

	t.Run("missing connection on create and update returns API 404 text", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		missingCfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestGone),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
		}
		_, d := h.create(missingCfg)
		if !d.HasError() || !strings.Contains(fmt.Sprint(d), "VCS connection not found") {
			t.Fatalf("create 404 diagnostics = %v, want API detail", d)
		}

		validCfg := missingCfg
		validCfg.VCSConnectionID = types.StringValue(vcsScopeTestConn1)
		state, d := h.create(validCfg)
		if d.HasError() {
			t.Fatalf("create valid: %v", d)
		}
		delete(h.api.connections, vcsScopeTestConn1)
		validCfg.ProjectIDs = vcsScopeSet(vcsScopeTestProj2)
		_, d = h.update(validCfg, state)
		if !d.HasError() || !strings.Contains(fmt.Sprint(d), "VCS connection not found") {
			t.Fatalf("update 404 diagnostics = %v, want API detail", d)
		}
	})
}

func TestVCSConnectionScopeInUseConflict(t *testing.T) {
	h := newVCSScopeTestHarness(t)
	h.api.inUseProject = vcsScopeTestProj2
	h.api.inUseName = "prod-network"

	// Narrowing on create while a workspace in proj2 still uses the connection fails with 409.
	cfg := modelStackweaverVCSConnectionScope{
		ID:                 types.StringNull(),
		VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
		OrganizationScoped: types.BoolValue(false),
		ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
	}
	_, d := h.create(cfg)
	if !d.HasError() {
		t.Fatal("create narrowing while in use succeeded, want 409 error")
	}
	msg := fmt.Sprint(d)
	for _, want := range []string{"1 workspace outside the proposed projects still uses it", "workspaces: 1", "workspace prod-network"} {
		if !strings.Contains(msg, want) {
			t.Errorf("409 create diagnostic = %q, want %q", msg, want)
		}
	}
	if !h.api.connections[vcsScopeTestConn1].organizationScoped {
		t.Error("refused create mutated server state")
	}
	if w := h.api.writes(); len(w) != 1 {
		t.Errorf("409 create sent %d writes, want 1 (no retry)", len(w))
	}

	// Including proj2 succeeds.
	both := cfg
	both.ProjectIDs = vcsScopeSet(vcsScopeTestProj1, vcsScopeTestProj2)
	state, d := h.create(both)
	if d.HasError() {
		t.Fatalf("create including in-use project: %v", d)
	}
	h.api.writes()

	// Removing proj2 on update fails with 409 and leaves server unchanged.
	_, d = h.update(cfg, state)
	if !d.HasError() {
		t.Fatal("update removing in-use project succeeded, want 409 error")
	}
	if !strings.Contains(fmt.Sprint(d), "workspace prod-network") {
		t.Errorf("409 update diagnostic = %q, want affected workspace name", fmt.Sprint(d))
	}
	if !slices.Contains(h.api.connections[vcsScopeTestConn1].projectIDs, vcsScopeTestProj2) {
		t.Error("refused update mutated server projects")
	}
}

func TestVCSConnectionScopeRefusalsAndOlderAPI(t *testing.T) {
	t.Run("403 forbidden text reaches user on create, read, update and delete", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
		}
		state, d := h.create(cfg)
		if d.HasError() {
			t.Fatalf("create: %v", d)
		}
		h.api.replyStatus = http.StatusForbidden
		h.api.replyBody = `{"errors":[{"status":"403","title":"Forbidden","detail":"manage-vcs-settings permission required"}]}`

		if _, d := h.create(cfg); !d.HasError() || !strings.Contains(fmt.Sprint(d), "manage-vcs-settings permission required") {
			t.Errorf("403 create = %v", d)
		}
		if _, _, d := h.read(state); !d.HasError() || !strings.Contains(fmt.Sprint(d), "manage-vcs-settings permission required") {
			t.Errorf("403 read = %v", d)
		}
		next := cfg
		next.ProjectIDs = vcsScopeSet(vcsScopeTestProj2)
		if _, d := h.update(next, state); !d.HasError() || !strings.Contains(fmt.Sprint(d), "manage-vcs-settings permission required") {
			t.Errorf("403 update = %v", d)
		}
		if d := h.delete(state); !d.HasError() || !strings.Contains(fmt.Sprint(d), "manage-vcs-settings permission required") {
			t.Errorf("403 delete = %v", d)
		}
	})

	t.Run("older API without organization-scoped reports clear unsupported error", func(t *testing.T) {
		h := newVCSScopeTestHarness(t)
		h.api.omitScope = true
		cfg := modelStackweaverVCSConnectionScope{
			ID:                 types.StringNull(),
			VCSConnectionID:    types.StringValue(vcsScopeTestConn1),
			OrganizationScoped: types.BoolValue(false),
			ProjectIDs:         vcsScopeSet(vcsScopeTestProj1),
		}
		if _, d := h.create(cfg); !d.HasError() || !strings.Contains(fmt.Sprint(d), "5.192.0") {
			t.Errorf("older API create = %v, want message mentioning release after 5.192.0", d)
		}
		state := cfg
		state.ID = types.StringValue(vcsScopeTestConn1)
		if _, _, d := h.read(state); !d.HasError() || !strings.Contains(fmt.Sprint(d), "5.192.0") {
			t.Errorf("older API read = %v, want message mentioning release after 5.192.0", d)
		}
		next := cfg
		next.ProjectIDs = vcsScopeSet(vcsScopeTestProj2)
		if _, d := h.update(next, state); !d.HasError() || !strings.Contains(fmt.Sprint(d), "5.192.0") {
			t.Errorf("older API update = %v, want message mentioning release after 5.192.0", d)
		}
	})
}

func TestVCSConnectionDataSourceScope(t *testing.T) {
	for name, tc := range map[string]struct {
		doc           string
		wantOrgScoped types.Bool
		wantProjects  types.Set
	}{
		"limited to two projects": {
			doc:           `{"data":[{"id":"` + vcsScopeTestConn1 + `","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"4242","organization-scoped":false},"relationships":{"allowed-projects":{"data":[{"id":"` + vcsScopeTestProj1 + `","type":"projects"},{"id":"` + vcsScopeTestProj2 + `","type":"projects"}],"meta":{"total":2}}}}]}`,
			wantOrgScoped: types.BoolValue(false),
			wantProjects:  vcsScopeSet(vcsScopeTestProj1, vcsScopeTestProj2),
		},
		"partial allowlist when API total exceeds readable projects": {
			doc:           `{"data":[{"id":"` + vcsScopeTestConn1 + `","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"4242","organization-scoped":false},"relationships":{"allowed-projects":{"data":[{"id":"` + vcsScopeTestProj1 + `","type":"projects"}],"meta":{"total":3}}}}]}`,
			wantOrgScoped: types.BoolValue(false),
			wantProjects:  vcsScopeSet(vcsScopeTestProj1),
		},
		"organization scoped with no projects": {
			doc:           `{"data":[{"id":"` + vcsScopeTestConn1 + `","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"4242","organization-scoped":true},"relationships":{"allowed-projects":{"data":[],"meta":{"total":0}}}}]}`,
			wantOrgScoped: types.BoolValue(true),
			wantProjects:  vcsScopeSet(),
		},
		"older API omits scope": {
			doc:           `{"data":[{"id":"` + vcsScopeTestConn1 + `","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"4242"}}]}`,
			wantOrgScoped: types.BoolNull(),
			wantProjects:  types.SetNull(types.StringType),
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return http.StatusOK, tc.doc
			})
			st, diags := platformDataSourceRead(t, NewVCSConnectionDataSource(), c, map[string]tftypes.Value{
				"installation_id": tftypes.NewValue(tftypes.String, "4242"),
			})
			if diags.HasError() {
				t.Fatalf("read: %v", diags)
			}
			if got := platformStateValue[types.Bool](t, st, path.Root("organization_scoped")); !got.Equal(tc.wantOrgScoped) {
				t.Errorf("organization_scoped = %s, want %s", got, tc.wantOrgScoped)
			}
			if got := platformStateValue[types.Set](t, st, path.Root("project_ids")); !got.Equal(tc.wantProjects) {
				t.Errorf("project_ids = %s, want %s", got, tc.wantProjects)
			}
		})
	}
}

// TestAccStackweaverVCSConnectionScope_basic sets, changes, imports and destroys the project scope
// of the connection named by STACKWEAVER_ACC_VCS_CONNECTION_ID, checks the data source, and verifies
// through the API that destroy restores organization scope while leaving the connection intact.
func TestAccStackweaverVCSConnectionScope_basic(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION", "STACKWEAVER_ACC_VCS_CONNECTION_ID")
	org, connID := v[0], v[1]
	conn := testAccAPI(t, http.MethodGet, "/vcs-connections/"+connID, nil)
	vcsProvider, _ := testAccAttribute(conn, "provider").(string)
	account, _ := testAccAttribute(conn, "account_name").(string)
	origOrgScoped, _ := testAccAttribute(conn, "organization-scoped").(bool)
	origProjectIDs := testAccRelationshipIDs(conn, "allowed-projects")

	t.Cleanup(func() {
		refs := make([]map[string]string, 0, len(origProjectIDs))
		for _, pid := range origProjectIDs {
			refs = append(refs, map[string]string{"type": "projects", "id": pid})
		}
		_, _, _ = testAccAPIRaw(http.MethodPatch, "/vcs-connections/"+connID, map[string]any{
			"data": map[string]any{
				"type":       "vcs-connections",
				"attributes": map[string]any{"organization-scoped": origOrgScoped},
				"relationships": map[string]any{
					"allowed-projects": map[string]any{"data": refs},
				},
			},
		}, os.Getenv("TFE_TOKEN"))
	})

	name := testAccName("vcs-scope")
	const addr = "stackweaver_vcs_connection_scope.test"
	const dataAddr = "data.stackweaver_vcs_connection.test"

	config := func(orgScoped bool, projectExprs string) string {
		return fmt.Sprintf(`
resource "stackweaver_project" "p1" {
  organization = %[1]q
  name         = "%[2]s-p1"
}

resource "stackweaver_project" "p2" {
  organization = %[1]q
  name         = "%[2]s-p2"
}

resource "stackweaver_vcs_connection_scope" "test" {
  vcs_connection_id   = %[3]q
  organization_scoped = %[4]t
  project_ids         = [%[5]s]
}

data "stackweaver_vcs_connection" "test" {
  organization = %[1]q
  vcs_provider = %[6]q
  account_name = %[7]q
  depends_on   = [stackweaver_vcs_connection_scope.test]
}
`, org, name, connID, orgScoped, projectExprs, vcsProvider, account)
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy: func(*terraform.State) error {
			after := testAccAPI(t, http.MethodGet, "/vcs-connections/"+connID, nil)
			if testAccDataString(after, "id") != connID {
				return fmt.Errorf("connection %s missing after destroying scope", connID)
			}
			if scoped, _ := testAccAttribute(after, "organization-scoped").(bool); !scoped {
				return fmt.Errorf("connection %s has organization-scoped = %v after destroying scope, want true", connID, testAccAttribute(after, "organization-scoped"))
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: config(false, "stackweaver_project.p1.id"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "id", connID),
					tfresource.TestCheckResourceAttr(addr, "vcs_connection_id", connID),
					tfresource.TestCheckResourceAttr(addr, "organization_scoped", "false"),
					tfresource.TestCheckResourceAttr(addr, "project_ids.#", "1"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "project_ids.*", "stackweaver_project.p1", "id"),
					tfresource.TestCheckResourceAttr(dataAddr, "organization_scoped", "false"),
					tfresource.TestCheckResourceAttr(dataAddr, "project_ids.#", "1"),
					tfresource.TestCheckTypeSetElemAttrPair(dataAddr, "project_ids.*", "stackweaver_project.p1", "id"),
				),
			},
			{
				Config:           config(false, "stackweaver_project.p1.id"),
				ConfigPlanChecks: expectEmptyPlan(),
			},
			{
				Config: config(false, "stackweaver_project.p1.id, stackweaver_project.p2.id"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "organization_scoped", "false"),
					tfresource.TestCheckResourceAttr(addr, "project_ids.#", "2"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "project_ids.*", "stackweaver_project.p1", "id"),
					tfresource.TestCheckTypeSetElemAttrPair(addr, "project_ids.*", "stackweaver_project.p2", "id"),
					tfresource.TestCheckResourceAttr(dataAddr, "project_ids.#", "2"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: config(true, "stackweaver_project.p1.id, stackweaver_project.p2.id"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "organization_scoped", "true"),
					tfresource.TestCheckResourceAttr(dataAddr, "organization_scoped", "true"),
				),
			},
			{
				Config:      config(false, fmt.Sprintf("%q", vcsScopeTestGone)),
				ExpectError: regexp.MustCompile(vcsScopeTestGone),
			},
		},
	})
}

func testAccRelationshipIDs(doc map[string]any, name string) []string {
	data, _ := doc["data"].(map[string]any)
	rels, _ := data["relationships"].(map[string]any)
	rel, _ := rels[name].(map[string]any)
	items, _ := rel["data"].([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		m, _ := it.(map[string]any)
		if id, ok := m["id"].(string); ok && id != "" {
			out = append(out, id)
		}
	}
	return out
}
