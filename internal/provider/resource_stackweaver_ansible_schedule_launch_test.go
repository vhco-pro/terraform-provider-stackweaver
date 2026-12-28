// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func TestScheduleLaunchConfig(t *testing.T) {
	none := scheduleLaunchValues{
		ExtraVars: types.DynamicNull(), Limit: types.StringNull(),
		Tags: types.StringNull(), SkipTags: types.StringNull(),
	}
	got, err := none.config()
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("no launch values: config = %#v, want an empty, non-nil map", got)
	}

	vars := testDyn(t, map[string]attr.Value{"a": types.StringValue("1"), "n": testNumber(t, "3")})
	all := scheduleLaunchValues{
		ExtraVars: vars, Limit: types.StringValue("web"),
		Tags: types.StringValue("deploy"), SkipTags: types.StringValue(""),
	}
	got, err = all.config()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"extra_vars": map[string]any{"a": "1", "n": float64(3)}, "limit": "web", "tags": "deploy", "skip_tags": ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config = %#v, want %#v", got, want)
	}
}

func TestScheduleLaunchValuesFromConfig(t *testing.T) {
	ctx := context.Background()
	lv, err := scheduleLaunchValuesFromConfig(ctx, map[string]any{
		"extra_vars": map[string]any{"reboot": false, "name": "x"}, "limit": "web",
	})
	if err != nil {
		t.Fatal(err)
	}
	if lv.Limit.ValueString() != "web" || !lv.Tags.IsNull() || !lv.SkipTags.IsNull() {
		t.Errorf("limit %v tags %v skip_tags %v", lv.Limit, lv.Tags, lv.SkipTags)
	}
	// Each value keeps its JSON type (#55, D3): the boolean stays a boolean.
	if want := testDyn(t, map[string]attr.Value{"reboot": types.BoolValue(false), "name": types.StringValue("x")}); !lv.ExtraVars.Equal(want) {
		t.Errorf("extra_vars = %v, want reboot = false (a boolean) and name = \"x\"", lv.ExtraVars)
	}
	empty, err := scheduleLaunchValuesFromConfig(ctx, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !empty.ExtraVars.IsNull() || !empty.Limit.IsNull() {
		t.Errorf("an empty config gave %v, %v; want nulls", empty.ExtraVars, empty.Limit)
	}
}

func TestScheduleLaunchValuesTypeRule(t *testing.T) {
	if msg := scheduleLaunchValuesConfigError(types.StringValue("job_template"), true); msg != "" {
		t.Errorf("job_template with launch values: %q, want no error", msg)
	}
	if msg := scheduleLaunchValuesConfigError(types.StringValue("playbook_sync"), true); !strings.Contains(msg, "job_template") {
		t.Errorf("playbook_sync with launch values: %q, want the job_template rule", msg)
	}
	if msg := scheduleLaunchValuesConfigError(types.StringValue("playbook_sync"), false); msg != "" {
		t.Errorf("playbook_sync without launch values: %q", msg)
	}
	if msg := scheduleLaunchValuesConfigError(types.StringUnknown(), true); msg != "" {
		t.Errorf("unknown type: %q, want not judged", msg)
	}
}

func TestScheduleConfigUpgradeV0(t *testing.T) {
	ctx := context.Background()
	lv, err := upgradeScheduleConfigV0(ctx, "sch-1", `{"limit":"web","extra_vars":{"a":"1"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if lv.Limit.ValueString() != "web" || !lv.ExtraVars.Equal(testDyn(t, map[string]attr.Value{"a": types.StringValue("1")})) {
		t.Errorf("upgraded = %+v", lv)
	}
	empty, err := upgradeScheduleConfigV0(ctx, "sch-1", "")
	if err != nil || !empty.Limit.IsNull() || !empty.ExtraVars.IsNull() {
		t.Errorf("empty config upgraded to %+v, %v; want nulls", empty, err)
	}
	if _, err := upgradeScheduleConfigV0(ctx, "sch-1", `{"inventory_id":"x"}`); err == nil || !strings.Contains(err.Error(), "sch-1") {
		t.Errorf("unknown key: err = %v, want an error naming the schedule", err)
	}
	if _, err := upgradeScheduleConfigV0(ctx, "sch-1", `not json`); err == nil || !strings.Contains(err.Error(), "sch-1") {
		t.Errorf("unparseable config: err = %v, want an error naming the schedule", err)
	}
}

// TestScheduleInventorySyncTargetRule pins the API's rule that an inventory_sync schedule takes only
// inventory-id: another target with that type fails at plan with the API's sentence.
func TestScheduleInventorySyncTargetRule(t *testing.T) {
	const want = "an inventory_sync schedule takes only inventory-id"
	set, unset := types.StringValue("id-1"), types.StringNull()
	for _, c := range []struct {
		name    string
		typ     types.String
		targets scheduleTargets
		want    string
	}{
		{"inventory source", types.StringValue("inventory_sync"), scheduleTargets{InventorySourceID: set}, want},
		{"playbook", types.StringValue("inventory_sync"), scheduleTargets{PlaybookID: set}, want},
		{"job template", types.StringValue("inventory_sync"), scheduleTargets{JobTemplateID: set}, want},
		{"workflow", types.StringValue("inventory_sync"), scheduleTargets{WorkflowID: set}, want},
		{"inventory only", types.StringValue("inventory_sync"), scheduleTargets{InventoryID: set, PlaybookID: unset}, ""},
		{"other type", types.StringValue("playbook_sync"), scheduleTargets{PlaybookID: set}, ""},
		{"unknown type", types.StringUnknown(), scheduleTargets{PlaybookID: set}, ""},
		{"unknown target", types.StringValue("inventory_sync"), scheduleTargets{PlaybookID: types.StringUnknown()}, ""},
	} {
		got := scheduleInventorySyncTargetError(c.typ, c.targets)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestScheduleUpdateConfig pins R-6 F-01: an update whose launch values match state sends no config,
// so the stored values, numbers included, stay as the API holds them; a changed value sends the full
// object, and removing the last value sends an empty one.
func TestScheduleUpdateConfig(t *testing.T) {
	vars := func(v string) types.Dynamic {
		return testDyn(t, map[string]attr.Value{"retries": testNumber(t, v)})
	}
	none := scheduleLaunchValues{
		ExtraVars: types.DynamicNull(), Limit: types.StringNull(),
		Tags: types.StringNull(), SkipTags: types.StringNull(),
	}
	withVars := func(v string) scheduleLaunchValues {
		lv := none
		lv.ExtraVars = vars(v)
		return lv
	}

	got, err := scheduleUpdateConfig(withVars("3"), withVars("3"))
	if err != nil || got != nil {
		t.Errorf("unchanged launch values: config = %#v, %v, want nil (omitted)", got, err)
	}
	got, err = scheduleUpdateConfig(none, none)
	if err != nil || got != nil {
		t.Errorf("no launch values before or after: config = %#v, %v, want nil (omitted)", got, err)
	}
	got, err = scheduleUpdateConfig(withVars("4"), withVars("3"))
	want := map[string]any{"extra_vars": map[string]any{"retries": float64(4)}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("changed value: config = %#v, %v, want %#v", got, err, want)
	}
	got, err = scheduleUpdateConfig(none, withVars("3"))
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("last value removed: config = %#v, %v, want an empty, non-nil map", got, err)
	}
}

// TestScheduleConfigUpgradeV0ValueTypes pins D5 of #55: the version 0 upgrader keeps each extra_vars
// value's JSON type, which the old config string held (it converted them to strings until #55, D-03 of
// the Ansible parity feature), and still rejects, naming the schedule, extra_vars that is not an object
// and a limit, tags or skip_tags that is not a string (R-10 F-02).
func TestScheduleConfigUpgradeV0ValueTypes(t *testing.T) {
	ctx := context.Background()
	lv, err := upgradeScheduleConfigV0(ctx, "sch-1", `{"extra_vars":{"retries":3,"debug":true,"nested":{"a":1},"list":[1,2]}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := testDyn(t, map[string]attr.Value{
		"retries": testNumber(t, "3"), "debug": types.BoolValue(true),
		"nested": testObject(t, map[string]attr.Value{"a": testNumber(t, "1")}), "list": testTuple(t, testNumber(t, "1"), testNumber(t, "2")),
	})
	if !lv.ExtraVars.Equal(want) {
		t.Errorf("extra_vars = %s, want %s", lv.ExtraVars, want)
	}
	for _, raw := range []string{`{"extra_vars":"x"}`, `{"extra_vars":[1]}`, `{"extra_vars":[]}`, `{"limit":3}`, `{"tags":["a"]}`, `{"skip_tags":true}`} {
		if _, err := upgradeScheduleConfigV0(ctx, "sch-1", raw); err == nil || !strings.Contains(err.Error(), "sch-1") {
			t.Errorf("config %s: err = %v, want a rejection naming the schedule", raw, err)
		}
	}
}

// TestScheduleExampleUsesSchema pins R-10 F-09: every argument of the schedule example's resource
// block is an attribute of the current schema, so the example cannot drift back to config.
func TestScheduleExampleUsesSchema(t *testing.T) {
	b, err := os.ReadFile("../../examples/resources/stackweaver_ansible_schedule/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	start := strings.Index(src, `resource "stackweaver_ansible_schedule"`)
	if start < 0 {
		t.Fatal("the example has no stackweaver_ansible_schedule resource")
	}
	block := src[start:]
	sch := scheduleSchema(2)
	arg := regexp.MustCompile(`^\s+([a-z_]+)\s+=`)
	n := 0
	for _, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "environment") {
			continue // a key of the extra_vars map
		}
		if m := arg.FindStringSubmatch(line); m != nil {
			n++
			if _, ok := sch.Attributes[m[1]]; !ok {
				t.Errorf("the example sets %q, which the schedule schema does not have", m[1])
			}
		}
	}
	if n == 0 {
		t.Fatal("found no arguments in the example")
	}
}

// TestScheduleConfigUpgradeV0EmptyForms pins R-11 F-06: provider 0.4.1 stored no config, a blank
// string, the JSON literal null or an empty object for a schedule without launch values; each
// upgrades to unset launch arguments. A JSON value that is not an object, or text that is not JSON,
// fails naming the schedule.
func TestScheduleConfigUpgradeV0EmptyForms(t *testing.T) {
	ctx := context.Background()
	for name, raw := range map[string]string{"omitted": "", "blank": "  \n", "literal null": "null", "empty object": "{}"} {
		lv, err := upgradeScheduleConfigV0(ctx, "sch-1", raw)
		if err != nil {
			t.Errorf("%s: %v, want unset launch arguments", name, err)
			continue
		}
		if !lv.ExtraVars.IsNull() || !lv.Limit.IsNull() || !lv.Tags.IsNull() || !lv.SkipTags.IsNull() {
			t.Errorf("%s: upgraded to %+v, want every launch argument null", name, lv)
		}
	}
	for _, raw := range []string{`[]`, `"x"`, `3`, `{`, `nul`, `{} x`, `{}{}`} {
		if _, err := upgradeScheduleConfigV0(ctx, "sch-1", raw); err == nil || !strings.Contains(err.Error(), "sch-1") {
			t.Errorf("config %q: err = %v, want a rejection naming the schedule", raw, err)
		}
	}
}

// scheduleStateV0 is schema version 0 state of a job_template schedule with config.
func scheduleStateV0(config types.String) modelStackweaverAnsibleScheduleV0 {
	return modelStackweaverAnsibleScheduleV0{
		ID: types.StringValue("sch-1"), Name: types.StringValue("nightly"), Description: types.StringValue(""),
		Type: types.StringValue("job_template"), JobTemplateID: types.StringValue("jt-1"),
		InventorySourceID: types.StringNull(), PlaybookID: types.StringNull(), WorkflowID: types.StringNull(),
		CronExpression: types.StringValue("0 4 * * *"), Timezone: types.StringValue("UTC"),
		StartDateTime: types.StringNull(), EndDateTime: types.StringNull(), Config: config,
		Status: types.StringValue("enabled"), NextRunAt: types.StringNull(), LastRunAt: types.StringNull(),
		LastRunStatus: types.StringNull(), LastJobID: types.StringNull(), RunCount: types.Int64Value(0),
	}
}

// upgradeScheduleState runs the registered version 0 state upgrader on old and returns the state it
// writes, before any refresh.
func upgradeScheduleState(t *testing.T, old modelStackweaverAnsibleScheduleV0) (modelStackweaverAnsibleSchedule, *resource.UpgradeStateResponse) {
	t.Helper()
	ctx := context.Background()
	up, ok := (&resourceStackweaverAnsibleSchedule{}).UpgradeState(ctx)[0]
	if !ok || up.PriorSchema == nil {
		t.Fatal("no registered upgrader from schema version 0")
	}
	prior := tfsdk.State{Schema: *up.PriorSchema}
	if d := prior.Set(ctx, old); d.HasError() {
		t.Fatal(d)
	}
	resp := &resource.UpgradeStateResponse{State: tfsdk.State{Schema: scheduleSchema(2)}}
	up.StateUpgrader(ctx, resource.UpgradeStateRequest{State: &prior}, resp)
	var got modelStackweaverAnsibleSchedule
	if !resp.Diagnostics.HasError() {
		if d := resp.State.Get(ctx, &got); d.HasError() {
			t.Fatal(d)
		}
	}
	return got, resp
}

// TestScheduleStateUpgraderCarriesLaunchValues pins R-11 F-07: the registered upgrader itself, before
// any refresh, puts each of the four stored keys into its schema version 1 attribute.
func TestScheduleStateUpgraderCarriesLaunchValues(t *testing.T) {
	got, resp := upgradeScheduleState(t, scheduleStateV0(types.StringValue(
		`{"extra_vars":{"env":"staging"},"limit":"web","tags":"deploy","skip_tags":"slow"}`)))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if !got.ExtraVars.Equal(testDyn(t, map[string]attr.Value{"env": types.StringValue("staging")})) {
		t.Errorf("extra_vars = %v, want {env = staging}", got.ExtraVars)
	}
	for name, c := range map[string]struct{ got, want string }{
		"limit": {got.Limit.ValueString(), "web"}, "tags": {got.Tags.ValueString(), "deploy"}, "skip_tags": {got.SkipTags.ValueString(), "slow"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
	if got.ID.ValueString() != "sch-1" || got.JobTemplateID.ValueString() != "jt-1" || !got.InventoryID.IsNull() {
		t.Errorf("id %v, job_template_id %v, inventory_id %v; want sch-1, jt-1 and null", got.ID, got.JobTemplateID, got.InventoryID)
	}

	// No config stored (attribute null): every launch argument is unset.
	got, resp = upgradeScheduleState(t, scheduleStateV0(types.StringNull()))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if !got.ExtraVars.IsNull() || !got.Limit.IsNull() || !got.Tags.IsNull() || !got.SkipTags.IsNull() {
		t.Errorf("null config upgraded to %+v, want unset launch arguments", got)
	}
}

// TestScheduleSpecMatchesSchema pins R-12 F-06: every attribute the schedule spec's schema table
// lists exists in the provider schema, is marked Required exactly when the schema requires it, and
// the spec's first acceptance example names only schema arguments.
func TestScheduleSpecMatchesSchema(t *testing.T) {
	b, err := os.ReadFile("../../spec/resources/stackweaver_ansible_schedule.md")
	if err != nil {
		t.Fatal(err)
	}
	sch := scheduleSchema(2)
	row := regexp.MustCompile("^\\| `([a-z_]+)` \\| [^|]+ \\| ([^|]+) \\|")
	listed := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		m := row.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name, marker := m[1], strings.TrimSpace(m[2])
		listed[name] = true
		a, ok := sch.Attributes[name]
		if !ok {
			t.Errorf("the spec lists %q, which the schema does not have", name)
			continue
		}
		if (marker == "Required") != a.IsRequired() {
			t.Errorf("the spec marks %q %q, the schema required=%v", name, marker, a.IsRequired())
		}
	}
	for name, a := range sch.Attributes {
		if a.IsRequired() && !listed[name] {
			t.Errorf("the schema requires %q, which the spec does not list", name)
		}
	}
	src := string(b)
	i := strings.Index(src, "1. `apply` of `{")
	if i < 0 {
		t.Fatal("the spec has no first acceptance example")
	}
	example := src[i+len("1. `apply` of `{") : i+strings.Index(src[i:], "}`")]
	for _, part := range strings.Split(example, ",") {
		name := strings.TrimSpace(strings.SplitN(part, "=", 2)[0])
		if _, ok := sch.Attributes[name]; !ok {
			t.Errorf("the first example names %q, which the schema does not have", name)
		}
	}
}

// TestScheduleConfigUpgradeV0KeepsNumberPrecision pins R-14 F-04 on the upgrade path: a large integer
// keeps every digit, as a number since #55.
func TestScheduleConfigUpgradeV0KeepsNumberPrecision(t *testing.T) {
	lv, err := upgradeScheduleConfigV0(context.Background(), "sch-1", `{"extra_vars":{"big":9007199254740993,"obj":{"n":9007199254740993}}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := testDyn(t, map[string]attr.Value{
		"big": testNumber(t, "9007199254740993"),
		"obj": testObject(t, map[string]attr.Value{"n": testNumber(t, "9007199254740993")}),
	})
	if !lv.ExtraVars.Equal(want) {
		t.Errorf("extra_vars = %s, want %s", lv.ExtraVars, want)
	}
}

// testScheduleValues builds a schedule value of the current schema from attrs (Go values or framework
// values) and extraVars, as a config, a plan or a state takes it.
func testScheduleValues(t *testing.T, attrs map[string]any, extraVars types.Dynamic) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	sch := scheduleSchema(2)
	st := tfsdk.State{Schema: sch, Raw: tftypes.NewValue(sch.Type().TerraformType(ctx), nil)}
	for k, v := range attrs {
		if d := st.SetAttribute(ctx, path.Root(k), v); d.HasError() {
			t.Fatal(d)
		}
	}
	if d := st.SetAttribute(ctx, path.Root("extra_vars"), extraVars); d.HasError() {
		t.Fatal(d)
	}
	return st
}

const (
	testScheduleJobTemplateID = "3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f"
	testSchedulePlaybookID    = "4d5e6f7a-8b9c-4d0e-9f1a-2b3c4d5e6f7a"
)

// testScheduleAttrs are a schedule's attributes of the given type, with its target.
func testScheduleAttrs(typ attr.Value) map[string]any {
	attrs := map[string]any{"id": "sch-1", "name": "nightly", "type": typ, "cron_expression": "0 4 * * *", "timezone": "UTC"}
	if s, ok := typ.(types.String); ok && s.ValueString() == "playbook_sync" {
		attrs["playbook_id"] = testSchedulePlaybookID
	} else {
		attrs["job_template_id"] = testScheduleJobTemplateID
	}
	return attrs
}

func testScheduleValidate(t *testing.T, typ attr.Value, extraVars types.Dynamic) diag.Diagnostics {
	t.Helper()
	st := testScheduleValues(t, testScheduleAttrs(typ), extraVars)
	resp := &resource.ValidateConfigResponse{}
	(&resourceStackweaverAnsibleSchedule{}).ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: tfsdk.Config(st)}, resp)
	return resp.Diagnostics
}

// TestScheduleExtraVarsMustBeObject pins D1 and AC-08: on a job_template schedule an extra_vars that is
// not an object is refused with Stackweaver's sentence, and on another type the existing launch-values
// refusal comes first, whatever extra_vars holds, as Stackweaver checks the type first.
func TestScheduleExtraVarsMustBeObject(t *testing.T) {
	jt := types.StringValue("job_template")
	for name, v := range map[string]types.Dynamic{
		"string": types.DynamicValue(types.StringValue("x")),
		"list":   types.DynamicValue(testTuple(t, types.StringValue("a"))),
	} {
		d := testScheduleValidate(t, jt, v)
		if d.ErrorsCount() != 1 || !strings.HasPrefix(d.Errors()[0].Detail(), "config.extra_vars must be an object") {
			t.Errorf("job_template with a %s: %v, want one refusal starting \"config.extra_vars must be an object\"", name, d)
		}
	}
	pb := types.StringValue("playbook_sync")
	for name, v := range map[string]types.Dynamic{
		"string":         types.DynamicValue(types.StringValue("x")),
		"inexact number": testDyn(t, map[string]attr.Value{"retries": testNumber(t, "9007199254740993")}),
	} {
		d := testScheduleValidate(t, pb, v)
		if d.ErrorsCount() != 1 || !strings.Contains(d.Errors()[0].Detail(), "config is not accepted for playbook_sync schedules") {
			t.Errorf("playbook_sync with a %s: %v, want only the launch-values refusal", name, d)
		}
	}
}

// TestScheduleLateTypeLaunchChecks pins D4 and AC-08: with a type unknown at plan the launch-value checks
// wait, and Create runs them in Stackweaver's order (type, shape, number) before any request.
func TestScheduleLateTypeLaunchChecks(t *testing.T) {
	ctx := context.Background()
	inexact := testDyn(t, map[string]attr.Value{"retries": testNumber(t, "9007199254740993")})
	scalar := types.DynamicValue(types.StringValue("x"))
	for name, v := range map[string]types.Dynamic{"inexact number": inexact, "scalar": scalar} {
		if d := testScheduleValidate(t, types.StringUnknown(), v); d.HasError() {
			t.Errorf("unknown type with a %s was refused at plan: %v", name, d)
		}
	}
	for _, c := range []struct {
		typ, name string
		vars      types.Dynamic
		want      string
	}{
		{"playbook_sync", "inexact number", inexact, "config is not accepted for playbook_sync schedules"},
		{"job_template", "inexact number", inexact, ansibleVarsInexactDetail("extra_vars")},
		{"job_template", "scalar", scalar, "config.extra_vars must be an object"},
	} {
		client, requests := testRecordingClient(t)
		r := &resourceStackweaverAnsibleSchedule{}
		r.Configure(ctx, resource.ConfigureRequest{ProviderData: client}, &resource.ConfigureResponse{})
		plan := testScheduleValues(t, testScheduleAttrs(types.StringValue(c.typ)), c.vars)
		resp := &resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Schema.Type().TerraformType(ctx), nil)}}
		r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan(plan)}, resp)
		if resp.Diagnostics.ErrorsCount() != 1 || !strings.HasPrefix(resp.Diagnostics.Errors()[0].Detail(), c.want) {
			t.Errorf("%s with a %s: %v, want one refusal starting %q", c.typ, c.name, resp.Diagnostics, c.want)
		}
		if n := requests.Load(); n != 0 {
			t.Errorf("%s with a %s: %d requests reached Stackweaver, want none", c.typ, c.name, n)
		}
	}
}

// TestScheduleTypedNullExtraVarsIsOmitted pins R-13's AC-08 finding: extra_vars = tomap(null), a typed
// null inside the dynamic value, is an omitted launch value like a literal null, so a playbook_sync
// schedule is not refused and a job_template schedule's config carries no extra_vars.
func TestScheduleTypedNullExtraVarsIsOmitted(t *testing.T) {
	typedNull := types.DynamicValue(types.MapNull(types.StringType))
	if d := testScheduleValidate(t, types.StringValue("playbook_sync"), typedNull); d.HasError() {
		t.Errorf("playbook_sync with extra_vars = tomap(null): %v, want no refusal", d)
	}
	lv := scheduleLaunchValues{ExtraVars: typedNull, Limit: types.StringValue("web"), Tags: types.StringNull(), SkipTags: types.StringNull()}
	cfg, err := lv.config()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg["extra_vars"]; ok || cfg["limit"] != "web" {
		t.Errorf("config = %#v, want limit alone", cfg)
	}
	if (scheduleLaunchValues{ExtraVars: typedNull, Limit: types.StringNull(), Tags: types.StringNull(), SkipTags: types.StringNull()}).any() {
		t.Error("a typed null extra_vars counts as a launch value")
	}
}

// TestScheduleTypedNullExtraVarsSettles pins R-15's AC-05 finding: a configured extra_vars = tomap(null)
// on a schedule whose stored config has no extra_vars sends no config and refreshes to the same typed
// null, so the plan settles instead of resending config: {} on every apply.
func TestScheduleTypedNullExtraVarsSettles(t *testing.T) {
	typedNull := types.DynamicValue(types.MapNull(types.StringType))
	none := scheduleLaunchValues{ExtraVars: types.DynamicNull(), Limit: types.StringNull(), Tags: types.StringNull(), SkipTags: types.StringNull()}
	planned := none
	planned.ExtraVars = typedNull
	if cfg, err := scheduleUpdateConfig(planned, none); err != nil || cfg != nil {
		t.Errorf("typed null against null: config = %#v, %v; want nothing sent", cfg, err)
	}
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "job-template":{"data":{"id":"jt-1","type":"job-templates"}}}}}`
	got := refreshScheduleWith(t, doc, func(p *modelStackweaverAnsibleSchedule) { p.ExtraVars = typedNull })
	if !got.ExtraVars.Equal(typedNull) {
		t.Errorf("refreshed extra_vars = %s, want the configured typed null kept", got.ExtraVars)
	}
}

// TestScheduleUnknownTypedExtraVarsWaits pins R-17 F-01: on a playbook_sync schedule, an extra_vars
// expression unknown at plan inside a known type, such as tomap(cond ? {...} : null), is not refused at
// plan, because it may resolve to null; once known, a map is refused and a null is not.
func TestScheduleUnknownTypedExtraVarsWaits(t *testing.T) {
	pb := types.StringValue("playbook_sync")
	if d := testScheduleValidate(t, pb, types.DynamicValue(types.MapUnknown(types.StringType))); d.HasError() {
		t.Errorf("an unknown typed extra_vars was refused at plan: %v", d)
	}
	known := types.DynamicValue(types.MapValueMust(types.StringType, map[string]attr.Value{"example": types.StringValue("v")}))
	if d := testScheduleValidate(t, pb, known); !d.HasError() {
		t.Error("a known map on a playbook_sync schedule was not refused")
	}
	if (scheduleLaunchValues{ExtraVars: types.DynamicValue(types.MapUnknown(types.StringType)), Limit: types.StringNull(), Tags: types.StringNull(), SkipTags: types.StringNull()}).any() {
		t.Error("an unknown typed extra_vars counts as a set launch value at plan")
	}
}

// TestScheduleStateUpgradeFailureGuidance pins that every failed v0 config state upgrade tells the
// operator that changing the configuration does not get past the error and gives the exact state rm
// and import recovery commands with the schedule ID, and that importing the schedule recovers cleanly.
func TestScheduleStateUpgradeFailureGuidance(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown key":         `{"limit":"web","secret-api-token":5}`,
		"not json":            `not json`,
		"non-object json":     `["a"]`,
		"mistyped extra_vars": `{"extra_vars":"x"}`,
		"mistyped limit":      `{"limit":42}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, resp := upgradeScheduleState(t, scheduleStateV0(types.StringValue(raw)))
			if !resp.Diagnostics.HasError() {
				t.Fatalf("config %s upgraded without error, want refusal", raw)
			}
			detail := resp.Diagnostics.Errors()[0].Detail()
			for _, want := range []string{
				"sch-1",
				"Changing the configuration does not get past",
				"terraform state rm",
				"terraform import",
			} {
				if !strings.Contains(detail, want) {
					t.Errorf("error detail %q missing %q", detail, want)
				}
			}
			if name == "unknown key" {
				if !strings.Contains(detail, "1 unsupported key") {
					t.Errorf("error detail %q missing unsupported key count", detail)
				}
				if strings.Contains(detail, "secret-api-token") {
					t.Errorf("error detail %q echoed unsupported key name", detail)
				}
			}
		})
	}

	// Recovery: after removing the failed v0 resource from state, ImportState -> Read -> ModifyPlan
	// recovers the schedule under the same ID, warns about the unsupported key without echoing its
	// name, keeps the supported launch value, and produces an empty next plan with no writes.
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","misfire-grace":3600,
	  "config":{"limit":"web","secret-api-token":5}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = w.Write([]byte(doc))
	}))
	defer srv.Close()
	client, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r := &resourceStackweaverAnsibleSchedule{}
	r.Configure(ctx, resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: client, Organization: "acme"}}, &resource.ConfigureResponse{})
	sch := scheduleSchema(2)
	emptyRaw := tftypes.NewValue(sch.Type().TerraformType(ctx), nil)

	importResp := &resource.ImportStateResponse{State: tfsdk.State{Schema: sch, Raw: emptyRaw}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "sch-1"}, importResp)
	if importResp.Diagnostics.HasError() {
		t.Fatalf("ImportState failed: %v", importResp.Diagnostics)
	}

	readResp := &resource.ReadResponse{State: tfsdk.State{Schema: sch, Raw: emptyRaw}}
	r.Read(ctx, resource.ReadRequest{State: importResp.State}, readResp)
	if readResp.Diagnostics.HasError() {
		t.Fatalf("Read after ImportState failed: %v", readResp.Diagnostics)
	}
	var imported modelStackweaverAnsibleSchedule
	if d := readResp.State.Get(ctx, &imported); d.HasError() {
		t.Fatal(d)
	}
	if imported.ID.ValueString() != "sch-1" || imported.Limit.ValueString() != "web" || imported.JobTemplateID.ValueString() != "jt-1" {
		t.Errorf("imported id=%v limit=%v job_template_id=%v, want sch-1, web, jt-1", imported.ID, imported.Limit, imported.JobTemplateID)
	}
	if readResp.Diagnostics.WarningsCount() != 1 {
		t.Fatalf("warnings = %v, want 1 warning", readResp.Diagnostics.Warnings())
	}
	warn := readResp.Diagnostics.Warnings()[0].Detail()
	if !strings.Contains(warn, "1 unsupported key") || strings.Contains(warn, "secret-api-token") {
		t.Errorf("warning %q should report unsupported key count without echoing key name", warn)
	}

	// Next plan against the matching configuration produces no errors, no replacement, and keeps
	// the same schedule ID and attributes unchanged.
	cfgModel := imported
	cfgModel.ID = types.StringNull()
	cfgModel.Description = types.StringNull()
	cfgModel.Status = types.StringNull()
	cfgModel.MisfireGrace = types.Int64Null()
	cfgPlan := tfsdk.Plan{Schema: sch}
	if d := cfgPlan.Set(ctx, cfgModel); d.HasError() {
		t.Fatal(d)
	}
	cfg := tfsdk.Config{Schema: sch, Raw: cfgPlan.Raw}
	planned := tfsdk.Plan{Schema: sch}
	if d := planned.Set(ctx, imported); d.HasError() {
		t.Fatal(d)
	}
	planResp := &resource.ModifyPlanResponse{Plan: planned}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{Config: cfg, State: readResp.State, Plan: planned}, planResp)
	if planResp.Diagnostics.HasError() {
		t.Fatalf("ModifyPlan after import failed: %v", planResp.Diagnostics)
	}
	if len(planResp.RequiresReplace) != 0 {
		t.Fatalf("RequiresReplace = %v, want none", planResp.RequiresReplace)
	}
	var afterPlan modelStackweaverAnsibleSchedule
	if d := planResp.Plan.Get(ctx, &afterPlan); d.HasError() {
		t.Fatal(d)
	}
	if scheduleReplacementPlanned(imported, afterPlan) || !afterPlan.ID.Equal(imported.ID) || !afterPlan.Limit.Equal(imported.Limit) || !afterPlan.MisfireGrace.Equal(imported.MisfireGrace) {
		t.Fatalf("next plan changed imported schedule: before=%+v after=%+v", imported, afterPlan)
	}
	for _, req := range requests {
		if !strings.HasPrefix(req, "GET ") {
			t.Errorf("recovery sent %s, want only reads", req)
		}
	}
}

// TestScheduleExtraVarsSensitivityMatchesNeighbours pins that schedule extra_vars stays non-sensitive
// to match neighbouring Ansible resources (job template and job), and that the resource page documents
// that it is not marked sensitive and is not encrypted in state.
func TestScheduleExtraVarsSensitivityMatchesNeighbours(t *testing.T) {
	ctx := context.Background()
	var schedResp, jtResp resource.SchemaResponse
	NewAnsibleScheduleResource().Schema(ctx, resource.SchemaRequest{}, &schedResp)
	NewAnsibleJobTemplateResource().Schema(ctx, resource.SchemaRequest{}, &jtResp)
	schedAttr := schedResp.Schema.Attributes["extra_vars"]
	jtAttr := jtResp.Schema.Attributes["extra_vars"]
	if schedAttr.IsSensitive() != jtAttr.IsSensitive() || schedAttr.IsSensitive() {
		t.Fatalf("schedule extra_vars sensitive=%v, job_template extra_vars sensitive=%v; want both false",
			schedAttr.IsSensitive(), jtAttr.IsSensitive())
	}
	b, err := os.ReadFile("../../website/docs/r/ansible_schedule.html.markdown")
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(b)), " ")
	for _, want := range []string{"not marked sensitive", "Terraform state"} {
		if !strings.Contains(flat, want) {
			t.Errorf("resource page missing %q for extra_vars sensitivity documentation", want)
		}
	}
}

// TestScheduleUpgradeDocRecovery pins that the resource documentation page limits the automatic v0
// state upgrade promise to the supported config shape and documents the exact state rm and import
// recovery commands.
func TestScheduleUpgradeDocRecovery(t *testing.T) {
	b, err := os.ReadFile("../../website/docs/r/ansible_schedule.html.markdown")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	start := strings.Index(src, "## Upgrading from 0.6.x and earlier")
	if start < 0 {
		t.Fatal("missing upgrade section in website/docs/r/ansible_schedule.html.markdown")
	}
	end := strings.Index(src[start:], "\n## Import")
	if end < 0 {
		t.Fatal("missing Import section after upgrade section")
	}
	section := src[start : start+end]
	flat := strings.Join(strings.Fields(section), " ")
	if strings.Contains(flat, "The provider upgrades existing state on the first plan") {
		t.Error("upgrade section still makes an unbounded promise to upgrade all existing state")
	}
	for _, want := range []string{
		"terraform state rm stackweaver_ansible_schedule.",
		"terraform import stackweaver_ansible_schedule.",
		"does not get past",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("upgrade section missing %q", want)
		}
	}
}
