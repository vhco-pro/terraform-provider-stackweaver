// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"reflect"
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
