// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"sort"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// ---------------------------------------------------------------------------
// Stackweaver delta: plan security scanning settings
// ---------------------------------------------------------------------------
//
// A workspace's plan security scan settings are native attributes of the workspace resource
// (Stackweaver plan security scanning). They travel in the same native PATCH and GET as the other
// native settings (workspaceNativeChanges, workspaceNativeRead) and are Optional and Computed with
// no default, so a configuration that names none, a TFE configuration included, keeps the API's
// defaults (advisory, Trivy, high, high, no ignored rules) and plans no change. The scanner and
// ignored rule lists are sets: their order means nothing.

var planScanRuleID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

var planScanSeverities = []string{"low", "medium", "high", "critical"}

// workspacePlanScanStrings are the string settings, by attribute and wire key.
var workspacePlanScanStrings = []struct{ key, wire string }{
	{"plan_scan_mode", "plan-scan-mode"},
	{"plan_scan_severity_threshold", "plan-scan-severity-threshold"},
	{"plan_scan_checkov_severity", "plan-scan-checkov-severity"},
}

// workspacePlanScanSets are the set settings, by attribute and wire key.
var workspacePlanScanSets = []struct{ key, wire string }{
	{"plan_scan_scanners", "plan-scan-scanners"},
	{"plan_scan_ignored_rules", "plan-scan-ignored-rules"},
}

// workspacePlanScanSchema returns the resource schema of the scan settings.
func workspacePlanScanSchema() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		"plan_scan_mode": {
			Type: schema.TypeString, Optional: true, Computed: true,
			ValidateFunc: validation.StringInSlice([]string{"off", "advisory", "mandatory"}, false),
		},
		"plan_scan_scanners": {
			Type: schema.TypeSet, Optional: true, Computed: true, MinItems: 1,
			Elem: &schema.Schema{Type: schema.TypeString, ValidateFunc: validation.StringInSlice([]string{"trivy", "checkov"}, false)},
		},
		"plan_scan_severity_threshold": {
			Type: schema.TypeString, Optional: true, Computed: true,
			ValidateFunc: validation.StringInSlice(planScanSeverities, false),
		},
		"plan_scan_checkov_severity": {
			Type: schema.TypeString, Optional: true, Computed: true,
			ValidateFunc: validation.StringInSlice(planScanSeverities, false),
		},
		"plan_scan_ignored_rules": {
			Type: schema.TypeSet, Optional: true, Computed: true, MaxItems: 200,
			Elem: &schema.Schema{Type: schema.TypeString, ValidateFunc: validation.StringMatch(planScanRuleID, "a rule ID of letters, digits, '_', '.' and '-', up to 64 characters")},
		},
	}
}

// workspacePlanScanDataSchema returns the data source schema of the scan settings: read-only.
func workspacePlanScanDataSchema() map[string]*schema.Schema {
	set := func() *schema.Schema {
		return &schema.Schema{Type: schema.TypeSet, Computed: true, Elem: &schema.Schema{Type: schema.TypeString}}
	}
	return map[string]*schema.Schema{
		"plan_scan_mode":               {Type: schema.TypeString, Computed: true},
		"plan_scan_scanners":           set(),
		"plan_scan_severity_threshold": {Type: schema.TypeString, Computed: true},
		"plan_scan_checkov_severity":   {Type: schema.TypeString, Computed: true},
		"plan_scan_ignored_rules":      set(),
	}
}

// configuredStringSet returns the configured value of set attribute key, sorted, and whether the
// configuration sets it.
func configuredStringSet(raw cty.Value, key string) ([]string, bool) {
	if raw.IsNull() || !raw.IsKnown() || !raw.Type().IsObjectType() || !raw.Type().HasAttribute(key) {
		return nil, false
	}
	v := raw.GetAttr(key)
	if v.IsNull() || !v.IsWhollyKnown() || (!v.Type().IsSetType() && !v.Type().IsListType()) {
		return nil, false
	}
	out := []string{}
	for it := v.ElementIterator(); it.Next(); {
		_, e := it.Element()
		if e.IsNull() || e.Type() != cty.String {
			continue
		}
		out = append(out, e.AsString())
	}
	sort.Strings(out)
	return out, true
}

// stateStringSet returns a set attribute's value in state, sorted.
func stateStringSet(v any) []string {
	out := []string{}
	if s, ok := v.(*schema.Set); ok {
		for _, e := range s.List() {
			out = append(out, fmt.Sprint(e))
		}
	}
	sort.Strings(out)
	return out
}

// workspacePlanScanChanges adds the scan settings to change to the native PATCH attributes, by
// wire key, and returns the setting names they come from: on create every setting the
// configuration sets, on update those whose configured value differs from state.
func workspacePlanScanChanges(d *schema.ResourceData, create bool, changed map[string]any) []string {
	raw := d.GetRawConfig()
	var keys []string
	for _, s := range workspacePlanScanStrings {
		v, ok := levelConfigured(raw, s.key)
		if !ok {
			continue
		}
		if !create {
			if old, _ := d.GetChange(s.key); fmt.Sprint(old) == fmt.Sprint(v) {
				continue
			}
		}
		changed[s.wire] = v
		keys = append(keys, s.key)
	}
	for _, s := range workspacePlanScanSets {
		v, ok := configuredStringSet(raw, s.key)
		if !ok {
			continue
		}
		if !create {
			if old, _ := d.GetChange(s.key); fmt.Sprint(stateStringSet(old)) == fmt.Sprint(v) {
				continue
			}
		}
		changed[s.wire] = v
		keys = append(keys, s.key)
	}
	return keys
}

// setWorkspacePlanScan sets the scan settings from the workspace's native attributes; an API that
// reports none leaves them empty.
func setWorkspacePlanScan(d *schema.ResourceData, attrs map[string]any) error {
	for _, s := range workspacePlanScanStrings {
		v, _ := nativeString(attrs, s.wire)
		if err := d.Set(s.key, v); err != nil {
			return err
		}
	}
	for _, s := range workspacePlanScanSets {
		items := []any{}
		if list, ok := attrs[s.wire].([]any); ok {
			for _, e := range list {
				if str, ok := e.(string); ok {
					items = append(items, str)
				}
			}
		}
		if err := d.Set(s.key, items); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
