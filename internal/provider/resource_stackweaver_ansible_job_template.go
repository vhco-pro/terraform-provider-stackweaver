// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Served by the native
// internal/stackweaver client, registered only under its primary
// "stackweaver_ansible_job_template" name (native resources get NO tfe_ alias).
var (
	_ resource.Resource                   = &resourceStackweaverAnsibleJobTemplate{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverAnsibleJobTemplate{}
	_ resource.ResourceWithImportState    = &resourceStackweaverAnsibleJobTemplate{}
	_ resource.ResourceWithModifyPlan     = &resourceStackweaverAnsibleJobTemplate{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverAnsibleJobTemplate{}
	_ resource.ResourceWithUpgradeState   = &resourceStackweaverAnsibleJobTemplate{}
)

// NewAnsibleJobTemplateResource is the factory registered in frameworkResources.
func NewAnsibleJobTemplateResource() resource.Resource {
	return &resourceStackweaverAnsibleJobTemplate{}
}

type resourceStackweaverAnsibleJobTemplate struct {
	config ConfiguredClient
}

// modelStackweaverAnsibleJobTemplate maps the resource schema to a struct.
type modelStackweaverAnsibleJobTemplate struct {
	ID                    types.String  `tfsdk:"id"`
	Organization          types.String  `tfsdk:"organization"`
	ProjectID             types.String  `tfsdk:"project_id"`
	PlaybookID            types.String  `tfsdk:"playbook_id"`
	InventoryID           types.String  `tfsdk:"inventory_id"`
	AgentPoolID           types.String  `tfsdk:"agent_pool_id"`
	Name                  types.String  `tfsdk:"name"`
	Description           types.String  `tfsdk:"description"`
	ExtraVars             types.Dynamic `tfsdk:"extra_vars"`
	Limit                 types.String  `tfsdk:"limit"`
	Tags                  types.String  `tfsdk:"tags"`
	SkipTags              types.String  `tfsdk:"skip_tags"`
	Verbosity             types.Int64   `tfsdk:"verbosity"`
	Forks                 types.Int64   `tfsdk:"forks"`
	BecomeEnabled         types.Bool    `tfsdk:"become_enabled"`
	DiffMode              types.Bool    `tfsdk:"diff_mode"`
	JobType               types.String  `tfsdk:"job_type"`
	AskJobTypeOnLaunch    types.Bool    `tfsdk:"ask_job_type_on_launch"`
	AskDiffModeOnLaunch   types.Bool    `tfsdk:"ask_diff_mode_on_launch"`
	AskVariablesOnLaunch  types.Bool    `tfsdk:"ask_variables_on_launch"`
	AskLimitOnLaunch      types.Bool    `tfsdk:"ask_limit_on_launch"`
	AskTagsOnLaunch       types.Bool    `tfsdk:"ask_tags_on_launch"`
	AskSkipTagsOnLaunch   types.Bool    `tfsdk:"ask_skip_tags_on_launch"`
	AskSourceModeOnLaunch types.Bool    `tfsdk:"ask_source_mode_on_launch"`
	Enabled               types.Bool    `tfsdk:"enabled"`
	TimeoutSeconds        types.Int64   `tfsdk:"timeout_seconds"`
	AllowSimultaneous     types.Bool    `tfsdk:"allow_simultaneous"`
	RetentionDays         types.Int64   `tfsdk:"retention_days"`
	JobSliceCount         types.Int64   `tfsdk:"job_slice_count"`
	ScheduleEnabled       types.Bool    `tfsdk:"schedule_enabled"`
	ScheduleCron          types.String  `tfsdk:"schedule_cron"`
	AllowCallbacks        types.Bool    `tfsdk:"allow_callbacks"`
	LaunchOnWebhook       types.Bool    `tfsdk:"launch_on_webhook"`
	HostConfigKey         types.String  `tfsdk:"host_config_key"`
	CreatedAt             types.String  `tfsdk:"created_at"`
	UpdatedAt             types.String  `tfsdk:"updated_at"`
	RunImageID            types.String  `tfsdk:"run_image_id"`
	IdentityBindingID     types.String  `tfsdk:"identity_binding_id"`
}

// modelFromJobTemplate maps a native job template into the resource model. The
// organization is carried from the caller because the API does not echo it. An extra_vars value equal
// to prior as JSON keeps prior's type (D3).
func modelFromJobTemplate(t *stackweaver.AnsibleJobTemplate, organization string, prior types.Dynamic) (modelStackweaverAnsibleJobTemplate, error) {
	extraVars, err := ansibleVarsFromJSON(t.ExtraVars, prior)
	if err != nil {
		return modelStackweaverAnsibleJobTemplate{}, err
	}

	m := modelStackweaverAnsibleJobTemplate{
		ID:                    types.StringValue(t.ID),
		Organization:          types.StringValue(organization),
		ProjectID:             types.StringValue(t.ProjectID),
		PlaybookID:            types.StringValue(t.PlaybookID),
		InventoryID:           types.StringValue(t.InventoryID),
		Name:                  types.StringValue(t.Name),
		Description:           types.StringValue(t.Description),
		ExtraVars:             extraVars,
		Limit:                 types.StringValue(t.Limit),
		Tags:                  types.StringValue(t.Tags),
		SkipTags:              types.StringValue(t.SkipTags),
		Verbosity:             types.Int64Value(int64(t.Verbosity)),
		Forks:                 types.Int64Value(int64(t.Forks)),
		BecomeEnabled:         types.BoolValue(t.BecomeEnabled),
		DiffMode:              types.BoolValue(t.DiffMode),
		JobType:               types.StringValue(jobTypeOf(t)),
		AskJobTypeOnLaunch:    types.BoolValue(t.AskJobTypeOnLaunch),
		AskDiffModeOnLaunch:   types.BoolValue(t.AskDiffModeOnLaunch),
		AskVariablesOnLaunch:  types.BoolValue(t.AskVariablesOnLaunch),
		AskLimitOnLaunch:      types.BoolValue(t.AskLimitOnLaunch),
		AskTagsOnLaunch:       types.BoolValue(t.AskTagsOnLaunch),
		AskSkipTagsOnLaunch:   types.BoolValue(t.AskSkipTagsOnLaunch),
		AskSourceModeOnLaunch: types.BoolPointerValue(t.AskSourceModeOnLaunch),
		Enabled:               types.BoolValue(t.Enabled),
		TimeoutSeconds:        types.Int64Value(int64(t.TimeoutSeconds)),
		AllowSimultaneous:     types.BoolValue(t.AllowSimultaneous),
		JobSliceCount:         types.Int64Value(int64(t.JobSliceCount)),
		ScheduleEnabled:       types.BoolValue(t.ScheduleEnabled),
		ScheduleCron:          types.StringValue(t.ScheduleCron),
		AllowCallbacks:        types.BoolValue(t.AllowCallbacks),
		LaunchOnWebhook:       types.BoolValue(t.LaunchOnWebhook),
		HostConfigKey:         types.StringValue(t.HostConfigKey),
		CreatedAt:             types.StringValue(t.CreatedAt),
		UpdatedAt:             types.StringValue(t.UpdatedAt),
	}

	// agent_pool_id is an optional relationship; keep it null
	// when the server reports no linkage so an unset config does not drift.
	if t.AgentPoolID != "" {
		m.AgentPoolID = types.StringValue(t.AgentPoolID)
	} else {
		m.AgentPoolID = types.StringNull()
	}

	// retention_days is a nullable override (nil = inherit the org default).
	if t.RetentionDays != nil {
		m.RetentionDays = types.Int64Value(int64(*t.RetentionDays))
	} else {
		m.RetentionDays = types.Int64Null()
	}

	m.RunImageID = levelRefValue(t.RunImageID)
	m.IdentityBindingID = levelRefValue(t.IdentityBindingID)

	return m, nil
}

// levelRefValue maps a level reference the API returned (an id, or "" for null) into state: an
// unset reference is null, so a configuration that leaves it out plans no change.
func levelRefValue(id string) types.String {
	if id == "" {
		return types.StringNull()
	}
	return types.StringValue(id)
}

// levelRefForUpdate is what an update sends for a level reference such as run_image_id (D1): the
// planned id when set, "" when the configuration removed a value the state holds, which clears
// the level so it inherits, and nothing (nil) when it stays unset.
func levelRefForUpdate(plan, state types.String) *string {
	if !plan.IsNull() && !plan.IsUnknown() {
		v := plan.ValueString()
		return &v
	}
	if plan.IsNull() && !state.IsNull() && state.ValueString() != "" {
		empty := ""
		return &empty
	}
	return nil
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverAnsibleJobTemplate) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// Metadata implements resource.Resource.
func (r *resourceStackweaverAnsibleJobTemplate) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_job_template"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverAnsibleJobTemplate) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// Version 1: extra_vars became a dynamic value (plan/features/ansible-variable-types.md, D5).
		Version:     1,
		Description: "Registers an Ansible job template: the central, AWX-style reusable run configuration binding a playbook, inventory, and (optionally) a credential together with the execution knobs and launch triggers a launched job inherits.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Service-generated identifier for the job template.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"organization": schema.StringAttribute{
				Description: "Name of the organization. Create is org-scoped. Changing this forces a new job template.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"project_id": schema.StringAttribute{
				Description: "ID of the owning project. Defaults to the organization's first project when omitted. Changing this forces a new job template.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"playbook_id": schema.StringAttribute{
				Description: "ID of the playbook to run.",
				Required:    true,
			},
			"inventory_id": schema.StringAttribute{
				Description: "ID of the inventory to run against.",
				Required:    true,
			},
			"agent_pool_id": schema.StringAttribute{
				Description: "ID of the agent pool to run on. Must belong to the same organization.",
				Optional:    true,
			},
			"run_image_id": schema.StringAttribute{
				Description: "ID of an Ansible run image of the organization that this template's jobs run in. " +
					"Leave unset to inherit the run image of the project, organization or deployment; removing it returns to inheriting.",
				Optional:   true,
				Validators: []validator.String{levelReference{}},
			},
			"identity_binding_id": schema.StringAttribute{
				Description: "ID of the identity binding this template's jobs run as. The agent pool the template runs on must offer it. " +
					"Leave unset to inherit the binding of the project, organization or deployment; removing it returns to inheriting.",
				Optional:   true,
				Validators: []validator.String{levelReference{}},
			},
			"name": schema.StringAttribute{
				Description: "Name of the job template, unique within the project.",
				Required:    true,
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the job template.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"extra_vars": ansibleVarsAttributeWithDefault("Extra variables passed to the playbook run, as an object of variable names to values."),
			"limit": schema.StringAttribute{
				Description: "Host pattern limit (--limit).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"tags": schema.StringAttribute{
				Description: "Only run plays and tasks tagged with these values (--tags).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"skip_tags": schema.StringAttribute{
				Description: "Skip plays and tasks tagged with these values (--skip-tags).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"verbosity": schema.Int64Attribute{
				Description: "Ansible verbosity level, 0-4.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
			},
			"forks": schema.Int64Attribute{
				Description: "Number of parallel forks. Defaults to 5. 0 sets no number, so the applicable ansible.cfg or Ansible's own default decides.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(5),
			},
			"become_enabled": schema.BoolAttribute{
				Description: "Enable privilege escalation (become / sudo).",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"diff_mode": schema.BoolAttribute{
				Description: "Run in diff mode (--diff).",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"job_type": schema.StringAttribute{
				Description: "How the template's jobs run: `run`, or `check` for a dry run (--check). Defaults to `run`.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{stringvalidator.OneOf("run", "check")},
				Default:     stringdefault.StaticString("run"),
			},
			"ask_job_type_on_launch": schema.BoolAttribute{
				Description: "Whether a launch may choose a job type other than `job_type`. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"ask_diff_mode_on_launch": schema.BoolAttribute{
				Description: "Whether a launch may choose a diff mode other than `diff_mode`. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"ask_variables_on_launch": launchPromptAttribute("extra variables"),
			"ask_limit_on_launch":     launchPromptAttribute("the limit"),
			"ask_tags_on_launch":      launchPromptAttribute("the tags"),
			"ask_skip_tags_on_launch": launchPromptAttribute("the skip tags"),
			"ask_source_mode_on_launch": schema.BoolAttribute{
				Description: "Whether a launch may choose, for its one job, another playbook source than the playbook's own. " +
					"Schedules and workflow nodes always use the playbook's own. " +
					"Left out, it keeps the value Stackweaver holds. A new template, also one that replaces another, starts with it off. " +
					"Null on a Stackweaver that does not support it.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the template is enabled. Defaults to true. (API projection of the inverted model field Disabled.)",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"timeout_seconds": schema.Int64Attribute{
				Description: "Time limit of the template's jobs in seconds. 0 uses the project's, the organization's or the installation's limit; there is no unlimited.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
			},
			"allow_simultaneous": schema.BoolAttribute{
				Description: "Allow simultaneous runs of this template (AWX concurrent-run semantics).",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"retention_days": schema.Int64Attribute{
				Description: "Per-template job retention override in days. 0 keeps jobs forever; -1 removes the override so the template inherits the organization setting, which can delete old jobs. Left out, the provider never sends it and reads the value Stackweaver holds. Other negative values are refused.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.Int64{retentionRange{}},
			},
			"job_slice_count": schema.Int64Attribute{
				Description: "Number of job slices. Defaults to 1; a value greater than 1 slices the launch.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(1),
			},
			"schedule_enabled": schema.BoolAttribute{
				Description: "Whether the template's schedule is enabled.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"schedule_cron": schema.StringAttribute{
				Description: "Cron expression for the template's schedule.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"allow_callbacks": schema.BoolAttribute{
				Description: "Enable provisioning callbacks. Update-only: it is not accepted on create and is applied by a follow-up update.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"launch_on_webhook": schema.BoolAttribute{
				Description: "Launch on webhook. Update-only: it is not accepted on create and is applied by a follow-up update.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"host_config_key": schema.StringAttribute{
				Description:   "Host config key for provisioning callbacks. Sensitive: whoever has it can launch the template through its callback address. Turning allow_callbacks off and on again replaces it.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				Description: "Timestamp when the job template was created.",
				Computed:    true,
			},
			"updated_at": schema.StringAttribute{
				Description: "Timestamp when the job template was last updated.",
				Computed:    true,
			},
		},
	}
}

// service builds the native job-templates service, or returns an error when the
// provider was configured without a hostname/token.
func (r *resourceStackweaverAnsibleJobTemplate) service() (*stackweaver.AnsibleJobTemplatesService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_job_template resources")
	}
	return stackweaver.NewAnsibleJobTemplatesService(r.config.Stackweaver), nil
}

// int64PtrFromPlan returns a *int for a known, non-null Int64; otherwise nil.
func int64PtrFromPlan(v types.Int64) *int {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	i := int(v.ValueInt64())
	return &i
}

// boolPtrFromPlan returns a *bool for a known, non-null Bool; otherwise nil.
func boolPtrFromPlan(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

// ModifyPlan marks host_config_key unknown when allow_callbacks changes: Stackweaver discards the key when
// callbacks are turned off and creates one when they are turned on. Otherwise the key keeps its value.
func (r *resourceStackweaverAnsibleJobTemplate) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var was, planned types.Bool
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("allow_callbacks"), &was)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("allow_callbacks"), &planned)...)
	if !resp.Diagnostics.HasError() && !planned.Equal(was) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("host_config_key"), types.StringUnknown())...)
	}
}

// Create implements resource.Resource.
func (r *resourceStackweaverAnsibleJobTemplate) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleJobTemplate
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A refusal Terraform could not make at plan, because a value was unknown then, is made
	// here before any request (R-12 F-02).
	if d := levelReferencesAtApply(map[string]types.String{"run_image_id": plan.RunImageID, "identity_binding_id": plan.IdentityBindingID}); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	if msg := retentionError(plan.RetentionDays); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("retention_days"), "Invalid retention_days", msg)
		return
	}
	// A number that became known only now is checked before any request (D4).
	if d := ansibleVarsValidate("extra_vars", plan.ExtraVars); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	extraVars, err := ansibleVarsToRequest(plan.ExtraVars)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("extra_vars"), "Invalid extra_vars", err.Error())
		return
	}

	options := stackweaver.AnsibleJobTemplateCreateOptions{
		Organization:          plan.Organization.ValueString(),
		ProjectID:             plan.ProjectID.ValueString(),
		PlaybookID:            plan.PlaybookID.ValueString(),
		InventoryID:           plan.InventoryID.ValueString(),
		AgentPoolID:           plan.AgentPoolID.ValueString(),
		Name:                  plan.Name.ValueString(),
		Description:           plan.Description.ValueString(),
		ExtraVars:             extraVars,
		Limit:                 plan.Limit.ValueString(),
		Tags:                  plan.Tags.ValueString(),
		SkipTags:              plan.SkipTags.ValueString(),
		Verbosity:             int(plan.Verbosity.ValueInt64()),
		Forks:                 int64PtrFromPlan(plan.Forks),
		BecomeEnabled:         plan.BecomeEnabled.ValueBool(),
		DiffMode:              plan.DiffMode.ValueBool(),
		JobType:               plannedJobType(plan.JobType),
		AskJobTypeOnLaunch:    trueOnly(plan.AskJobTypeOnLaunch),
		AskDiffModeOnLaunch:   trueOnly(plan.AskDiffModeOnLaunch),
		AskVariablesOnLaunch:  boolPtrFromPlan(plan.AskVariablesOnLaunch),
		AskLimitOnLaunch:      boolPtrFromPlan(plan.AskLimitOnLaunch),
		AskTagsOnLaunch:       boolPtrFromPlan(plan.AskTagsOnLaunch),
		AskSkipTagsOnLaunch:   boolPtrFromPlan(plan.AskSkipTagsOnLaunch),
		AskSourceModeOnLaunch: boolPtrFromPlan(plan.AskSourceModeOnLaunch),
		ScheduleEnabled:       plan.ScheduleEnabled.ValueBool(),
		ScheduleCron:          plan.ScheduleCron.ValueString(),
		Enabled:               boolPtrFromPlan(plan.Enabled),
		TimeoutSeconds:        int(plan.TimeoutSeconds.ValueInt64()),
		AllowSimultaneous:     plan.AllowSimultaneous.ValueBool(),
		RetentionDays:         retentionForCreate(plan.RetentionDays),
		JobSliceCount:         int64PtrFromPlan(plan.JobSliceCount),
		RunImageID:            plan.RunImageID.ValueString(),
		IdentityBindingID:     plan.IdentityBindingID.ValueString(),
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible job template %s", options.Name))
	template, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible job template", err.Error())
		return
	}

	// allow_callbacks and launch_on_webhook are not accepted on create; apply
	// them with a follow-up update when one is on. A new template has both off.
	allowCallbacks := boolPtrFromPlan(plan.AllowCallbacks)
	launchOnWebhook := boolPtrFromPlan(plan.LaunchOnWebhook)
	if plan.AllowCallbacks.ValueBool() || plan.LaunchOnWebhook.ValueBool() {
		tflog.Debug(ctx, fmt.Sprintf("Applying update-only launch triggers on ansible job template %s", template.ID))
		template, err = svc.Update(ctx, template.ID, stackweaver.AnsibleJobTemplateUpdateOptions{
			AllowCallbacks:  allowCallbacks,
			LaunchOnWebhook: launchOnWebhook,
		})
		if err != nil {
			resp.Diagnostics.AddError("Error applying launch triggers to ansible job template", err.Error())
			return
		}
	}

	model, err := modelFromJobTemplate(template, plan.Organization.ValueString(), plan.ExtraVars)
	if err != nil {
		resp.Diagnostics.AddError("Error mapping ansible job template", err.Error())
		return
	}
	if model.ExtraVars, err = ansibleVarsAfterWrite(plan.ExtraVars, template.ExtraVars); err != nil {
		resp.Diagnostics.AddError("Error mapping ansible job template", err.Error())
		return
	}
	model.AgentPoolID = keepIDSpelling(plan.AgentPoolID, model.AgentPoolID)
	model.RunImageID = keepIDSpelling(plan.RunImageID, model.RunImageID)
	model.IdentityBindingID = keepIDSpelling(plan.IdentityBindingID, model.IdentityBindingID)
	model.RetentionDays = retentionState(plan.RetentionDays, model.RetentionDays)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
	resp.Diagnostics.Append(jobTemplateSourceModeIgnored(plan, options.AskSourceModeOnLaunch, template)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverAnsibleJobTemplate) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleJobTemplate
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Read ansible job template %s", id))
	template, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible job template %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible job template", err.Error())
		return
	}

	// The API does not echo the organization; carry it from prior state.
	model, err := modelFromJobTemplate(template, state.Organization.ValueString(), state.ExtraVars)
	if err != nil {
		resp.Diagnostics.AddError("Error mapping ansible job template", err.Error())
		return
	}
	model.AgentPoolID = keepIDSpelling(state.AgentPoolID, model.AgentPoolID)
	model.RunImageID = keepIDSpelling(state.RunImageID, model.RunImageID)
	model.IdentityBindingID = keepIDSpelling(state.IdentityBindingID, model.IdentityBindingID)
	model.RetentionDays = retentionState(state.RetentionDays, model.RetentionDays)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverAnsibleJobTemplate) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleJobTemplate
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A refusal Terraform could not make at plan, because a value was unknown then, is made
	// here before any request (R-12 F-02).
	if d := levelReferencesAtApply(map[string]types.String{"run_image_id": plan.RunImageID, "identity_binding_id": plan.IdentityBindingID}); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	if msg := retentionError(plan.RetentionDays); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("retention_days"), "Invalid retention_days", msg)
		return
	}
	// A number that became known only now is checked before any request (D4).
	if d := ansibleVarsValidate("extra_vars", plan.ExtraVars); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}

	var state modelStackweaverAnsibleJobTemplate
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	var configRetention types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("retention_days"), &configRetention)...)
	if resp.Diagnostics.HasError() {
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	extraVars, err := ansibleVarsToRequest(plan.ExtraVars)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("extra_vars"), "Invalid extra_vars", err.Error())
		return
	}

	// Only an attribute whose planned value differs from state is sent, a configured, unchanged one
	// included, so a value another writer stored since the plan stays (#63).
	options := stackweaver.AnsibleJobTemplateUpdateOptions{
		Name:                  changedStringPtr(plan.Name, state.Name),
		Description:           changedStringPtr(plan.Description, state.Description),
		Limit:                 changedStringPtr(plan.Limit, state.Limit),
		Tags:                  changedStringPtr(plan.Tags, state.Tags),
		SkipTags:              changedStringPtr(plan.SkipTags, state.SkipTags),
		Verbosity:             changedIntPtr(plan.Verbosity, state.Verbosity),
		Forks:                 changedIntPtr(plan.Forks, state.Forks),
		BecomeEnabled:         changedBoolPtr(plan.BecomeEnabled, state.BecomeEnabled),
		DiffMode:              changedBoolPtr(plan.DiffMode, state.DiffMode),
		JobType:               changedStringPtr(plan.JobType, state.JobType),
		AskJobTypeOnLaunch:    changedBoolPtr(plan.AskJobTypeOnLaunch, state.AskJobTypeOnLaunch),
		AskDiffModeOnLaunch:   changedBoolPtr(plan.AskDiffModeOnLaunch, state.AskDiffModeOnLaunch),
		AskVariablesOnLaunch:  changedBoolPtr(plan.AskVariablesOnLaunch, state.AskVariablesOnLaunch),
		AskLimitOnLaunch:      changedBoolPtr(plan.AskLimitOnLaunch, state.AskLimitOnLaunch),
		AskTagsOnLaunch:       changedBoolPtr(plan.AskTagsOnLaunch, state.AskTagsOnLaunch),
		AskSkipTagsOnLaunch:   changedBoolPtr(plan.AskSkipTagsOnLaunch, state.AskSkipTagsOnLaunch),
		AskSourceModeOnLaunch: changedBoolPtr(plan.AskSourceModeOnLaunch, state.AskSourceModeOnLaunch),
		ScheduleEnabled:       changedBoolPtr(plan.ScheduleEnabled, state.ScheduleEnabled),
		ScheduleCron:          changedStringPtr(plan.ScheduleCron, state.ScheduleCron),
		Enabled:               changedBoolPtr(plan.Enabled, state.Enabled),
		TimeoutSeconds:        changedIntPtr(plan.TimeoutSeconds, state.TimeoutSeconds),
		AllowSimultaneous:     changedBoolPtr(plan.AllowSimultaneous, state.AllowSimultaneous),
		JobSliceCount:         changedIntPtr(plan.JobSliceCount, state.JobSliceCount),
		AllowCallbacks:        changedBoolPtr(plan.AllowCallbacks, state.AllowCallbacks),
		LaunchOnWebhook:       changedBoolPtr(plan.LaunchOnWebhook, state.LaunchOnWebhook),
	}
	if idChanged(plan.PlaybookID, state.PlaybookID) {
		options.PlaybookID = plan.PlaybookID.ValueString()
	}
	if idChanged(plan.InventoryID, state.InventoryID) {
		options.InventoryID = plan.InventoryID.ValueString()
	}
	if idChanged(plan.AgentPoolID, state.AgentPoolID) {
		pool := plan.AgentPoolID.ValueString()
		options.AgentPoolID = &pool
	}
	if idChanged(plan.RunImageID, state.RunImageID) {
		options.RunImageID = levelRefForUpdate(plan.RunImageID, state.RunImageID)
	}
	if idChanged(plan.IdentityBindingID, state.IdentityBindingID) {
		options.IdentityBindingID = levelRefForUpdate(plan.IdentityBindingID, state.IdentityBindingID)
	}
	if !plan.RetentionDays.IsUnknown() && !plan.RetentionDays.Equal(state.RetentionDays) {
		options.RetentionDays = retentionForUpdate(configRetention, plan.RetentionDays)
	}
	if !plan.ExtraVars.IsUnknown() && !plan.ExtraVars.Equal(state.ExtraVars) {
		if extraVars == nil {
			extraVars = map[string]any{}
		}
		options.ExtraVars = &extraVars
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Update ansible job template %s", id))
	template, err := svc.Update(ctx, id, options)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible job template", err.Error())
		return
	}
	if d := jobTemplateSourceModeIgnored(plan, options.AskSourceModeOnLaunch, template); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}

	model, err := modelFromJobTemplate(template, plan.Organization.ValueString(), plan.ExtraVars)
	if err != nil {
		resp.Diagnostics.AddError("Error mapping ansible job template", err.Error())
		return
	}
	if model.ExtraVars, err = ansibleVarsAfterWrite(plan.ExtraVars, template.ExtraVars); err != nil {
		resp.Diagnostics.AddError("Error mapping ansible job template", err.Error())
		return
	}
	model.AgentPoolID = keepIDSpelling(plan.AgentPoolID, model.AgentPoolID)
	model.RunImageID = keepIDSpelling(plan.RunImageID, model.RunImageID)
	model.IdentityBindingID = keepIDSpelling(plan.IdentityBindingID, model.IdentityBindingID)
	model.RetentionDays = retentionState(plan.RetentionDays, model.RetentionDays)
	// Every attribute the plan knew keeps its planned value, so another writer's change to an unsent
	// one does not fail the apply; the next refresh shows it (#63).
	keepKnownPlanned(&model, plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverAnsibleJobTemplate) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleJobTemplate
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible job template %s", id))
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible job template", err.Error())
		return
	}
}

// ValidateConfig refuses extra_vars that are not an object, and a known number in them that Stackweaver
// cannot store exactly (D4).
func (r *resourceStackweaverAnsibleJobTemplate) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var vars types.Dynamic
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("extra_vars"), &vars)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(ansibleVarsValidate("extra_vars", vars)...)
}

// UpgradeState upgrades schema version 0 state, whose extra_vars are a string map (D5).
func (r *resourceStackweaverAnsibleJobTemplate) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	return map[int64]resource.StateUpgrader{0: ansibleVarsStringMapUpgrader(ansibleVarsPriorSchema(sr.Schema, "extra_vars"), "extra_vars")}
}

// ImportState implements resource.ResourceWithImportState (import by id).
func (r *resourceStackweaverAnsibleJobTemplate) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAnsibleOrganization(ctx, req, resp, r.config.Organization)
}

// plannedJobType is the job type a create sends: check when configured, or "" for run, which is
// Stackweaver's default, so a create against a Stackweaver without template job types sends nothing.
func plannedJobType(v types.String) string {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "run" {
		return ""
	}
	return v.ValueString()
}

// launchPromptAttribute is a flag that lets a launch, schedule or workflow node set what of the
// template. It has no default: left out, it keeps the value Stackweaver holds, because the upgrade that
// adds the flags turns them on for the templates that exist (#105).
func launchPromptAttribute(what string) schema.BoolAttribute {
	return schema.BoolAttribute{
		Description: "Whether a launch, schedule or workflow node may set " + what + " of the template. " +
			"Left out, it keeps the value Stackweaver holds. A new template, also one that replaces another, starts with it off.",
		Optional:      true,
		Computed:      true,
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
}

// trueOnly is what a create sends for an ask-on-launch flag: true when set, and nothing for false,
// Stackweaver's default.
func trueOnly(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() || !v.ValueBool() {
		return nil
	}
	b := true
	return &b
}

// jobTypeOf is a template's job type as state holds it: run when Stackweaver reports none.
func jobTypeOf(t *stackweaver.AnsibleJobTemplate) string {
	if t.JobType == "" {
		return "run"
	}
	return t.JobType
}

// retentionForCreate is what a create sends for retention_days: a value of 0 or more as it is, and
// nothing for -1 (inherit) or a value left out, so no override is stored (R-18 F-01).
func retentionForCreate(plan types.Int64) *int {
	if plan.IsNull() || plan.IsUnknown() || plan.ValueInt64() < 0 {
		return nil
	}
	v := int(plan.ValueInt64())
	return &v
}

// retentionForUpdate is what an update sends for retention_days. Left out of the configuration,
// nothing: the decision reads the configuration, not the plan, so an override another writer sets
// after the plan is never overwritten by an unrelated edit and never cleared by omission (R-18 F-01,
// R-19 F-01). Configured, the planned value, -1 included, which is the API's clear value
// (playbooks.go:1334-1339 at 70610744d).
func retentionForUpdate(config, plan types.Int64) *int {
	if config.IsNull() || plan.IsNull() || plan.IsUnknown() {
		return nil
	}
	v := int(plan.ValueInt64())
	return &v
}

// retentionState is retention_days in state after a write or read: a configured -1 stays -1 while the
// API holds no override (the API reads the cleared override as null); any value the API holds is read
// as it is, so an override set elsewhere shows as drift.
func retentionState(prior, api types.Int64) types.Int64 {
	if api.IsNull() && !prior.IsNull() && !prior.IsUnknown() && prior.ValueInt64() == -1 {
		return prior
	}
	return api
}

// retentionError refuses a known negative retention_days other than -1. Stackweaver reads a negative
// value on an update as clearing the override, and stores it as it is on a create, where it keeps
// jobs forever, so only -1, the documented inherit value, is accepted (R-18 F-01).
func retentionError(v types.Int64) string {
	if v.IsNull() || v.IsUnknown() || v.ValueInt64() >= -1 {
		return ""
	}
	return "retention_days must be 0 or more, or -1 to inherit the organization setting. Stackweaver reads another " +
		"negative value as clearing the override, which can delete old jobs; 0 keeps jobs forever."
}

// retentionRange applies retentionError at plan; a value only known at apply is refused there.
type retentionRange struct{}

func (retentionRange) Description(context.Context) string { return "must not be negative" }

func (v retentionRange) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (retentionRange) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if msg := retentionError(req.ConfigValue); msg != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid retention_days", msg)
	}
}
