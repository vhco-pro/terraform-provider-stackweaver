// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestScheduleLaunchConfig(t *testing.T) {
	ctx := context.Background()
	none := scheduleLaunchValues{
		ExtraVars: types.MapNull(types.StringType), Limit: types.StringNull(),
		Tags: types.StringNull(), SkipTags: types.StringNull(),
	}
	got, err := none.config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("no launch values: config = %#v, want an empty, non-nil map", got)
	}

	vars, _ := types.MapValue(types.StringType, map[string]attr.Value{"a": types.StringValue("1")})
	all := scheduleLaunchValues{
		ExtraVars: vars, Limit: types.StringValue("web"),
		Tags: types.StringValue("deploy"), SkipTags: types.StringValue(""),
	}
	got, err = all.config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"extra_vars": map[string]any{"a": "1"}, "limit": "web", "tags": "deploy", "skip_tags": ""}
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
	elems := lv.ExtraVars.Elements()
	if elems["reboot"].(types.String).ValueString() != "false" || elems["name"].(types.String).ValueString() != "x" {
		t.Errorf("extra_vars = %v, want reboot=\"false\" (JSON text) and name=\"x\"", elems)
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
	if lv.Limit.ValueString() != "web" || lv.ExtraVars.Elements()["a"].(types.String).ValueString() != "1" {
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
	ctx := context.Background()
	vars := func(v string) types.Map {
		m, _ := types.MapValue(types.StringType, map[string]attr.Value{"retries": types.StringValue(v)})
		return m
	}
	none := scheduleLaunchValues{
		ExtraVars: types.MapNull(types.StringType), Limit: types.StringNull(),
		Tags: types.StringNull(), SkipTags: types.StringNull(),
	}
	withVars := func(v string) scheduleLaunchValues {
		lv := none
		lv.ExtraVars = vars(v)
		return lv
	}

	got, err := scheduleUpdateConfig(ctx, withVars("3"), withVars("3"))
	if err != nil || got != nil {
		t.Errorf("unchanged launch values: config = %#v, %v, want nil (omitted)", got, err)
	}
	got, err = scheduleUpdateConfig(ctx, none, none)
	if err != nil || got != nil {
		t.Errorf("no launch values before or after: config = %#v, %v, want nil (omitted)", got, err)
	}
	got, err = scheduleUpdateConfig(ctx, withVars("4"), withVars("3"))
	want := map[string]any{"extra_vars": map[string]any{"retries": "4"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("changed value: config = %#v, %v, want %#v", got, err, want)
	}
	got, err = scheduleUpdateConfig(ctx, none, withVars("3"))
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("last value removed: config = %#v, %v, want an empty, non-nil map", got, err)
	}
}

// TestScheduleConfigUpgradeV0ValueTypes pins R-10 F-02: the upgrader converts every extra_vars value
// to a string (a number or boolean to its text, an object or array to its JSON text), as reads do
// (D-03), and rejects, naming the schedule, extra_vars that is not an object and a limit, tags or
// skip_tags that is not a string.
func TestScheduleConfigUpgradeV0ValueTypes(t *testing.T) {
	ctx := context.Background()
	lv, err := upgradeScheduleConfigV0(ctx, "sch-1", `{"extra_vars":{"retries":3,"debug":true,"nested":{"a":1},"list":[1,2]}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"retries": "3", "debug": "true", "nested": `{"a":1}`, "list": "[1,2]"}
	for k, v := range want {
		if got := lv.ExtraVars.Elements()[k].(types.String).ValueString(); got != v {
			t.Errorf("extra_vars.%s = %q, want %q", k, got, v)
		}
	}
	for _, raw := range []string{`{"extra_vars":"x"}`, `{"extra_vars":[1]}`, `{"limit":3}`, `{"tags":["a"]}`, `{"skip_tags":true}`} {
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
	sch := scheduleSchema(1)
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
	resp := &resource.UpgradeStateResponse{State: tfsdk.State{Schema: scheduleSchema(1)}}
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
	if v, ok := got.ExtraVars.Elements()["env"].(types.String); !ok || v.ValueString() != "staging" {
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
	sch := scheduleSchema(1)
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

// TestScheduleConfigUpgradeV0KeepsNumberPrecision pins R-14 F-04 on the upgrade path.
func TestScheduleConfigUpgradeV0KeepsNumberPrecision(t *testing.T) {
	lv, err := upgradeScheduleConfigV0(context.Background(), "sch-1", `{"extra_vars":{"big":9007199254740993,"obj":{"n":9007199254740993}}}`)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"big": "9007199254740993", "obj": `{"n":9007199254740993}`} {
		if v, ok := lv.ExtraVars.Elements()[k].(types.String); !ok || v.ValueString() != want {
			t.Errorf("extra_vars.%s = %v, want %s", k, lv.ExtraVars.Elements()[k], want)
		}
	}
}
