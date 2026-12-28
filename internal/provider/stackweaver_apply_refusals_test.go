// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// refusalAPI counts the requests a resource sends; a refusal at apply must send none.
type refusalAPI struct {
	mu       sync.Mutex
	requests []string
}

func (a *refusalAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r.Method+" "+r.URL.Path)
	http.Error(w, `{"errors":[{"status":"500","title":"unexpected request"}]}`, http.StatusInternalServerError)
}

// configuredRefusalResource configures r against a refusalAPI and returns the API.
func configuredRefusalResource(t *testing.T, r resource.Resource) *refusalAPI {
	t.Helper()
	api := &refusalAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r.(resource.ResourceWithConfigure).Configure(context.Background(),
		resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	return api
}

// objectWith returns the schema's object value with attrs set and every other attribute null.
func objectWith(t *testing.T, r resource.Resource, attrs map[string]attr.Value) (tfsdk.Plan, tfsdk.State) {
	t.Helper()
	ctx := context.Background()
	var sresp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sresp)
	sch := sresp.Schema
	null := tftypes.NewValue(sch.Type().TerraformType(ctx), nil)
	plan, state := tfsdk.Plan{Schema: sch, Raw: null}, tfsdk.State{Schema: sch, Raw: null}
	for name, v := range attrs {
		if d := plan.SetAttribute(ctx, path.Root(name), v); d.HasError() {
			t.Fatalf("setting %s: %v", name, d)
		}
		if d := state.SetAttribute(ctx, path.Root(name), v); d.HasError() {
			t.Fatalf("setting %s: %v", name, d)
		}
	}
	return plan, state
}

// assertRefusedBeforeWrite runs Create (state nil) or Update and requires an error containing want
// and no request.
func assertRefusedBeforeWrite(t *testing.T, name string, r resource.Resource, api *refusalAPI, plan tfsdk.Plan, state *tfsdk.State, want string) {
	t.Helper()
	ctx := context.Background()
	var diags interface {
		HasError() bool
	}
	var detail string
	if state == nil {
		resp := &resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
		r.Create(ctx, resource.CreateRequest{Plan: plan}, resp)
		diags = resp.Diagnostics
		for _, d := range resp.Diagnostics.Errors() {
			detail += d.Detail() + " "
		}
	} else {
		resp := &resource.UpdateResponse{State: *state}
		r.Update(ctx, resource.UpdateRequest{Plan: plan, State: *state}, resp)
		diags = resp.Diagnostics
		for _, d := range resp.Diagnostics.Errors() {
			detail += d.Detail() + " "
		}
	}
	if !diags.HasError() || !strings.Contains(detail, want) {
		t.Errorf("%s: errors %q, want one containing %q", name, detail, want)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.requests) != 0 {
		t.Errorf("%s: sent %v before refusing, want no request", name, api.requests)
	}
	api.requests = nil
}

// TestRefusalsAtApplyBeforeAnyWrite pins R-12 F-02: a refusal Terraform could not make at plan,
// because a value was unknown then, is made at apply before any request, with the same diagnostic.
func TestRefusalsAtApplyBeforeAnyWrite(t *testing.T) {
	s := types.StringValue
	t.Run("schedule launch values on a playbook_sync schedule", func(t *testing.T) {
		r := NewAnsibleScheduleResource()
		api := configuredRefusalResource(t, r)
		plan, _ := objectWith(t, r, map[string]attr.Value{"name": s("n"), "type": s("playbook_sync"), "playbook_id": s("pb-1"), "cron_expression": s("0 4 * * *"), "limit": s("web")})
		assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "config is not accepted for playbook_sync schedules; send an empty config")
	})
	t.Run("schedule inventory_sync with another target", func(t *testing.T) {
		r := NewAnsibleScheduleResource()
		api := configuredRefusalResource(t, r)
		plan, _ := objectWith(t, r, map[string]attr.Value{"name": s("n"), "type": s("inventory_sync"), "playbook_id": s("pb-1"), "cron_expression": s("0 4 * * *")})
		assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "an inventory_sync schedule takes only inventory-id")
	})
	t.Run("schedule launch values on update", func(t *testing.T) {
		r := NewAnsibleScheduleResource()
		api := configuredRefusalResource(t, r)
		plan, state := objectWith(t, r, map[string]attr.Value{"id": s("sch-1"), "name": s("n"), "type": s("playbook_sync"), "playbook_id": s("pb-1"), "cron_expression": s("0 4 * * *"), "tags": s("deploy")})
		assertRefusedBeforeWrite(t, "update", r, api, plan, &state, "config is not accepted for playbook_sync schedules")
	})
	t.Run("inventory identity binding on a static inventory", func(t *testing.T) {
		r := NewAnsibleInventoryResource()
		api := configuredRefusalResource(t, r)
		// A non-empty id and "" alike: the API refuses the key itself on a static inventory, so its
		// rule comes before the empty-selection check (R-33 F-01).
		for _, binding := range []string{"ib-1", ""} {
			plan, state := objectWith(t, r, map[string]attr.Value{"id": s("inv-1"), "name": s("n"), "type": s("static"), "identity_binding_id": s(binding)})
			assertRefusedBeforeWrite(t, "create with "+binding, r, api, plan, nil, "identity-binding-id is set only on an inventory of type vcs")
			assertRefusedBeforeWrite(t, "update with "+binding, r, api, plan, &state, "identity-binding-id is set only on an inventory of type vcs")
		}
	})
	t.Run("empty selections", func(t *testing.T) {
		for _, c := range []struct {
			r     resource.Resource
			attrs map[string]attr.Value
		}{
			{NewAnsibleJobTemplateResource(), map[string]attr.Value{"id": s("jt-1"), "name": s("n"), "run_image_id": s("")}},
			{NewAnsibleJobTemplateResource(), map[string]attr.Value{"id": s("jt-1"), "name": s("n"), "identity_binding_id": s("")}},
			{NewAnsibleInventorySourceResource(), map[string]attr.Value{"id": s("src-1"), "name": s("n"), "run_image_id": s("")}},
			{NewAnsibleInventorySourceResource(), map[string]attr.Value{"id": s("src-1"), "name": s("n"), "identity_binding_id": s("")}},
			{NewAnsibleInventoryResource(), map[string]attr.Value{"id": s("inv-1"), "name": s("n"), "type": s("vcs"), "identity_binding_id": s("")}},
		} {
			api := configuredRefusalResource(t, c.r)
			plan, state := objectWith(t, c.r, c.attrs)
			assertRefusedBeforeWrite(t, "create", c.r, api, plan, nil, "remove the argument instead of setting")
			assertRefusedBeforeWrite(t, "update", c.r, api, plan, &state, "remove the argument instead of setting")
		}
	})
	t.Run("inventory source sync timeout out of range", func(t *testing.T) {
		r := NewAnsibleInventorySourceResource()
		api := configuredRefusalResource(t, r)
		const sentence = "sync-timeout must be zero (inherit) or a number of seconds up to 86400 (24 hours)"
		for _, v := range []int64{86401, -1} {
			plan, state := objectWith(t, r, map[string]attr.Value{"id": s("src-1"), "inventory_id": s("inv-1"), "name": s("n"), "sync_timeout": types.Int64Value(v)})
			assertRefusedBeforeWrite(t, "create", r, api, plan, nil, sentence)
			assertRefusedBeforeWrite(t, "update", r, api, plan, &state, sentence)
		}
	})
	t.Run("group parent", func(t *testing.T) {
		r := NewAnsibleGroupResource()
		api := configuredRefusalResource(t, r)
		plan, _ := objectWith(t, r, map[string]attr.Value{"inventory_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "name": s("child"), "parent_id": s("")})
		assertRefusedBeforeWrite(t, "create with an empty parent", r, api, plan, nil, "parent_id must name a group")
		_, state := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "name": s("child"), "parent_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000002")})
		for _, v := range []attr.Value{s(""), types.StringNull()} {
			plan, _ := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "name": s("child"), "parent_id": v})
			assertRefusedBeforeWrite(t, "update removing the parent", r, api, plan, &state, "cannot detach a group from its parent in place")
		}
	})
}

// TestSyncTimeoutRefusedAtPlan pins R-13 F-01's plan path: a known sync_timeout outside 0 to 86400
// fails at plan with the API's sentence; 0 and 86400 pass.
func TestSyncTimeoutRefusedAtPlan(t *testing.T) {
	ctx := context.Background()
	var sresp resource.SchemaResponse
	NewAnsibleInventorySourceResource().Schema(ctx, resource.SchemaRequest{}, &sresp)
	a := sresp.Schema.Attributes["sync_timeout"].(rschema.Int64Attribute)
	check := func(v int64) string {
		var msgs []string
		for _, val := range a.Validators {
			var out validator.Int64Response
			val.ValidateInt64(ctx, validator.Int64Request{Path: path.Root("sync_timeout"), ConfigValue: types.Int64Value(v)}, &out)
			for _, d := range out.Diagnostics.Errors() {
				msgs = append(msgs, d.Detail())
			}
		}
		return strings.Join(msgs, " ")
	}
	for _, v := range []int64{-1, 86401} {
		if msg := check(v); !strings.Contains(msg, "sync-timeout must be zero (inherit) or a number of seconds up to 86400 (24 hours)") {
			t.Errorf("sync_timeout = %d: %q, want the API's sentence", v, msg)
		}
	}
	for _, v := range []int64{0, 86400} {
		if msg := check(v); msg != "" {
			t.Errorf("sync_timeout = %d: %q, want no error", v, msg)
		}
	}
}

// TestScheduleLaunchValueUnknownAtPlan pins R-14 F-03: an unknown launch value is not present at
// plan; at apply, a value that resolved to null passes and one that resolved to a value is refused
// before any write.
func TestScheduleLaunchValueUnknownAtPlan(t *testing.T) {
	unknown := scheduleLaunchValues{ExtraVars: types.DynamicNull(), Limit: types.StringUnknown(), Tags: types.StringNull(), SkipTags: types.StringNull()}
	if msg := scheduleLaunchValuesConfigError(types.StringValue("playbook_sync"), unknown.any()); msg != "" {
		t.Errorf("an unknown limit on a playbook_sync schedule refused at plan: %q", msg)
	}

	s := types.StringValue
	r := NewAnsibleScheduleResource()
	api := configuredRefusalResource(t, r)
	// Resolved to null: no refusal, so the create reaches the API (which this fake answers 500).
	plan, _ := objectWith(t, r, map[string]attr.Value{"name": s("n"), "type": s("playbook_sync"), "playbook_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "cron_expression": s("0 4 * * *"), "limit": types.StringNull()})
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	api.mu.Lock()
	sent := len(api.requests)
	api.requests = nil
	api.mu.Unlock()
	if sent != 1 {
		t.Errorf("a late null limit: %d requests, want the create sent", sent)
	}
	for _, d := range resp.Diagnostics.Errors() {
		if strings.Contains(d.Detail(), "config is not accepted") {
			t.Errorf("a late null limit was refused: %q", d.Detail())
		}
	}
	// Resolved to a value: refused before any write.
	plan, _ = objectWith(t, r, map[string]attr.Value{"name": s("n"), "type": s("playbook_sync"), "playbook_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "cron_expression": s("0 4 * * *"), "limit": s("web")})
	assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "config is not accepted for playbook_sync schedules")
}

// TestScheduleTargetRequired pins R-15 F-01: the selected type's own target is required, with the
// API's sentence, at plan when known and at apply before any write when late.
func TestScheduleTargetRequired(t *testing.T) {
	s := types.StringValue
	null := types.StringNull()
	for _, c := range []struct {
		typ     string
		targets scheduleTargets
		want    string
	}{
		{"job_template", scheduleTargets{InventoryID: s("inv-1")}, "job-template-id is required for job_template schedules"},
		{"inventory_source", scheduleTargets{PlaybookID: s("pb-1")}, "inventory-source-id is required for inventory_source schedules"},
		{"playbook_sync", scheduleTargets{JobTemplateID: s("jt-1")}, "playbook-id is required for playbook_sync schedules"},
		{"workflow", scheduleTargets{InventorySourceID: s("src-1")}, "workflow-id is required for workflow schedules"},
		{"inventory_sync", scheduleTargets{}, "inventory_id is required for inventory_sync schedules"},
	} {
		if got := scheduleTargetRequiredError(s(c.typ), c.targets); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.typ, got, c.want)
		}
	}
	ok := scheduleTargets{JobTemplateID: s("jt-1"), InventorySourceID: null, PlaybookID: null, WorkflowID: null, InventoryID: null}
	if got := scheduleTargetRequiredError(s("job_template"), ok); got != "" {
		t.Errorf("job_template with its target: %q", got)
	}
	late := scheduleTargets{JobTemplateID: types.StringUnknown(), InventorySourceID: null, PlaybookID: null, WorkflowID: null, InventoryID: null}
	if got := scheduleTargetRequiredError(s("job_template"), late); got != "" {
		t.Errorf("job_template with an unknown target: %q, want it judged at apply", got)
	}
	if got := scheduleTargetRequiredError(types.StringUnknown(), ok); got != "" {
		t.Errorf("unknown type: %q", got)
	}

	r := NewAnsibleScheduleResource()
	api := configuredRefusalResource(t, r)
	plan, state := objectWith(t, r, map[string]attr.Value{"id": s("sch-1"), "name": s("n"), "type": s("job_template"), "inventory_id": s("inv-1"), "cron_expression": s("0 4 * * *")})
	assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "job-template-id is required for job_template schedules")
	assertRefusedBeforeWrite(t, "update", r, api, plan, &state, "job-template-id is required for job_template schedules")
}

// TestScheduleEmptyTargetIsMissing pins R-16 F-01: a known "" target counts as missing, for the
// type's own target rule and for the exactly-one rule, at plan and at apply.
func TestScheduleEmptyTargetIsMissing(t *testing.T) {
	s := types.StringValue
	null := types.StringNull()
	empty := scheduleTargets{JobTemplateID: null, InventorySourceID: s(""), PlaybookID: null, WorkflowID: null, InventoryID: null}
	if got := scheduleTargetRequiredError(s("inventory_source"), empty); !strings.Contains(got, "inventory-source-id is required for inventory_source schedules") {
		t.Errorf("inventory_source with \"\": %q, want the API's missing-target sentence", got)
	}
	if got := scheduleExactlyOneTargetError(empty); got == "" {
		t.Error("an empty target counted as the one set target")
	}
	one := scheduleTargets{JobTemplateID: null, InventorySourceID: s("src-1"), PlaybookID: s(""), WorkflowID: null, InventoryID: null}
	if got := scheduleExactlyOneTargetError(one); got != "" {
		t.Errorf("one target and an empty one: %q, want no error", got)
	}
	two := scheduleTargets{JobTemplateID: s("jt-1"), InventorySourceID: s("src-1"), PlaybookID: null, WorkflowID: null, InventoryID: null}
	if got := scheduleExactlyOneTargetError(two); got == "" {
		t.Error("two targets passed")
	}
	late := scheduleTargets{JobTemplateID: types.StringUnknown(), InventorySourceID: null, PlaybookID: null, WorkflowID: null, InventoryID: null}
	if got := scheduleExactlyOneTargetError(late); got != "" {
		t.Errorf("an unknown target: %q, want it judged at apply", got)
	}

	r := NewAnsibleScheduleResource()
	api := configuredRefusalResource(t, r)
	plan, state := objectWith(t, r, map[string]attr.Value{"id": s("sch-1"), "name": s("n"), "type": s("inventory_source"), "inventory_source_id": s(""), "cron_expression": s("0 4 * * *")})
	assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "inventory-source-id is required for inventory_source schedules")
	assertRefusedBeforeWrite(t, "update", r, api, plan, &state, "inventory-source-id is required for inventory_source schedules")
}

// TestScheduleTargetCountAndEmptyForeignTarget pins R-17 F-03 and F-05: two known non-empty targets
// fail at plan whatever other target is unknown; an empty non-matching target counts as omitted, so
// an inventory_sync schedule with a valid inventory_id and job_template_id = "" passes.
func TestScheduleTargetCountAndEmptyForeignTarget(t *testing.T) {
	s := types.StringValue
	null := types.StringNull()
	two := scheduleTargets{JobTemplateID: s("jt-1"), InventorySourceID: s("src-1"), PlaybookID: types.StringUnknown(), WorkflowID: null, InventoryID: null}
	if got := scheduleExactlyOneTargetError(two); got == "" {
		t.Error("two known targets with an unknown third passed at plan")
	}
	emptyForeign := scheduleTargets{JobTemplateID: s(""), InventorySourceID: null, PlaybookID: null, WorkflowID: null, InventoryID: s("inv-1")}
	if got := scheduleInventorySyncTargetError(s("inventory_sync"), emptyForeign); got != "" {
		t.Errorf("inventory_sync with job_template_id = \"\": %q, want no error", got)
	}
	if got := scheduleExactlyOneTargetError(emptyForeign); got != "" {
		t.Errorf("one target and an empty one: %q", got)
	}
	if got := scheduleTargetRequiredError(s("inventory_sync"), emptyForeign); got != "" {
		t.Errorf("inventory_sync with its target: %q", got)
	}
}

// TestScheduleEmptyTargetNotReplaced pins R-17 F-05 for replacement planning: a target moving between
// null and "" is no change of target, so it plans no replacement; a real change still does.
func TestScheduleEmptyTargetNotReplaced(t *testing.T) {
	s := types.StringValue
	for _, c := range []struct {
		state, plan types.String
		want        bool
	}{
		{types.StringNull(), s(""), false},
		{s(""), types.StringNull(), false},
		{s("jt-1"), s("jt-2"), true},
		{types.StringNull(), s("jt-1"), true},
	} {
		if got := scheduleTargetChangeReplaces(c.state, c.plan); got != c.want {
			t.Errorf("%v -> %v: replace %v, want %v", c.state, c.plan, got, c.want)
		}
	}
}

// TestScheduleTargetSyntax pins R-19 F-03: a known, non-empty target that uuid.Parse refuses is
// refused with the API's sentence for that target ("Invalid inventory-id" and the others) at plan and,
// for a value only known then, at create before any request; every spelling uuid.Parse accepts
// passes, and "", null and unknown are left to the other rules.
func TestScheduleTargetSyntax(t *testing.T) {
	s := types.StringValue
	null := types.StringNull()
	for arg, want := range map[string]string{
		"job_template_id": "Invalid job-template-id", "inventory_source_id": "Invalid inventory-source-id",
		"playbook_id": "Invalid playbook-id", "workflow_id": "Invalid workflow-id", "inventory_id": "Invalid inventory-id",
	} {
		tg := scheduleTargets{JobTemplateID: null, InventorySourceID: null, PlaybookID: null, WorkflowID: null, InventoryID: null}
		*tg.field(arg) = s("not-a-uuid")
		got := scheduleTargetSyntaxErrors(tg)
		if len(got) != 1 || !strings.HasPrefix(got[0].msg, want) || got[0].argument != arg || !strings.Contains(got[0].msg, arg) {
			t.Errorf("%s malformed: %+v, want one refusal opening %q and naming %s", arg, got, want, arg)
		}
	}
	for _, ok := range []types.String{
		s("5c1e0a3e-7d42-4b8f-9a10-000000000003"), s("5C1E0A3E-7D42-4B8F-9A10-000000000003"),
		s("{5c1e0a3e-7d42-4b8f-9a10-000000000003}"), s("urn:uuid:5c1e0a3e-7d42-4b8f-9a10-000000000003"),
		s("5c1e0a3e7d424b8f9a10000000000003"), s(""), null, types.StringUnknown(),
	} {
		tg := scheduleTargets{JobTemplateID: null, InventorySourceID: null, PlaybookID: null, WorkflowID: null, InventoryID: ok}
		if got := scheduleTargetSyntaxErrors(tg); len(got) != 0 {
			t.Errorf("inventory_id %v: %+v, want no refusal", ok, got)
		}
	}

	r := NewAnsibleScheduleResource()
	api := configuredRefusalResource(t, r)
	plan, _ := objectWith(t, r, map[string]attr.Value{"id": s("sch-1"), "name": s("n"), "type": s("inventory_sync"), "inventory_id": s("inv-1"), "cron_expression": s("0 4 * * *")})
	assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "Invalid inventory-id")
}

// TestScheduleTypeOneOf pins R-21 F-02: a known type other than the API's five fails at plan, so a
// typo in a replacement keeps the schedule.
func TestScheduleTypeOneOf(t *testing.T) {
	typeAttr, ok := scheduleSchema(2).Attributes["type"].(rschema.StringAttribute)
	if !ok {
		t.Fatal("type is missing")
	}
	check := func(v string) bool {
		for _, val := range typeAttr.Validators {
			resp := &validator.StringResponse{}
			val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("type"), ConfigValue: types.StringValue(v)}, resp)
			if resp.Diagnostics.HasError() {
				return false
			}
		}
		return true
	}
	for _, good := range []string{"job_template", "inventory_source", "playbook_sync", "workflow", "inventory_sync"} {
		if !check(good) {
			t.Errorf("%s refused", good)
		}
	}
	for _, bad := range []string{"inventory-sync", "Job_template", ""} {
		if check(bad) {
			t.Errorf("%q accepted, want a plan-time refusal", bad)
		}
	}
}

// TestScheduleOnlyMatchingTargetReplaces pins R-21 F-03: for a known type, only its own target drives a
// replacement; a non-matching target unknown at plan (which may resolve to "") never does, and is
// judged at apply; its own target unknown at plan does not replace either, because ModifyPlan refuses
// it (R-27 F-01). An unknown type keeps the per-target rule.
func TestScheduleOnlyMatchingTargetReplaces(t *testing.T) {
	s := types.StringValue
	null, unknown := types.StringNull(), types.StringUnknown()
	for _, c := range []struct {
		name, typ, argument string
		typUnknown          bool
		state, plan         types.String
		want                bool
	}{
		{"own target changes", "inventory_source", "inventory_source_id", false, s("a"), s("b"), true},
		// An existing schedule's own target unknown at plan is refused at plan instead (R-27 F-01).
		{"own target unknown", "inventory_source", "inventory_source_id", false, s("a"), unknown, false},
		// A prior target Stackweaver cleared (deleted) reads null: an unknown new own target must
		// replace in the initial plan, never update then replace (R-28 F-01).
		{"own target unknown after deletion", "inventory_source", "inventory_source_id", false, null, unknown, true},
		{"foreign target late", "inventory_source", "job_template_id", false, null, unknown, false},
		{"foreign target set", "inventory_sync", "job_template_id", false, null, s("jt-1"), false},
		{"unknown type, target late", "", "job_template_id", true, null, unknown, true},
	} {
		typ := s(c.typ)
		if c.typUnknown {
			typ = unknown
		}
		if got := scheduleTargetReplaces(typ, c.argument, c.state, c.plan); got != c.want {
			t.Errorf("%s: replace %v, want %v", c.name, got, c.want)
		}
	}
}

// TestScheduleNameNotEmpty pins R-22 F-02: a known empty name fails at plan, so neither a create nor
// an in-place update can store one, and no later replacement meets the API's create-time refusal.
func TestScheduleNameNotEmpty(t *testing.T) {
	nameAttr, ok := scheduleSchema(2).Attributes["name"].(rschema.StringAttribute)
	if !ok {
		t.Fatal("name is missing")
	}
	refused := func(v string) bool {
		for _, val := range nameAttr.Validators {
			resp := &validator.StringResponse{}
			val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("name"), ConfigValue: types.StringValue(v)}, resp)
			if resp.Diagnostics.HasError() {
				return true
			}
		}
		return false
	}
	if !refused("") {
		t.Error(`name "" accepted, want a plan-time refusal`)
	}
	if refused("nightly") {
		t.Error("name nightly refused")
	}
}

// TestNameLengthCountsCodePoints pins R-23 F-01 and F-02: schedule and group names are checked in
// Unicode code points, as the API's validator counts them (utf8.RuneCountInString); a schedule name of
// 255 copies of "é" passes and 256 fails, and an empty schedule or group name fails.
func TestNameLengthCountsCodePoints(t *testing.T) {
	check := func(attrs map[string]rschema.Attribute, v string) bool {
		a, ok := attrs["name"].(rschema.StringAttribute)
		if !ok {
			t.Fatal("name is missing")
		}
		for _, val := range a.Validators {
			resp := &validator.StringResponse{}
			val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("name"), ConfigValue: types.StringValue(v)}, resp)
			if resp.Diagnostics.HasError() {
				return false
			}
		}
		return true
	}
	sched := scheduleSchema(2).Attributes
	var gresp resource.SchemaResponse
	NewAnsibleGroupResource().Schema(context.Background(), resource.SchemaRequest{}, &gresp)
	group := gresp.Schema.Attributes
	if !check(sched, strings.Repeat("é", 255)) {
		t.Error("schedule name of 255 code points (510 bytes) refused")
	}
	if check(sched, strings.Repeat("é", 256)) {
		t.Error("schedule name of 256 code points accepted")
	}
	if check(sched, "") || check(group, "") {
		t.Error(`an empty schedule or group name accepted`)
	}
	// The group name column is varchar(255), counted in characters (R-24 F-01).
	if !check(group, strings.Repeat("é", 255)) {
		t.Error("group name of 255 code points refused")
	}
	if check(group, strings.Repeat("é", 256)) {
		t.Error("group name of 256 code points accepted; the column holds 255")
	}
}

// TestNameRefusedAtApply pins R-23 F-01 and F-03: a name that resolves to "" only at apply is refused
// before any request on create and update, for schedules and groups.
func TestNameRefusedAtApply(t *testing.T) {
	s := types.StringValue
	t.Run("schedule", func(t *testing.T) {
		r := NewAnsibleScheduleResource()
		api := configuredRefusalResource(t, r)
		plan, state := objectWith(t, r, map[string]attr.Value{"id": s("sch-1"), "name": s(""), "type": s("inventory_source"),
			"inventory_source_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "cron_expression": s("0 4 * * *")})
		assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "name must be 1 to 255 characters")
		assertRefusedBeforeWrite(t, "update", r, api, plan, &state, "name must be 1 to 255 characters")
	})
	t.Run("group", func(t *testing.T) {
		r := NewAnsibleGroupResource()
		api := configuredRefusalResource(t, r)
		plan, state := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s("inv-1"), "name": s("")})
		assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "name must not be empty")
		assertRefusedBeforeWrite(t, "update", r, api, plan, &state, "name must not be empty")
	})
}

// TestGroupApplyRefusalsR24 pins R-24 F-01 and F-06: a group name over 255 code points that resolves at
// apply is refused before any request, and a parent_id resolving to "" is refused on every update,
// including on a top-level group whose other attributes change.
func TestGroupApplyRefusalsR24(t *testing.T) {
	s := types.StringValue
	r := NewAnsibleGroupResource()
	api := configuredRefusalResource(t, r)
	long, _ := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s("inv-1"), "name": s(strings.Repeat("é", 256))})
	assertRefusedBeforeWrite(t, "create with an overlength name", r, api, long, nil, "1 to 255 characters")
	_, top := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s("inv-1"), "name": s("web"), "description": s("old")})
	plan, _ := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s("inv-1"), "name": s("web"), "description": s("new"), "parent_id": s("")})
	assertRefusedBeforeWrite(t, "update of a top-level group with a late empty parent", r, api, plan, &top, "parent_id must name a group")
}

// TestGroupInventorySpelling pins R-24 F-02: two spellings of one inventory UUID are the same
// inventory, so a case-only edit neither replaces the group nor lifts the parent removal refusal, and
// the state after an update keeps the configured spelling.
func TestGroupInventorySpelling(t *testing.T) {
	lower, upper := types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000001"), types.StringValue("5C1E0A3E-7D42-4B8F-9A10-000000000001")
	other := types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000002")
	if inventoryChangeReplaces(lower, upper) {
		t.Error("a case-only inventory_id edit counts as a move")
	}
	if !inventoryChangeReplaces(lower, other) || !inventoryChangeReplaces(lower, types.StringUnknown()) {
		t.Error("another or an unknown inventory does not count as a move")
	}
	plan := modelStackweaverAnsibleGroup{ID: types.StringValue("g1"), InventoryID: upper, Name: types.StringValue("web"),
		Description: types.StringValue(""), Variables: types.DynamicNull(), ParentID: types.StringNull(),
		SourceID: types.StringNull(), CreatedAt: types.StringValue("c"), UpdatedAt: types.StringUnknown()}
	response := plan
	response.InventoryID = lower
	if got := groupStateAfterUpdate(plan, response); !got.InventoryID.Equal(upper) {
		t.Errorf("state inventory_id = %v, want the configured %v", got.InventoryID, upper)
	}
}

// TestScheduleTimezoneNotEmpty pins R-24 F-03: an explicit timezone = "" fails at plan and, when it
// resolves only at apply, before any request on create and update; Stackweaver's update would store ""
// and its create refuses it. Leaving timezone out keeps the UTC default.
func TestScheduleTimezoneNotEmpty(t *testing.T) {
	tz, ok := scheduleSchema(2).Attributes["timezone"].(rschema.StringAttribute)
	if !ok {
		t.Fatal("timezone is missing")
	}
	refused := false
	for _, val := range tz.Validators {
		resp := &validator.StringResponse{}
		val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("timezone"), ConfigValue: types.StringValue("")}, resp)
		refused = refused || resp.Diagnostics.HasError()
	}
	if !refused {
		t.Error(`timezone "" accepted at plan`)
	}
	// The plan-time diagnostic is titled for the timezone, as the apply-time one is (R-33 F-03).
	tzResp := &validator.StringResponse{}
	timezoneNotEmpty.ValidateString(context.Background(), validator.StringRequest{Path: path.Root("timezone"), ConfigValue: types.StringValue("")}, tzResp)
	if tzResp.Diagnostics.ErrorsCount() != 1 || tzResp.Diagnostics.Errors()[0].Summary() != "Invalid timezone" {
		t.Errorf("timezone diagnostic = %v, want one titled Invalid timezone", tzResp.Diagnostics)
	}
	s := types.StringValue
	r := NewAnsibleScheduleResource()
	api := configuredRefusalResource(t, r)
	plan, state := objectWith(t, r, map[string]attr.Value{"id": s("sch-1"), "name": s("n"), "type": s("inventory_source"),
		"inventory_source_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "cron_expression": s("0 4 * * *"), "timezone": s("")})
	assertRefusedBeforeWrite(t, "create", r, api, plan, nil, "timezone must not be empty")
	assertRefusedBeforeWrite(t, "update", r, api, plan, &state, "timezone must not be empty")
}

// TestGroupIDSyntax pins R-25 F-02: a known inventory_id or parent_id that uuid.Parse refuses fails at
// plan with the API's sentence ("Invalid inventory ID", "Invalid parent group ID"), and one that
// resolves only at apply is refused before any request.
func TestGroupIDSyntax(t *testing.T) {
	var gresp resource.SchemaResponse
	NewAnsibleGroupResource().Schema(context.Background(), resource.SchemaRequest{}, &gresp)
	refusal := func(attrName, v string) string {
		a, ok := gresp.Schema.Attributes[attrName].(rschema.StringAttribute)
		if !ok {
			t.Fatalf("%s is missing", attrName)
		}
		for _, val := range a.Validators {
			resp := &validator.StringResponse{}
			val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root(attrName), ConfigValue: types.StringValue(v)}, resp)
			if resp.Diagnostics.HasError() {
				return resp.Diagnostics.Errors()[0].Detail()
			}
		}
		return ""
	}
	if got := refusal("inventory_id", "not-a-uuid"); !strings.HasPrefix(got, "Invalid inventory ID") {
		t.Errorf("inventory_id not-a-uuid: %q, want the API's \"Invalid inventory ID\"", got)
	}
	if got := refusal("parent_id", "not-a-uuid"); !strings.HasPrefix(got, "Invalid parent group ID") {
		t.Errorf("parent_id not-a-uuid: %q, want the API's \"Invalid parent group ID\"", got)
	}
	for _, ok := range []string{"5c1e0a3e-7d42-4b8f-9a10-000000000001", "5C1E0A3E-7D42-4B8F-9A10-000000000001"} {
		if got := refusal("inventory_id", ok) + refusal("parent_id", ok); got != "" {
			t.Errorf("%s refused: %q", ok, got)
		}
	}
	s := types.StringValue
	r := NewAnsibleGroupResource()
	api := configuredRefusalResource(t, r)
	inv := "5c1e0a3e-7d42-4b8f-9a10-000000000001"
	bad, _ := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s("not-a-uuid"), "name": s("web")})
	assertRefusedBeforeWrite(t, "create with a late malformed inventory_id", r, api, bad, nil, "Invalid inventory ID")
	badParent, _ := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s(inv), "name": s("web"), "parent_id": s("not-a-uuid")})
	assertRefusedBeforeWrite(t, "create with a late malformed parent_id", r, api, badParent, nil, "Invalid parent group ID")
	_, attached := objectWith(t, r, map[string]attr.Value{"id": s("g-1"), "inventory_id": s(inv), "name": s("web"), "parent_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000002")})
	assertRefusedBeforeWrite(t, "update with a late malformed parent_id", r, api, badParent, &attached, "Invalid parent group ID")
}

// TestGroupUpdateParentSpelling pins R-25 F-04: an update whose parent_id differs from state only in
// spelling sends no parent relationship, so it cannot move a group another writer moved back.
func TestGroupUpdateParentSpelling(t *testing.T) {
	state := modelStackweaverAnsibleGroup{ID: types.StringValue("g1"), InventoryID: types.StringValue("inv"), Name: types.StringValue("web"),
		Description: types.StringValue(""), Variables: types.DynamicNull(),
		ParentID: types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000002"), SourceID: types.StringNull(),
		CreatedAt: types.StringValue("c"), UpdatedAt: types.StringValue("u")}
	plan := state
	plan.ParentID = types.StringValue("5C1E0A3E-7D42-4B8F-9A10-000000000002")
	plan.Description = types.StringValue("changed")
	opts, d := groupUpdateOptions(plan, state)
	if d.HasError() {
		t.Fatal(d)
	}
	if opts.ParentID != nil {
		t.Errorf("a spelling-only parent change sends parent %q, want none", *opts.ParentID)
	}
	plan.ParentID = types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000003")
	if opts, _ := groupUpdateOptions(plan, state); opts.ParentID == nil {
		t.Error("another parent sends nothing, want the new parent")
	}
}

// TestGroupUnknownInventoryRefused pins R-26 F-01: an existing group's inventory_id unknown at plan is
// refused at plan, so the group is never replaced on a value Terraform cannot compare; a known value
// passes, and a first create (no state) is not judged here.
func TestGroupUnknownInventoryRefused(t *testing.T) {
	if msg := groupUnknownInventoryError(types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000001"), types.StringUnknown()); !strings.Contains(msg, "known at plan") {
		t.Errorf("unknown inventory_id on an existing group: %q, want the refusal", msg)
	}
	if msg := groupUnknownInventoryError(types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000001"), types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000002")); msg != "" {
		t.Errorf("a known move: %q, want no refusal", msg)
	}
}

// TestScheduleTypeRefusedAtApply pins R-26 F-02: a type that resolves to a value outside the five only
// at apply is refused in Create before any request.
func TestScheduleTypeRefusedAtApply(t *testing.T) {
	s := types.StringValue
	r := NewAnsibleScheduleResource()
	api := configuredRefusalResource(t, r)
	plan, _ := objectWith(t, r, map[string]attr.Value{"name": s("n"), "type": s("inventory-sync"),
		"inventory_id": s("5c1e0a3e-7d42-4b8f-9a10-000000000001"), "cron_expression": s("0 4 * * *")})
	assertRefusedBeforeWrite(t, "create with a late type typo", r, api, plan, nil, "value must be one of")
}

// TestScheduleUnknownTargetRefused pins R-27 F-01: an existing schedule whose own target is unknown at
// plan is refused at plan while state holds a target, or when changing an existing schedule's type;
// a known target, a same-type deleted (null) prior target, a foreign unknown target and an unknown
// type pass.
func TestScheduleUnknownTargetRefused(t *testing.T) {
	s := types.StringValue
	null, unknown := types.StringNull(), types.StringUnknown()
	held := s("5c1e0a3e-7d42-4b8f-9a10-000000000001")
	own := scheduleTargets{JobTemplateID: null, InventorySourceID: unknown, PlaybookID: null, WorkflowID: null, InventoryID: null}
	if msg := scheduleUnknownTargetError(s("inventory_source"), s("inventory_source"), own, held); !strings.Contains(msg, "known at plan") {
		t.Errorf("own target unknown: %q, want the refusal", msg)
	}
	// A target Stackweaver cleared (deleted) reads null; a same-type replacement must replace the
	// schedule anyway, so an unknown replacement target is not refused.
	if msg := scheduleUnknownTargetError(s("inventory_source"), s("inventory_source"), own, null); msg != "" {
		t.Errorf("own target unknown after the old one was deleted: %q, want no refusal", msg)
	}
	// Changing an existing schedule's type requires the new target to be known at plan, even when
	// state holds null for the new type's target.
	pbOwn := scheduleTargets{JobTemplateID: null, InventorySourceID: null, PlaybookID: unknown, WorkflowID: null, InventoryID: null}
	if msg := scheduleUnknownTargetError(s("job_template"), s("playbook_sync"), pbOwn, null); !strings.Contains(msg, "known at plan when changing") {
		t.Errorf("type change with unknown new target: %q, want the refusal", msg)
	}
	// An inventory_sync schedule cannot take a recreated inventory in the same apply: it has never
	// synced, which Stackweaver requires, so the plan fails instead of losing the schedule (R-29 F-01).
	syncOwn := scheduleTargets{JobTemplateID: null, InventorySourceID: null, PlaybookID: null, WorkflowID: null, InventoryID: unknown}
	if msg := scheduleUnknownTargetError(s("inventory_sync"), s("inventory_sync"), syncOwn, null); !strings.Contains(msg, "sync") || !strings.Contains(msg, "first") {
		t.Errorf("inventory_sync with a deleted inventory and an unknown new one: %q, want the refusal telling to sync first", msg)
	}
	foreign := scheduleTargets{JobTemplateID: unknown, InventorySourceID: held, PlaybookID: null, WorkflowID: null, InventoryID: null}
	if msg := scheduleUnknownTargetError(s("inventory_source"), s("inventory_source"), foreign, held); msg != "" {
		t.Errorf("foreign target unknown: %q, want no refusal", msg)
	}
	if msg := scheduleUnknownTargetError(s("inventory_source"), unknown, own, held); msg != "" {
		t.Errorf("unknown type: %q, want no refusal", msg)
	}
}
