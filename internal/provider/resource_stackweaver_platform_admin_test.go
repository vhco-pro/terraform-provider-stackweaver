// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// platformAdminTestUser is one user the fake admin users API knows.
type platformAdminTestUser struct {
	id       string
	email    string
	admin    bool
	declared bool
}

// platformAdminTestAPI fakes the admin users routes. forbidden answers every route with the
// detail-less 404 a caller without the role gets.
type platformAdminTestAPI struct {
	mu        sync.Mutex
	users     []*platformAdminTestUser
	forbidden bool
	// hidden leaves the last administrator out of the listing, as paging does while the listing changes.
	hidden   bool
	requests []string
}

func (a *platformAdminTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r.Method+" "+r.URL.RequestURI())
	w.Header().Set("Content-Type", "application/vnd.api+json")
	reply := func(status int, body string) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
	if a.forbidden {
		reply(404, `{"errors":[{"status":"404","title":"Not Found"}]}`)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users" {
		q := r.URL.Query().Get("q")
		admins := r.URL.Query().Get("filter[admin]") == "true"
		data := []string{}
		for _, u := range a.users {
			if (admins && u.admin) || (!admins && strings.EqualFold(u.email, q)) {
				data = append(data, platformAdminTestUserDoc(u))
			}
		}
		if admins && a.hidden {
			data = data[:len(data)-1]
		}
		reply(200, `{"data":[`+strings.Join(data, ",")+`],"meta":{"pagination":{"current-page":1,"page-size":20,"prev-page":null,"next-page":null,"total-pages":1,"total-count":`+fmt.Sprint(len(data))+`}}}`)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v2/admin/users/"), "/")
	if r.Method != http.MethodPost || len(parts) != 3 || parts[1] != "actions" {
		reply(404, `{"errors":[{"status":"404","title":"Not Found"}]}`)
		return
	}
	var target *platformAdminTestUser
	for _, u := range a.users {
		if u.id == parts[0] {
			target = u
		}
	}
	switch {
	case target == nil:
		reply(404, `{"errors":[{"status":"404","title":"Not Found","detail":"User not found, or client is not an administrator."}]}`)
	case parts[2] == "grant_admin" && target.admin:
		reply(400, `{"errors":[{"status":"400","title":"Bad Request","detail":"User is already an administrator."}]}`)
	case parts[2] == "grant_admin":
		target.admin = true
		reply(200, `{"data":`+platformAdminTestUserDoc(target)+`}`)
	case parts[2] == "revoke_admin" && target.declared:
		reply(422, `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"platform administrator is declared by the deployment configuration (STACKWEAVER_PLATFORM_ADMINS) and cannot be revoked here"}]}`)
	case parts[2] == "revoke_admin" && !target.admin:
		reply(400, `{"errors":[{"status":"400","title":"Bad Request","detail":"User is not an administrator."}]}`)
	default:
		target.admin = false
		reply(200, `{"data":`+platformAdminTestUserDoc(target)+`}`)
	}
}

func (a *platformAdminTestAPI) seen() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.requests...)
}

func platformAdminTestUserDoc(u *platformAdminTestUser) string {
	return fmt.Sprintf(`{"id":%q,"type":"users","attributes":{"username":%q,"email":%q,"is-admin":%t,"platform-admin-declared":%t}}`, u.id, u.email, u.email, u.admin, u.declared)
}

// newPlatformAdminTestResource returns the resource wired to a fake admin users API.
func newPlatformAdminTestResource(t *testing.T, api *platformAdminTestAPI) *resourceStackweaverPlatformAdmin {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "fixture-api-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, ok := NewPlatformAdminResource().(*resourceStackweaverPlatformAdmin)
	if !ok {
		t.Fatal("NewPlatformAdminResource does not return *resourceStackweaverPlatformAdmin")
	}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
	return r
}

func platformAdminTestSchema(t *testing.T) schema.Schema {
	t.Helper()
	var resp resource.SchemaResponse
	NewPlatformAdminResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp.Schema
}

// platformAdminTestValue builds an object value of the schema; attributes not in vals are null.
func platformAdminTestValue(t *testing.T, s schema.Schema, vals map[string]tftypes.Value) tftypes.Value {
	t.Helper()
	typ, ok := s.Type().TerraformType(context.Background()).(tftypes.Object)
	if !ok {
		t.Fatal("schema type is not an object")
	}
	attrs := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := vals[name]; ok {
			attrs[name] = v
		} else {
			attrs[name] = tftypes.NewValue(at, nil)
		}
	}
	return tftypes.NewValue(typ, attrs)
}

func platformAdminTestNull(t *testing.T, s schema.Schema) tftypes.Value {
	t.Helper()
	return tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)
}

func platformAdminTestStr(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }

func platformAdminTestUnknownStr() tftypes.Value {
	return tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
}

// platformAdminTestCreatePlan is the planned value of a new resource with email.
func platformAdminTestCreatePlan(t *testing.T, s schema.Schema, email tftypes.Value) tftypes.Value {
	t.Helper()
	return platformAdminTestValue(t, s, map[string]tftypes.Value{
		"email":    email,
		"id":       platformAdminTestUnknownStr(),
		"user_id":  platformAdminTestUnknownStr(),
		"declared": tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
	})
}

// platformAdminTestState is the state of a managed administrator.
func platformAdminTestState(t *testing.T, s schema.Schema, email, id string, declared bool) tftypes.Value {
	t.Helper()
	return platformAdminTestValue(t, s, map[string]tftypes.Value{
		"email":    platformAdminTestStr(email),
		"id":       platformAdminTestStr(id),
		"user_id":  platformAdminTestStr(id),
		"declared": tftypes.NewValue(tftypes.Bool, declared),
	})
}

func platformAdminTestModifyPlan(t *testing.T, r *resourceStackweaverPlatformAdmin, email tftypes.Value) *resource.ModifyPlanResponse {
	t.Helper()
	s := platformAdminTestSchema(t)
	plan := platformAdminTestCreatePlan(t, s, email)
	config := platformAdminTestValue(t, s, map[string]tftypes.Value{"email": email})
	resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: plan}}
	r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: s, Raw: config},
		Plan:   tfsdk.Plan{Schema: s, Raw: plan},
		State:  tfsdk.State{Schema: s, Raw: platformAdminTestNull(t, s)},
	}, resp)
	return resp
}

func platformAdminTestCreate(t *testing.T, r *resourceStackweaverPlatformAdmin, email string) *resource.CreateResponse {
	t.Helper()
	s := platformAdminTestSchema(t)
	plan := platformAdminTestCreatePlan(t, s, platformAdminTestStr(email))
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: platformAdminTestNull(t, s)}}
	r.Create(context.Background(), resource.CreateRequest{
		Config: tfsdk.Config{Schema: s, Raw: platformAdminTestValue(t, s, map[string]tftypes.Value{"email": platformAdminTestStr(email)})},
		Plan:   tfsdk.Plan{Schema: s, Raw: plan},
	}, resp)
	return resp
}

func TestPlatformAdminPlanDeclaredUser(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-dec", email: "boot@example.com", admin: true, declared: true}}}
	r := newPlatformAdminTestResource(t, api)
	resp := platformAdminTestModifyPlan(t, r, platformAdminTestStr("boot@example.com"))
	if !resp.Diagnostics.HasError() {
		t.Fatal("planning a declared administrator succeeded, want a plan error")
	}
	if got := fmt.Sprint(resp.Diagnostics); !strings.Contains(got, "deployment declares") {
		t.Fatalf("plan error = %s, want it to say the deployment declares the user", got)
	}
}

func TestPlatformAdminPlanUnknownUser(t *testing.T) {
	r := newPlatformAdminTestResource(t, &platformAdminTestAPI{})
	resp := platformAdminTestModifyPlan(t, r, platformAdminTestStr("ghost@example.com"))
	if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), "ghost@example.com") {
		t.Fatalf("plan for an unknown user = %v, want an error naming the email", resp.Diagnostics)
	}
}

func TestPlatformAdminPlanMissingToken(t *testing.T) {
	r := newPlatformAdminTestResource(t, &platformAdminTestAPI{forbidden: true})
	resp := platformAdminTestModifyPlan(t, r, platformAdminTestStr("ops@example.com"))
	if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), "platform administrator checkbox") {
		t.Fatalf("plan with a token without the role = %v, want the missing-token error", resp.Diagnostics)
	}
}

func TestPlatformAdminDeclaredUserUnknownAtPlan(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-dec", email: "boot@example.com", admin: true, declared: true}}}
	r := newPlatformAdminTestResource(t, api)

	plan := platformAdminTestModifyPlan(t, r, platformAdminTestUnknownStr())
	if plan.Diagnostics.HasError() {
		t.Fatalf("plan with an email unknown at plan time = %v, want the check skipped", plan.Diagnostics)
	}
	if got := api.seen(); len(got) != 0 {
		t.Fatalf("requests at plan = %v, want none", got)
	}

	create := platformAdminTestCreate(t, r, "boot@example.com")
	if !create.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(create.Diagnostics), "deployment declares") {
		t.Fatalf("create of a declared administrator = %v, want the declared error", create.Diagnostics)
	}
	for _, req := range api.seen() {
		if strings.Contains(req, "grant_admin") {
			t.Fatalf("create sent %s for a declared administrator", req)
		}
	}
}

func TestPlatformAdminCreateAdoptsAdministrator(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-1", email: "ops@example.com", admin: true}}}
	r := newPlatformAdminTestResource(t, api)
	resp := platformAdminTestCreate(t, r, "Ops@Example.com")
	if resp.Diagnostics.HasError() {
		t.Fatalf("create on an existing administrator: %v", resp.Diagnostics)
	}
	var m modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(resp.State.Get(context.Background(), &m)...)
	if m.Email.ValueString() != "Ops@Example.com" || m.UserID.ValueString() != "u-1" || m.ID.ValueString() != "u-1" || m.Declared.ValueBool() {
		t.Fatalf("state = %+v, want the configured email, u-1, not declared", m)
	}
}

func TestPlatformAdminEmailCaseKeepsPriorValue(t *testing.T) {
	s := platformAdminTestSchema(t)
	a, ok := s.Attributes["email"].(schema.StringAttribute)
	if !ok {
		t.Fatal("email is not a string attribute")
	}
	run := func(state, config string) (types.String, bool) {
		req := planmodifier.StringRequest{
			Path:        path.Root("email"),
			StateValue:  types.StringValue(state),
			PlanValue:   types.StringValue(config),
			ConfigValue: types.StringValue(config),
			State:       tfsdk.State{Schema: s, Raw: platformAdminTestState(t, s, state, "u-1", false)},
			Plan:        tfsdk.Plan{Schema: s, Raw: platformAdminTestState(t, s, config, "u-1", false)},
		}
		replace := false
		for _, m := range a.PlanModifiers {
			resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
			m.PlanModifyString(context.Background(), req, resp)
			req.PlanValue = resp.PlanValue
			replace = replace || resp.RequiresReplace
		}
		return req.PlanValue, replace
	}

	if planned, replace := run("ops@example.com", "OPS@Example.COM"); replace || planned.ValueString() != "ops@example.com" {
		t.Fatalf("another letter case planned %q, replace %t; want the prior value and no replacement", planned.ValueString(), replace)
	}
	if planned, _ := run("ops@example.com", "dev@example.com"); planned.ValueString() != "dev@example.com" {
		t.Fatalf("another email planned %q", planned.ValueString())
	}
}

func TestPlatformAdminEmailValidation(t *testing.T) {
	s := platformAdminTestSchema(t)
	a, ok := s.Attributes["email"].(schema.StringAttribute)
	if !ok {
		t.Fatal("email is not a string attribute")
	}
	check := func(v string) bool {
		resp := &validator.StringResponse{}
		for _, val := range a.Validators {
			val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("email"), ConfigValue: types.StringValue(v)}, resp)
		}
		return !resp.Diagnostics.HasError()
	}
	if !check("ops@example.com") {
		t.Error("a full address was refused")
	}
	for _, bad := range []string{"ops", "Ops <ops@example.com>", "ops@example.com, dev@example.com", ""} {
		if check(bad) {
			t.Errorf("%q was accepted, want it refused", bad)
		}
	}
}

func TestPlatformAdminReadNowDeclared(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-1", email: "ops@example.com", admin: true, declared: true}}}
	r := newPlatformAdminTestResource(t, api)
	s := platformAdminTestSchema(t)
	state := platformAdminTestState(t, s, "Ops@Example.com", "u-1", false)
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: s, Raw: state}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: state}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	if resp.Diagnostics.WarningsCount() == 0 {
		t.Error("read of a now-declared administrator gave no warning")
	}
	if resp.State.Raw.IsNull() {
		t.Fatal("read removed a now-declared administrator from state")
	}
	var m modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(resp.State.Get(context.Background(), &m)...)
	if !m.Declared.ValueBool() || m.Email.ValueString() != "Ops@Example.com" {
		t.Fatalf("state = %+v, want declared = true and the configured email", m)
	}
}

func TestPlatformAdminReadRemovesFormerAdministrator(t *testing.T) {
	for name, api := range map[string]*platformAdminTestAPI{
		"no longer an administrator": {users: []*platformAdminTestUser{{id: "u-1", email: "ops@example.com"}}},
		"user gone":                  {},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPlatformAdminTestResource(t, api)
			s := platformAdminTestSchema(t)
			state := platformAdminTestState(t, s, "ops@example.com", "u-1", false)
			resp := &resource.ReadResponse{State: tfsdk.State{Schema: s, Raw: state}}
			platformAdminTestSetPrivate(t, resp, "u-1")
			r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: state}}, resp)
			if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
				t.Fatalf("read = %v, null state %t; want the resource removed", resp.Diagnostics, resp.State.Raw.IsNull())
			}
			if raw, diags := resp.Private.GetKey(context.Background(), platformAdminPrivateKey); diags.HasError() || string(raw) != `""` {
				t.Errorf("private entry %s, %v; want it cleared, so the next create is no replacement", raw, diags)
			}
		})
	}
}

func platformAdminTestRead(t *testing.T, r *resourceStackweaverPlatformAdmin, email, id string) (*resource.ReadResponse, modelStackweaverPlatformAdmin) {
	t.Helper()
	s := platformAdminTestSchema(t)
	state := platformAdminTestState(t, s, email, id, false)
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: s, Raw: state}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: state}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	var m modelStackweaverPlatformAdmin
	if !resp.State.Raw.IsNull() {
		resp.Diagnostics.Append(resp.State.Get(context.Background(), &m)...)
	}
	return resp, m
}

// The user id in state identifies the administrator: a changed address updates email, whoever has
// the old address now.
func TestPlatformAdminReadFollowsUserID(t *testing.T) {
	for name, others := range map[string][]*platformAdminTestUser{
		"old address unused":                        nil,
		"old address held by a plain user":          {{id: "u-2", email: "old@example.com"}},
		"old address held by another administrator": {{id: "u-2", email: "old@example.com", admin: true}},
	} {
		t.Run(name, func(t *testing.T) {
			api := &platformAdminTestAPI{users: append(others, &platformAdminTestUser{id: "u-1", email: "new@example.com", admin: true})}
			resp, m := platformAdminTestRead(t, newPlatformAdminTestResource(t, api), "old@example.com", "u-1")
			if resp.State.Raw.IsNull() {
				t.Fatal("read removed an administrator whose address changed")
			}
			if m.UserID.ValueString() != "u-1" || m.ID.ValueString() != "u-1" || m.Email.ValueString() != "new@example.com" {
				t.Fatalf("state = %+v, want user u-1 with the address new@example.com", m)
			}
		})
	}
}

// A former administrator is removed even when another administrator has the address now.
func TestPlatformAdminReadRemovesByUserID(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{
		{id: "u-1", email: "new@example.com"},
		{id: "u-2", email: "ops@example.com", admin: true},
	}}
	if resp, m := platformAdminTestRead(t, newPlatformAdminTestResource(t, api), "ops@example.com", "u-1"); !resp.State.Raw.IsNull() {
		t.Fatalf("state = %+v, want the resource removed", m)
	}
}

// A listing that fills a page may have missed a user, so it alone never drops the resource: a lookup of
// the address has to show that the same user lost the role.
func TestPlatformAdminReadFullPage(t *testing.T) {
	page := func(last *platformAdminTestUser) []*platformAdminTestUser {
		users := make([]*platformAdminTestUser, 0, 101)
		for i := range 100 {
			users = append(users, &platformAdminTestUser{id: fmt.Sprintf("a-%d", i), email: fmt.Sprintf("a%d@example.com", i), admin: true})
		}
		return append(users, last)
	}
	for name, tc := range map[string]struct {
		user        *platformAdminTestUser
		hidden      bool
		stateEmail  string
		kept, fails bool
	}{
		"listed":                                {&platformAdminTestUser{id: "u-1", email: "new@example.com", admin: true}, false, "old@example.com", true, false},
		"missed, found by address":              {&platformAdminTestUser{id: "u-1", email: "ops@example.com", admin: true}, true, "ops@example.com", true, false},
		"missed, address changed":               {&platformAdminTestUser{id: "u-1", email: "new@example.com", admin: true}, true, "old@example.com", true, true},
		"lost the role":                         {&platformAdminTestUser{id: "u-1", email: "ops@example.com"}, false, "ops@example.com", false, false},
		"address held by another administrator": {&platformAdminTestUser{id: "u-2", email: "ops@example.com", admin: true}, true, "ops@example.com", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPlatformAdminTestResource(t, &platformAdminTestAPI{users: page(tc.user), hidden: tc.hidden})
			s := platformAdminTestSchema(t)
			state := platformAdminTestState(t, s, tc.stateEmail, "u-1", false)
			resp := &resource.ReadResponse{State: tfsdk.State{Schema: s, Raw: state}}
			r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: state}}, resp)
			if resp.Diagnostics.HasError() != tc.fails || resp.State.Raw.IsNull() == tc.kept {
				t.Fatalf("read = %v, null state %t; want an error %t and the resource kept %t", resp.Diagnostics, resp.State.Raw.IsNull(), tc.fails, tc.kept)
			}
		})
	}
}

// platformAdminTestSetPrivate gives the request or response that target points at a private state holding
// the managed user's id. The framework's type is internal, so it is built through reflection.
func platformAdminTestSetPrivate(t *testing.T, target any, id string) {
	t.Helper()
	field := reflect.ValueOf(target).Elem().FieldByName("Private")
	field.Set(reflect.New(field.Type().Elem()))
	private, ok := field.Interface().(privateSetter)
	if !ok {
		t.Fatalf("%T is not private state", field.Interface())
	}
	if id != "" {
		if diags := platformAdminSetPrivate(context.Background(), private, id); diags.HasError() {
			t.Fatal(diags)
		}
	}
}

// Terraform plans a replacement twice, the second time without the prior state. An address that belonged
// to another user in the first call and is the managed user's own in the second must not be planned: with
// create_before_destroy the role would be granted and then revoked from the same user.
func TestPlatformAdminPlanReplacementSecondCall(t *testing.T) {
	r := newPlatformAdminTestResource(t, &platformAdminTestAPI{users: []*platformAdminTestUser{
		{id: "u-1", email: "ops@example.com", admin: true},
		{id: "u-2", email: "other@example.com"},
		{id: "u-3", email: "lost@example.com"},
	}})
	s := platformAdminTestSchema(t)
	for name, tc := range map[string]struct {
		email, managed string
		refused        bool
	}{
		"first create":                         {"other@example.com", "", false},
		"replacement by another user":          {"other@example.com", "u-1", false},
		"replacement by the managed user":      {"ops@example.com", "u-1", true},
		"create for an existing administrator": {"ops@example.com", "", false},
		"create after the role was lost":       {"lost@example.com", "u-3", false},
	} {
		t.Run(name, func(t *testing.T) {
			email := platformAdminTestStr(tc.email)
			req := resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: s, Raw: platformAdminTestValue(t, s, map[string]tftypes.Value{"email": email})},
				Plan:   tfsdk.Plan{Schema: s, Raw: platformAdminTestCreatePlan(t, s, email)},
				State:  tfsdk.State{Schema: s, Raw: platformAdminTestNull(t, s)},
			}
			platformAdminTestSetPrivate(t, &req, tc.managed)
			resp := &resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(context.Background(), req, resp)
			if resp.Diagnostics.HasError() != tc.refused {
				t.Fatalf("plan = %v, want it refused %t", resp.Diagnostics, tc.refused)
			}
		})
	}
}

// State from a provider that recorded no private state, planned without a refresh: the first plan call
// records the managed user, and the second, which gets that private state, refuses the same user.
func TestPlatformAdminPlanReplacementAfterUpgrade(t *testing.T) {
	r := newPlatformAdminTestResource(t, &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-1", email: "ops@example.com", admin: true}}})
	s := platformAdminTestSchema(t)
	email := platformAdminTestStr("ops@example.com")
	config := tfsdk.Config{Schema: s, Raw: platformAdminTestValue(t, s, map[string]tftypes.Value{"email": email})}
	prior := platformAdminTestState(t, s, "ops@example.com", "u-1", false)

	first := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: prior}}
	platformAdminTestSetPrivate(t, first, "")
	r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{Config: config, Plan: first.Plan, State: tfsdk.State{Schema: s, Raw: prior}}, first)
	if first.Diagnostics.HasError() {
		t.Fatalf("first plan: %v", first.Diagnostics)
	}

	req := resource.ModifyPlanRequest{
		Config: config, Plan: tfsdk.Plan{Schema: s, Raw: platformAdminTestCreatePlan(t, s, email)},
		State: tfsdk.State{Schema: s, Raw: platformAdminTestNull(t, s)}, Private: first.Private,
	}
	second := &resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(t.Context(), req, second)
	if !second.Diagnostics.HasError() {
		t.Fatal("the second plan call accepted a replacement by the managed user")
	}
}

// Create grants the role only to the user the plan named.
func TestPlatformAdminCreateChecksPlannedUser(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-1", email: "ops@example.com"}}}
	r := newPlatformAdminTestResource(t, api)
	planned := platformAdminTestModifyPlan(t, r, platformAdminTestStr("ops@example.com"))
	var m modelStackweaverPlatformAdmin
	planned.Diagnostics.Append(planned.Plan.Get(context.Background(), &m)...)
	if planned.Diagnostics.HasError() || m.UserID.ValueString() != "u-1" || m.ID.ValueString() != "u-1" {
		t.Fatalf("plan = %v, %+v; want user u-1 named", planned.Diagnostics, m)
	}

	api.users = []*platformAdminTestUser{{id: "u-2", email: "ops@example.com"}, {id: "u-1", email: "new@example.com"}}
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: planned.Plan.Schema, Raw: platformAdminTestNull(t, platformAdminTestSchema(t))}}
	r.Create(context.Background(), resource.CreateRequest{Plan: planned.Plan}, resp)
	if !resp.Diagnostics.HasError() || api.users[0].admin || api.users[1].admin {
		t.Fatalf("create = %v, administrators %t and %t; want an error and no grant", resp.Diagnostics, api.users[0].admin, api.users[1].admin)
	}
}

// State that holds only id still identifies the user by it, not by the address.
func TestPlatformAdminReadWithoutUserID(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{
		{id: "u-1", email: "new@example.com", admin: true},
		{id: "u-2", email: "old@example.com", admin: true},
	}}
	r := newPlatformAdminTestResource(t, api)
	s := platformAdminTestSchema(t)
	state := platformAdminTestValue(t, s, map[string]tftypes.Value{"email": platformAdminTestStr("old@example.com"), "id": platformAdminTestStr("u-1")})
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: s, Raw: state}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: state}}, resp)
	var m modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(resp.State.Get(context.Background(), &m)...)
	if resp.Diagnostics.HasError() || m.UserID.ValueString() != "u-1" {
		t.Fatalf("read = %v, state %+v; want user u-1", resp.Diagnostics, m)
	}
}

// An answer without an address leaves the known one in state.
func TestPlatformAdminReadKeepsEmailWithoutAnswer(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-1", admin: true}}}
	if _, m := platformAdminTestRead(t, newPlatformAdminTestResource(t, api), "ops@example.com", "u-1"); m.Email.ValueString() != "ops@example.com" {
		t.Fatalf("email = %q, want the known address", m.Email.ValueString())
	}
}

// An import knows only the address, so the read after it finds the user by the address.
func TestPlatformAdminReadAfterImport(t *testing.T) {
	r := newPlatformAdminTestResource(t, &platformAdminTestAPI{users: []*platformAdminTestUser{{id: "u-1", email: "ops@example.com", admin: true}}})
	s := platformAdminTestSchema(t)
	imported := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: platformAdminTestNull(t, s)}}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: "ops@example.com"}, imported)
	resp := &resource.ReadResponse{State: imported.State}
	r.Read(context.Background(), resource.ReadRequest{State: imported.State}, resp)
	var m modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(resp.State.Get(context.Background(), &m)...)
	if imported.Diagnostics.HasError() || resp.Diagnostics.HasError() || m.UserID.ValueString() != "u-1" {
		t.Fatalf("read after import = %v, state %+v; want user u-1", resp.Diagnostics, m)
	}
}

// A different address is checked at plan, before the managed user's role is revoked. The managed user's
// own new address, which a plan without a refresh still sees as different, updates in place: a
// replacement with create_before_destroy would grant the role and then revoke it from the same user.
func TestPlatformAdminPlanAddressChange(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{
		{id: "u-1", email: "new@example.com", admin: true},
		{id: "u-2", email: "other@example.com"},
	}}
	r := newPlatformAdminTestResource(t, api)
	s := platformAdminTestSchema(t)
	for name, tc := range map[string]struct {
		state         string
		plan          tftypes.Value
		replace, fail bool
	}{
		"same address":                   {"new@example.com", platformAdminTestStr("new@example.com"), false, false},
		"another user":                   {"new@example.com", platformAdminTestStr("other@example.com"), true, false},
		"nobody's address":               {"new@example.com", platformAdminTestStr("old@example.com"), true, true},
		"the managed user's new address": {"old@example.com", platformAdminTestStr("new@example.com"), false, false},
		"an address known only at apply": {"new@example.com", platformAdminTestUnknownStr(), false, true},
	} {
		t.Run(name, func(t *testing.T) {
			state := platformAdminTestState(t, s, tc.state, "u-1", false)
			plan := platformAdminTestValue(t, s, map[string]tftypes.Value{
				"email": tc.plan, "id": platformAdminTestStr("u-1"), "user_id": platformAdminTestStr("u-1"), "declared": tftypes.NewValue(tftypes.Bool, false),
			})
			resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: plan}}
			r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: s, Raw: platformAdminTestValue(t, s, map[string]tftypes.Value{"email": tc.plan})},
				Plan:   tfsdk.Plan{Schema: s, Raw: plan},
				State:  tfsdk.State{Schema: s, Raw: state},
			}, resp)
			if resp.Diagnostics.HasError() != tc.fail || (len(resp.RequiresReplace) > 0) != tc.replace {
				t.Fatalf("plan = %v, replace %v; want an error %t and a replacement %t", resp.Diagnostics, resp.RequiresReplace, tc.fail, tc.replace)
			}
			if tc.fail && !strings.Contains(fmt.Sprint(resp.Diagnostics), "manages the user whose address is new@example.com") {
				t.Errorf("error = %v, want the managed user named", resp.Diagnostics)
			}
		})
	}
}

// The in-place update records the new address and calls no API.
func TestPlatformAdminUpdateRecordsAddress(t *testing.T) {
	api := &platformAdminTestAPI{}
	r := newPlatformAdminTestResource(t, api)
	s := platformAdminTestSchema(t)
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: s, Raw: platformAdminTestNull(t, s)}}
	r.Update(context.Background(), resource.UpdateRequest{
		State: tfsdk.State{Schema: s, Raw: platformAdminTestState(t, s, "old@example.com", "u-1", false)},
		Plan:  tfsdk.Plan{Schema: s, Raw: platformAdminTestState(t, s, "new@example.com", "u-1", false)},
	}, resp)
	var m modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(resp.State.Get(context.Background(), &m)...)
	if resp.Diagnostics.HasError() || m.Email.ValueString() != "new@example.com" || m.UserID.ValueString() != "u-1" || len(api.seen()) != 0 {
		t.Fatalf("update = %v, state %+v, requests %v", resp.Diagnostics, m, api.seen())
	}
}

func platformAdminTestDelete(t *testing.T, r *resourceStackweaverPlatformAdmin, email, id string) *resource.DeleteResponse {
	t.Helper()
	s := platformAdminTestSchema(t)
	state := platformAdminTestState(t, s, email, id, false)
	resp := &resource.DeleteResponse{State: tfsdk.State{Schema: s, Raw: state}}
	r.Delete(context.Background(), resource.DeleteRequest{State: tfsdk.State{Schema: s, Raw: state}}, resp)
	return resp
}

func TestPlatformAdminDelete(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{
		{id: "u-1", email: "ops@example.com", admin: true},
		{id: "u-2", email: "plain@example.com"},
		{id: "u-3", email: "boot@example.com", admin: true, declared: true},
	}}
	r := newPlatformAdminTestResource(t, api)

	if resp := platformAdminTestDelete(t, r, "ops@example.com", "u-1"); resp.Diagnostics.HasError() {
		t.Errorf("revoke: %v", resp.Diagnostics)
	}
	if resp := platformAdminTestDelete(t, r, "plain@example.com", "u-2"); resp.Diagnostics.HasError() {
		t.Errorf("revoke on a non-administrator: %v, want success", resp.Diagnostics)
	}
	resp := platformAdminTestDelete(t, r, "boot@example.com", "u-3")
	if resp.Diagnostics.HasError() {
		t.Fatalf("revoke on a declared administrator: %v, want removal from state with a warning", resp.Diagnostics)
	}
	if resp.Diagnostics.WarningsCount() == 0 || !strings.Contains(fmt.Sprint(resp.Diagnostics), "deployment declares") {
		t.Fatalf("revoke on a declared administrator warned %v, want the role-kept warning", resp.Diagnostics)
	}
	if api.users[0].admin {
		t.Error("u-1 is still an administrator after delete")
	}
}

// A replacement with create_before_destroy destroys the old object after the new one adopted the same
// user, and Terraform tells the provider nothing about a tainted old object. The destroy keeps a role
// that the same apply granted, and only that one; a later apply, with a client of its own, revokes it.
func TestPlatformAdminDeleteKeepsRoleOfSameApply(t *testing.T) {
	api := &platformAdminTestAPI{users: []*platformAdminTestUser{
		{id: "u-1", email: "ops@example.com", admin: true},
		{id: "u-2", email: "other@example.com", admin: true},
	}}
	r := newPlatformAdminTestResource(t, api)
	if resp := platformAdminTestCreate(t, r, "ops@example.com"); resp.Diagnostics.HasError() {
		t.Fatalf("adopting the administrator: %v", resp.Diagnostics)
	}
	resp := platformAdminTestDelete(t, r, "ops@example.com", "u-1")
	if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 1 || !strings.Contains(resp.Diagnostics[0].Detail(), "this apply") {
		t.Errorf("deleting the old object answered %v, want a warning that this apply granted the role", resp.Diagnostics)
	}
	if !api.users[0].admin {
		t.Error("u-1 lost the role that the same apply granted")
	}
	if resp := platformAdminTestDelete(t, r, "other@example.com", "u-2"); len(resp.Diagnostics) != 0 || api.users[1].admin {
		t.Errorf("deleting another administrator: %v, still an administrator = %t", resp.Diagnostics, api.users[1].admin)
	}
	if resp := platformAdminTestDelete(t, newPlatformAdminTestResource(t, api), "ops@example.com", "u-1"); len(resp.Diagnostics) != 0 || api.users[0].admin {
		t.Errorf("deleting in a later apply: %v, still an administrator = %t", resp.Diagnostics, api.users[0].admin)
	}
}

func TestPlatformAdminImportByEmail(t *testing.T) {
	r := newPlatformAdminTestResource(t, &platformAdminTestAPI{})
	s := platformAdminTestSchema(t)
	resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: platformAdminTestNull(t, s)}}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: "ops@example.com"}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("import: %v", resp.Diagnostics)
	}
	var email types.String
	resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root("email"), &email)...)
	if email.ValueString() != "ops@example.com" {
		t.Fatalf("imported email = %q", email.ValueString())
	}
}

// --- acceptance tests ---

// testAccPlatformPreCheck skips unless TF_ACC and the connection and fixture variables are set,
// and returns the fixture values in the order named.
func testAccPlatformPreCheck(t *testing.T, fixtures ...string) []string {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("skipping: set TF_ACC to run this acceptance test")
	}
	return testAccRequireEnv(t, append([]string{"TFE_HOSTNAME", "TFE_TOKEN"}, fixtures...)...)[2:]
}

func testAccPlatformAdminConfig(token, email string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  token = %q
}

resource "stackweaver_platform_admin" "test" {
  email = %q
}
`, token, email)
}

// testAccPlatformAdminIsAdmin reads through the API whether the user with email is a platform
// administrator.
func testAccPlatformAdminIsAdmin(token, email string) (bool, error) {
	out, status, err := testAccAPIRaw(http.MethodGet, "/admin/users?q="+url.QueryEscape(email), nil, token)
	if err != nil {
		return false, err
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("admin lookup of %s: status %d: %v", email, status, out)
	}
	data, _ := out["data"].([]any)
	if len(data) == 0 {
		return false, fmt.Errorf("no user has the email %s", email)
	}
	first, _ := data[0].(map[string]any)
	attrs, _ := first["attributes"].(map[string]any)
	admin, _ := attrs["is-admin"].(bool)
	return admin, nil
}

func TestAccStackweaverPlatformAdmin_basic(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN", "STACKWEAVER_ACC_SECOND_USER_EMAIL")
	token, email := v[0], v[1]
	addr := "stackweaver_platform_admin.test"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy: func(*terraform.State) error {
			admin, err := testAccPlatformAdminIsAdmin(token, email)
			if err != nil {
				return err
			}
			if admin {
				return fmt.Errorf("%s is still a platform administrator after destroy", email)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccPlatformAdminConfig(token, email),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "email", email),
					tfresource.TestCheckResourceAttr(addr, "declared", "false"),
					tfresource.TestCheckResourceAttrSet(addr, "user_id"),
					func(*terraform.State) error {
						admin, err := testAccPlatformAdminIsAdmin(token, email)
						if err != nil {
							return err
						}
						if !admin {
							return fmt.Errorf("%s is not a platform administrator after apply", email)
						}
						return nil
					},
				),
			},
			{
				Config:   testAccPlatformAdminConfig(token, strings.ToUpper(email)),
				PlanOnly: true,
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateId:     email,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccStackweaverPlatformAdmin_declared(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN", "STACKWEAVER_ACC_DECLARED_ADMIN_EMAIL")
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config:      testAccPlatformAdminConfig(v[0], v[1]),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`deployment\s+declares`),
			},
		},
	})
}

// TestAccStackweaverPlatformAdmin_forbidden plans with STACKWEAVER_ACC_ORDINARY_TOKEN, a user token
// of a user who is not a platform administrator, and expects the missing-token error at plan.
// TFE_TOKEN is not used: on a slot it often belongs to the declared administrator.
func TestAccStackweaverPlatformAdmin_forbidden(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORDINARY_TOKEN", "STACKWEAVER_ACC_SECOND_USER_EMAIL")
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config:      testAccPlatformAdminConfig(v[0], v[1]),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`platform\s+administrator\s+checkbox`),
			},
		},
	})
}

// TestPlatformAdminComputedAttributesKeepState pins that the computed attributes keep their state
// values when the plan has no other change: a case-only email change keeps email from state, and
// declared and user_id must not become unknown with it, or the plan shows an update.
func TestPlatformAdminComputedAttributesKeepState(t *testing.T) {
	var resp resource.SchemaResponse
	NewPlatformAdminResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	declared, ok := resp.Schema.Attributes["declared"].(schema.BoolAttribute)
	if !ok || len(declared.PlanModifiers) == 0 {
		t.Errorf("declared has no plan modifier; a case-only email change plans it as known after apply")
	}
	userID, ok := resp.Schema.Attributes["user_id"].(schema.StringAttribute)
	if !ok || len(userID.PlanModifiers) == 0 {
		t.Errorf("user_id has no plan modifier")
	}
}
