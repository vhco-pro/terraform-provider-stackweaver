// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const (
	scopeProjectA = "aaaaaaaa-0000-4000-8000-000000000001"
	scopeProjectB = "bbbbbbbb-0000-4000-8000-000000000002"
)

func credentialScopeSchema(t *testing.T) schema.Schema {
	t.Helper()
	var sr resource.SchemaResponse
	NewAnsibleCredentialResource().Schema(t.Context(), resource.SchemaRequest{}, &sr)
	return sr.Schema
}

func credentialScopeValue(t *testing.T, s schema.Schema, project, wide any) tftypes.Value {
	t.Helper()
	return updateValue(t, s, map[string]any{"id": "c-1", "organization": "acme", "name": "n", "credential_type": "ssh", "project_id": project, "organization_wide": wide})
}

// The plan says where the credential will be. Leaving both arguments out never moves an existing one, so
// deleting a line widens nothing.
func TestCredentialScopePlan(t *testing.T) {
	type scope struct{ project, wide any }
	unknown := updateUnknown{}
	created := &scope{}
	for name, tc := range map[string]struct {
		prior   *scope // nil for a create
		config  scope
		want    scope
		refused bool
	}{
		"create, both left out":             {nil, scope{}, scope{unknown, unknown}, false},
		"create in a project":               {nil, scope{scopeProjectA, nil}, scope{scopeProjectA, false}, false},
		"create organization-wide":          {nil, scope{nil, true}, scope{nil, true}, false},
		"create, not organization-wide":     {nil, scope{nil, false}, scope{unknown, false}, false},
		"create, project known at apply":    {nil, scope{unknown, nil}, scope{unknown, unknown}, false},
		"create, wide known at apply":       {nil, scope{nil, unknown}, scope{unknown, unknown}, false},
		"both set":                          {nil, scope{scopeProjectA, true}, scope{}, true},
		"project set, wide false":           {nil, scope{scopeProjectA, false}, scope{scopeProjectA, false}, false},
		"left out, in a project":            {&scope{scopeProjectA, false}, scope{}, scope{scopeProjectA, false}, false},
		"left out, organization-wide":       {&scope{nil, true}, scope{}, scope{nil, true}, false},
		"left out, state of an earlier one": {created, scope{}, scope{nil, nil}, false},
		"moved to another project":          {&scope{scopeProjectA, false}, scope{scopeProjectB, nil}, scope{scopeProjectB, false}, false},
		"organization-wide to a project":    {&scope{nil, true}, scope{scopeProjectA, nil}, scope{scopeProjectA, false}, false},
		"project to organization-wide":      {&scope{scopeProjectA, false}, scope{nil, true}, scope{nil, true}, false},
		"false without a project":           {&scope{nil, true}, scope{nil, false}, scope{}, true},
		"false, already in a project":       {&scope{scopeProjectA, false}, scope{nil, false}, scope{scopeProjectA, false}, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := credentialScopeSchema(t)
			// Terraform proposes the configured values, the prior ones for computed attributes left out of
			// an update, and unknown ones for a create.
			proposed := tc.config
			if tc.prior != nil && proposed.project == nil {
				proposed.project = tc.prior.project
			} else if tc.prior == nil && proposed.project == nil {
				proposed.project = unknown
			}
			if tc.prior != nil && proposed.wide == nil {
				proposed.wide = tc.prior.wide
			} else if tc.prior == nil && proposed.wide == nil {
				proposed.wide = unknown
			}
			state := tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)
			if tc.prior != nil {
				state = credentialScopeValue(t, s, tc.prior.project, tc.prior.wide)
			}
			req := resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: s, Raw: credentialScopeValue(t, s, tc.config.project, tc.config.wide)},
				Plan:   tfsdk.Plan{Schema: s, Raw: credentialScopeValue(t, s, proposed.project, proposed.wide)},
				State:  tfsdk.State{Schema: s, Raw: state},
			}
			resp := &resource.ModifyPlanResponse{Plan: req.Plan}
			r, ok := NewAnsibleCredentialResource().(resource.ResourceWithModifyPlan)
			if !ok {
				t.Fatal("the credential resource does not modify its plan")
			}
			r.ModifyPlan(t.Context(), req, resp)
			if resp.Diagnostics.HasError() != tc.refused {
				t.Fatalf("plan = %v, want it refused %t", resp.Diagnostics, tc.refused)
			}
			if want := credentialScopeValue(t, s, tc.want.project, tc.want.wide); !tc.refused && !resp.Plan.Raw.Equal(want) {
				t.Errorf("planned %s, want %s", resp.Plan.Raw, want)
			}
		})
	}
}

// credentialScopeAPI answers writes and reads with the project relationship it holds; an earlier Stackweaver
// version (old) never sends one. sent records the project member of each write: absent, null or an id.
type credentialScopeAPI struct {
	project any
	old     bool
	sent    []string
}

func (a *credentialScopeAPI) route(r *http.Request) (int, string) {
	if r.Method != http.MethodGet {
		var doc struct {
			Data struct {
				Relationships map[string]json.RawMessage
			}
		}
		_ = json.NewDecoder(r.Body).Decode(&doc)
		var member struct{ Data *struct{ ID string } }
		raw, present := doc.Data.Relationships["project"]
		_ = json.Unmarshal(raw, &member)
		switch {
		case !present:
			a.sent = append(a.sent, "absent")
			if r.Method == http.MethodPost {
				a.project = scopeProjectB // the default project
			}
		case member.Data == nil:
			a.sent, a.project = append(a.sent, "null"), nil
		default:
			a.sent, a.project = append(a.sent, member.Data.ID), member.Data.ID
		}
	}
	project := `"project":{"data":null}`
	if a.project != nil {
		project = fmt.Sprintf(`"project":{"data":{"type":"projects","id":%q}}`, a.project)
	}
	if a.old {
		project = `"organization":{"data":{"type":"organizations","id":"o-1"}}`
	}
	return 200, `{"data":{"type":"ansible-credentials","id":"c-1","attributes":{"name":"n","credential-type":"ssh"},"relationships":{` + project + `}}}`
}

// A write sends the project only when the credential moves, and state records what the API answers.
func TestCredentialScopeWrites(t *testing.T) {
	unknown := updateUnknown{}
	for name, tc := range map[string]struct {
		api                     credentialScopeAPI
		create                  bool
		priorProject, priorWide any
		project, wide           any
		sent                    string
		stateProject, stateWide any
		fails                   bool
	}{
		"create in the default project": {api: credentialScopeAPI{}, create: true, project: unknown, wide: unknown, sent: "absent", stateProject: scopeProjectB, stateWide: false},
		"create in a project":           {api: credentialScopeAPI{}, create: true, project: scopeProjectA, wide: false, sent: scopeProjectA, stateProject: scopeProjectA, stateWide: false},
		"create organization-wide":      {api: credentialScopeAPI{}, create: true, wide: true, sent: "null", stateWide: true},
		"empty project at apply":        {api: credentialScopeAPI{}, create: true, project: "", wide: false, fails: true},
		"state of an earlier provider":  {api: credentialScopeAPI{}, priorProject: scopeProjectA, project: scopeProjectA, wide: false, sent: scopeProjectA, stateProject: scopeProjectA, stateWide: false},
		"both, one known at apply":      {api: credentialScopeAPI{}, create: true, project: scopeProjectA, wide: true, fails: true},
		"unrelated edit, project":       {api: credentialScopeAPI{project: scopeProjectA}, priorProject: scopeProjectA, priorWide: false, project: scopeProjectA, wide: false, sent: "absent", stateProject: scopeProjectA, stateWide: false},
		"unrelated edit, wide":          {api: credentialScopeAPI{}, priorWide: true, wide: true, sent: "absent", stateWide: true},
		"to organization-wide":          {api: credentialScopeAPI{project: scopeProjectA}, priorProject: scopeProjectA, priorWide: false, wide: true, sent: "null", stateWide: true},
		"to a project":                  {api: credentialScopeAPI{}, priorWide: true, project: scopeProjectA, wide: false, sent: scopeProjectA, stateProject: scopeProjectA, stateWide: false},
		"older API, project":            {api: credentialScopeAPI{old: true}, create: true, project: scopeProjectA, wide: false, sent: scopeProjectA, stateProject: scopeProjectA, stateWide: false},
		"older API, left out":           {api: credentialScopeAPI{old: true}, create: true, project: unknown, wide: unknown, sent: "absent", stateWide: false},
		"older API, organization-wide":  {api: credentialScopeAPI{old: true}, create: true, wide: true, sent: "null", stateWide: false, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, tc.api.route)
			s := credentialScopeSchema(t)
			r := &resourceStackweaverAnsibleCredential{config: ConfiguredClient{Stackweaver: c, Organization: "acme"}}
			plan := tfsdk.Plan{Schema: s, Raw: credentialScopeValue(t, s, tc.project, tc.wide)}
			var state tfsdk.State
			var failed bool
			if tc.create {
				resp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}}
				r.Create(t.Context(), resource.CreateRequest{Plan: plan, Config: tfsdk.Config(plan)}, resp)
				state, failed = resp.State, resp.Diagnostics.HasError()
			} else {
				prior := tfsdk.State{Schema: s, Raw: credentialScopeValue(t, s, tc.priorProject, tc.priorWide)}
				resp := &resource.UpdateResponse{State: prior}
				r.Update(t.Context(), resource.UpdateRequest{Plan: plan, Config: tfsdk.Config(plan), State: prior}, resp)
				state, failed = resp.State, resp.Diagnostics.HasError()
			}
			if failed != tc.fails {
				t.Fatalf("failed = %t, want %t", failed, tc.fails)
			}
			if tc.sent == "" {
				if len(tc.api.sent) != 0 {
					t.Fatalf("sent %v, want no request", tc.api.sent)
				}
				return
			}
			if len(tc.api.sent) != 1 || tc.api.sent[0] != tc.sent {
				t.Fatalf("sent project %v, want %s", tc.api.sent, tc.sent)
			}
			var m modelStackweaverAnsibleCredential
			if diags := state.Get(t.Context(), &m); diags.HasError() {
				t.Fatal(diags)
			}
			wantProject := types.StringNull()
			if id, ok := tc.stateProject.(string); ok {
				wantProject = types.StringValue(id)
			}
			if !m.ProjectID.Equal(wantProject) || !m.OrganizationWide.Equal(types.BoolValue(tc.stateWide == true)) || m.ID.ValueString() != "c-1" {
				t.Errorf("state: id %s, project %s, organization-wide %s; want c-1, %s, %v", m.ID, m.ProjectID, m.OrganizationWide, wantProject, tc.stateWide)
			}
		})
	}
}

// A refresh shows where the credential is now. An earlier Stackweaver version does not say, so state stays.
func TestCredentialScopeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		api     credentialScopeAPI
		prior   any
		project types.String
		wide    bool
	}{
		"moved to the organization":      {credentialScopeAPI{}, scopeProjectA, types.StringNull(), true},
		"state of an earlier provider":   {credentialScopeAPI{project: scopeProjectB}, nil, types.StringValue(scopeProjectB), false},
		"older API":                      {credentialScopeAPI{old: true}, scopeProjectA, types.StringValue(scopeProjectA), false},
		"same project, another spelling": {credentialScopeAPI{project: scopeProjectA}, "AAAAAAAA-0000-4000-8000-000000000001", types.StringValue("AAAAAAAA-0000-4000-8000-000000000001"), false},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, tc.api.route)
			s := credentialScopeSchema(t)
			state := tfsdk.State{Schema: s, Raw: credentialScopeValue(t, s, tc.prior, nil)}
			resp := &resource.ReadResponse{State: state}
			(&resourceStackweaverAnsibleCredential{config: ConfiguredClient{Stackweaver: c}}).Read(t.Context(), resource.ReadRequest{State: state}, resp)
			var m modelStackweaverAnsibleCredential
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &m)...)
			if resp.Diagnostics.HasError() || !m.ProjectID.Equal(tc.project) || m.OrganizationWide.ValueBool() != tc.wide || m.OrganizationWide.IsNull() {
				t.Errorf("read = %v: project %s, organization-wide %s; want %s, %t", resp.Diagnostics, m.ProjectID, m.OrganizationWide, tc.project, tc.wide)
			}
		})
	}
}

// Terraform plans a replacement a second time without the prior state. A replacement that names no project
// would go to the default project, so it is refused unless the old credential was there.
func TestCredentialScopeReplacement(t *testing.T) {
	unknown := updateUnknown{}
	for name, tc := range map[string]struct {
		priorProject, priorWide any
		organization            string
		wide                    any // configured
		wantProject, wantWide   any
		refused                 bool
	}{
		"in a project":               {scopeProjectA, false, "acme", nil, nil, nil, true},
		"in the default project":     {scopeProjectB, false, "acme", nil, unknown, unknown, false},
		"in a project that is gone":  {"cccccccc-0000-4000-8000-000000000003", false, "acme", nil, nil, nil, true},
		"organization-wide":          {nil, true, "acme", nil, nil, nil, true},
		"wide set to false":          {nil, true, "acme", false, unknown, false, false},
		"in another organization":    {scopeProjectA, false, "other", nil, unknown, unknown, false},
		"made organization-wide":     {scopeProjectA, false, "acme", true, nil, true, false},
		"in a project, wide = false": {scopeProjectA, false, "acme", false, nil, nil, true},
		"state of an earlier one":    {nil, nil, "acme", nil, unknown, unknown, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := credentialScopeSchema(t)
			raw := func(organization, typ string, project, wide any) tftypes.Value {
				return updateValue(t, s, map[string]any{"organization": organization, "name": "n", "credential_type": typ, "project_id": project, "organization_wide": wide})
			}
			c, _ := newPlatformDataTestClient(t, func(r *http.Request) (int, string) {
				names := map[string]string{"/api/v2/projects/" + scopeProjectA: "web", "/api/v2/projects/" + scopeProjectB: "default"}
				if name := names[r.URL.Path]; name != "" {
					return 200, fmt.Sprintf(`{"data":{"id":"p","type":"projects","attributes":{"name":%q}}}`, name)
				}
				return 404, `{"errors":[{"status":"404","title":"Not Found"}]}`
			})
			r := &resourceStackweaverAnsibleCredential{config: ConfiguredClient{Stackweaver: c}}
			config := tfsdk.Config{Schema: s, Raw: raw(tc.organization, "ssh", nil, tc.wide)}
			first := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: raw(tc.organization, "ssh", tc.priorProject, tc.priorWide)}}
			setTestPrivate(t, first)
			r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{Config: config, Plan: first.Plan, State: tfsdk.State{Schema: s, Raw: raw("acme", "vault", tc.priorProject, tc.priorWide)}}, first)
			if first.Diagnostics.HasError() {
				t.Fatalf("first plan call: %v", first.Diagnostics)
			}
			second := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: raw(tc.organization, "ssh", unknown, unknown)}}
			r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{Config: config, Plan: second.Plan, Private: first.Private,
				State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}}, second)
			if second.Diagnostics.HasError() != tc.refused {
				t.Fatalf("second plan call = %v, want it refused %t", second.Diagnostics, tc.refused)
			}
			if want := raw(tc.organization, "ssh", tc.wantProject, tc.wantWide); !tc.refused && !second.Plan.Raw.Equal(want) {
				t.Errorf("planned %s, %v; want %s", second.Plan.Raw, second.Diagnostics, want)
			}
		})
	}
}
