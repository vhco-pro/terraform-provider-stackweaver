// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"strings"

	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/jsonapi"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var (
	_ resource.Resource                = &resourceTFEProject{}
	_ resource.ResourceWithConfigure   = &resourceTFEProject{}
	_ resource.ResourceWithImportState = &resourceTFEProject{}
	_ resource.ResourceWithModifyPlan  = &resourceTFEProject{}
)

func NewProjectResource() resource.Resource {
	return &resourceTFEProject{}
}

type resourceTFEProject struct {
	config ConfiguredClient
}

var projectIDRegexp = regexp.MustCompile("^prj-[a-zA-Z0-9]{16}$")

// modelTFEProject maps the resource schema data to a struct.
type modelTFEProject struct {
	ID                          types.String `tfsdk:"id"`
	Name                        types.String `tfsdk:"name"`
	Description                 types.String `tfsdk:"description"`
	Organization                types.String `tfsdk:"organization"`
	AutoDestroyActivityDuration types.String `tfsdk:"auto_destroy_activity_duration"`
	Tags                        types.Map    `tfsdk:"tags"`
	IgnoreAdditionalTags        types.Bool   `tfsdk:"ignore_additional_tags"`

	// Stackweaver delta: the native project settings (see the native settings block below).
	TofuVersion       types.String `tfsdk:"tofu_version"`
	RunTimeout        types.Int64  `tfsdk:"run_timeout"`
	TofuRunImageID    types.String `tfsdk:"tofu_run_image_id"`
	AnsibleRunImageID types.String `tfsdk:"ansible_run_image_id"`
	ProviderLockMode  types.String `tfsdk:"provider_lock_mode"`
	IdentityBindingID types.String `tfsdk:"identity_binding_id"`

	AnsibleImageCollections types.Set `tfsdk:"ansible_image_collections"`
}

type modelProjectIdentity struct {
	ID       types.String `tfsdk:"id"`
	Hostname types.String `tfsdk:"hostname"`
}

// modelFromTFEProject builds a modelTFEProject struct from a tfe.Project value.
func modelFromTFEProject(p *tfe.Project, tags []*tfe.TagBinding, ignoreAdditionalTags types.Bool) (modelTFEProject, diag.Diagnostics) {
	var diags diag.Diagnostics

	model := modelTFEProject{
		ID:                   types.StringValue(p.ID),
		Name:                 types.StringValue(p.Name),
		Description:          types.StringValue(p.Description),
		Organization:         types.StringValue(p.Organization.Name),
		IgnoreAdditionalTags: ignoreAdditionalTags,

		AnsibleImageCollections: types.SetNull(types.StringType), // Stackweaver delta: a set needs its element type
	}

	if p.AutoDestroyActivityDuration.IsSpecified() {
		duration, err := p.AutoDestroyActivityDuration.Get()
		if err != nil {
			diags.AddAttributeError(path.Root("auto_destroy_activity_duration"), "Invalid duration", fmt.Sprintf("Error reading auto destroy activity duration: %v", err))
		}

		model.AutoDestroyActivityDuration = types.StringValue(duration)
	}

	tagElems := make(map[string]attr.Value)
	for _, binding := range tags {
		tagElems[binding.Key] = types.StringValue(binding.Value)
	}
	model.Tags = types.MapValueMust(types.StringType, tagElems)

	return model, diags
}

// Configure implements resource.ResourceWithConfigure
func (r *resourceTFEProject) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Early exit if provider is unconfigured (i.e. we're only validating config or something)
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected resource Configure type",
			fmt.Sprintf("Expected tfe.ConfiguredClient, got %T. This is a bug in the tfe provider, so please report it on GitHub.", req.ProviderData),
		)
	}
	r.config = client
}

// Metadata implements resource.Resource
func (r *resourceTFEProject) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

// Schema implements resource.Resource
func (r *resourceTFEProject) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "Service-generated identifier for the variable",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},

			"name": schema.StringAttribute{
				Description: "Name of the project.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 40),
					stringvalidator.RegexMatches(regexp.MustCompile(`\A[\w\-][\w\- ]+[\w\-]\z`),
						"can only include letters, numbers, spaces, -, and _.",
					),
				},
			},

			"description": schema.StringAttribute{
				Description: "Description of the project.",
				Optional:    true,
				Computed:    true,
			},

			"organization": schema.StringAttribute{
				Description: "Name of the organization to which the project belongs.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},

			"auto_destroy_activity_duration": schema.StringAttribute{
				Description: "Duration after which the project will be auto-destroyed.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(
						regexp.MustCompile(`^\d{1,4}[dh]$`),
						"must be 1-4 digits followed by 'd' or 'h'.",
					),
				},
			},

			"tags": schema.MapAttribute{
				Description: "A map of key-value tags to add to the project.",
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
			},

			"ignore_additional_tags": schema.BoolAttribute{
				Description: "Explicitly ignores tags created outside of Terraform so they will not be overwritten by tags defined in configuration.",
				Optional:    true,
			},
		},
	}

	// Stackweaver delta: the native project settings (see the native settings block below).
	for k, a := range projectNativeSchema() {
		resp.Schema.Attributes[k] = a
	}
}

func (r *resourceTFEProject) IdentitySchema(ctx context.Context, req resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = identityschema.Schema{
		Attributes: map[string]identityschema.Attribute{
			"id": identityschema.StringAttribute{
				RequiredForImport: true,
			},
			"hostname": identityschema.StringAttribute{
				OptionalForImport: true,
			},
		},
	}
}

// Create implements resource.Resource
func (r *resourceTFEProject) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelTFEProject
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Get the organization name from resource or provider config
	var orgName string
	resp.Diagnostics.Append(r.config.dataOrDefaultOrganization(ctx, req.Config, &orgName)...)
	if resp.Diagnostics.HasError() {
		return
	}

	name := plan.Name.ValueString()

	options := tfe.ProjectCreateOptions{
		Name:        name,
		Description: plan.Description.ValueStringPointer(),
	}

	if !plan.AutoDestroyActivityDuration.IsNull() {
		options.AutoDestroyActivityDuration = jsonapi.NewNullableAttrWithValue(plan.AutoDestroyActivityDuration.ValueString())
	}

	tags := plan.Tags.Elements()
	for key, val := range tags {
		if strVal, ok := val.(types.String); ok && !strVal.IsNull() {
			options.TagBindings = append(options.TagBindings, &tfe.TagBinding{
				Key:   key,
				Value: strVal.ValueString(),
			})
		}
	}

	tflog.Debug(ctx, fmt.Sprintf("Create project %s", name))
	project, err := r.config.Client.Projects.Create(ctx, orgName, options)

	if err != nil {
		resp.Diagnostics.AddError("Error creating project", err.Error())
		return
	}

	result, diags := modelFromTFEProject(project, options.TagBindings, plan.IgnoreAdditionalTags)
	if diags.HasError() {
		return
	}

	// Stackweaver delta: apply the configured native settings; a refusal is a warning, so the new
	// project is saved untainted.
	resp.Diagnostics.Append(r.projectNativeCreate(ctx, plan, &result)...)

	resp.Diagnostics.Append(resp.State.Set(ctx, &result)...)

	identity := modelProjectIdentity{
		ID:       result.ID,
		Hostname: types.StringValue(r.config.Client.BaseURL().Host),
	}
	resp.Diagnostics.Append(resp.Identity.Set(ctx, &identity)...)
}

// Read implements resource.Resource
func (r *resourceTFEProject) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelTFEProject
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()

	tflog.Debug(ctx, fmt.Sprintf("Read project %s", id))
	project, err := r.config.Client.Projects.ReadWithOptions(ctx, id, tfe.ProjectReadOptions{
		Include: []tfe.ProjectIncludeOpt{tfe.ProjectEffectiveTagBindings},
	})
	if err != nil && errors.Is(err, tfe.ErrResourceNotFound) {
		tflog.Debug(ctx, fmt.Sprintf("Project %s no longer exists", id))
		r.setReadIdentity(ctx, req, resp, id)
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil && errors.Is(err, tfe.ErrInvalidIncludeValue) {
		tflog.Debug(ctx, fmt.Sprintf("[DEBUG] Project %s read failed due to unsupported Include; retrying without it", id))
		project, err = r.config.Client.Projects.Read(ctx, id)
		if err != nil && errors.Is(err, tfe.ErrResourceNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Project %s no longer exists", id))
			r.setReadIdentity(ctx, req, resp, id)
			resp.State.RemoveResource(ctx)
			return
		} else if err != nil {
			resp.Diagnostics.AddError("Error reading project", err.Error())
			return
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading project", err.Error())
		return
	}

	tagBindings := []*tfe.TagBinding{}
	for _, binding := range project.EffectiveTagBindings {
		tagBindings = append(tagBindings, &tfe.TagBinding{
			Key:   binding.Key,
			Value: binding.Value,
		})
	}

	var result modelTFEProject
	var diags diag.Diagnostics
	if state.IgnoreAdditionalTags.ValueBool() {
		allowedTags := []*tfe.TagBinding{}

		currentTags := state.Tags.Elements()
		for _, binding := range tagBindings {
			if _, ok := currentTags[binding.Key]; ok {
				allowedTags = append(allowedTags, binding)
			}
		}
		result, diags = modelFromTFEProject(project, allowedTags, state.IgnoreAdditionalTags)
	} else {
		result, diags = modelFromTFEProject(project, tagBindings, state.IgnoreAdditionalTags)
	}

	if diags.HasError() {
		return
	}

	// Stackweaver delta: read the native project settings.
	if err := r.projectNativeRead(ctx, &result); err != nil {
		resp.Diagnostics.AddError("Error reading project", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &result)...)

	identity := modelProjectIdentity{
		ID:       result.ID,
		Hostname: types.StringValue(r.config.Client.BaseURL().Host),
	}
	resp.Diagnostics.Append(resp.Identity.Set(ctx, &identity)...)
}

func (r *resourceTFEProject) setReadIdentity(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse, projectID string) {
	if resp.Identity == nil {
		return
	}

	if req.Identity != nil {
		currentIdentity := &modelProjectIdentity{}
		resp.Diagnostics.Append(req.Identity.Get(ctx, &currentIdentity)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if currentIdentity != nil && !currentIdentity.ID.IsNull() {
			return
		}
	}

	identity := modelProjectIdentity{
		ID:       types.StringValue(projectID),
		Hostname: types.StringValue(r.config.Client.BaseURL().Host),
	}
	resp.Diagnostics.Append(resp.Identity.Set(ctx, &identity)...)
}

// Update implements resource.Resource
func (r *resourceTFEProject) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelTFEProject
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state modelTFEProject
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()
	name := plan.Name.ValueString()

	options := tfe.ProjectUpdateOptions{
		Name:        &name,
		Description: plan.Description.ValueStringPointer(),
	}

	// If auto_destroy_activity_duration was previously specified and is now being
	// cleared out, set an explicit null in the update options struct.
	if !state.AutoDestroyActivityDuration.IsNull() && plan.AutoDestroyActivityDuration.IsNull() {
		options.AutoDestroyActivityDuration = jsonapi.NewNullNullableAttr[string]()
	} else if !plan.AutoDestroyActivityDuration.IsNull() {
		options.AutoDestroyActivityDuration = jsonapi.NewNullableAttrWithValue(plan.AutoDestroyActivityDuration.ValueString())
	}

	for key, val := range plan.Tags.Elements() {
		if strVal, ok := val.(types.String); ok && !strVal.IsNull() {
			options.TagBindings = append(options.TagBindings, &tfe.TagBinding{
				Key:   key,
				Value: strVal.ValueString(),
			})
		}
	}

	if len(options.TagBindings) == 0 && !plan.IgnoreAdditionalTags.ValueBool() {
		err := r.config.Client.Projects.DeleteAllTagBindings(ctx, id)
		if err != nil {
			resp.Diagnostics.AddError("Error removing tag bindings from project", err.Error())
			return
		}
	}

	tflog.Debug(ctx, fmt.Sprintf("Update project %s", id))
	project, err := r.config.Client.Projects.Update(ctx, id, options)
	if err != nil {
		resp.Diagnostics.AddError("Error updating project", err.Error())
		return
	}

	result, diags := modelFromTFEProject(project, options.TagBindings, plan.IgnoreAdditionalTags)
	if diags.HasError() {
		return
	}

	// Stackweaver delta: apply the native settings whose configured value changed; on update a
	// refusal is an error, with state keeping the settings' prior values.
	if err := r.projectNativeUpdate(ctx, plan, state, &result); err != nil {
		resp.Diagnostics.AddError("Error updating project", err.Error())
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &result)...)

	currentIdentity := &modelProjectIdentity{}
	resp.Diagnostics.Append(req.Identity.Get(ctx, &currentIdentity)...)
	// Only set the identity if it is null/empty in the current state
	if !resp.Diagnostics.HasError() && (currentIdentity == nil || currentIdentity.ID.IsNull()) {
		identity := modelProjectIdentity{
			ID:       result.ID,
			Hostname: types.StringValue(r.config.Client.BaseURL().Host),
		}
		resp.Diagnostics.Append(resp.Identity.Set(ctx, &identity)...)
	}
}

// Delete implements resource.Resource
func (r *resourceTFEProject) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelTFEProject
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()

	tflog.Debug(ctx, fmt.Sprintf("Delete project %s", id))
	err := r.config.Client.Projects.Delete(ctx, id)
	if err != nil {
		if errors.Is(err, tfe.ErrResourceNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Project %s no longer exists", id))
			// The resource is implicitly deleted from state after returning
			return
		}
		resp.Diagnostics.AddError("Error deleting project", err.Error())
		return
	}
}

func (r *resourceTFEProject) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}

	modifyPlanForDefaultOrganizationChange(ctx, r.config.Organization, req.State, req.Config, req.Plan, resp)
}

func (r *resourceTFEProject) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughWithIdentity(ctx, path.Root("id"), path.Root("id"), req, resp)
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native project settings
// ---------------------------------------------------------------------------
//
// The seven settings below are not part of the TFE API. They travel in one native
// PATCH /projects/:id after the go-tfe create or update (nativePatch, native_seam.go) and are read
// with a native GET after every read (nativeRead). They are Optional and Computed with no default,
// so a configuration that does not name them, a TFE configuration included, plans no change;
// removing one from the configuration keeps the server value. A configuration resets one to
// inherit from the organization by setting "" or, for run_timeout, 0, and for provider_lock_mode "inherit". The image collections are the
// project's own, and an empty set clears them.

// collectionNameRegexp is a collection's full name as Stackweaver accepts it.
var collectionNameRegexp = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\.[A-Za-z_][A-Za-z0-9_]*$`)

// projectNativeSchema returns the schema of the native settings. UseStateForUnknown keeps an
// unconfigured setting at its state value when another attribute changes.
func projectNativeSchema() map[string]schema.Attribute {
	str := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			Description:   description,
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	return map[string]schema.Attribute{
		"tofu_version": str(`The OpenTofu version the project's workspaces inherit; "" inherits from the organization.`),
		"run_timeout": schema.Int64Attribute{
			Description:   "The run timeout in seconds the project's workspaces and job templates inherit, up to 86400; 0 inherits from the organization.",
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			Validators:    []validator.Int64{int64validator.Between(0, 86400)},
		},
		"tofu_run_image_id":    str(`The run image of the project's OpenTofu runs; "" inherits from the organization.`),
		"ansible_run_image_id": str(`The run image of the project's Ansible jobs; "" inherits from the organization.`),
		"identity_binding_id":  str(`The identity binding the project's runs and jobs use; "" inherits from the organization.`),
		"provider_lock_mode": schema.StringAttribute{
			Description:   "Whether the project's OpenTofu runs use only the committed provider lock file: readonly, or inherit from the organization.",
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			Validators:    []validator.String{stringvalidator.OneOf("inherit", "readonly")},
		},
		"ansible_image_collections": schema.SetAttribute{
			Description:   "The collections, each written namespace.name, that the project's Ansible jobs take from the job image instead of from the repository's requirements. At most 50; an empty set clears them.",
			ElementType:   types.StringType,
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			Validators: []validator.Set{
				setvalidator.SizeAtMost(50),
				setvalidator.ValueStringsAre(stringvalidator.RegexMatches(collectionNameRegexp, "must be a collection name written namespace.name, such as azure.azcollection")),
			},
		},
	}
}

// projectNativeSetting is one native setting of a model: its argument, its wire key, and the field that
// holds it, of which exactly one is set.
type projectNativeSetting struct {
	key, wire string
	str       *types.String
	num       *types.Int64
	set       *types.Set
}

func (s projectNativeSetting) value() attr.Value {
	switch {
	case s.str != nil:
		return *s.str
	case s.num != nil:
		return *s.num
	default:
		return *s.set
	}
}

// copyFrom gives the setting the value the same setting has in another model.
func (s projectNativeSetting) copyFrom(from projectNativeSetting) {
	switch {
	case s.str != nil:
		*s.str = *from.str
	case s.num != nil:
		*s.num = *from.num
	default:
		*s.set = *from.set
	}
}

func (s projectNativeSetting) setNull() {
	switch {
	case s.str != nil:
		*s.str = types.StringNull()
	case s.num != nil:
		*s.num = types.Int64Null()
	default:
		*s.set = types.SetNull(types.StringType)
	}
}

// wireValue is the setting's known value as the API takes it.
func (s projectNativeSetting) wireValue() any {
	switch {
	case s.str != nil:
		return s.str.ValueString()
	case s.num != nil:
		return s.num.ValueInt64()
	}
	names := make([]string, 0, len(s.set.Elements()))
	for _, e := range s.set.Elements() {
		if name, ok := e.(types.String); ok {
			names = append(names, name.ValueString())
		}
	}
	slices.Sort(names)
	return names
}

// projectNativeValues returns the native settings of m.
func projectNativeValues(m *modelTFEProject) []projectNativeSetting {
	return []projectNativeSetting{
		{key: "tofu_version", wire: "tofu-version", str: &m.TofuVersion},
		{key: "run_timeout", wire: "run-timeout", num: &m.RunTimeout},
		{key: "tofu_run_image_id", wire: "tofu-run-image-id", str: &m.TofuRunImageID},
		{key: "ansible_run_image_id", wire: "ansible-run-image-id", str: &m.AnsibleRunImageID},
		{key: "identity_binding_id", wire: "identity-binding-id", str: &m.IdentityBindingID},
		{key: "provider_lock_mode", wire: "provider-lock-mode", str: &m.ProviderLockMode},
		{key: "ansible_image_collections", wire: "ansible-image-collections", set: &m.AnsibleImageCollections},
	}
}

// projectNativeChanges returns the native attributes to PATCH, by wire key, and the setting names
// they come from: every setting known in the plan (the configured ones; on update a setting the
// configuration leaves out keeps its state value) whose value differs from prior, or all of them
// when prior is nil (create).
func projectNativeChanges(plan modelTFEProject, prior *modelTFEProject) (map[string]any, []string) {
	changed := map[string]any{}
	var keys []string
	var before []projectNativeSetting
	if prior != nil {
		before = projectNativeValues(prior)
	}
	for i, s := range projectNativeValues(&plan) {
		v := s.value()
		if v.IsUnknown() || v.IsNull() || (prior != nil && before[i].value().Equal(v)) {
			continue
		}
		changed[s.wire] = s.wireValue()
		keys = append(keys, s.key)
	}
	return changed, keys
}

// projectNativeFill sets each native setting of result to its planned value when the plan knows
// it, and otherwise to the value read back from the server (null when the read fails), so state
// matches the plan and holds no unknown.
func (r *resourceTFEProject) projectNativeFill(ctx context.Context, plan modelTFEProject, result *modelTFEProject) error {
	read := modelTFEProject{ID: result.ID}
	var readErr error
	planned, out := projectNativeValues(&plan), projectNativeValues(result)
	if slices.ContainsFunc(planned, func(s projectNativeSetting) bool { return s.value().IsUnknown() }) {
		readErr = r.projectNativeRead(ctx, &read)
	}
	got := projectNativeValues(&read)
	for i, s := range planned {
		switch {
		case !s.value().IsUnknown():
			out[i].copyFrom(s)
		case readErr == nil:
			out[i].copyFrom(got[i])
		default:
			out[i].setNull()
		}
	}
	return readErr
}

// projectNativeCreate applies the configured native settings of a new project and fills result.
// A refusal is returned as a warning naming the settings, never as an error, because an error
// from create taints the new project: the configured settings keep their planned values, which
// Terraform requires of a create, and the next refresh reads the server's, so the next plan shows
// them as an in-place update.
func (r *resourceTFEProject) projectNativeCreate(ctx context.Context, plan modelTFEProject, result *modelTFEProject) diag.Diagnostics {
	var diags diag.Diagnostics
	changed, keys := projectNativeChanges(plan, nil)
	if err := r.config.nativePatch(ctx, "/projects/"+result.ID.ValueString(), "projects", changed); err != nil {
		diags.AddWarning("Project created without its native settings",
			fmt.Sprintf("Stackweaver created project %s but did not apply %s: %s. "+
				"The next plan shows the settings as an in-place update.",
				result.ID.ValueString(), strings.Join(keys, ", "), err))
	}
	if err := r.projectNativeFill(ctx, plan, result); err != nil {
		diags.AddWarning("Project native settings not read",
			fmt.Sprintf("Stackweaver created project %s but its native settings could not be read: %s. The next refresh reads them.",
				result.ID.ValueString(), err))
	}
	return diags
}

// projectNativeUpdate applies the native settings whose configured value changed and fills
// result. On a refusal result keeps the settings' prior values.
func (r *resourceTFEProject) projectNativeUpdate(ctx context.Context, plan, prior modelTFEProject, result *modelTFEProject) error {
	changed, keys := projectNativeChanges(plan, &prior)
	if err := r.config.nativePatch(ctx, "/projects/"+result.ID.ValueString(), "projects", changed); err != nil {
		out := projectNativeValues(result)
		for i, s := range projectNativeValues(&prior) {
			out[i].copyFrom(s)
		}
		return fmt.Errorf("updating the native settings %s of project %s: %w", strings.Join(keys, ", "), result.ID.ValueString(), err)
	}
	return r.projectNativeFill(ctx, plan, result)
}

// projectNativeRead reads the native settings of the project into m. A null run image or binding
// id reads as "", an absent run timeout as 0, and absent image collections as an empty set.
func (r *resourceTFEProject) projectNativeRead(ctx context.Context, m *modelTFEProject) error {
	attrs, err := r.config.nativeRead(ctx, "/projects/"+m.ID.ValueString())
	if err != nil {
		return fmt.Errorf("reading the native settings of project %s: %w", m.ID.ValueString(), err)
	}
	for _, s := range projectNativeValues(m) {
		switch {
		case s.str != nil:
			v, _ := nativeString(attrs, s.wire)
			*s.str = types.StringValue(v)
		case s.num != nil:
			n, _ := nativeInt(attrs, s.wire)
			*s.num = types.Int64Value(n)
		default:
			names, _ := nativeStrings(attrs, s.wire)
			elems := make([]attr.Value, 0, len(names))
			for _, name := range names {
				elems = append(elems, types.StringValue(name))
			}
			*s.set = types.SetValueMust(types.StringType, elems)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
