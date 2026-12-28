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
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// gitCredTestRecord is one credential the fake API holds.
type gitCredTestRecord struct {
	id, org, name, kind, host, pathPrefix, username, knownHosts, secret, vcs string
	global                                                                   bool
	workspaces, projects                                                     []string
}

// gitCredTestRequest is one request the fake API received, with its decoded body.
type gitCredTestRequest struct {
	method, path string
	body         map[string]any
}

// gitCredTestAPI fakes the native Git credential routes with the API's defaults: a github-app
// credential's host is github.com and an https-token credential's username is git. reject, when
// set, answers the next write with a 422 carrying that detail.
type gitCredTestAPI struct {
	mu       sync.Mutex
	creds    map[string]*gitCredTestRecord
	next     int
	requests []gitCredTestRequest
	reject   string
}

func newGitCredTestAPI() *gitCredTestAPI {
	return &gitCredTestAPI{creds: map[string]*gitCredTestRecord{}}
}

func (a *gitCredTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, gitCredTestRequest{r.Method, r.URL.Path, body})
	w.Header().Set("Content-Type", "application/vnd.api+json")
	reply := func(status int, doc string) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, doc)
	}
	notFound := func() { reply(404, `{"errors":[{"status":"404","title":"Not Found"}]}`) }
	if a.reject != "" && r.Method != http.MethodGet {
		detail := a.reject
		a.reject = ""
		reply(422, fmt.Sprintf(`{"errors":[{"status":"422","title":"Unprocessable Entity","detail":%q}]}`, detail))
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/v2")
	if org, ok := strings.CutPrefix(p, "/organizations/"); ok {
		org, rest, _ := strings.Cut(org, "/")
		if rest != "git-credentials" {
			notFound()
			return
		}
		switch r.Method {
		case http.MethodGet:
			var docs []string
			for _, id := range a.ids() {
				if c := a.creds[id]; c.org == org {
					docs = append(docs, c.doc())
				}
			}
			reply(200, `{"data":[`+strings.Join(docs, ",")+`],"meta":{"pagination":{"current-page":1,"next-page":null,"total-pages":1}}}`)
		case http.MethodPost:
			a.next++
			c := &gitCredTestRecord{id: fmt.Sprintf("gitcred-%d", a.next), org: org}
			data, _ := body["data"].(map[string]any)
			attrs, _ := data["attributes"].(map[string]any)
			c.kind, _ = attrs["kind"].(string)
			c.apply(data)
			rels, _ := data["relationships"].(map[string]any)
			c.workspaces = gitCredTestRefs(rels["workspaces"])
			c.projects = gitCredTestRefs(rels["projects"])
			a.creds[c.id] = c
			reply(201, `{"data":`+c.doc()+`}`)
		default:
			notFound()
		}
		return
	}
	rest, ok := strings.CutPrefix(p, "/git-credentials/")
	if !ok {
		notFound()
		return
	}
	id, rel, _ := strings.Cut(rest, "/relationships/")
	c := a.creds[id]
	if c == nil {
		notFound()
		return
	}
	switch {
	case rel != "":
		ids := gitCredTestRefs(body)
		target := &c.workspaces
		if rel == "projects" {
			target = &c.projects
		}
		if r.Method == http.MethodPost {
			*target = gitCredTestUnion(*target, ids)
		} else {
			*target = gitCredTestMinus(*target, ids)
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet:
		reply(200, `{"data":`+c.doc()+`}`)
	case r.Method == http.MethodPatch:
		data, _ := body["data"].(map[string]any)
		c.apply(data)
		reply(200, `{"data":`+c.doc()+`}`)
	case r.Method == http.MethodDelete:
		delete(a.creds, id)
		w.WriteHeader(http.StatusNoContent)
	default:
		notFound()
	}
}

func (a *gitCredTestAPI) ids() []string {
	ids := make([]string, 0, len(a.creds))
	for id := range a.creds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// writes returns the non-GET requests received since the last call, as "METHOD path".
func (a *gitCredTestAPI) writes() []gitCredTestRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []gitCredTestRequest
	for _, r := range a.requests {
		if r.method != http.MethodGet {
			out = append(out, r)
		}
	}
	a.requests = nil
	return out
}

// apply copies a create or update document's attributes and connection onto c, filling the API's
// defaults for the kind.
func (c *gitCredTestRecord) apply(data map[string]any) {
	attrs, _ := data["attributes"].(map[string]any)
	for key, dst := range map[string]*string{
		"name": &c.name, "host": &c.host, "path-prefix": &c.pathPrefix, "username": &c.username,
		"known-hosts": &c.knownHosts, "token": &c.secret, "private-key": &c.secret,
	} {
		if v, ok := attrs[key].(string); ok {
			*dst = v
		}
	}
	if g, ok := attrs["global"].(bool); ok {
		c.global = g
	}
	if rels, ok := data["relationships"].(map[string]any); ok {
		if link, ok := rels["vcs-connection"].(map[string]any); ok {
			c.vcs = ""
			if ref, ok := link["data"].(map[string]any); ok {
				c.vcs, _ = ref["id"].(string)
			}
		}
	}
	c.host = strings.ToLower(c.host)
	if c.kind == stackweaver.GitCredentialKindGitHubApp && c.host == "" {
		c.host = "github.com"
	}
	if c.kind == stackweaver.GitCredentialKindHTTPSToken && c.username == "" {
		c.username = "git"
	}
}

func (c *gitCredTestRecord) doc() string {
	vcs := `{"data":null}`
	if c.vcs != "" {
		vcs = fmt.Sprintf(`{"data":{"type":"vcs-connections","id":%q}}`, c.vcs)
	}
	refs := func(typ string, ids []string) string {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			out = append(out, fmt.Sprintf(`{"type":%q,"id":%q}`, typ, id))
		}
		return `{"data":[` + strings.Join(out, ",") + `]}`
	}
	return fmt.Sprintf(`{"id":%q,"type":"git-credentials","attributes":{"name":%q,"kind":%q,"host":%q,"path-prefix":%q,`+
		`"username":%q,"known-hosts":%q,"global":%t,"secret-set":%t,"created-at":"2026-12-19T10:00:00Z","updated-at":"2026-12-19T10:00:00Z"},`+
		`"relationships":{"organization":{"data":{"type":"organizations","id":%q}},"vcs-connection":%s,"workspaces":%s,"projects":%s}}`,
		c.id, c.name, c.kind, c.host, c.pathPrefix, c.username, c.knownHosts, c.global, c.secret != "", c.org, vcs,
		refs("workspaces", c.workspaces), refs("projects", c.projects))
}

// gitCredTestRefs reads the ids of a to-many relationship document.
func gitCredTestRefs(v any) []string {
	m, _ := v.(map[string]any)
	list, _ := m["data"].([]any)
	var ids []string
	for _, e := range list {
		ref, _ := e.(map[string]any)
		if id, ok := ref["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func gitCredTestUnion(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, v := range b {
		found := false
		for _, x := range out {
			found = found || x == v
		}
		if !found {
			out = append(out, v)
		}
	}
	return out
}

func gitCredTestMinus(a, b []string) []string {
	var out []string
	for _, v := range a {
		keep := true
		for _, x := range b {
			keep = keep && x != v
		}
		if keep {
			out = append(out, v)
		}
	}
	return out
}

// --- driving the resource ---

type gitCredTestHarness struct {
	t   *testing.T
	api *gitCredTestAPI
	r   *resourceStackweaverGitCredential
	s   schema.Schema
	c   *stackweaver.Client
}

func newGitCredTestHarness(t *testing.T) *gitCredTestHarness {
	t.Helper()
	api := newGitCredTestAPI()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, ok := NewGitCredentialResource().(*resourceStackweaverGitCredential)
	if !ok {
		t.Fatal("NewGitCredentialResource does not return *resourceStackweaverGitCredential")
	}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
	return &gitCredTestHarness{t: t, api: api, r: r, s: resourceSchema(t, r), c: c}
}

// raw is m as a value of the resource schema.
func (h *gitCredTestHarness) raw(m modelStackweaverGitCredential) tftypes.Value {
	h.t.Helper()
	st := tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)}
	if d := st.Set(context.Background(), &m); d.HasError() {
		h.t.Fatalf("building a value: %v", d)
	}
	return st.Raw
}

func (h *gitCredTestHarness) null() tftypes.Value {
	return tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)
}

func (h *gitCredTestHarness) model(raw tftypes.Value) modelStackweaverGitCredential {
	h.t.Helper()
	var m modelStackweaverGitCredential
	if d := (tfsdk.State{Schema: h.s, Raw: raw}).Get(context.Background(), &m); d.HasError() {
		h.t.Fatalf("reading a value: %v", d)
	}
	return m
}

// plan builds the plan Terraform would for cfg over prior (nil on create): computed values the
// configuration leaves null are unknown, or kept where the schema uses the state, then ModifyPlan.
func (h *gitCredTestHarness) plan(cfg modelStackweaverGitCredential, prior *modelStackweaverGitCredential) modelStackweaverGitCredential {
	h.t.Helper()
	p := cfg
	p.ID, p.SecretSet = types.StringUnknown(), types.BoolUnknown()
	if prior != nil {
		p.ID, p.SecretSet = prior.ID, prior.SecretSet
	}
	if p.Global.IsNull() {
		p.Global = types.BoolValue(false)
	}
	if p.Host.IsNull() {
		p.Host = types.StringUnknown()
	}
	if p.Username.IsNull() {
		p.Username = types.StringUnknown()
	}
	state := h.null()
	if prior != nil {
		state = h.raw(*prior)
	}
	resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: h.s, Raw: h.raw(p)}}
	h.r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: h.s, Raw: h.raw(cfg)},
		Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(p)},
		State:  tfsdk.State{Schema: h.s, Raw: state},
	}, resp)
	if resp.Diagnostics.HasError() {
		h.t.Fatalf("modify plan: %v", resp.Diagnostics)
	}
	return h.model(resp.Plan.Raw)
}

func (h *gitCredTestHarness) create(cfg modelStackweaverGitCredential) (modelStackweaverGitCredential, diag.Diagnostics) {
	h.t.Helper()
	plan := h.plan(cfg, nil)
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: h.s, Raw: h.null()}}
	h.r.Create(context.Background(), resource.CreateRequest{
		Config: tfsdk.Config{Schema: h.s, Raw: h.raw(cfg)},
		Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(plan)},
	}, resp)
	if resp.Diagnostics.HasError() {
		return modelStackweaverGitCredential{}, resp.Diagnostics
	}
	return h.model(resp.State.Raw), resp.Diagnostics
}

// read refreshes state; removed reports that the resource left the state.
func (h *gitCredTestHarness) read(state modelStackweaverGitCredential) (m modelStackweaverGitCredential, removed bool) {
	h.t.Helper()
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}, resp)
	if resp.Diagnostics.HasError() {
		h.t.Fatalf("read: %v", resp.Diagnostics)
	}
	if resp.State.Raw.IsNull() {
		return modelStackweaverGitCredential{}, true
	}
	return h.model(resp.State.Raw), false
}

func (h *gitCredTestHarness) update(cfg, state modelStackweaverGitCredential) (modelStackweaverGitCredential, diag.Diagnostics) {
	h.t.Helper()
	plan := h.plan(cfg, &state)
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Update(context.Background(), resource.UpdateRequest{
		Config: tfsdk.Config{Schema: h.s, Raw: h.raw(cfg)},
		Plan:   tfsdk.Plan{Schema: h.s, Raw: h.raw(plan)},
		State:  tfsdk.State{Schema: h.s, Raw: h.raw(state)},
	}, resp)
	if resp.Diagnostics.HasError() {
		return modelStackweaverGitCredential{}, resp.Diagnostics
	}
	return h.model(resp.State.Raw), resp.Diagnostics
}

func (h *gitCredTestHarness) delete(state modelStackweaverGitCredential) diag.Diagnostics {
	h.t.Helper()
	resp := &resource.DeleteResponse{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}
	h.r.Delete(context.Background(), resource.DeleteRequest{State: tfsdk.State{Schema: h.s, Raw: h.raw(state)}}, resp)
	return resp.Diagnostics
}

// importID imports id and reads it, as terraform import does.
func (h *gitCredTestHarness) importID(id string) modelStackweaverGitCredential {
	h.t.Helper()
	resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: h.s, Raw: h.null()}}
	h.r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, resp)
	if resp.Diagnostics.HasError() {
		h.t.Fatalf("import: %v", resp.Diagnostics)
	}
	m, removed := h.read(h.model(resp.State.Raw))
	if removed {
		h.t.Fatalf("import of %s found nothing", id)
	}
	return m
}

func gitCredTestSet(ids ...string) types.Set {
	elems := make([]attr.Value, 0, len(ids))
	for _, id := range ids {
		elems = append(elems, types.StringValue(id))
	}
	return types.SetValueMust(types.StringType, elems)
}

// gitCredTestConfig is a configuration with only the organization, name and kind set.
func gitCredTestConfig(kind string) modelStackweaverGitCredential {
	return modelStackweaverGitCredential{
		ID: types.StringNull(), Organization: types.StringValue("acme"), Name: types.StringValue("modules"),
		Kind: types.StringValue(kind), Host: types.StringNull(), PathPrefix: types.StringNull(),
		Username: types.StringNull(), Token: types.StringNull(), PrivateKey: types.StringNull(),
		KnownHosts: types.StringNull(), Global: types.BoolNull(), VCSConnectionID: types.StringNull(),
		WorkspaceIDs: types.SetNull(types.StringType), ProjectIDs: types.SetNull(types.StringType),
		SecretSet: types.BoolNull(),
	}
}

const (
	gitCredTestProject1 = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
	gitCredTestProject2 = "1c6d8b3f-4a5e-4f2b-8d9c-8e7f6a5b4c3d"
	gitCredTestVCS      = "2d7e9c4a-5b6f-4a3c-9e0d-9f8a7b6c5d4e"
)

// requestLine is "METHOD path" of r, with the /api/v2 prefix dropped.
func requestLine(r gitCredTestRequest) string {
	return r.method + " " + strings.TrimPrefix(r.path, "/api/v2")
}

func requestAttrs(r gitCredTestRequest) map[string]any {
	data, _ := r.body["data"].(map[string]any)
	attrs, _ := data["attributes"].(map[string]any)
	return attrs
}

// --- tests ---

func TestGitCredentialResourceSchema(t *testing.T) {
	s := resourceSchema(t, NewGitCredentialResource())
	checkMarkers(t, s, map[string]marker{
		"id":                markComputed,
		"organization":      markRequired,
		"name":              markRequired,
		"kind":              markRequired,
		"host":              markOptionalComputed,
		"path_prefix":       markOptional,
		"username":          markOptionalComputed,
		"token":             markOptional,
		"private_key":       markOptional,
		"known_hosts":       markOptional,
		"global":            markOptionalComputed,
		"vcs_connection_id": markOptional,
		"workspace_ids":     markOptional,
		"project_ids":       markOptional,
		"secret_set":        markComputed,
	})
	for _, name := range []string{"organization", "kind"} {
		if !stringRequiresReplace(t, s, name) {
			t.Errorf("changing %s must plan a replacement", name)
		}
	}
	for _, name := range []string{"name", "host", "path_prefix", "username", "token", "private_key", "known_hosts", "vcs_connection_id"} {
		if stringRequiresReplace(t, s, name) {
			t.Errorf("changing %s must not plan a replacement", name)
		}
	}
	for _, name := range []string{"token", "private_key"} {
		if a, ok := s.Attributes[name].(schema.StringAttribute); !ok || !a.Sensitive {
			t.Errorf("%s must be sensitive", name)
		}
	}
	for _, bad := range []string{"GitHub.com", " git.example.com", "https://git.example.com", "git.example.com/acme", "user@git.example.com"} {
		if d := validateString(t, s, "host", types.StringValue(bad)); !d.HasError() {
			t.Errorf("host %q was accepted", bad)
		}
	}
	if d := validateString(t, s, "host", types.StringValue("git.example.com:8443")); d.HasError() {
		t.Errorf("host refused: %v", d)
	}
	for _, bad := range []string{"/acme", "acme/", "", " acme"} {
		if d := validateString(t, s, "path_prefix", types.StringValue(bad)); !d.HasError() {
			t.Errorf("path_prefix %q was accepted", bad)
		}
	}
	if d := validateString(t, s, "path_prefix", types.StringValue("acme/modules")); d.HasError() {
		t.Errorf("path_prefix refused: %v", d)
	}
	if d := validateString(t, s, "kind", types.StringValue("password")); !d.HasError() {
		t.Error("an unknown kind was accepted")
	}
}

// gitCredTestKinds are a full configuration of each kind and the secret it rotates.
func gitCredTestKinds() []struct {
	kind   string
	cfg    modelStackweaverGitCredential
	rotate func(*modelStackweaverGitCredential)
	secret string
	host   string
	user   string
} {
	https := gitCredTestConfig(stackweaver.GitCredentialKindHTTPSToken)
	https.Host = types.StringValue("git.example.com")
	https.PathPrefix = types.StringValue("acme")
	https.Token = types.StringValue("token-1")
	ssh := gitCredTestConfig(stackweaver.GitCredentialKindSSHKey)
	ssh.Host = types.StringValue("git.example.com:2222")
	ssh.PrivateKey = types.StringValue("key-1")
	ssh.KnownHosts = types.StringValue("[git.example.com]:2222 ssh-ed25519 AAAA\n")
	app := gitCredTestConfig(stackweaver.GitCredentialKindGitHubApp)
	app.PathPrefix = types.StringValue("acme")
	app.VCSConnectionID = types.StringValue(gitCredTestVCS)
	return []struct {
		kind   string
		cfg    modelStackweaverGitCredential
		rotate func(*modelStackweaverGitCredential)
		secret string
		host   string
		user   string
	}{
		{"https-token", https, func(m *modelStackweaverGitCredential) { m.Token = types.StringValue("token-2") }, "token", "git.example.com", "git"},
		{"ssh-key", ssh, func(m *modelStackweaverGitCredential) { m.PrivateKey = types.StringValue("key-2") }, "private-key", "git.example.com:2222", ""},
		{"github-app", app, nil, "", "github.com", ""},
	}
}

// TestGitCredentialLifecycle creates, reads, updates with grant changes, imports and deletes a
// credential of each kind against the fake API.
func TestGitCredentialLifecycle(t *testing.T) {
	for _, k := range gitCredTestKinds() {
		t.Run(k.kind, func(t *testing.T) {
			h := newGitCredTestHarness(t)
			cfg := k.cfg
			cfg.WorkspaceIDs = gitCredTestSet("ws-a", "ws-b")
			cfg.ProjectIDs = gitCredTestSet(gitCredTestProject1)

			// Create sends every configured value and the grants in one request.
			state, d := h.create(cfg)
			if d.HasError() {
				t.Fatalf("create: %v", d)
			}
			w := h.api.writes()
			if len(w) != 1 || requestLine(w[0]) != "POST /organizations/acme/git-credentials" {
				t.Fatalf("create requests = %v", w)
			}
			attrs := requestAttrs(w[0])
			if attrs["kind"] != k.kind || attrs["name"] != "modules" {
				t.Errorf("create attributes = %v", attrs)
			}
			if k.secret != "" && attrs[k.secret] == nil {
				t.Errorf("create did not send %s: %v", k.secret, attrs)
			}
			rels, _ := w[0].body["data"].(map[string]any)["relationships"].(map[string]any)
			if got := gitCredTestRefs(rels["workspaces"]); fmt.Sprint(got) != "[ws-a ws-b]" {
				t.Errorf("create workspaces = %v", got)
			}
			if got := gitCredTestRefs(rels["projects"]); fmt.Sprint(got) != "["+gitCredTestProject1+"]" {
				t.Errorf("create projects = %v", got)
			}
			if state.ID.ValueString() == "" || state.Host.ValueString() != k.host || state.Username.ValueString() != k.user ||
				state.SecretSet.ValueBool() != (k.secret != "") || state.Global.ValueBool() {
				t.Fatalf("created state = %+v", state)
			}
			if !state.Token.Equal(cfg.Token) || !state.PrivateKey.Equal(cfg.PrivateKey) {
				t.Error("the configured secret was not kept in state")
			}

			// A read changes nothing.
			read, removed := h.read(state)
			if removed || !h.raw(read).Equal(h.raw(state)) {
				t.Fatalf("read after create = %+v, want %+v", read, state)
			}

			// An update renames, rotates the secret, sets global and moves grants.
			next := cfg
			next.Name = types.StringValue("modules-2")
			next.Global = types.BoolValue(true)
			if k.rotate != nil {
				k.rotate(&next)
			}
			next.WorkspaceIDs = gitCredTestSet("ws-b", "ws-c")
			next.ProjectIDs = gitCredTestSet(gitCredTestProject2)
			state, d = h.update(next, read)
			if d.HasError() {
				t.Fatalf("update: %v", d)
			}
			w = h.api.writes()
			var lines []string
			for _, r := range w {
				lines = append(lines, requestLine(r))
			}
			id := state.ID.ValueString()
			want := []string{
				"PATCH /git-credentials/" + id,
				"POST /git-credentials/" + id + "/relationships/workspaces",
				"DELETE /git-credentials/" + id + "/relationships/workspaces",
				"POST /git-credentials/" + id + "/relationships/projects",
				"DELETE /git-credentials/" + id + "/relationships/projects",
			}
			if strings.Join(lines, "\n") != strings.Join(want, "\n") {
				t.Fatalf("update requests:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
			}
			patch := requestAttrs(w[0])
			wantPatch := map[string]bool{"name": true, "global": true}
			if k.secret != "" {
				wantPatch[k.secret] = true
			}
			if len(patch) != len(wantPatch) {
				t.Errorf("PATCH attributes = %v, want only %v", patch, wantPatch)
			}
			for key := range wantPatch {
				if _, ok := patch[key]; !ok {
					t.Errorf("PATCH attributes = %v, missing %s", patch, key)
				}
			}
			for i, want := range []string{"[ws-c]", "[ws-a]", "[" + gitCredTestProject2 + "]", "[" + gitCredTestProject1 + "]"} {
				if got := fmt.Sprint(gitCredTestRefs(w[i+1].body)); got != want {
					t.Errorf("%s sent %s, want %s", lines[i+1], got, want)
				}
			}
			if !state.WorkspaceIDs.Equal(next.WorkspaceIDs) || !state.ProjectIDs.Equal(next.ProjectIDs) || !state.Global.ValueBool() ||
				state.Name.ValueString() != "modules-2" || !state.Token.Equal(next.Token) || !state.PrivateKey.Equal(next.PrivateKey) {
				t.Fatalf("updated state = %+v", state)
			}

			// An unchanged configuration writes nothing.
			again, d := h.update(next, state)
			if d.HasError() {
				t.Fatalf("no-op update: %v", d)
			}
			if w := h.api.writes(); len(w) != 0 {
				t.Errorf("a no-op update sent %v", w)
			}
			if !h.raw(again).Equal(h.raw(state)) {
				t.Errorf("a no-op update changed state: %+v", again)
			}

			// Import by id reads everything but the secret, organization included.
			imported := h.importID(id)
			if imported.Organization.ValueString() != "acme" || !imported.Token.IsNull() || !imported.PrivateKey.IsNull() {
				t.Errorf("imported state = %+v", imported)
			}
			want2 := state
			want2.Token, want2.PrivateKey = types.StringNull(), types.StringNull()
			if !h.raw(imported).Equal(h.raw(want2)) {
				t.Errorf("imported state = %+v\nwant %+v", imported, want2)
			}

			// Delete removes it; a second delete of a missing credential succeeds and a read drops it.
			if d := h.delete(state); d.HasError() {
				t.Fatalf("delete: %v", d)
			}
			if w := h.api.writes(); len(w) != 1 || requestLine(w[0]) != "DELETE /git-credentials/"+id {
				t.Errorf("delete requests = %v", w)
			}
			if d := h.delete(state); d.HasError() {
				t.Errorf("deleting a missing credential: %v", d)
			}
			if _, removed := h.read(state); !removed {
				t.Error("a read of a deleted credential kept it in state")
			}
		})
	}
}

// TestGitCredentialRemovals pins what a removed value sends: "" for a string, which clears it, a null
// relationship for the connection, nothing for a secret, and the kind's default for host and
// username.
func TestGitCredentialRemovals(t *testing.T) {
	h := newGitCredTestHarness(t)
	cfg := gitCredTestConfig(stackweaver.GitCredentialKindSSHKey)
	cfg.Host = types.StringValue("git.example.com")
	cfg.PathPrefix = types.StringValue("acme")
	cfg.PrivateKey = types.StringValue("key-1")
	cfg.KnownHosts = types.StringValue("git.example.com ssh-ed25519 AAAA\n")
	cfg.WorkspaceIDs = gitCredTestSet("ws-a")
	state, d := h.create(cfg)
	if d.HasError() {
		t.Fatal(d)
	}
	h.api.writes()

	next := gitCredTestConfig(stackweaver.GitCredentialKindSSHKey)
	next.PrivateKey = cfg.PrivateKey
	state, d = h.update(next, state)
	if d.HasError() {
		t.Fatal(d)
	}
	w := h.api.writes()
	if len(w) != 2 {
		t.Fatalf("removal requests = %v", w)
	}
	if got := fmt.Sprint(requestAttrs(w[0])); got != "map[host: known-hosts: path-prefix:]" {
		t.Errorf("removal PATCH attributes = %s", got)
	}
	if requestLine(w[1]) != "DELETE /git-credentials/"+state.ID.ValueString()+"/relationships/workspaces" {
		t.Errorf("grant removal = %s", requestLine(w[1]))
	}
	if !state.Host.IsNull() || !state.PathPrefix.IsNull() || !state.KnownHosts.IsNull() || !state.WorkspaceIDs.IsNull() ||
		!state.PrivateKey.Equal(cfg.PrivateKey) || !state.SecretSet.ValueBool() {
		t.Errorf("state after removals = %+v", state)
	}

	// An https-token username removal plans the default git; a removed connection sends null.
	o := gitCredentialUpdateOptions(
		modelStackweaverGitCredential{VCSConnectionID: types.StringNull(), Username: types.StringValue("git")},
		modelStackweaverGitCredential{VCSConnectionID: types.StringValue(gitCredTestVCS), Username: types.StringValue("deploy")},
	)
	if o.VCSConnectionID == nil || *o.VCSConnectionID != "" || o.Username == nil || *o.Username != "git" {
		t.Errorf("removal options = %+v", o)
	}
	o = gitCredentialUpdateOptions(
		modelStackweaverGitCredential{Token: types.StringNull(), PrivateKey: types.StringNull()},
		modelStackweaverGitCredential{Token: types.StringValue("t"), PrivateKey: types.StringValue("k")},
	)
	if o.Token != nil || o.PrivateKey != nil {
		t.Errorf("a removed secret was sent: %+v", o)
	}
	plan := h.plan(gitCredTestConfig(stackweaver.GitCredentialKindHTTPSToken), nil)
	if plan.Username.ValueString() != "git" || !plan.Host.IsNull() {
		t.Errorf("https-token plan defaults = %+v", plan)
	}
	plan = h.plan(gitCredTestConfig(stackweaver.GitCredentialKindGitHubApp), nil)
	if plan.Host.ValueString() != "github.com" || !plan.Username.IsNull() {
		t.Errorf("github-app plan defaults = %+v", plan)
	}
	cfgUnknown := gitCredTestConfig(stackweaver.GitCredentialKindHTTPSToken)
	cfgUnknown.Kind = types.StringUnknown()
	if plan := h.plan(cfgUnknown, nil); !plan.Host.IsUnknown() || !plan.Username.IsUnknown() {
		t.Errorf("an unknown kind must leave host and username unknown: %+v", plan)
	}
}

// TestGitCredentialEmptyGrantSet keeps a configured empty set and sends no grants.
func TestGitCredentialEmptyGrantSet(t *testing.T) {
	h := newGitCredTestHarness(t)
	cfg := gitCredTestKinds()[0].cfg
	cfg.WorkspaceIDs = gitCredTestSet()
	state, d := h.create(cfg)
	if d.HasError() {
		t.Fatal(d)
	}
	if state.WorkspaceIDs.IsNull() || len(state.WorkspaceIDs.Elements()) != 0 || !state.ProjectIDs.IsNull() {
		t.Errorf("grant sets = %v, %v; want an empty set and null", state.WorkspaceIDs, state.ProjectIDs)
	}
	w := h.api.writes()
	if _, ok := w[0].body["data"].(map[string]any)["relationships"]; ok {
		t.Errorf("create sent relationships for no grants: %v", w[0].body)
	}
}

// TestGitCredentialValidationOnAttribute reports a 422 on the attribute its pointer names.
func TestGitCredentialValidationOnAttribute(t *testing.T) {
	h := newGitCredTestHarness(t)
	h.api.reject = "data.attributes.path-prefix: \"acme/x.git\" must name an owner or group, not a repository with .git"
	_, d := h.create(gitCredTestKinds()[0].cfg)
	if !d.HasError() {
		t.Fatal("a refused create succeeded")
	}
	var found bool
	for _, e := range d.Errors() {
		if a, ok := e.(diag.DiagnosticWithPath); ok && a.Path().Equal(path.Root("path_prefix")) && strings.Contains(e.Detail(), ".git") {
			found = true
		}
	}
	if !found {
		t.Errorf("diagnostics = %v, want an error on path_prefix", d)
	}
	h.api.reject = "data.relationships.vcs-connection: a github-app credential needs a GitHub App connection"
	if _, d := h.create(gitCredTestKinds()[2].cfg); !d.HasError() || d.Errors()[0].(diag.DiagnosticWithPath).Path().String() != "vcs_connection_id" {
		t.Errorf("diagnostics = %v, want an error on vcs_connection_id", d)
	}
}

func TestGitCredentialConfigErrors(t *testing.T) {
	str := types.StringValue
	cases := []struct {
		name string
		edit func(*modelStackweaverGitCredential)
		kind string
		want string
	}{
		{"https-token complete", func(m *modelStackweaverGitCredential) { m.Host, m.Token = str("h"), str("t") }, "https-token", ""},
		{"https-token without host or token", nil, "https-token", "host token"},
		{"https-token with ssh fields", func(m *modelStackweaverGitCredential) {
			m.Host, m.Token, m.PrivateKey, m.KnownHosts, m.VCSConnectionID = str("h"), str("t"), str("k"), str("kh"), str(gitCredTestVCS)
		}, "https-token", "known_hosts private_key vcs_connection_id"},
		{"ssh-key complete", func(m *modelStackweaverGitCredential) { m.PrivateKey = str("k") }, "ssh-key", ""},
		{"ssh-key prefix without host", func(m *modelStackweaverGitCredential) {
			m.PrivateKey, m.PathPrefix, m.Token, m.Username = str("k"), str("acme"), str("t"), str("u")
		}, "ssh-key", "path_prefix token username"},
		{"github-app without connection", nil, "github-app", "vcs_connection_id"},
		{"github-app other host", func(m *modelStackweaverGitCredential) {
			m.VCSConnectionID, m.Host, m.Token = str(gitCredTestVCS), str("gitlab.com"), str("t")
		}, "github-app", "host token"},
		{"github-app github.com", func(m *modelStackweaverGitCredential) {
			m.VCSConnectionID, m.Host = str(gitCredTestVCS), str("github.com")
		}, "github-app", ""},
		{"unknown secret is not judged", func(m *modelStackweaverGitCredential) { m.Host, m.Token = str("h"), types.StringUnknown() }, "https-token", ""},
	}
	for _, c := range cases {
		m := gitCredTestConfig(c.kind)
		if c.edit != nil {
			c.edit(&m)
		}
		errs := gitCredentialConfigErrors(m)
		var names []string
		for n := range errs {
			names = append(names, n)
		}
		sort.Strings(names)
		if got := strings.Join(names, " "); got != c.want {
			t.Errorf("%s: errors on %q, want %q (%v)", c.name, got, c.want, errs)
		}
	}
	m := gitCredTestConfig("")
	m.Kind = types.StringUnknown()
	if errs := gitCredentialConfigErrors(m); len(errs) != 0 {
		t.Errorf("an unknown kind was judged: %v", errs)
	}
}

// TestGitCredentialDataSource finds a credential by name and fails on a missing one.
func TestGitCredentialDataSource(t *testing.T) {
	h := newGitCredTestHarness(t)
	cfg := gitCredTestKinds()[0].cfg
	cfg.ProjectIDs = gitCredTestSet(gitCredTestProject1)
	created, d := h.create(cfg)
	if d.HasError() {
		t.Fatal(d)
	}
	ds, ok := NewGitCredentialDataSource().(*dataSourceStackweaverGitCredential)
	if !ok {
		t.Fatal("NewGitCredentialDataSource does not return *dataSourceStackweaverGitCredential")
	}
	ds.Configure(context.Background(), datasource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: h.c}}, &datasource.ConfigureResponse{})
	var sresp datasource.SchemaResponse
	ds.Schema(context.Background(), datasource.SchemaRequest{}, &sresp)
	typ := sresp.Schema.Type().TerraformType(context.Background())
	lookup := func(name string) (*datasource.ReadResponse, modelStackweaverGitCredentialDataSource) {
		objType, _ := typ.(tftypes.Object)
		vals := map[string]tftypes.Value{}
		for n, at := range objType.AttributeTypes {
			vals[n] = tftypes.NewValue(at, nil)
		}
		vals["organization"] = tftypes.NewValue(tftypes.String, "acme")
		vals["name"] = tftypes.NewValue(tftypes.String, name)
		cfg := tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, vals)}
		resp := &datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
		ds.Read(context.Background(), datasource.ReadRequest{Config: cfg}, resp)
		var m modelStackweaverGitCredentialDataSource
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.Append(resp.State.Get(context.Background(), &m)...)
		}
		return resp, m
	}
	resp, m := lookup("modules")
	if resp.Diagnostics.HasError() {
		t.Fatalf("lookup: %v", resp.Diagnostics)
	}
	if m.ID != created.ID || m.Kind.ValueString() != "https-token" || m.Host.ValueString() != "git.example.com" ||
		m.Username.ValueString() != "git" || !m.SecretSet.ValueBool() || !m.ProjectIDs.Equal(gitCredTestSet(gitCredTestProject1)) ||
		m.WorkspaceIDs.IsNull() || len(m.WorkspaceIDs.Elements()) != 0 {
		t.Errorf("data source = %+v", m)
	}
	if resp, _ := lookup("missing"); !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), `no Git credential named "missing"`) {
		t.Errorf("missing lookup diagnostics = %v", resp.Diagnostics)
	}
}
