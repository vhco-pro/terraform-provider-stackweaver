// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"io"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. A declarative cron
// schedule that periodically triggers an Ansible target. Registered only under
// "stackweaver_ansible_schedule" (no tfe_ alias).
var (
	_ resource.Resource                   = &resourceStackweaverAnsibleSchedule{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverAnsibleSchedule{}
	_ resource.ResourceWithImportState    = &resourceStackweaverAnsibleSchedule{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverAnsibleSchedule{}
	_ resource.ResourceWithUpgradeState   = &resourceStackweaverAnsibleSchedule{}
	_ resource.ResourceWithModifyPlan     = &resourceStackweaverAnsibleSchedule{}
)

// NewAnsibleScheduleResource is the factory registered in frameworkResources.
func NewAnsibleScheduleResource() resource.Resource {
	return &resourceStackweaverAnsibleSchedule{}
}

type resourceStackweaverAnsibleSchedule struct {
	config ConfiguredClient
}

type modelStackweaverAnsibleSchedule struct {
	ID                types.String  `tfsdk:"id"`
	Name              types.String  `tfsdk:"name"`
	Description       types.String  `tfsdk:"description"`
	Type              types.String  `tfsdk:"type"`
	JobTemplateID     types.String  `tfsdk:"job_template_id"`
	InventorySourceID types.String  `tfsdk:"inventory_source_id"`
	PlaybookID        types.String  `tfsdk:"playbook_id"`
	WorkflowID        types.String  `tfsdk:"workflow_id"`
	InventoryID       types.String  `tfsdk:"inventory_id"`
	CronExpression    types.String  `tfsdk:"cron_expression"`
	Timezone          types.String  `tfsdk:"timezone"`
	StartDateTime     types.String  `tfsdk:"start_date_time"`
	EndDateTime       types.String  `tfsdk:"end_date_time"`
	ExtraVars         types.Dynamic `tfsdk:"extra_vars"`
	Limit             types.String  `tfsdk:"limit"`
	Tags              types.String  `tfsdk:"tags"`
	SkipTags          types.String  `tfsdk:"skip_tags"`
	Enabled           types.Bool    `tfsdk:"enabled"`
	Status            types.String  `tfsdk:"status"`
	NextRunAt         types.String  `tfsdk:"next_run_at"`
	LastRunAt         types.String  `tfsdk:"last_run_at"`
	LastRunStatus     types.String  `tfsdk:"last_run_status"`
	LastJobID         types.String  `tfsdk:"last_job_id"`
	LastWorkItemID    types.String  `tfsdk:"last_work_item_id"`
	LastRunError      types.String  `tfsdk:"last_run_error"`
	RunCount          types.Int64   `tfsdk:"run_count"`
	MisfireGrace      types.Int64   `tfsdk:"misfire_grace"`
	LastSkippedAt     types.String  `tfsdk:"last_skipped_at"`
	LastSkipReason    types.String  `tfsdk:"last_skip_reason"`
}

// modelStackweaverAnsibleScheduleV0 is the schema version 0 state (provider 0.6.x and earlier),
// with the launch values in a raw config JSON string.
type modelStackweaverAnsibleScheduleV0 struct {
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	Description       types.String `tfsdk:"description"`
	Type              types.String `tfsdk:"type"`
	JobTemplateID     types.String `tfsdk:"job_template_id"`
	InventorySourceID types.String `tfsdk:"inventory_source_id"`
	PlaybookID        types.String `tfsdk:"playbook_id"`
	WorkflowID        types.String `tfsdk:"workflow_id"`
	CronExpression    types.String `tfsdk:"cron_expression"`
	Timezone          types.String `tfsdk:"timezone"`
	StartDateTime     types.String `tfsdk:"start_date_time"`
	EndDateTime       types.String `tfsdk:"end_date_time"`
	Config            types.String `tfsdk:"config"`
	Status            types.String `tfsdk:"status"`
	NextRunAt         types.String `tfsdk:"next_run_at"`
	LastRunAt         types.String `tfsdk:"last_run_at"`
	LastRunStatus     types.String `tfsdk:"last_run_status"`
	LastJobID         types.String `tfsdk:"last_job_id"`
	RunCount          types.Int64  `tfsdk:"run_count"`
}

// scheduleLaunchValues are the values a job_template schedule applies to the job it launches,
// sent in the schedule's config object (D5).
type scheduleLaunchValues struct {
	ExtraVars types.Dynamic
	Limit     types.String
	Tags      types.String
	SkipTags  types.String
}

// scheduleTypes are the API's five schedule types (CreateScheduleRequest's oneof binding,
// backend/internal/api/v2/handlers/ansible/schedules.go:86-105 at 70610744d).
var scheduleTypes = []string{"job_template", "inventory_source", "playbook_sync", "workflow", "inventory_sync"}

// scheduleLaunchKeys are the config keys the API accepts, in a stable order for messages.
var scheduleLaunchKeys = []string{"extra_vars", "limit", "tags", "skip_tags"}

// any reports whether a launch value is set.
//
// Only a known, non-null value counts: an unknown one at plan may resolve to null, so it is judged
// at apply, where every value is known (R-14 F-03).
func (lv scheduleLaunchValues) any() bool {
	set := func(v attr.Value) bool { return !v.IsNull() && !v.IsUnknown() }
	// A typed null inside the dynamic extra_vars, such as tomap(null), is omitted like a literal null,
	// and a typed value still unknown inside it waits for apply like an unknown one (R-17 F-01).
	vars := set(lv.ExtraVars) && !lv.ExtraVars.IsUnderlyingValueNull() && !lv.ExtraVars.IsUnderlyingValueUnknown()
	return vars || set(lv.Limit) || set(lv.Tags) || set(lv.SkipTags)
}

// config builds the config object: an empty, non-nil map when no value is set, so an update
// always replaces the stored config.
func (lv scheduleLaunchValues) config() (map[string]any, error) {
	out := map[string]any{}
	if !lv.ExtraVars.IsNull() && !lv.ExtraVars.IsUnknown() && !lv.ExtraVars.IsUnderlyingValueNull() {
		vars, err := ansibleVarsToRequest(lv.ExtraVars)
		if err != nil {
			return nil, err
		}
		out["extra_vars"] = vars
	}
	for key, v := range map[string]types.String{"limit": lv.Limit, "tags": lv.Tags, "skip_tags": lv.SkipTags} {
		if !v.IsNull() && !v.IsUnknown() {
			out[key] = v.ValueString()
		}
	}
	return out, nil
}

// scheduleLaunchValuesFromConfig reads launch values from a stored config. An absent key is null; each
// extra_vars value keeps its JSON type (#55, D3), so it reads back without loss.
func scheduleLaunchValuesFromConfig(_ context.Context, cfg map[string]any) (scheduleLaunchValues, error) {
	lv := scheduleLaunchValues{
		ExtraVars: types.DynamicNull(),
		Limit:     types.StringNull(),
		Tags:      types.StringNull(),
		SkipTags:  types.StringNull(),
	}
	if raw, ok := cfg["extra_vars"]; ok {
		vars, ok := raw.(map[string]any)
		if !ok {
			return lv, fmt.Errorf("config.extra_vars is not an object")
		}
		v, err := ansibleVarsFromAny(vars)
		if err != nil {
			return lv, fmt.Errorf("config.extra_vars: %w", err)
		}
		lv.ExtraVars = types.DynamicValue(v)
	}
	for key, dst := range map[string]*types.String{"limit": &lv.Limit, "tags": &lv.Tags, "skip_tags": &lv.SkipTags} {
		if raw, ok := cfg[key]; ok {
			str, ok := raw.(string)
			if !ok {
				return lv, fmt.Errorf("config.%s is not a string", key)
			}
			*dst = types.StringValue(str)
		}
	}
	return lv, nil
}

// scheduleLegacyConfigKeys returns, sorted, the keys of a stored config other than the four launch
// values. Stackweaver before 3eec74173 stored any key; the current API returns them and refuses to
// launch a schedule that holds them (scheduleLaunchOverrides, core/services/ansible/schedule_config.go
// at 70610744d). The provider cannot represent them, so it reports them (R-28 F-02).
func scheduleLegacyConfigKeys(cfg map[string]any) []string {
	var keys []string
	for k := range cfg {
		if !slices.Contains(scheduleLaunchKeys, k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// scheduleLaunchValuesLenient reads each launch key on its own: a value of the right type is kept, and a
// recognized key of the wrong type (an older Stackweaver accepted {"limit":42}) reads as unset and is
// returned, sorted, so the others still read (R-29 F-02).
func scheduleLaunchValuesLenient(ctx context.Context, cfg map[string]any) (scheduleLaunchValues, []string) {
	lv, _ := scheduleLaunchValuesFromConfig(ctx, map[string]any{})
	var invalid []string
	for _, key := range scheduleLaunchKeys {
		raw, ok := cfg[key]
		if !ok {
			continue
		}
		one, err := scheduleLaunchValuesFromConfig(ctx, map[string]any{key: raw})
		if err != nil {
			invalid = append(invalid, key)
			continue
		}
		switch key {
		case "extra_vars":
			lv.ExtraVars = one.ExtraVars
		case "limit":
			lv.Limit = one.Limit
		case "tags":
			lv.Tags = one.Tags
		case "skip_tags":
			lv.SkipTags = one.SkipTags
		}
	}
	sort.Strings(invalid)
	return lv, invalid
}

// scheduleUnsupportedKeyCount formats a count of unsupported config keys without naming them.
func scheduleUnsupportedKeyCount(n int) string {
	if n == 1 {
		return "1 unsupported key"
	}
	return fmt.Sprintf("%d unsupported keys", n)
}

// scheduleConfigIssues describes what a stored config holds that the provider cannot manage: keys other
// than the four launch values (reported by count without printing key names, so a credential stored as a
// key is never echoed), and launch values of the wrong type; "" when there is none.
func scheduleConfigIssues(ctx context.Context, cfg map[string]any) string {
	var parts []string
	if keys := scheduleLegacyConfigKeys(cfg); len(keys) > 0 {
		parts = append(parts, "keys Terraform does not manage ("+scheduleUnsupportedKeyCount(len(keys))+"; names omitted)")
	}
	if _, invalid := scheduleLaunchValuesLenient(ctx, cfg); len(invalid) > 0 {
		parts = append(parts, "launch values of the wrong type ("+strings.Join(invalid, ", ")+": extra_vars must be an object, "+
			"limit, tags and skip_tags strings), which Terraform reads as unset")
	}
	return strings.Join(parts, " and ")
}

// scheduleLegacyConfigDetail is the diagnostic for a stored config the provider cannot manage whole: a
// warning on refresh and import, and the refusal of an update that would rewrite the config.
func scheduleLegacyConfigDetail(id, issues string) string {
	return fmt.Sprintf("Schedule %s stores config %s, which an older Stackweaver "+
		"accepted. Stackweaver refuses to launch the schedule while they are present. An update that changes "+
		"extra_vars, limit, tags or skip_tags rewrites the whole config, so the provider refuses it rather than "+
		"drop or overwrite them: remove or correct them in Stackweaver, keeping any launch values you need in this "+
		"configuration, then apply again.", id, issues)
}

// scheduleLaunchValuesConfigError returns the rule a configuration breaks when it sets launch
// values on a schedule whose type is not job_template, or "". An unknown type is not judged.
func scheduleLaunchValuesConfigError(typ types.String, hasValues bool) string {
	if !hasValues || typ.IsUnknown() || typ.IsNull() || typ.ValueString() == "job_template" {
		return ""
	}
	return fmt.Sprintf("config is not accepted for %s schedules; send an empty config. Remove extra_vars, limit, tags and skip_tags: they apply only to a job_template schedule's launch.", typ.ValueString())
}

// scheduleExtraVarsShapeDetail is Stackweaver's refusal of an extra_vars that is not an object
// (scheduleLaunchOverrides, core/services/ansible/schedule_config.go:40-63 at 235b96131), followed by the
// Terraform remedy.
const scheduleExtraVarsShapeDetail = "config.extra_vars must be an object. Set extra_vars to an object of variable names to values."

// scheduleExtraVarsErrors refuses, on a job_template schedule, an extra_vars that is not an object and
// then a number in it that Stackweaver cannot store exactly, in Stackweaver's order after the schedule-type
// rule (D1, D4). Another type is left to scheduleLaunchValuesConfigError, and an unknown type waits for
// apply, where Create and Update call this again.
func scheduleExtraVarsErrors(typ types.String, extra types.Dynamic) diag.Diagnostics {
	var diags diag.Diagnostics
	if typ.IsNull() || typ.IsUnknown() || typ.ValueString() != "job_template" ||
		extra.IsNull() || extra.IsUnknown() || extra.IsUnderlyingValueNull() || extra.IsUnderlyingValueUnknown() {
		return diags
	}
	switch extra.UnderlyingValue().(type) {
	case basetypes.ObjectValue, basetypes.MapValue:
	default:
		diags.AddAttributeError(path.Root("extra_vars"), "Invalid extra_vars", scheduleExtraVarsShapeDetail)
		return diags
	}
	diags.Append(ansibleVarsNumbersOnly("extra_vars", extra)...)
	return diags
}

// scheduleUpdateConfig returns the config an update sends: nil, which omits it, when the planned
// launch values match state, so values the API holds stay as stored (a number in extra_vars is not
// rewritten as a string); otherwise the full object, {} when no value is left, so removing a value
// removes it on the server.
func scheduleUpdateConfig(plan, state scheduleLaunchValues) (map[string]any, error) {
	if scheduleExtraVarsSame(plan.ExtraVars, state.ExtraVars) && plan.Limit.Equal(state.Limit) &&
		plan.Tags.Equal(state.Tags) && plan.SkipTags.Equal(state.SkipTags) {
		return nil, nil
	}
	return plan.config()
}

// scheduleExtraVarsSame reports whether two extra_vars values are the same launch value: equal, or both
// absent, a typed null such as tomap(null) counting as absent like a literal null (R-15).
func scheduleExtraVarsSame(a, b types.Dynamic) bool {
	absent := func(v types.Dynamic) bool { return v.IsNull() || (!v.IsUnknown() && v.IsUnderlyingValueNull()) }
	return a.Equal(b) || (absent(a) && absent(b))
}

// scheduleTargets holds a schedule configuration's target ids.
type scheduleTargets struct {
	JobTemplateID     types.String
	InventorySourceID types.String
	PlaybookID        types.String
	WorkflowID        types.String
	InventoryID       types.String
}

// field returns the target a Terraform argument names, or nil for another name.
func (t *scheduleTargets) field(argument string) *types.String {
	switch argument {
	case "job_template_id":
		return &t.JobTemplateID
	case "inventory_source_id":
		return &t.InventorySourceID
	case "playbook_id":
		return &t.PlaybookID
	case "workflow_id":
		return &t.WorkflowID
	case "inventory_id":
		return &t.InventoryID
	}
	return nil
}

// scheduleTargetKeys are the API's key for each target argument, in a stable order for messages.
var scheduleTargetKeys = []struct{ argument, key string }{
	{"job_template_id", "job-template-id"}, {"inventory_source_id", "inventory-source-id"},
	{"playbook_id", "playbook-id"}, {"workflow_id", "workflow-id"}, {"inventory_id", "inventory-id"},
}

// scheduleTargetSyntaxError is a target the API would refuse as malformed.
type scheduleTargetSyntaxError struct{ argument, msg string }

// scheduleTargetSyntaxErrors refuses each known, non-empty target that uuid.Parse, which the API uses,
// does not accept, with the API's sentence ("Invalid inventory-id" and the others,
// backend/internal/api/v2/handlers/ansible/schedules.go at 70610744d) and the argument to fix. A
// replacement onto a mistyped target then fails at plan and keeps the schedule (R-19 F-03).
func scheduleTargetSyntaxErrors(t scheduleTargets) []scheduleTargetSyntaxError {
	var out []scheduleTargetSyntaxError
	for _, k := range scheduleTargetKeys {
		v := *t.field(k.argument)
		if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
			continue
		}
		if _, err := uuid.Parse(v.ValueString()); err != nil {
			out = append(out, scheduleTargetSyntaxError{k.argument, "Invalid " + k.key + ": " + k.argument + " must be a UUID, the id of the target."})
		}
	}
	return out
}

// scheduleInventorySyncTargetError states the API's rule that an inventory_sync schedule takes only
// inventory-id, when typ is inventory_sync and another target is set. An unknown type or target is
// not judged.
func scheduleInventorySyncTargetError(typ types.String, t scheduleTargets) string {
	if typ.IsUnknown() || typ.IsNull() || typ.ValueString() != "inventory_sync" {
		return ""
	}
	for _, other := range []types.String{t.JobTemplateID, t.InventorySourceID, t.PlaybookID, t.WorkflowID} {
		if !other.IsNull() && !other.IsUnknown() && other.ValueString() != "" {
			return "an inventory_sync schedule takes only inventory-id. Set only the inventory_id argument, and remove job_template_id, inventory_source_id, playbook_id and workflow_id."
		}
	}
	return ""
}

// refreshTarget is a target id after a refresh: the API's id in the configured spelling, null when the
// API holds none, and a configured "" kept as it is, since an empty target is the same as none
// (R-17 F-05).
func refreshTarget(prior, api types.String) types.String {
	if api.IsNull() && !prior.IsNull() && !prior.IsUnknown() && prior.ValueString() == "" {
		return prior
	}
	return keepIDSpelling(prior, api)
}

// scheduleTargetSentences are the API's refusals of a schedule without its type's target
// (backend/internal/api/v2/handlers/ansible/schedules.go and, for inventory_sync,
// core/services/ansible/scheduler.go at 70610744d), with the Terraform argument to set.
var scheduleTargetSentences = map[string]struct{ sentence, argument string }{
	"job_template":     {"job-template-id is required for job_template schedules", "job_template_id"},
	"inventory_source": {"inventory-source-id is required for inventory_source schedules", "inventory_source_id"},
	"playbook_sync":    {"playbook-id is required for playbook_sync schedules", "playbook_id"},
	"workflow":         {"workflow-id is required for workflow schedules", "workflow_id"},
	"inventory_sync":   {"inventory_id is required for inventory_sync schedules", "inventory_id"},
}

// scheduleTargetRequiredError states the API's rule when a known type's own target is null, or
// returns "". An unknown type or target is judged once known (R-15 F-01).
func scheduleTargetRequiredError(typ types.String, t scheduleTargets) string {
	if typ.IsUnknown() || typ.IsNull() {
		return ""
	}
	rule, ok := scheduleTargetSentences[typ.ValueString()]
	if !ok {
		return ""
	}
	target := map[string]types.String{
		"job_template_id": t.JobTemplateID, "inventory_source_id": t.InventorySourceID,
		"playbook_id": t.PlaybookID, "workflow_id": t.WorkflowID, "inventory_id": t.InventoryID,
	}[rule.argument]
	if !target.IsNull() && (target.IsUnknown() || target.ValueString() != "") {
		return ""
	}
	return rule.sentence + ". Set " + rule.argument + " for a " + typ.ValueString() + " schedule."
}

// scheduleTargetChangeReplaces reports whether a target's planned change is a change of target: null
// and "" are both no target, and two spellings of one UUID are one target (R-17 F-05).
func scheduleTargetChangeReplaces(state, plan types.String) bool {
	empty := func(v types.String) bool { return v.IsNull() || (!v.IsUnknown() && v.ValueString() == "") }
	if empty(state) && empty(plan) {
		return false
	}
	return !keepIDSpelling(state, plan).Equal(state)
}

// scheduleTargetReplaces reports whether a planned change of the argument target replaces the
// schedule. For a known type only its own target can: a non-matching target, even one unknown at plan
// that may resolve to "", never does, and the exactly-one and inventory_sync rules judge it once
// known. An unknown type keeps the per-target rule (R-21 F-03).
func scheduleTargetReplaces(typ types.String, argument string, state, plan types.String) bool {
	if typ.IsNull() || typ.IsUnknown() {
		return scheduleTargetChangeReplaces(state, plan)
	}
	rule, ok := scheduleTargetSentences[typ.ValueString()]
	// Another target never replaces (R-21 F-03). An existing schedule's own target unknown at plan
	// is refused by ModifyPlan while state holds a target (R-27 F-01); when Stackweaver cleared the
	// target because it was deleted, state reads null and the unknown new target replaces in the
	// initial plan, so Terraform never sees an update turn into a replacement (R-28 F-01).
	priorEmpty := state.IsNull() || (!state.IsUnknown() && state.ValueString() == "")
	if ok && (rule.argument != argument || (plan.IsUnknown() && !priorEmpty)) {
		return false
	}
	return scheduleTargetChangeReplaces(state, plan)
}

// scheduleUnknownTargetError refuses an existing schedule whose known type's own target is unknown at
// plan while state holds a target, or when changing an existing schedule's type. Terraform cannot
// compare an unknown target with state (which would replace the schedule and lose its status and run
// history even when it resolves to the same target), and when changing type it cannot verify that the
// new target exists in this organization before removing the schedule and its run record. A first
// create, which has no state, may use an unknown target, and a same-type replacement after Stackweaver
// cleared a deleted target may too, except for inventory_sync (R-27 F-01, R-28 F-01, R-29 F-01).
func scheduleUnknownTargetError(stateType, typ types.String, t scheduleTargets, prior types.String) string {
	if typ.IsNull() || typ.IsUnknown() {
		return ""
	}
	rule, ok := scheduleTargetSentences[typ.ValueString()]
	if !ok || !t.field(rule.argument).IsUnknown() {
		return ""
	}
	if !stateType.IsNull() && !stateType.IsUnknown() && !stateType.Equal(typ) {
		return rule.argument + " must be known at plan when changing an existing schedule's type: " +
			"Terraform cannot verify that the new target exists in this organization before replacing the schedule, " +
			"so a missing, foreign or ineligible target would fail after Terraform had removed the schedule and its " +
			"run record. Take the id from a value known at plan (apply its source first, for example with -target), " +
			"then apply again."
	}
	if prior.IsNull() || prior.ValueString() == "" {
		// A prior target Stackweaver cleared, because it was deleted, reads null: the schedule needs
		// a new target and is replaced in any case, so an unknown one is allowed (R-28 F-01), except
		// for inventory_sync: an inventory created in the same apply has never synced, which
		// Stackweaver requires of a target, so the replacement's create would fail after Terraform
		// destroyed the schedule (R-29 F-01).
		if typ.ValueString() != "inventory_sync" {
			return ""
		}
		return "inventory_id must be known at plan to replace this inventory_sync schedule, whose inventory was deleted: " +
			"an inventory created in the same apply has never synced, and Stackweaver refuses it as a target, after " +
			"Terraform has removed the schedule. Create the inventory and wait for its first sync first (for example " +
			"terraform apply -target on the inventory), then apply again."
	}
	return rule.argument + " must be known at plan for an existing schedule: an unknown value would replace the schedule, " +
		"losing its status and run history, even if it resolves to the same target. Take the id from a value known at plan " +
		"(apply its source first, for example with -target); to change the target, give the new id as a known value."
}

// scheduleTargetRefusal reads the known own target a replacement names and fails the plan while
// Stackweaver would refuse to create the replacement, because Terraform's default order deletes the
// schedule and its run record first: a missing target (404, R-30 F-01), a target of another
// organization than the one the replacement is created in (#73), or an inventory that cannot be synced
// on a schedule (scheduleInventoryEligibility). It runs for every planned replacement, a type change
// included, not only when refresh found the old target cleared (#73).
func scheduleTargetRefusal(ctx context.Context, client *stackweaver.Client, organization string, typ types.String, targets scheduleTargets) diag.Diagnostics {
	var diags diag.Diagnostics
	rule, ok := scheduleTargetSentences[typ.ValueString()]
	if !ok || typ.IsUnknown() || typ.IsNull() {
		return diags
	}
	target := *targets.field(rule.argument)
	base, ok := scheduleTargetPaths[rule.argument]
	if !ok || target.IsNull() || target.IsUnknown() || target.ValueString() == "" {
		return diags
	}
	svc := stackweaver.NewAnsibleSchedulesService(client)
	exists, err := svc.TargetExists(ctx, base+url.PathEscape(target.ValueString()))
	if err != nil {
		diags.AddError("Error reading the schedule's target", err.Error())
		return diags
	}
	if !exists {
		diags.AddAttributeError(path.Root(rule.argument), "Schedule target not found",
			fmt.Sprintf("%s %s does not exist, and Stackweaver would refuse to create the replacement after Terraform "+
				"had removed the schedule and its run record. Set %s to an existing target, or create the target first, "+
				"then apply again.", rule.argument, target.ValueString(), rule.argument))
		return diags
	}
	diags.Append(scheduleTargetOrganizationRefusal(ctx, svc, organization, rule.argument, target.ValueString())...)
	if diags.HasError() || rule.argument != "inventory_id" {
		return diags
	}
	return scheduleInventoryEligibility(ctx, client, target.ValueString())
}

// scheduleTargetOrganizationRefusal fails the plan when the target belongs to another organization
// than the one the replacement is created in: a token that can read two organizations sees the
// target, but Stackweaver refuses it as a referent of this one (inventoryEligible's
// referentNotFound and the other targets' organization checks) after the delete (#73).
func scheduleTargetOrganizationRefusal(ctx context.Context, svc *stackweaver.AnsibleSchedulesService, organization, argument, id string) diag.Diagnostics {
	var diags diag.Diagnostics
	if organization == "" {
		return diags
	}
	owner, err := svc.ScheduleTargetOrganization(ctx, argument, id)
	if err != nil {
		diags.AddError("Error reading the schedule target's organization", err.Error())
		return diags
	}
	same := strings.EqualFold(owner.Name, organization)
	if owner.ID != "" {
		orgID, err := svc.OrganizationExternalID(ctx, organization)
		if err != nil {
			diags.AddError("Error reading the organization", err.Error())
			return diags
		}
		same = strings.EqualFold(owner.ID, orgID)
	}
	if !same {
		diags.AddAttributeError(path.Root(argument), "Schedule target in another organization",
			fmt.Sprintf("%s %s belongs to another organization than %s, where the replacement schedule is created, and "+
				"Stackweaver would refuse it after Terraform had removed the schedule and its run record. Set %s to a "+
				"target of %s, then apply again.", argument, id, organization, argument, organization))
	}
	return diags
}

// scheduleInventoryEligibility reads the inventory a replacement inventory_sync schedule's configuration
// names and fails the plan unless Stackweaver would accept it as a target. When the API reports
// sync-schedulable, that boolean is authoritative, catching an inventory synced long ago whose
// applied sync sequence is still zero and accepting one Stackweaver marks schedulable. Against an
// older API that omits sync-schedulable, the check falls back to requiring a VCS inventory with a
// connection, a repository, a path and a set last-sync-at.
func scheduleInventoryEligibility(ctx context.Context, client *stackweaver.Client, id string) diag.Diagnostics {
	var diags diag.Diagnostics
	inv, err := stackweaver.NewAnsibleInventoriesService(client).Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			diags.AddAttributeError(path.Root("inventory_id"), "Schedule target not found",
				fmt.Sprintf("inventory_id %s does not exist, and Stackweaver "+
					"would refuse to create the replacement after Terraform had removed the schedule and its run record. "+
					"Set inventory_id to an existing, synced VCS inventory, then apply again.", id))
			return diags
		}
		diags.AddError("Error reading the schedule's inventory", err.Error())
		return diags
	}
	if inv.SyncSchedulable != nil {
		if !*inv.SyncSchedulable {
			diags.AddAttributeError(path.Root("inventory_id"), "Inventory cannot take an inventory_sync schedule",
				fmt.Sprintf("Inventory %s is not yet a valid target for this schedule's replacement: Stackweaver "+
					"reports that it cannot be the target of an inventory_sync schedule (it must be a VCS inventory "+
					"with a connection, a repository and a path that has completed its first sync). Replacing the "+
					"schedule would delete it before Stackweaver refuses the new one, losing the schedule and its "+
					"run record, so the plan stops here. Sync the inventory first, or choose an inventory whose "+
					"sync_schedulable is true.", id))
		}
		return diags
	}
	if inv.Type != "vcs" || inv.VCSConnectionID == "" || inv.VCSRepository == "" || inv.InventoryPath == "" || inv.LastSyncAt == "" {
		diags.AddAttributeError(path.Root("inventory_id"), "Inventory cannot be synced on a schedule",
			fmt.Sprintf("Inventory %s is not yet a valid target for this schedule's replacement: Stackweaver "+
				"accepts only a VCS inventory with a connection, a repository and a path that has completed its first sync, "+
				"and it would refuse the replacement after Terraform had removed the schedule and its run record. Give the "+
				"inventory a VCS connection, repository and path, wait for its first sync to succeed, then apply again.", id))
	}
	return diags
}

// scheduleTargetPaths are the API reads of each target a cleared target can be checked against
// (R-30 F-01).
var scheduleTargetPaths = map[string]string{
	"job_template_id": "/ansible/job-templates/", "inventory_source_id": "/ansible/inventory-sources/",
	"playbook_id": "/ansible/playbooks/", "workflow_id": "/ansible/workflows/", "inventory_id": "/ansible/inventories/",
}

// scheduleReplacementPlanned reports whether the plan replaces the schedule: a change of type
// (RequiresReplace), or of a target under scheduleTargetReplaces. The dates update in place.
func scheduleReplacementPlanned(state, plan modelStackweaverAnsibleSchedule) bool {
	if !state.Type.Equal(plan.Type) {
		return true
	}
	st := scheduleTargets{JobTemplateID: state.JobTemplateID, InventorySourceID: state.InventorySourceID, PlaybookID: state.PlaybookID, WorkflowID: state.WorkflowID, InventoryID: state.InventoryID}
	pt := scheduleTargets{JobTemplateID: plan.JobTemplateID, InventorySourceID: plan.InventorySourceID, PlaybookID: plan.PlaybookID, WorkflowID: plan.WorkflowID, InventoryID: plan.InventoryID}
	for _, k := range scheduleTargetKeys {
		if scheduleTargetReplaces(plan.Type, k.argument, *st.field(k.argument), *pt.field(k.argument)) {
			return true
		}
	}
	return false
}

// replacementRefusals guards a planned replacement, which deletes the schedule before the create, so a
// create Stackweaver would refuse would leave nothing (R-30). When the configuration names a known own
// target, it is read, and a missing one, one of another organization or an ineligible inventory fails
// the plan (scheduleTargetRefusal, F-01, #73). When the stored config holds values Terraform cannot manage, the replacement would create the
// schedule without them and the delete would remove their only copy, so the plan fails (F-02).
func (r *resourceStackweaverAnsibleSchedule) replacementRefusals(ctx context.Context, req resource.ModifyPlanRequest,
	typ types.String, targets scheduleTargets,
) diag.Diagnostics {
	var diags diag.Diagnostics
	// The framework hands ModifyPlan no attribute's RequiresReplace, so the replacement is worked out
	// from the same rules the plan modifiers apply.
	var state, plan modelStackweaverAnsibleSchedule
	diags.Append(req.State.Get(ctx, &state)...)
	diags.Append(req.Plan.Get(ctx, &plan)...)
	if diags.HasError() || !scheduleReplacementPlanned(state, plan) {
		return diags
	}
	client, err := r.client()
	if err != nil {
		return diags
	}
	svc := stackweaver.NewAnsibleSchedulesService(client)
	diags.Append(scheduleTargetRefusal(ctx, client, r.config.Organization, typ, targets)...)
	if diags.HasError() {
		return diags
	}
	var id types.String
	diags.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if diags.HasError() || id.IsNull() || id.IsUnknown() {
		return diags
	}
	current, err := svc.Read(ctx, id.ValueString())
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			return diags
		}
		diags.AddError("Error reading ansible schedule", err.Error())
		return diags
	}
	if issues := scheduleConfigIssues(ctx, current.Config); issues != "" {
		diags.AddError("Schedule config holds values Terraform cannot manage",
			scheduleLegacyConfigDetail(id.ValueString(), issues)+" A replacement creates the schedule from extra_vars, limit, "+
				"tags and skip_tags only and deletes the original, so this plan is refused as well.")
	}
	return diags
}

// scheduleInventorySyncRefusal fails the plan of a replacement whose inventory_sync target Stackweaver
// reports as not schedulable: the replacement would delete the schedule before Stackweaver refuses its
// create (#82). An API that does not report sync-schedulable, an unknown target or another type is not
// judged.
func scheduleInventorySyncRefusal(ctx context.Context, client *stackweaver.Client, typ, inventoryID types.String) diag.Diagnostics {
	var diags diag.Diagnostics
	if typ.ValueString() != "inventory_sync" || inventoryID.IsUnknown() || inventoryID.IsNull() || inventoryID.ValueString() == "" {
		return diags
	}
	inv, err := stackweaver.NewAnsibleInventoriesService(client).Read(ctx, inventoryID.ValueString())
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			return diags
		}
		diags.AddError("Error reading the schedule's inventory", err.Error())
		return diags
	}
	if inv.SyncSchedulable != nil && !*inv.SyncSchedulable {
		diags.AddAttributeError(path.Root("inventory_id"), "Inventory cannot take an inventory_sync schedule",
			fmt.Sprintf("Stackweaver reports that inventory %s cannot be the target of an inventory_sync schedule: it must be a "+
				"VCS inventory with a connection, a repository and a path whose file sync has applied once. Replacing the "+
				"schedule would delete it before Stackweaver refuses the new one, so the plan stops here. Sync the inventory "+
				"first, or choose an inventory whose sync_schedulable is true.", inventoryID.ValueString()))
	}
	return diags
}

// scheduleUnknownTypeError refuses an existing schedule's type that is unknown at plan. Terraform cannot
// compare it with state, so it would replace the schedule, and Stackweaver creates the replacement
// enabled with no run history, even when the value resolves to the current type; a first create, which
// has no state, may use an unknown type (#70, the own-target rule of scheduleUnknownTargetError).
func scheduleUnknownTypeError(state, plan types.String) string {
	if state.IsNull() || !plan.IsUnknown() {
		return ""
	}
	return "type must be known at plan for an existing schedule: an unknown value would replace the schedule, " +
		"losing its status and run history (a disabled schedule comes back enabled), even if it resolves to the " +
		"current type. Take the type from a value known at plan (apply its source first, for example with -target); " +
		"to change the type, give the new type as a known value."
}

// schedulePrivateKey names the private state entry Create, Read and Update write: the id of the
// schedule the resource instance manages, as {"id":"..."}. Terraform hands a resource's private state
// to the second plan call of a replacement, the one with a null prior state, so ModifyPlan can tell a
// replacement's create from a first create there (#74).
const schedulePrivateKey = "schedule"

// privateSetter is the SetKey half of the framework's private state, which a response hands as a
// pointer to an internal type.
type privateSetter interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}

// scheduleSetPrivate records the managed schedule's id under schedulePrivateKey. The framework always
// hands an initialized private state; a response a unit test builds by hand has none, and is skipped.
func scheduleSetPrivate(ctx context.Context, private privateSetter, id string) diag.Diagnostics {
	if v := reflect.ValueOf(private); !v.IsValid() || v.IsNil() {
		return nil
	}
	b, err := json.Marshal(map[string]string{"id": id})
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("Error recording the schedule id", err.Error())
		return diags
	}
	return private.SetKey(ctx, schedulePrivateKey, b)
}

// scheduleReplacedID returns the id schedulePrivateKey holds, or "".
func scheduleReplacedID(raw []byte) string {
	var v struct {
		ID string `json:"id"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v.ID
}

// replacedConfigRefusal guards the create half of a replacement Terraform selects outside the
// provider's plan, through lifecycle.replace_triggered_by or -replace: its plan has a null prior state,
// so replacementRefusals never runs. While the replaced schedule's stored config holds values
// Terraform cannot manage, the replacement would create the schedule without them and delete their
// only copy, so the plan fails (#74). A schedule that is gone (404) has nothing to protect.
func (r *resourceStackweaverAnsibleSchedule) replacedConfigRefusal(ctx context.Context, id string) diag.Diagnostics {
	var diags diag.Diagnostics
	client, err := r.client()
	if err != nil {
		return diags
	}
	current, err := stackweaver.NewAnsibleSchedulesService(client).Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			return diags
		}
		diags.AddError("Error reading ansible schedule", err.Error())
		return diags
	}
	if issues := scheduleConfigIssues(ctx, current.Config); issues != "" {
		diags.AddError("Schedule config holds values Terraform cannot manage",
			scheduleLegacyConfigDetail(id, issues)+" This plan replaces the schedule (for example through "+
				"lifecycle.replace_triggered_by or -replace); a replacement creates the schedule from extra_vars, limit, "+
				"tags and skip_tags only and deletes the original, so this plan is refused as well.")
	}
	return diags
}

// scheduleMisfireGraceDefault is the limit on lateness, in seconds, that Stackweaver gives a schedule
// created without one or updated with null.
const scheduleMisfireGraceDefault = 3600

// scheduleMisfireGraceRefusal answers a configured misfire_grace against an API that has no such limit.
const scheduleMisfireGraceRefusal = "misfire_grace needs Stackweaver 5.189.0 or later, which limits how late an occurrence may start. " +
	"This one would ignore the value, so the provider sends nothing. Upgrade Stackweaver, or remove misfire_grace."

// scheduleMisfireGraceError returns why Stackweaver would refuse a known misfire_grace, or "".
func scheduleMisfireGraceError(v types.Int64) string {
	if n := v.ValueInt64(); v.IsNull() || v.IsUnknown() || n == 0 || (n >= 60 && n <= 604800) {
		return ""
	}
	return fmt.Sprintf("misfire_grace must be 0, or 60 to 604800 seconds (one minute to seven days), got %d: 0 launches an occurrence however late the scheduler reaches it.", v.ValueInt64())
}

// misfireGraceRange holds misfire_grace to the values Stackweaver accepts.
type misfireGraceRange struct{}

func (misfireGraceRange) Description(context.Context) string { return "must be 0, or 60 to 604800" }

func (v misfireGraceRange) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (misfireGraceRange) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if msg := scheduleMisfireGraceError(req.ConfigValue); msg != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid misfire_grace", msg)
	}
}

// scheduleMisfireGraceRemoved reports whether a configuration leaves misfire_grace out.
func scheduleMisfireGraceRemoved(ctx context.Context, config tfsdk.Config) (bool, diag.Diagnostics) {
	if config.Raw.IsNull() {
		return false, nil
	}
	var v types.Int64
	diags := config.GetAttribute(ctx, path.Root("misfire_grace"), &v)
	return v.IsNull() && !diags.HasError(), diags
}

// planMisfireGraceDefault plans the default limit for a schedule that holds another one while the
// configuration has none. A static schema default would also plan it against an API without the
// attribute, whose reads never settle it. The framework marks computed attributes unknown before this
// runs, so the ones the update reads again are marked here.
func planMisfireGraceDefault(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	removed, diags := scheduleMisfireGraceRemoved(ctx, req.Config)
	resp.Diagnostics.Append(diags...)
	var stored types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("misfire_grace"), &stored)...)
	if resp.Diagnostics.HasError() || !removed || stored.IsNull() {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("misfire_grace"), types.Int64Value(scheduleMisfireGraceDefault))...)
	if stored.ValueInt64() == scheduleMisfireGraceDefault {
		return
	}
	for _, name := range []string{
		"status", "next_run_at", "last_run_at", "last_run_status", "last_job_id",
		"last_work_item_id", "last_run_error", "last_skipped_at", "last_skip_reason",
	} {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(name), types.StringUnknown())...)
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("run_count"), types.Int64Unknown())...)
}

// ModifyPlan plans the default limit on lateness once a configuration leaves misfire_grace out
// (planMisfireGraceDefault). It refuses an existing schedule whose type (scheduleUnknownTypeError) or own target
// (scheduleUnknownTargetError) is unknown at plan, and a replacement while the stored config holds
// values Terraform cannot manage (replacementRefusals, and replacedConfigRefusal for a replacement
// Terraform selects outside the provider's plan).
func (r *resourceStackweaverAnsibleSchedule) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	if req.State.Raw.IsNull() {
		raw, d := req.Private.GetKey(ctx, schedulePrivateKey)
		resp.Diagnostics.Append(d...)
		if id := scheduleReplacedID(raw); id != "" && !resp.Diagnostics.HasError() {
			resp.Diagnostics.Append(r.replacedConfigRefusal(ctx, id)...)
			var typ, inventoryID types.String
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("type"), &typ)...)
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("inventory_id"), &inventoryID)...)
			if client, err := r.client(); err == nil && !resp.Diagnostics.HasError() {
				resp.Diagnostics.Append(scheduleInventorySyncRefusal(ctx, client, typ, inventoryID)...)
			}
		}
		return
	}
	planMisfireGraceDefault(ctx, req, resp)
	var typ types.String
	var targets scheduleTargets
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("type"), &typ)...)
	for _, k := range scheduleTargetKeys {
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(k.argument), targets.field(k.argument))...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	var stateType types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("type"), &stateType)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := scheduleUnknownTypeError(stateType, typ); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "Type unknown at plan", msg)
		return
	}
	var prior types.String
	if rule, ok := scheduleTargetSentences[typ.ValueString()]; ok && !typ.IsUnknown() && !typ.IsNull() {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(rule.argument), &prior)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := scheduleUnknownTargetError(stateType, typ, targets, prior); msg != "" {
		rule := scheduleTargetSentences[typ.ValueString()]
		resp.Diagnostics.AddAttributeError(path.Root(rule.argument), "Target id unknown at plan", msg)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.replacementRefusals(ctx, req, typ, targets)...)
}

// scheduleExactlyOneTargetError reports when other than exactly one target is set. A known "" is not
// set (R-16 F-01). Two known targets fail whatever another target resolves to; otherwise an unknown
// target leaves the count to apply (R-17 F-03).
func scheduleExactlyOneTargetError(t scheduleTargets) string {
	set, unknown := 0, false
	for _, v := range []types.String{t.JobTemplateID, t.InventorySourceID, t.PlaybookID, t.WorkflowID, t.InventoryID} {
		switch {
		case v.IsUnknown():
			unknown = true
		case !v.IsNull() && v.ValueString() != "":
			set++
		}
	}
	if set == 1 || (unknown && set < 2) {
		return ""
	}
	return "Exactly one of job_template_id, inventory_source_id, playbook_id, workflow_id or inventory_id must be set to a non-empty id, the one the schedule's type names."
}

// scheduleRefusalsAtApply repeats the plan-time refusals on the values known at apply: the launch
// values outside a job_template schedule and another target on an inventory_sync schedule.
func scheduleRefusalsAtApply(plan modelStackweaverAnsibleSchedule) diag.Diagnostics {
	var diags diag.Diagnostics
	// A type only known at apply is held to the five values before any request (R-26 F-02).
	if !plan.Type.IsNull() && !plan.Type.IsUnknown() && !slices.Contains(scheduleTypes, plan.Type.ValueString()) {
		diags.AddAttributeError(path.Root("type"), "Invalid Attribute Value Match",
			fmt.Sprintf("Attribute type value must be one of: %q, got: %q", scheduleTypes, plan.Type.ValueString()))
	}
	// A name only known at apply is held to the plan-time limit before any request (R-23 F-03).
	if msg := scheduleNameLength.errorFor(plan.Name); msg != "" {
		diags.AddAttributeError(path.Root("name"), "Invalid name", msg)
	}
	if msg := timezoneNotEmpty.errorFor(plan.Timezone); msg != "" {
		diags.AddAttributeError(path.Root("timezone"), "Invalid timezone", msg)
	}
	if msg := scheduleMisfireGraceError(plan.MisfireGrace); msg != "" {
		diags.AddAttributeError(path.Root("misfire_grace"), "Invalid misfire_grace", msg)
	}
	if msg := scheduleLaunchValuesConfigError(plan.Type, plan.launchValues().any()); msg != "" {
		diags.AddError("Invalid launch values", msg)
	} else {
		diags.Append(scheduleExtraVarsErrors(plan.Type, plan.ExtraVars)...)
	}
	targets := scheduleTargets{
		JobTemplateID: plan.JobTemplateID, InventorySourceID: plan.InventorySourceID,
		PlaybookID: plan.PlaybookID, WorkflowID: plan.WorkflowID, InventoryID: plan.InventoryID,
	}
	if msg := scheduleInventorySyncTargetError(plan.Type, targets); msg != "" {
		diags.AddAttributeError(path.Root("type"), "Invalid schedule target", msg)
	}
	if msg := scheduleTargetRequiredError(plan.Type, targets); msg != "" {
		diags.AddAttributeError(path.Root("type"), "Missing schedule target", msg)
	}
	if msg := scheduleExactlyOneTargetError(targets); msg != "" {
		diags.AddError("Invalid schedule targets", msg)
	}
	return diags
}

// scheduleUpgradeRecovery tells the operator how to recover from a failed v0 config state upgrade:
// Terraform runs UpgradeState before planning the configuration, so editing configuration cannot bypass it.
func scheduleUpgradeRecovery(id string) string {
	target := id
	if target == "" {
		target = "<schedule_id>"
	}
	return fmt.Sprintf("Changing the configuration does not get past this state upgrade. "+
		"Remove the schedule from Terraform state (terraform state rm <resource_address>) "+
		"and import it again (terraform import <resource_address> %s).", target)
}

// upgradeScheduleConfigV0 turns a schema version 0 config string into launch values. Only an empty
// config or a JSON object holding extra_vars (object) and limit, tags or skip_tags (strings) is
// upgraded automatically; anything else fails naming the schedule and how to recover.
func upgradeScheduleConfigV0(ctx context.Context, id, raw string) (scheduleLaunchValues, error) {
	if strings.TrimSpace(raw) == "" {
		return scheduleLaunchValuesFromConfig(ctx, map[string]any{})
	}
	// UseNumber keeps every digit of a large integer when it becomes a string (R-14 F-04).
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var cfg map[string]any
	err := dec.Decode(&cfg)
	if err == nil {
		if _, tail := dec.Token(); tail != io.EOF {
			err = errors.New("unexpected data after the JSON value")
		}
	}
	if err != nil {
		return scheduleLaunchValues{}, fmt.Errorf("schedule %s: its config is not a JSON object (%w). %s", id, err, scheduleUpgradeRecovery(id))
	}
	if keys := scheduleLegacyConfigKeys(cfg); len(keys) > 0 {
		return scheduleLaunchValues{}, fmt.Errorf("schedule %s: config has %s with no attribute (names omitted); the schedule now takes only extra_vars, limit, tags and skip_tags. %s", id, scheduleUnsupportedKeyCount(len(keys)), scheduleUpgradeRecovery(id))
	}
	lv, err := scheduleLaunchValuesFromConfig(ctx, cfg)
	if err != nil {
		return lv, fmt.Errorf("schedule %s: %w. %s", id, err, scheduleUpgradeRecovery(id))
	}
	return lv, nil
}

func (r *resourceStackweaverAnsibleSchedule) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected resource Configure type",
			fmt.Sprintf("Expected provider.ConfiguredClient, got %T. This is a bug in the provider, so please report it on GitHub.", req.ProviderData),
		)
		return
	}
	r.config = client
}

func (r *resourceStackweaverAnsibleSchedule) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_schedule"
}

func (r *resourceStackweaverAnsibleSchedule) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = scheduleSchema(2)
}

// scheduleSchema returns the schedule schema at the given version: 2 has extra_vars as a dynamic value
// (#55), 1 (provider 0.7.x) the typed launch values with extra_vars as a string map, and 0 (provider
// 0.6.x and earlier) the raw config string.
func scheduleSchema(version int64) schema.Schema {
	forceNewString := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	targetForceNew := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(
		func(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			var typ types.String
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("type"), &typ)...)
			resp.RequiresReplace = scheduleTargetReplaces(typ, req.Path.String(), req.StateValue, req.PlanValue)
		},
		"A known change of the type's own target replaces the schedule; null and \"\", or two spellings of one UUID, are the same target, and an existing schedule's own target unknown at plan fails at plan unless its old target of the same type was deleted.",
		"A known change of the type's own target replaces the schedule; null and `\"\"`, or two spellings of one UUID, are the same target, and an existing schedule's own target unknown at plan fails at plan unless its old target of the same type was deleted.",
	)}
	sch := schema.Schema{
		Version:     version,
		Description: "A declarative cron schedule that periodically triggers an Ansible target (job template, inventory-source sync, playbook sync, or workflow). The organization is taken from the provider configuration.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Service-generated identifier for the schedule.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Description: "Display name of the schedule, 1 to 255 characters (Unicode code points). An empty name fails at plan: Stackweaver refuses it on create, so a later replacement would fail after the old schedule was removed.",
				Required:    true,
				// The API's create binding is min=1,max=255 in code points (CreateScheduleRequest); its
				// update does not check, so the provider refuses another length for both (R-22 F-02,
				// R-23 F-02).
				Validators: []validator.String{scheduleNameLength},
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the schedule. Left out, the provider does not manage it and keeps the value Stackweaver holds.",
				Optional:    true,
				Computed:    true,
			},
			"type": schema.StringAttribute{
				Description:   "What the schedule triggers: \"job_template\", \"inventory_source\", \"playbook_sync\", \"workflow\" or \"inventory_sync\". Determines which target id is required. Changing this forces a new schedule. For an existing schedule, a value unknown at plan fails at plan, because it would replace the schedule (which Stackweaver creates enabled, without its run history) even when it resolves to the current type: take it from a value known at plan. A first create may use a value only known during apply.",
				Required:      true,
				PlanModifiers: forceNewString,
				// The API's five types (CreateScheduleRequest's oneof binding); a known typo fails
				// at plan, before a replacement can destroy the schedule (R-21 F-02).
				Validators: []validator.String{stringvalidator.OneOf(scheduleTypes...)},
			},
			"job_template_id": schema.StringAttribute{
				Description:   "Target job template (set iff type = job_template). Changing this forces a new schedule.",
				Optional:      true,
				PlanModifiers: targetForceNew,
			},
			"inventory_source_id": schema.StringAttribute{
				Description:   "Target inventory source (set iff type = inventory_source). Changing this forces a new schedule.",
				Optional:      true,
				PlanModifiers: targetForceNew,
			},
			"playbook_id": schema.StringAttribute{
				Description:   "Target playbook (set iff type = playbook_sync). Changing this forces a new schedule.",
				Optional:      true,
				PlanModifiers: targetForceNew,
			},
			"workflow_id": schema.StringAttribute{
				Description:   "Target workflow (set iff type = workflow). Changing this forces a new schedule.",
				Optional:      true,
				PlanModifiers: targetForceNew,
			},
			"cron_expression": schema.StringAttribute{
				Description: "Standard 5-field cron expression (minute hour day month weekday).",
				Required:    true,
			},
			"timezone": schema.StringAttribute{
				Description: "IANA timezone for the cron expression (e.g. America/New_York). Defaults to UTC when left out. An explicit empty value fails at plan, or at apply before any request when it is only known then.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("UTC"),
				Validators:  []validator.String{timezoneNotEmpty},
			},
			"start_date_time": schema.StringAttribute{
				Description: "RFC3339 instant after which the schedule becomes active. Updated in place; removing it, or setting it to \"\", clears it. Needs Stackweaver 5.157.0 or later to change after create.",
				Optional:    true,
			},
			"end_date_time": schema.StringAttribute{
				Description: "RFC3339 instant after which the schedule stops. Updated in place; removing it, or setting it to \"\", clears it. Needs Stackweaver 5.157.0 or later to change after create.",
				Optional:    true,
			},
			"status": schema.StringAttribute{
				Description: "Whether the schedule is enabled or disabled, as Stackweaver reports it. Read only: Stackweaver's enable and disable actions change it.",
				Computed:    true,
			},
			"next_run_at": schema.StringAttribute{
				Description: "Next calculated run time.",
				Computed:    true,
			},
			"last_run_at": schema.StringAttribute{
				Description: "Most recent execution time.",
				Computed:    true,
			},
			"last_run_status": schema.StringAttribute{
				Description: "Status of the most recent execution.",
				Computed:    true,
			},
			"last_job_id": schema.StringAttribute{
				Description: "ID of the most recent job the schedule created.",
				Computed:    true,
			},
			"run_count": schema.Int64Attribute{
				Description: "Total number of executions.",
				Computed:    true,
			},
		},
	}
	if version == 0 {
		sch.Attributes["config"] = schema.StringAttribute{
			Description: "Extra configuration as a JSON object string (e.g. extra_vars override for job-template schedules).",
			Optional:    true,
			Computed:    true,
		}
		return sch
	}
	sch.Attributes["enabled"] = schema.BoolAttribute{
		Description: "Whether the schedule runs. Defaults to true. A schedule created with false is stored disabled in the " +
			"create itself and never runs before it is enabled; that needs " + scheduleCreateStatusMinimum + ". A change enables or " +
			"disables the existing schedule in place. A schedule disabled outside Terraform is enabled again by the next apply " +
			"unless the configuration sets false.",
		Optional: true,
		Computed: true,
		Default:  booldefault.StaticBool(true),
	}
	sch.Attributes["inventory_id"] = schema.StringAttribute{
		Description: "Target VCS inventory (set iff type = inventory_sync). It must belong to the organization, have a VCS connection, " +
			"a repository and a path, and have synced successfully once. Changing this forces a new schedule.",
		Optional:      true,
		PlanModifiers: targetForceNew,
	}
	const extraVarsMerge = "Extra variables merged key by key over the job template's when the schedule launches: a key set here wins, a template key left out still applies, " +
		"and an omitted or empty object leaves the template's variables as they are. Variable sets marked priority still win. Only a job_template schedule takes launch values."
	if version == 1 {
		sch.Attributes["extra_vars"] = schema.MapAttribute{
			Description: extraVarsMerge + " Values are strings.",
			ElementType: types.StringType,
			Optional:    true,
		}
	} else {
		extra := ansibleVarsAttribute(extraVarsMerge)
		extra.Computed = false
		sch.Attributes["extra_vars"] = extra
	}
	sch.Attributes["limit"] = schema.StringAttribute{
		Description: "Host pattern the launched job is limited to, in place of the template's. \"\" runs with an empty limit. job_template schedules only.",
		Optional:    true,
	}
	sch.Attributes["tags"] = schema.StringAttribute{
		Description: "Tags the launched job runs, in place of the template's. \"\" runs with no tags. job_template schedules only.",
		Optional:    true,
	}
	sch.Attributes["skip_tags"] = schema.StringAttribute{
		Description: "Tags the launched job skips, in place of the template's. \"\" skips none. job_template schedules only.",
		Optional:    true,
	}
	sch.Attributes["last_work_item_id"] = schema.StringAttribute{
		Description: "The work item recorded for the last run, when one exists: inventory_sync, inventory_source and playbook_sync runs request a work item; job_template runs record a job (last_job_id) and workflow runs neither, so it is empty for them.",
		Computed:    true,
	}
	sch.Attributes["last_run_error"] = schema.StringAttribute{
		Description: "Why the last occurrence of an inventory_sync schedule requested no work, such as an inventory that is no longer eligible; empty when it requested work and for other schedule types. Needs Stackweaver 5.143.0 or later.",
		Computed:    true,
	}
	sch.Attributes["misfire_grace"] = schema.Int64Attribute{
		Description: "How many seconds after its time an occurrence may still start work: 60 to 604800, or 0 for no limit. An occurrence " +
			"the scheduler reaches later is skipped. Left out, the schedule has Stackweaver's default of 3600; removing the " +
			"argument returns it to that default. Needs Stackweaver 5.189.0 or later.",
		Optional:   true,
		Computed:   true,
		Validators: []validator.Int64{misfireGraceRange{}},
	}
	sch.Attributes["last_skipped_at"] = schema.StringAttribute{
		Description: "When the schedule last skipped an occurrence. A skipped occurrence starts nothing and leaves the last run as it was. Null when none was skipped, and for a workflow schedule when the token may not read the workflow's runs. Before Stackweaver 5.189.0 only a workflow schedule has it.",
		Computed:    true,
	}
	sch.Attributes["last_skip_reason"] = schema.StringAttribute{
		Description: "Why that occurrence was skipped: \"late\", past misfire_grace; \"previous_occurrence_queued\", work of an earlier " +
			"occurrence had not started; or \"queue_full\", the workflow already had as many waiting runs as it may.",
		Computed: true,
	}
	return sch
}

// ValidateConfig refuses launch values on a schedule whose type is not job_template.
func (r *resourceStackweaverAnsibleSchedule) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var typ types.String
	var lv scheduleLaunchValues
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("extra_vars"), &lv.ExtraVars)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("limit"), &lv.Limit)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tags"), &lv.Tags)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("skip_tags"), &lv.SkipTags)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := scheduleLaunchValuesConfigError(typ, lv.any()); msg != "" {
		resp.Diagnostics.AddError("Invalid launch values", msg)
	} else {
		resp.Diagnostics.Append(scheduleExtraVarsErrors(typ, lv.ExtraVars)...)
	}
	var targets scheduleTargets
	for name, v := range map[string]*types.String{
		"job_template_id": &targets.JobTemplateID, "inventory_source_id": &targets.InventorySourceID,
		"playbook_id": &targets.PlaybookID, "workflow_id": &targets.WorkflowID, "inventory_id": &targets.InventoryID,
	} {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), v)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := scheduleInventorySyncTargetError(typ, targets); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "Invalid schedule target", msg)
	}
	if msg := scheduleTargetRequiredError(typ, targets); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "Missing schedule target", msg)
	}
	if msg := scheduleExactlyOneTargetError(targets); msg != "" {
		resp.Diagnostics.AddError("Invalid schedule targets", msg)
	}
	for _, e := range scheduleTargetSyntaxErrors(targets) {
		resp.Diagnostics.AddAttributeError(path.Root(e.argument), "Invalid schedule target", e.msg)
	}
}

// UpgradeState moves schema version 0 state, with its config string, to the typed launch values, keeping
// each extra_vars value's JSON type, and schema version 1 state, whose extra_vars are a string map, to a
// dynamic value of the same strings (#55, D5).
func (r *resourceStackweaverAnsibleSchedule) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	prior := scheduleSchema(0)
	return map[int64]resource.StateUpgrader{
		1: ansibleVarsStringMapUpgrader(scheduleSchema(1), "extra_vars"),
		0: {
			PriorSchema: &prior,
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var old modelStackweaverAnsibleScheduleV0
				resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
				if resp.Diagnostics.HasError() {
					return
				}
				lv, err := upgradeScheduleConfigV0(ctx, old.ID.ValueString(), old.Config.ValueString())
				if err != nil {
					resp.Diagnostics.AddError("Cannot upgrade the schedule's config", err.Error())
					return
				}
				resp.Diagnostics.Append(resp.State.Set(ctx, modelStackweaverAnsibleSchedule{
					ID: old.ID, Name: old.Name, Description: old.Description, Type: old.Type,
					JobTemplateID: old.JobTemplateID, InventorySourceID: old.InventorySourceID,
					PlaybookID: old.PlaybookID, WorkflowID: old.WorkflowID, InventoryID: types.StringNull(),
					CronExpression: old.CronExpression, Timezone: old.Timezone,
					StartDateTime: old.StartDateTime, EndDateTime: old.EndDateTime,
					ExtraVars: lv.ExtraVars, Limit: lv.Limit, Tags: lv.Tags, SkipTags: lv.SkipTags,
					Status: old.Status, NextRunAt: old.NextRunAt, LastRunAt: old.LastRunAt,
					LastRunStatus: old.LastRunStatus, LastJobID: old.LastJobID,
					LastWorkItemID: types.StringNull(), LastRunError: types.StringNull(),
					LastSkippedAt: types.StringNull(), LastSkipReason: types.StringNull(), MisfireGrace: types.Int64Null(),
					RunCount: old.RunCount, Enabled: types.BoolValue(old.Status.ValueString() != "disabled"),
				})...)
			},
		},
	}
}

// launchValues returns the model's launch values.
func (m modelStackweaverAnsibleSchedule) launchValues() scheduleLaunchValues {
	return scheduleLaunchValues{ExtraVars: m.ExtraVars, Limit: m.Limit, Tags: m.Tags, SkipTags: m.SkipTags}
}

func (r *resourceStackweaverAnsibleSchedule) client() (*stackweaver.Client, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_schedule resources")
	}
	return r.config.Stackweaver, nil
}

func (r *resourceStackweaverAnsibleSchedule) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleSchedule
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A refusal Terraform could not make at plan, because a value was unknown then, is made
	// here before any request (R-12 F-02).
	if d := scheduleRefusalsAtApply(plan); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	// Targets are ForceNew and an update never sends one, so only a create checks their syntax.
	for _, e := range scheduleTargetSyntaxErrors(scheduleTargets{
		JobTemplateID: plan.JobTemplateID, InventorySourceID: plan.InventorySourceID,
		PlaybookID: plan.PlaybookID, WorkflowID: plan.WorkflowID, InventoryID: plan.InventoryID,
	}) {
		resp.Diagnostics.AddAttributeError(path.Root(e.argument), "Invalid schedule target", e.msg)
	}
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	if r.config.Organization == "" {
		resp.Diagnostics.AddError("Missing organization", "An organization must be configured on the provider to create a stackweaver_ansible_schedule.")
		return
	}

	config, err := plan.launchValues().config()
	if err != nil {
		resp.Diagnostics.AddError("Invalid extra_vars", err.Error())
		return
	}

	options := stackweaver.AnsibleScheduleCreateOptions{
		Organization:      r.config.Organization,
		Name:              plan.Name.ValueString(),
		Description:       plan.Description.ValueString(),
		Type:              plan.Type.ValueString(),
		JobTemplateID:     plan.JobTemplateID.ValueString(),
		InventorySourceID: plan.InventorySourceID.ValueString(),
		PlaybookID:        plan.PlaybookID.ValueString(),
		WorkflowID:        plan.WorkflowID.ValueString(),
		InventoryID:       plan.InventoryID.ValueString(),
		CronExpression:    plan.CronExpression.ValueString(),
		Timezone:          plan.Timezone.ValueString(),
		StartDateTime:     plan.StartDateTime.ValueString(),
		EndDateTime:       plan.EndDateTime.ValueString(),
		Config:            config,
		Status:            "enabled",
	}

	svc := stackweaver.NewAnsibleSchedulesService(client)
	disabled := !plan.Enabled.IsUnknown() && !plan.Enabled.IsNull() && !plan.Enabled.ValueBool()
	options.MisfireGrace = int64PtrFromPlan(plan.MisfireGrace)
	var attrs []string
	if disabled || options.MisfireGrace != nil {
		if attrs, err = svc.CreateAttributes(ctx, r.config.Organization); err != nil {
			resp.Diagnostics.AddError("Error reading the schedule create attributes", err.Error())
			return
		}
	}
	if options.MisfireGrace != nil && !slices.Contains(attrs, "misfire-grace") {
		resp.Diagnostics.AddAttributeError(path.Root("misfire_grace"), "Stackweaver has no limit on lateness", scheduleMisfireGraceRefusal)
		return
	}
	// A schedule meant to start disabled is created disabled in one request, never created and then
	// disabled, which would let it run in between (#60). An API that predates status would ignore it
	// and create the schedule enabled, so the create stops first.
	if disabled {
		if !slices.Contains(attrs, "status") {
			resp.Diagnostics.AddAttributeError(path.Root("enabled"), "Stackweaver cannot create a disabled schedule",
				"enabled = false needs "+scheduleCreateStatusMinimum+", which stores a schedule disabled in its create. "+
					"This Stackweaver would create the schedule enabled, so it could run before it is disabled; the provider "+
					"does not create it. Upgrade Stackweaver, or create the schedule with enabled = true.")
			return
		}
		options.Status = "disabled"
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible schedule %s", options.Name))
	schedule, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible schedule", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, r.stateFromSchedule(schedule, plan, true))...)
	resp.Diagnostics.Append(scheduleSetPrivate(ctx, resp.Private, schedule.ID)...)
}

func (r *resourceStackweaverAnsibleSchedule) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleSchedule
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Read ansible schedule %s", id))
	svc := stackweaver.NewAnsibleSchedulesService(client)
	schedule, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible schedule %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible schedule", err.Error())
		return
	}

	// An ID-only import starts with no type. A Stackweaver older than 5.157.0 returns no workflow
	// target, so an imported workflow schedule would read without one and a matching configuration
	// would plan its replacement, losing its status and run history: refuse the import from such an
	// API, which a read without last-run-followed identifies (R-29 F-03).
	if state.Type.IsNull() && schedule.Type == "workflow" && !schedule.RelatesWorkflow {
		resp.Diagnostics.AddError("Workflow schedules cannot be imported yet",
			fmt.Sprintf("Schedule %s is a workflow schedule. Stackweaver's read does not return a schedule's workflow, so "+
				"after an import Terraform would see no workflow_id and plan to replace the schedule, which would lose its "+
				"status and run history. Upgrade Stackweaver to 5.157.0 or later, which returns the workflow, then import again.", id))
		return
	}
	// A legacy config key cannot show in state, so the refresh says so instead of looking clean
	// (R-28 F-02).
	if issues := scheduleConfigIssues(ctx, schedule.Config); issues != "" {
		resp.Diagnostics.AddWarning("Schedule config holds values Terraform cannot manage", scheduleLegacyConfigDetail(id, issues))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, r.stateFromSchedule(schedule, state, false))...)
	resp.Diagnostics.Append(scheduleSetPrivate(ctx, resp.Private, schedule.ID)...)
}

// misfireGraceUpdate checks a changed limit on lateness before it is written and reports whether the
// configuration removed it. State without a limit means the last read returned none, so the API is
// asked whether it has the attribute.
func (r *resourceStackweaverAnsibleSchedule) misfireGraceUpdate(ctx context.Context, svc *stackweaver.AnsibleSchedulesService, config tfsdk.Config, stored types.Int64) (bool, diag.Diagnostics) {
	removed, diags := scheduleMisfireGraceRemoved(ctx, config)
	if diags.HasError() || !stored.IsNull() {
		return removed, diags
	}
	attrs, err := svc.CreateAttributes(ctx, r.config.Organization)
	if err != nil {
		diags.AddError("Error reading the schedule attributes", err.Error())
	} else if !slices.Contains(attrs, "misfire-grace") {
		diags.AddAttributeError(path.Root("misfire_grace"), "Stackweaver has no limit on lateness", scheduleMisfireGraceRefusal)
	}
	return removed, diags
}

func (r *resourceStackweaverAnsibleSchedule) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleSchedule
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A refusal Terraform could not make at plan, because a value was unknown then, is made
	// here before any request (R-12 F-02).
	if d := scheduleRefusalsAtApply(plan); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	var state modelStackweaverAnsibleSchedule
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	config, err := scheduleUpdateConfig(plan.launchValues(), state.launchValues())
	if err != nil {
		resp.Diagnostics.AddError("Invalid extra_vars", err.Error())
		return
	}

	svc := stackweaver.NewAnsibleSchedulesService(client)
	id := state.ID.ValueString()

	// A config write replaces the stored config whole, so it is refused, before any write, when the
	// stored config holds keys the provider does not manage, rather than drop them (R-28 F-02).
	if config != nil {
		current, err := svc.Read(ctx, id)
		if err != nil {
			resp.Diagnostics.AddError("Error reading ansible schedule", err.Error())
			return
		}
		if issues := scheduleConfigIssues(ctx, current.Config); issues != "" {
			resp.Diagnostics.AddError("Schedule config holds values Terraform cannot manage", scheduleLegacyConfigDetail(id, issues))
			return
		}
	}

	graceChanged := !plan.MisfireGrace.IsUnknown() && !plan.MisfireGrace.IsNull() && !plan.MisfireGrace.Equal(state.MisfireGrace)
	graceRemoved := false
	if graceChanged {
		var d diag.Diagnostics
		graceRemoved, d = r.misfireGraceUpdate(ctx, svc, req.Config, state.MisfireGrace)
		resp.Diagnostics.Append(d...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	// An unknown planned value is no change: it is never sent, and the response fills it, so an
	// unconfigured description, which a plan leaves unknown, is not cleared by an edit of another
	// attribute (R-10 F-01). With nothing known to send, the update reads the schedule instead.
	var schedule *stackweaver.AnsibleSchedule
	if config != nil || graceChanged || scheduleStringChanged(plan.Name, state.Name) || scheduleStringChanged(plan.Description, state.Description) ||
		scheduleStringChanged(plan.CronExpression, state.CronExpression) || scheduleStringChanged(plan.Timezone, state.Timezone) ||
		scheduleDateChanged(plan.StartDateTime, state.StartDateTime) || scheduleDateChanged(plan.EndDateTime, state.EndDateTime) {
		tflog.Debug(ctx, fmt.Sprintf("Update ansible schedule %s", id))
		// Only an attribute whose planned value differs from state is sent, a configured, unchanged one
		// included, so a value another writer stored since the plan stays (#83).
		update := stackweaver.AnsibleScheduleUpdateOptions{
			Name:           changedStringPtr(plan.Name, state.Name),
			Description:    changedStringPtr(plan.Description, state.Description),
			CronExpression: changedStringPtr(plan.CronExpression, state.CronExpression),
			Timezone:       changedStringPtr(plan.Timezone, state.Timezone),
			Config:         config,
			StartDateTime:  changedDatePtr(plan.StartDateTime, state.StartDateTime),
			EndDateTime:    changedDatePtr(plan.EndDateTime, state.EndDateTime),
		}
		if graceChanged {
			// A removed limit is sent as null, so the schedule takes Stackweaver's default.
			update.ResetMisfireGrace = graceRemoved
			update.MisfireGrace = int64PtrFromPlan(plan.MisfireGrace)
		}
		schedule, err = svc.Update(ctx, id, update)
		if err != nil {
			resp.Diagnostics.AddError("Error updating ansible schedule", err.Error())
			return
		}
	}

	// A change of enabled goes through Stackweaver's enable or disable action (#60).
	if !plan.Enabled.IsUnknown() && !plan.Enabled.IsNull() && !plan.Enabled.Equal(state.Enabled) {
		if schedule, err = svc.SetEnabled(ctx, id, plan.Enabled.ValueBool()); err != nil {
			resp.Diagnostics.AddError("Error changing whether the ansible schedule is enabled", err.Error())
			return
		}
	}

	if schedule == nil {
		// Nothing to send (only computed values were planned): read the schedule as it is.
		if schedule, err = svc.Read(ctx, id); err != nil {
			resp.Diagnostics.AddError("Error reading ansible schedule", err.Error())
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, r.stateFromSchedule(schedule, plan, true))...)
	resp.Diagnostics.Append(scheduleSetPrivate(ctx, resp.Private, schedule.ID)...)
}

func (r *resourceStackweaverAnsibleSchedule) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleSchedule
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible schedule %s", id))
	svc := stackweaver.NewAnsibleSchedulesService(client)
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible schedule", err.Error())
		return
	}
}

func (r *resourceStackweaverAnsibleSchedule) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// stateFromSchedule maps a native schedule into resource state. When echoPlan is
// true (after a write) the configured config/target/date values are echoed
// from prior so the result matches the plan exactly; otherwise (refresh) config
// is reconciled semantically, and each target and date the API returns is read,
// keeping the user's spelling of the same value to avoid format/echo drift.
func (r *resourceStackweaverAnsibleSchedule) stateFromSchedule(s *stackweaver.AnsibleSchedule, prior modelStackweaverAnsibleSchedule, echoPlan bool) modelStackweaverAnsibleSchedule {
	m := modelStackweaverAnsibleSchedule{
		ID:             types.StringValue(s.ID),
		Name:           types.StringValue(s.Name),
		Description:    types.StringValue(s.Description),
		Type:           types.StringValue(s.Type),
		CronExpression: types.StringValue(s.CronExpression),
		Timezone:       types.StringValue(s.Timezone),
		Status:         stringOrNull(s.Status),
		Enabled:        types.BoolValue(s.Status == "enabled"),
		NextRunAt:      stringOrNull(s.NextRunAt),
		LastRunAt:      stringOrNull(s.LastRunAt),
		LastRunStatus:  stringOrNull(s.LastRunStatus),
		LastJobID:      stringOrNull(s.LastJobID),
		LastWorkItemID: stringOrNull(s.LastWorkItemID),
		LastRunError:   stringOrNull(s.LastRunError),
		RunCount:       types.Int64Value(int64(s.RunCount)),
		MisfireGrace:   types.Int64Null(),
		LastSkippedAt:  stringOrNull(s.LastSkippedAt),
		LastSkipReason: stringOrNull(s.LastSkipReason),
		// Target ids and the dates start from the configured values: after a write they echo the
		// plan, and a refresh below reads each one the API returns (refreshTarget, refreshDate).
		JobTemplateID:     prior.JobTemplateID,
		InventorySourceID: prior.InventorySourceID,
		PlaybookID:        prior.PlaybookID,
		WorkflowID:        prior.WorkflowID,
		InventoryID:       prior.InventoryID,
		StartDateTime:     prior.StartDateTime,
		EndDateTime:       prior.EndDateTime,
	}
	if s.MisfireGrace != nil {
		m.MisfireGrace = types.Int64Value(int64(*s.MisfireGrace))
	}
	if echoPlan {
		scheduleKeepPlanned(&m, prior)
	} else {
		scheduleRefreshRead(&m, s, prior)
	}
	return m
}

// scheduleRefreshRead applies a refresh's reads to m: the launch values, each target the API returns
// and both dates, keeping the prior spelling of an unchanged value, and on an ID-only import the
// target as Stackweaver stores it.
func scheduleRefreshRead(m *modelStackweaverAnsibleSchedule, s *stackweaver.AnsibleSchedule, prior modelStackweaverAnsibleSchedule) {
	// Each launch value reads on its own; one of the wrong type reads as unset, and Read warns
	// of it (R-29 F-02).
	lv, _ := scheduleLaunchValuesLenient(context.Background(), s.Config)
	m.ExtraVars, m.Limit, m.Tags, m.SkipTags = lv.ExtraVars, lv.Limit, lv.Tags, lv.SkipTags
	// A configured typed null, such as tomap(null), stays while Stackweaver stores no extra_vars, so the
	// plan settles (R-15).
	if lv.ExtraVars.IsNull() && !prior.ExtraVars.IsNull() && !prior.ExtraVars.IsUnknown() && prior.ExtraVars.IsUnderlyingValueNull() {
		m.ExtraVars = prior.ExtraVars
	}
	// A stored extra_vars equal to the prior value as JSON keeps the prior value's type (#55, D3).
	if raw, ok := s.Config["extra_vars"].(map[string]any); ok && !lv.ExtraVars.IsNull() &&
		!prior.ExtraVars.IsNull() && !prior.ExtraVars.IsUnknown() && ansibleVarsEqual(prior.ExtraVars, raw) {
		m.ExtraVars = prior.ExtraVars
	}
	// The API echoes inventory-id while the inventory exists and omits it once the
	// inventory is deleted (the foreign key clears it), so a refresh reads it: a
	// configuration still naming the deleted inventory then plans a replacement.
	m.InventoryID = refreshTarget(prior.InventoryID, stringOrNull(s.InventoryID))
	// The API clears a target when it is deleted and omits its relationship, so the other
	// targets it exposes are read too: a deleted job template, inventory source, playbook or
	// workflow then plans a replacement (R-17 F-02). Only a read that carries last-run-followed
	// (Stackweaver 5.157.0 and later) relates the workflow; from an older API workflow_id stays as
	// state has it, or every workflow schedule would plan a replacement.
	m.JobTemplateID = refreshTarget(prior.JobTemplateID, stringOrNull(s.JobTemplateID))
	m.InventorySourceID = refreshTarget(prior.InventorySourceID, stringOrNull(s.InventorySourceID))
	m.PlaybookID = refreshTarget(prior.PlaybookID, stringOrNull(s.PlaybookID))
	if s.RelatesWorkflow {
		m.WorkflowID = refreshTarget(prior.WorkflowID, stringOrNull(s.WorkflowID))
	}
	// The dates update in place, so a refresh reads them; the same instant keeps its stored
	// spelling (refreshDate).
	m.StartDateTime = refreshDate(prior.StartDateTime, s.StartDateTime)
	m.EndDateTime = refreshDate(prior.EndDateTime, s.EndDateTime)
	// Import begins with only an ID. Read the target from the service so a matching
	// configuration does not replace the schedule.
	if prior.JobTemplateID.IsNull() && prior.InventorySourceID.IsNull() &&
		prior.PlaybookID.IsNull() && prior.WorkflowID.IsNull() && prior.InventoryID.IsNull() {
		m.JobTemplateID = stringOrNull(s.JobTemplateID)
		m.InventorySourceID = stringOrNull(s.InventorySourceID)
		m.PlaybookID = stringOrNull(s.PlaybookID)
		m.InventoryID = stringOrNull(s.InventoryID)
		if s.RelatesWorkflow {
			m.WorkflowID = stringOrNull(s.WorkflowID)
		}
	}
}

// scheduleStringChanged reports whether a known planned value differs from state; an unknown one
// is no change.
func scheduleStringChanged(plan, state types.String) bool {
	return !plan.IsUnknown() && !plan.Equal(state)
}

// changedStringPtr returns a pointer to a known planned value that differs from state, or nil, which
// omits it from the PATCH.
func changedStringPtr(plan, state types.String) *string {
	if !scheduleStringChanged(plan, state) {
		return nil
	}
	s := plan.ValueString()
	return &s
}

// scheduleDateNone reports whether a known date means "no date": null or "", which the create
// already leaves out.
func scheduleDateNone(v types.String) bool {
	return v.IsNull() || (!v.IsUnknown() && v.ValueString() == "")
}

// scheduleDateChanged reports whether a known planned date differs from state, null and "" being the
// same "no date".
func scheduleDateChanged(plan, state types.String) bool {
	if plan.IsUnknown() || (scheduleDateNone(plan) && scheduleDateNone(state)) {
		return false
	}
	return !plan.Equal(state)
}

// changedDatePtr returns the planned date to send, "" for one the plan removes (sent as null), or nil
// for no change.
func changedDatePtr(plan, state types.String) *string {
	if !scheduleDateChanged(plan, state) {
		return nil
	}
	v := ""
	if !scheduleDateNone(plan) {
		v = plan.ValueString()
	}
	return &v
}

// refreshDate reads a date the API returned. It keeps the prior string while it names the same
// instant, compared after truncating both to the whole second as the API formats them, so a stored
// spelling never shows as drift; it keeps a prior "" while the API has no date; and it takes the API's
// value otherwise, so a date changed outside Terraform does show.
func refreshDate(prior types.String, api string) types.String {
	if api == "" {
		if !prior.IsNull() && !prior.IsUnknown() && prior.ValueString() == "" {
			return prior
		}
		return types.StringNull()
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		p, perr := time.Parse(time.RFC3339, prior.ValueString())
		a, aerr := time.Parse(time.RFC3339, api)
		if perr == nil && aerr == nil && p.Truncate(time.Second).Equal(a.Truncate(time.Second)) {
			return prior
		}
	}
	return types.StringValue(api)
}

// scheduleKeepPlanned applies the update rule after a write: the launch values echo the plan, and
// every attribute the plan knew keeps its planned value whether or not the request sent it, so a
// concurrent change to an unsent one does not fail the apply; the next refresh shows it as drift (#83).
func scheduleKeepPlanned(m *modelStackweaverAnsibleSchedule, planned modelStackweaverAnsibleSchedule) {
	m.ExtraVars, m.Limit, m.Tags, m.SkipTags = planned.ExtraVars, planned.Limit, planned.Tags, planned.SkipTags
	for _, f := range []struct{ dst, planned *types.String }{
		{&m.Name, &planned.Name}, {&m.Description, &planned.Description},
		{&m.CronExpression, &planned.CronExpression}, {&m.Timezone, &planned.Timezone},
	} {
		if !f.planned.IsUnknown() && !f.planned.IsNull() {
			*f.dst = *f.planned
		}
	}
	if !planned.Enabled.IsUnknown() && !planned.Enabled.IsNull() {
		m.Enabled = planned.Enabled
	}
	if !planned.MisfireGrace.IsUnknown() && !planned.MisfireGrace.IsNull() {
		m.MisfireGrace = planned.MisfireGrace
	}
}

// scheduleCreateStatusMinimum names the first Stackweaver release whose API creates a schedule
// disabled (#60).
const scheduleCreateStatusMinimum = "Stackweaver 5.152.0 or later (API image 0.17.159)"

// stringOrNull returns a null string for "" (computed fields the server omits),
// else the value.
func stringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}
