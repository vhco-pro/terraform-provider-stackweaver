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
