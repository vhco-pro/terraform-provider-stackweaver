// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// updateDocument runs r's Update against a fake API and returns the attributes and relationships of the
// PATCH it sent. state holds the prior values; plan overrides them. Every other attribute is null. The API
// answers a name that another writer set meanwhile, and the state after the update must still match the plan.
func updateDocument(t *testing.T, r resource.ResourceWithConfigure, typ string, state, plan map[string]any) (attributes, relationships map[string]any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPatch {
			var doc struct {
				Data struct {
					Attributes    map[string]any `json:"attributes"`
					Relationships map[string]any `json:"relationships"`
				} `json:"data"`
			}
			body, _ := io.ReadAll(req.Body)
			if err := json.Unmarshal(body, &doc); err != nil {
				t.Errorf("PATCH body %s: %v", body, err)
			}
			attributes, relationships = doc.Data.Attributes, doc.Data.Relationships
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = fmt.Fprintf(w, `{"data":{"id":"x-1","type":%q,"attributes":{"name":"renamed by another writer","key":"renamed","category":"terraform"}}}`, typ)
	}))
	defer srv.Close()
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r.Configure(ctx, resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)

	merged := map[string]any{"id": "x-1"}
	for k, v := range state {
		merged[k] = v
	}
	prior := updateValue(t, sr.Schema, merged)
	for k, v := range plan {
		merged[k] = v
	}
	planned := updateValue(t, sr.Schema, merged)
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: prior}}
	r.Update(ctx, resource.UpdateRequest{
		State:  tfsdk.State{Schema: sr.Schema, Raw: prior},
		Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: planned},
		Config: tfsdk.Config{Schema: sr.Schema, Raw: planned},
	}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("update: %v", resp.Diagnostics)
	}
	var want, got map[string]tftypes.Value
	if err := errors.Join(planned.As(&want), resp.State.Raw.As(&got)); err != nil {
		t.Fatal(err)
	}
	for name, v := range want {
		if v.IsFullyKnown() && !v.Equal(got[name]) {
			t.Errorf("%s = %s after the update, want the planned %s", name, got[name], v)
		}
	}
	return attributes, relationships
}

// updateUnknown marks an attribute the plan left unknown.
type updateUnknown struct{}

func updateValue(t *testing.T, s schema.Schema, values map[string]any) tftypes.Value {
	t.Helper()
	obj, ok := s.Type().TerraformType(context.Background()).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	out := make(map[string]tftypes.Value, len(obj.AttributeTypes))
	for name, typ := range obj.AttributeTypes {
		v := values[name]
		if v == (updateUnknown{}) {
			v = tftypes.UnknownValue
		}
		out[name] = tftypes.NewValue(typ, v)
	}
	for name := range values {
		if _, ok := obj.AttributeTypes[name]; !ok {
			t.Fatalf("the schema has no attribute %s", name)
		}
	}
	return tftypes.NewValue(obj, out)
}

// TestAnsibleUpdateSendsOnlyChanges pins what an update sends: a known planned value that differs from
// state, and nothing for an unknown one. The API stores an empty string it is sent.
func TestAnsibleUpdateSendsOnlyChanges(t *testing.T) {
	configurable := func(r resource.Resource) resource.ResourceWithConfigure {
		c, ok := r.(resource.ResourceWithConfigure)
		if !ok {
			t.Fatalf("%T has no Configure", r)
		}
		return c
	}
	for name, tc := range map[string]struct {
		resource          resource.Resource
		typ               string
		state, plan       map[string]any
		wantAttributes    map[string]any
		wantRelationships map[string]any
	}{
		"playbook, unknown values": {
			resource: NewAnsiblePlaybookResource(), typ: "ansible-playbooks",
			state: map[string]any{"name": "a", "vcs_branch": "main", "playbook_path": "site.yml", "description": "d", "source_mode": "cached", "vcs_connection_id": "c-1"},
			plan: map[string]any{"name": "b", "vcs_branch": updateUnknown{}, "playbook_path": updateUnknown{}, "description": updateUnknown{},
				"source_mode": updateUnknown{}, "vcs_connection_id": updateUnknown{}},
			wantAttributes: map[string]any{"name": "b"},
		},
		"playbook, removed connection": {
			resource: NewAnsiblePlaybookResource(), typ: "ansible-playbooks",
			state:             map[string]any{"name": "a", "vcs_connection_id": "c-1"},
			plan:              map[string]any{"vcs_connection_id": ""},
			wantAttributes:    map[string]any{},
			wantRelationships: map[string]any{"vcs-connection": map[string]any{"data": map[string]any{"type": "vcs-connections", "id": ""}}},
		},
		"inventory source, unknown values": {
			resource: NewAnsibleInventorySourceResource(), typ: "ansible-inventory-sources",
			state:          map[string]any{"name": "a", "description": "d", "hostname_var": "public_ip", "config": `{"regions":["x"]}`, "enabled": false, "credential_id": "cr-1"},
			plan:           map[string]any{"name": "b", "description": updateUnknown{}, "hostname_var": updateUnknown{}, "config": updateUnknown{}, "enabled": updateUnknown{}},
			wantAttributes: map[string]any{"name": "b"},
		},
		"inventory source, removed values": {
			resource: NewAnsibleInventorySourceResource(), typ: "ansible-inventory-sources",
			state:          map[string]any{"name": "a", "config": `{"regions":["x"]}`, "credential_id": "cr-1", "overwrite": true},
			plan:           map[string]any{"config": "{}", "credential_id": nil, "overwrite": false},
			wantAttributes: map[string]any{"config": map[string]any{}, "credential-id": "", "overwrite": false},
		},
		"job template, removed pool": {
			resource: NewAnsibleJobTemplateResource(), typ: "ansible-job-templates",
			state:             map[string]any{"name": "a", "agent_pool_id": "p-1", "become_enabled": true},
			plan:              map[string]any{"agent_pool_id": nil, "become_enabled": false},
			wantAttributes:    map[string]any{"become-enabled": false},
			wantRelationships: map[string]any{"agent-pool": map[string]any{"data": map[string]any{"type": "agent-pools", "id": ""}}},
		},
		"variable, unknown sensitive": {
			resource: NewAnsibleJobTemplateVariableResource(), typ: "vars",
			state:          map[string]any{"job_template_id": "t-1", "key": "k", "value": "v", "sensitive": true, "category": "env"},
			plan:           map[string]any{"category": "terraform", "sensitive": updateUnknown{}},
			wantAttributes: map[string]any{"category": "terraform"},
		},
		"notification template, unknown description": {
			resource: NewAnsibleNotificationTemplateResource(), typ: "ansible-notification-templates",
			state:          map[string]any{"name": "a", "type": "webhook", "description": "d", "config": `{"url":"u"}`, "secret": "s"},
			plan:           map[string]any{"name": "b", "description": updateUnknown{}},
			wantAttributes: map[string]any{"name": "b"},
		},
		"notification template, changed config": {
			resource: NewAnsibleNotificationTemplateResource(), typ: "ansible-notification-templates",
			state:          map[string]any{"name": "a", "type": "webhook", "config": `{"url":"u"}`, "secret": "s"},
			plan:           map[string]any{"config": `{"url":"w"}`},
			wantAttributes: map[string]any{"config": map[string]any{"url": "w"}},
		},
		"notification template, changed config without a secret": {
			resource: NewAnsibleNotificationTemplateResource(), typ: "ansible-notification-templates",
			state:          map[string]any{"name": "a", "type": "teams", "config": `{"url":"u"}`},
			plan:           map[string]any{"config": `{"url":"w"}`},
			wantAttributes: map[string]any{"config": map[string]any{"url": "w"}},
		},
		"notification template, respelled config": {
			resource: NewAnsibleNotificationTemplateResource(), typ: "ansible-notification-templates",
			state:          map[string]any{"name": "a", "type": "webhook", "config": `{"url":"u"}`, "secret": "s"},
			plan:           map[string]any{"config": `{ "url": "u" }`},
			wantAttributes: map[string]any{},
		},
		"notification template, removed secret and config": {
			resource: NewAnsibleNotificationTemplateResource(), typ: "ansible-notification-templates",
			state:          map[string]any{"name": "a", "type": "webhook", "config": `{"url":"u"}`, "secret": "s"},
			plan:           map[string]any{"config": "{}", "secret": nil},
			wantAttributes: map[string]any{"config": map[string]any{}, "secret": ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			attributes, relationships := updateDocument(t, configurable(tc.resource), tc.typ, tc.state, tc.plan)
			if !reflect.DeepEqual(attributes, tc.wantAttributes) {
				t.Errorf("attributes = %v, want %v", attributes, tc.wantAttributes)
			}
			if len(relationships)+len(tc.wantRelationships) > 0 && !reflect.DeepEqual(relationships, tc.wantRelationships) {
				t.Errorf("relationships = %v, want %v", relationships, tc.wantRelationships)
			}
		})
	}
}

// setTestPrivate gives the request or response that target points at an empty private state. The
// framework's type is internal, so it is built through reflection.
func setTestPrivate(t *testing.T, target any) privateSetter {
	t.Helper()
	field := reflect.ValueOf(target).Elem().FieldByName("Private")
	field.Set(reflect.New(field.Type().Elem()))
	private, ok := field.Interface().(privateSetter)
	if !ok {
		t.Fatalf("%T is not private state", field.Interface())
	}
	return private
}

// Terraform plans a replacement a second time without the prior state. A sensitive variable must not be
// recreated without protection because the configuration leaves sensitive out.
func TestAnsibleVariableReplacementNeedsSensitive(t *testing.T) {
	var sr resource.SchemaResponse
	r := &resourceStackweaverAnsibleJobTemplateVariable{}
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	for name, tc := range map[string]struct {
		private    string
		configured any
		refused    bool
	}{
		"first create":                   {"", nil, false},
		"was not sensitive":              {"false", nil, false},
		"was sensitive, left out":        {"true", nil, true},
		"was sensitive, set to true":     {"true", true, false},
		"was sensitive, set to false":    {"true", false, false},
		"was sensitive, unknown at plan": {"true", updateUnknown{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			raw := updateValue(t, sr.Schema, map[string]any{"job_template_id": "t-2", "key": "k", "value": "v", "sensitive": tc.configured})
			req := resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: sr.Schema, Raw: raw},
				Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: raw},
				State:  tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(raw.Type(), nil)},
			}
			private := setTestPrivate(t, &req)
			if tc.private != "" {
				if diags := private.SetKey(t.Context(), variablePrivateKey, []byte(tc.private)); diags.HasError() {
					t.Fatal(diags)
				}
			}
			resp := &resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(t.Context(), req, resp)
			if resp.Diagnostics.HasError() != tc.refused {
				t.Fatalf("plan = %v, want it refused %t", resp.Diagnostics, tc.refused)
			}
		})
	}
}

// The API ignores an empty value, so the update refuses it instead of recording it.
func TestAnsibleVariableLateEmptyCategory(t *testing.T) {
	r := &resourceStackweaverAnsibleJobTemplateVariable{}
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) { return 500, "" })
	r.config = ConfiguredClient{Stackweaver: c}
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	value := func(category string) tftypes.Value {
		return updateValue(t, sr.Schema, map[string]any{"id": "v-1", "job_template_id": "t-1", "key": "k", "value": "v", "category": category})
	}
	plan, state := tfsdk.Plan{Schema: sr.Schema, Raw: value("")}, tfsdk.State{Schema: sr.Schema, Raw: value("env")}
	updated := &resource.UpdateResponse{State: state}
	r.Update(t.Context(), resource.UpdateRequest{State: state, Plan: plan}, updated)
	created := &resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Plan: plan}, created)
	if !updated.Diagnostics.HasError() || !created.Diagnostics.HasError() || len(api.seen()) != 0 {
		t.Fatalf("update = %v, create = %v after %v, want two errors and no request", updated.Diagnostics, created.Diagnostics, api.seen())
	}
}

func TestAnsibleVariableDescriptionCannotBeEmptied(t *testing.T) {
	r := &resourceStackweaverAnsibleJobTemplateVariable{}
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) { return 500, "" })
	r.config = ConfiguredClient{Stackweaver: c}
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	value := func(description string) tftypes.Value {
		return updateValue(t, sr.Schema, map[string]any{"id": "v-1", "job_template_id": "t-1", "key": "k", "value": "v", "description": description})
	}
	state := tfsdk.State{Schema: sr.Schema, Raw: value("old")}
	resp := &resource.UpdateResponse{State: state}
	r.Update(t.Context(), resource.UpdateRequest{State: state, Plan: tfsdk.Plan{Schema: sr.Schema, Raw: value("")}}, resp)
	if !resp.Diagnostics.HasError() || len(api.seen()) != 0 || !resp.State.Raw.Equal(state.Raw) {
		t.Fatalf("update = %v after %v, want an error, no request and the state unchanged", resp.Diagnostics, api.seen())
	}
}

// The same for the value, which an imported sensitive variable has not in state.
func TestAnsibleVariableValueCannotBeEmptied(t *testing.T) {
	r := &resourceStackweaverAnsibleJobTemplateVariable{}
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) { return 500, "" })
	r.config = ConfiguredClient{Stackweaver: c}
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	value := func(v any) tftypes.Value {
		return updateValue(t, sr.Schema, map[string]any{"id": "v-1", "job_template_id": "t-1", "key": "k", "value": v, "sensitive": true})
	}
	// An imported sensitive variable has no value in state.
	for _, prior := range []tftypes.Value{value("v"), value(nil)} {
		state := tfsdk.State{Schema: sr.Schema, Raw: prior}
		resp := &resource.UpdateResponse{State: state}
		r.Update(t.Context(), resource.UpdateRequest{State: state, Plan: tfsdk.Plan{Schema: sr.Schema, Raw: value("")}}, resp)
		if !resp.Diagnostics.HasError() || len(api.seen()) != 0 || !resp.State.Raw.Equal(prior) {
			t.Fatalf("update = %v after %v, want an error, no request and the state unchanged", resp.Diagnostics, api.seen())
		}
	}
}

// Reads tell only whether a secret is set. State must differ from the configuration when Stackweaver holds
// a secret that state does not know, or holds none where state has one.
func TestNotificationSecretState(t *testing.T) {
	null, known, empty, marker := types.StringNull(), types.StringValue("s"), types.StringValue(""), types.StringValue(notificationSecretUnknown)
	for name, tc := range map[string]struct {
		prior types.String
		set   bool
		want  types.String
	}{
		"none anywhere":                 {null, false, null},
		"known":                         {known, true, known},
		"removed outside Terraform":     {known, false, null},
		"left behind or imported":       {null, true, marker},
		"configured empty, none stored": {empty, false, empty},
		"configured empty, one stored":  {empty, true, marker},
		"still unknown":                 {marker, true, marker},
		"unknown one removed":           {marker, false, null},
	} {
		if got := notificationSecretState(tc.prior, tc.set); !got.Equal(tc.want) {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

// The API answers canonical ids and JSON; the configured spelling of the same value stays.
func TestAnsibleSourceKeepsSpelling(t *testing.T) {
	const id = "a128bbf5-a525-4142-a7d7-ca44cfdc9ab2"
	upper := strings.ToUpper(id)
	m := modelStackweaverAnsibleInventorySource{InventoryID: types.StringValue(upper), CredentialID: types.StringValue(upper), Config: types.StringValue(`{ "b": 1, "a": [2] }`)}
	m.applyServer(&stackweaver.AnsibleInventorySource{InventoryID: id, CredentialID: id, Config: `{"a":[2],"b":1}`})
	if m.InventoryID.ValueString() != upper || m.CredentialID.ValueString() != upper || m.Config.ValueString() != `{ "b": 1, "a": [2] }` {
		t.Errorf("model = %s %s %s, want the configured spellings", m.InventoryID, m.CredentialID, m.Config)
	}
	m.applyServer(&stackweaver.AnsibleInventorySource{InventoryID: id, Config: `{"a":[3]}`})
	if !m.CredentialID.IsNull() || m.Config.ValueString() != `{"a":[3]}` {
		t.Errorf("model = %s %s, want the API's changed values", m.CredentialID, m.Config)
	}
	p := modelFromPlaybook(&stackweaver.AnsiblePlaybook{ProjectID: id, VCSConnectionID: id}, modelStackweaverAnsiblePlaybook{ProjectID: types.StringValue(upper), VCSConnectionID: types.StringValue(upper)})
	if p.ProjectID.ValueString() != upper || p.VCSConnectionID.ValueString() != upper {
		t.Errorf("playbook = %s %s, want the configured spellings", p.ProjectID, p.VCSConnectionID)
	}
}

// State from an earlier provider holds no private state, and a plan without a refresh adds none: the first
// plan call of a replacement records the sensitivity for the second.
func TestAnsibleVariableReplacementAfterUpgrade(t *testing.T) {
	r := &resourceStackweaverAnsibleJobTemplateVariable{}
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	raw := func(template string, sensitive any) tftypes.Value {
		return updateValue(t, sr.Schema, map[string]any{"job_template_id": template, "key": "k", "value": "v", "sensitive": sensitive})
	}
	config := tfsdk.Config{Schema: sr.Schema, Raw: raw("t-2", nil)}
	first := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: sr.Schema, Raw: raw("t-2", true)}}
	setTestPrivate(t, first)
	r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{Config: config, Plan: first.Plan, State: tfsdk.State{Schema: sr.Schema, Raw: raw("t-1", true)}}, first)
	if first.Diagnostics.HasError() {
		t.Fatal(first.Diagnostics)
	}
	req := resource.ModifyPlanRequest{Config: config, Plan: tfsdk.Plan{Schema: sr.Schema, Raw: raw("t-2", updateUnknown{})},
		State: tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(config.Raw.Type(), nil)}, Private: first.Private}
	second := &resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(t.Context(), req, second)
	if !second.Diagnostics.HasError() {
		t.Fatal("the second plan call accepted the replacement without an explicit sensitive argument")
	}
}

// A constructed inventory keeps at least one input, and the plan says so.
func TestAnsibleInventoryKeepsAnInput(t *testing.T) {
	r := &resourceStackweaverAnsibleInventory{}
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	list := func(ids ...string) []tftypes.Value {
		out := []tftypes.Value{}
		for _, id := range ids {
			out = append(out, tftypes.NewValue(tftypes.String, id))
		}
		return out
	}
	for name, tc := range map[string]struct {
		had, planned any
		typ          any
		refused      bool
	}{
		"kept":                     {list("a", "b"), list("a"), "constructed", false},
		"removed":                  {list("a"), nil, "constructed", true},
		"emptied":                  {list("a"), list(), "constructed", true},
		"never had one":            {nil, nil, "constructed", false},
		"unknown":                  {list("a"), updateUnknown{}, "constructed", false},
		"replaced by another type": {list("a"), nil, "static", false},
		"type unknown":             {list("a"), nil, updateUnknown{}, false},
	} {
		raw := func(typ, inputs any) tftypes.Value {
			return updateValue(t, sr.Schema, map[string]any{"type": typ, "input_inventory_ids": inputs})
		}
		plan := tfsdk.Plan{Schema: sr.Schema, Raw: raw(tc.typ, tc.planned)}
		resp := &resource.ModifyPlanResponse{Plan: plan}
		r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{Config: tfsdk.Config{Schema: sr.Schema, Raw: raw(tc.typ, tc.planned)}, Plan: plan, State: tfsdk.State{Schema: sr.Schema, Raw: raw("constructed", tc.had)}}, resp)
		if resp.Diagnostics.HasError() != tc.refused {
			t.Errorf("%s: plan = %v, want it refused %t", name, resp.Diagnostics, tc.refused)
		}
	}
}

// Values the API ignores or replaces are refused at plan instead of being reported as applied.
func TestAnsibleValidatorsRefuseIgnoredValues(t *testing.T) {
	for _, tc := range []struct {
		resource  resource.Resource
		attribute string
		value     string
		refused   bool
	}{
		{NewAnsiblePlaybookResource(), "source_mode", "typo", true},
		{NewAnsiblePlaybookResource(), "source_mode", "fresh", false},
		{NewAnsiblePlaybookResource(), "name", "", true},
		{NewAnsibleNotificationTemplateResource(), "name", "", true},
		{NewAnsibleNotificationTemplateResource(), "secret", notificationSecretUnknown, true},
		{NewAnsibleNotificationTemplateResource(), "secret", "", false},
		{NewAnsibleJobTemplateVariableResource(), "key", "", true},
		{NewAnsibleJobTemplateVariableResource(), "category", "", true},
		{NewAnsibleInventorySourceResource(), "config", "", true},
		{NewAnsibleInventorySourceResource(), "config", `{"account":9007199254740993}`, true},
		{NewAnsibleInventorySourceResource(), "config", `{"a":[{"b":1e999}]}`, true},
		{NewAnsibleInventorySourceResource(), "config", `{"account":"9007199254740993","ratio":0.10,"n":1.0e-301,"m":100000000000000000000000}`, false},
		{NewAnsibleNotificationTemplateResource(), "config", `{"id":9007199254740993}`, true},
		{NewAnsibleNotificationTemplateResource(), "config", `{"port":587}`, false},
	} {
		var sr resource.SchemaResponse
		tc.resource.Schema(t.Context(), resource.SchemaRequest{}, &sr)
		attribute, ok := sr.Schema.Attributes[tc.attribute].(schema.StringAttribute)
		if !ok {
			t.Fatalf("%T has no string attribute %s", tc.resource, tc.attribute)
		}
		resp := &validator.StringResponse{}
		for _, v := range attribute.Validators {
			v.ValidateString(t.Context(), validator.StringRequest{Path: path.Root(tc.attribute), ConfigValue: types.StringValue(tc.value)}, resp)
		}
		for _, d := range resp.Diagnostics {
			if tc.attribute == "config" && tc.value != "" && (strings.Contains(d.Summary()+d.Detail(), "740993") || strings.Contains(d.Summary()+d.Detail(), "1e999")) {
				t.Errorf("%T: the refusal shows the configured number: %s: %s", tc.resource, d.Summary(), d.Detail())
			}
		}
		if resp.Diagnostics.HasError() != tc.refused {
			t.Errorf("%T: %s = %q: %v, want it refused %t", tc.resource, tc.attribute, tc.value, resp.Diagnostics, tc.refused)
		}
	}
}

// Two spellings of a number are equal, and a number the server rounded is not.
func TestJSONSemanticEqualNumbers(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{`{"a":1.0,"b":[1e2]}`, `{"b":[100],"a":1}`, true},
		{`{"a":9007199254740993}`, `{"a":9007199254740992}`, false},
		{`{"a":0.1}`, `{"a":0.10}`, true},
		{`{"a":1e999999999}`, `{"a":1e999999999}`, true},
		{`{"a":1e-999999999}`, `{"a":0}`, false},
		{`{"a":1.0e-301}`, `{"a":1e-301}`, true},
		{`{"a":-0.0}`, `{"a":0}`, true},
		{`{"a":-12.50E+1}`, `{"a":-125}`, true},
		{`{"a":12}`, `{"a":120}`, false},
		{`{"a":1e99999999999999999999}`, `{"a":1e99999999999999999999}`, true},
		{`{"a":10e9223372036854775807}`, `{"a":1e-9223372036854775808}`, false},
		{`{"a":10e9223372036854775807}`, `{"a":1e9223372036854775808}`, true},
		{`{"a":"1"}`, `{"a":1}`, false},
		{`{"a":1} x`, `{"a":1}`, false},
	} {
		if got := jsonSemanticEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("jsonSemanticEqual(%s, %s) = %t, want %t", tc.a, tc.b, got, tc.want)
		}
	}
}

// A changed config goes without the unchanged secret, so a value set in Stackweaver meanwhile stays. When
// Stackweaver refuses the config without the secret, the configured one is added. The marker of a secret
// that state does not know is never sent.
func TestNotificationSecretFollowsConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		secret  any
		refuses bool
		want    []any // the secret of each request, nil when absent
		fails   bool
	}{
		"accepted":                     {"s", false, []any{nil}, false},
		"refused":                      {"s", true, []any{nil, "s"}, false},
		"accepted, secret not known":   {notificationSecretUnknown, false, []any{nil}, false},
		"refused, secret not known":    {notificationSecretUnknown, true, []any{nil}, true},
		"refused, no secret in config": {nil, true, []any{nil}, true},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []any
			c, _ := newPlatformDataTestClient(t, func(r *http.Request) (int, string) {
				var doc struct {
					Data struct{ Attributes map[string]any }
				}
				if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
					return 400, err.Error()
				}
				secret, has := doc.Data.Attributes["secret"]
				sent = append(sent, secret)
				if tc.refuses && !has {
					return 422, `{"errors":[{"status":"422","detail":"Send the secret again."}]}`
				}
				return 200, `{"data":{"type":"ansible-notification-templates","id":"n-1","attributes":{"name":"a","notification-type":"webhook","config":{"url":"w"},"has-secret":true}}}`
			})
			r := &resourceStackweaverAnsibleNotificationTemplate{config: ConfiguredClient{Stackweaver: c}}
			var sr resource.SchemaResponse
			r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
			value := func(url string) tftypes.Value {
				return updateValue(t, sr.Schema, map[string]any{"id": "n-1", "name": "a", "type": "webhook", "config": `{"url":"` + url + `"}`, "secret": tc.secret})
			}
			state := tfsdk.State{Schema: sr.Schema, Raw: value("u")}
			resp := &resource.UpdateResponse{State: state}
			r.Update(t.Context(), resource.UpdateRequest{State: state, Plan: tfsdk.Plan{Schema: sr.Schema, Raw: value("w")}}, resp)
			if resp.Diagnostics.HasError() != tc.fails || !reflect.DeepEqual(sent, tc.want) {
				t.Fatalf("update = %v with secrets %v, want an error %t and secrets %v", resp.Diagnostics, sent, tc.fails, tc.want)
			}
		})
	}
}

// ignore_changes on secret carries the marker of an unknown secret into a replacement.
func TestNotificationCreateRefusesUnknownSecret(t *testing.T) {
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) { return 500, "" })
	r := &resourceStackweaverAnsibleNotificationTemplate{config: ConfiguredClient{Stackweaver: c, Organization: "o"}}
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Plan: tfsdk.Plan{Schema: sr.Schema, Raw: updateValue(t, sr.Schema, map[string]any{
		"name": "a", "type": "email", "config": "{}", "secret": notificationSecretUnknown,
	})}}, resp)
	if !resp.Diagnostics.HasError() || len(api.seen()) != 0 {
		t.Fatalf("create = %v after %v, want an error and no request", resp.Diagnostics, api.seen())
	}
}

// Turning callbacks off discards the key and turning them on creates one. The key is unknown in those
// plans, and stays known in every other.
func TestAnsibleHostConfigKeyPlan(t *testing.T) {
	r := &resourceStackweaverAnsibleJobTemplate{}
	var sr resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
	for name, tc := range map[string]struct {
		was, now any
		key      string
		unknown  bool
	}{
		"turned on":                {false, true, "", true},
		"turned off":               {true, false, "key-1", true},
		"stays on":                 {true, true, "key-1", false},
		"stays off":                {false, false, "", false},
		"on or off known at apply": {true, updateUnknown{}, "key-1", true},
		"on without a key":         {true, true, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			values := func(allow any, limit string) tftypes.Value {
				return updateValue(t, sr.Schema, map[string]any{"id": "t-1", "name": "t", "limit": limit, "allow_callbacks": allow, "host_config_key": tc.key})
			}
			plan := tfsdk.Plan{Schema: sr.Schema, Raw: values(tc.now, "web")}
			resp := &resource.ModifyPlanResponse{Plan: plan}
			r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{State: tfsdk.State{Schema: sr.Schema, Raw: values(tc.was, "")}, Plan: plan}, resp)
			var key types.String
			resp.Diagnostics.Append(resp.Plan.GetAttribute(t.Context(), path.Root("host_config_key"), &key)...)
			if resp.Diagnostics.HasError() || key.IsUnknown() != tc.unknown || (!tc.unknown && key.ValueString() != tc.key) {
				t.Fatalf("host_config_key = %s, %v; want it unknown %t", key, resp.Diagnostics, tc.unknown)
			}
		})
	}
}

// The key launches the template and a channel's config can hold a credential, so plans hide both.
func TestAnsibleSensitiveAttributes(t *testing.T) {
	for _, tc := range []struct {
		resource  resource.Resource
		attribute string
	}{{NewAnsibleJobTemplateResource(), "host_config_key"}, {NewAnsibleNotificationTemplateResource(), "config"}, {NewAnsibleNotificationTemplateResource(), "secret"}} {
		var sr resource.SchemaResponse
		tc.resource.Schema(t.Context(), resource.SchemaRequest{}, &sr)
		if !sr.Schema.Attributes[tc.attribute].IsSensitive() {
			t.Errorf("%T: %s is not sensitive", tc.resource, tc.attribute)
		}
	}
}
