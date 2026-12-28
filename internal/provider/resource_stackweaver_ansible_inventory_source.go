// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Attaches a dynamic
// inventory source to an existing Ansible inventory. Served by the native
// internal/stackweaver client and registered only under its primary
// "stackweaver_ansible_inventory_source" name (no tfe_ alias).
var (
	_ resource.Resource                   = &resourceStackweaverAnsibleInventorySource{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverAnsibleInventorySource{}
	_ resource.ResourceWithImportState    = &resourceStackweaverAnsibleInventorySource{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverAnsibleInventorySource{}
)

// NewAnsibleInventorySourceResource is the factory registered in
// frameworkResources.
func NewAnsibleInventorySourceResource() resource.Resource {
	return &resourceStackweaverAnsibleInventorySource{}
}

type resourceStackweaverAnsibleInventorySource struct {
	config ConfiguredClient
}

// modelStackweaverAnsibleInventorySource maps the resource schema to a struct.
type modelStackweaverAnsibleInventorySource struct {
	ID                      types.String `tfsdk:"id"`
	InventoryID             types.String `tfsdk:"inventory_id"`
	Name                    types.String `tfsdk:"name"`
	Description             types.String `tfsdk:"description"`
	SourceType              types.String `tfsdk:"source_type"`
	CredentialID            types.String `tfsdk:"credential_id"`
	Config                  types.String `tfsdk:"config"`
	UpdateOnLaunch          types.Bool   `tfsdk:"update_on_launch"`
	UpdateCacheTimeout      types.Int64  `tfsdk:"update_cache_timeout"`
	Overwrite               types.Bool   `tfsdk:"overwrite"`
	OverwriteVars           types.Bool   `tfsdk:"overwrite_vars"`
	Verbosity               types.Int64  `tfsdk:"verbosity"`
	GroupByInstanceID       types.Bool   `tfsdk:"group_by_instance_id"`
	GroupByRegion           types.Bool   `tfsdk:"group_by_region"`
	GroupByAvailabilityZone types.Bool   `tfsdk:"group_by_availability_zone"`
	GroupByTag              types.String `tfsdk:"group_by_tag"`
	HostnameVar             types.String `tfsdk:"hostname_var"`
	InstanceFilters         types.String `tfsdk:"instance_filters"`
	Status                  types.String `tfsdk:"status"`
	LastSyncAt              types.String `tfsdk:"last_sync_at"`
	LastSyncError           types.String `tfsdk:"last_sync_error"`
	LastSyncLog             types.String `tfsdk:"last_sync_log"`
	HostsCount              types.Int64  `tfsdk:"hosts_count"`
	Enabled                 types.Bool   `tfsdk:"enabled"`
	SyncTimeout             types.Int64  `tfsdk:"sync_timeout"`
	RunImageID              types.String `tfsdk:"run_image_id"`
	IdentityBindingID       types.String `tfsdk:"identity_binding_id"`
	EnabledVar              types.String `tfsdk:"enabled_var"`
	EnabledValue            types.String `tfsdk:"enabled_value"`
}

// applyServer overlays every server-returned field onto the model. config is
// stored normalized; credential_id maps an absent relationship to null.
func (m *modelStackweaverAnsibleInventorySource) applyServer(s *stackweaver.AnsibleInventorySource) {
	m.ID = types.StringValue(s.ID)
	m.InventoryID = keepIDSpelling(m.InventoryID, types.StringValue(s.InventoryID))
	m.Name = types.StringValue(s.Name)
	m.Description = types.StringValue(s.Description)
	m.SourceType = types.StringValue(s.Type)
	if s.CredentialID != "" {
		m.CredentialID = keepIDSpelling(m.CredentialID, types.StringValue(s.CredentialID))
	} else {
		m.CredentialID = types.StringNull()
	}
	// The same JSON in another spelling stays as configured.
	if m.Config.IsNull() || m.Config.IsUnknown() || !jsonSemanticEqual(m.Config.ValueString(), s.Config) {
		m.Config = types.StringValue(s.Config)
	}
	m.UpdateOnLaunch = types.BoolValue(s.UpdateOnLaunch)
	m.UpdateCacheTimeout = types.Int64Value(s.UpdateCacheTimeout)
	m.Overwrite = types.BoolValue(s.Overwrite)
	m.OverwriteVars = types.BoolValue(s.OverwriteVars)
	m.Verbosity = types.Int64Value(s.Verbosity)
	m.GroupByInstanceID = types.BoolValue(s.GroupByInstanceID)
	m.GroupByRegion = types.BoolValue(s.GroupByRegion)
	m.GroupByAvailabilityZone = types.BoolValue(s.GroupByAvailabilityZone)
	m.GroupByTag = types.StringValue(s.GroupByTag)
	m.HostnameVar = types.StringValue(s.HostnameVar)
	m.InstanceFilters = types.StringValue(s.InstanceFilters)
	m.Status = types.StringValue(s.Status)
	m.LastSyncAt = types.StringValue(s.LastSyncAt)
	m.LastSyncError = types.StringValue(s.LastSyncError)
	m.LastSyncLog = types.StringValue(s.LastSyncLog)
	m.HostsCount = types.Int64Value(s.HostsCount)
	m.Enabled = types.BoolValue(s.Enabled)
	m.SyncTimeout = types.Int64Value(s.SyncTimeout)
	m.RunImageID = keepIDSpelling(m.RunImageID, levelRefValue(s.RunImageID))
	m.IdentityBindingID = keepIDSpelling(m.IdentityBindingID, levelRefValue(s.IdentityBindingID))
	m.EnabledVar = types.StringValue(s.EnabledVar)
	m.EnabledValue = types.StringValue(s.EnabledValue)
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverAnsibleInventorySource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverAnsibleInventorySource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_inventory_source"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverAnsibleInventorySource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Attaches a dynamic inventory source (AWS, Azure, GCP, VMware, or custom) to an existing Ansible inventory. A sync populates the inventory's hosts and groups.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Service-generated identifier for the inventory source.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"inventory_id": schema.StringAttribute{
				Description: "ID of the owning inventory. Changing this forces a new source.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				Description: "Name of the inventory source (1-255 chars).",
				Required:    true,
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the source.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"source_type": schema.StringAttribute{
				Description: "Source type: one of aws, azure, gcp, vmware, custom. Immutable - changing it forces a new source.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"credential_id": schema.StringAttribute{
				Description: "ID of the cloud credential used for discovery. Omit (or set empty) to use workload-identity/OIDC.",
				Optional:    true,
			},
			"config": schema.StringAttribute{
				Description: "Provider-specific configuration as a JSON string (use jsonencode). Defaults to an empty object.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("{}"),
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), jsonNumbersValidator{}},
			},
			"update_on_launch": schema.BoolAttribute{
				Description: "Sync the source before each job run. Defaults to true.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"update_cache_timeout": schema.Int64Attribute{
				Description: "Seconds a prior sync stays fresh for update-on-launch (0 = always sync). Defaults to 0.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
			},
			"overwrite": schema.BoolAttribute{
				Description: "Remove source-owned hosts/groups the provider no longer reports. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"overwrite_vars": schema.BoolAttribute{
				Description: "Replace host vars wholesale on sync (false = merge). Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"verbosity": schema.Int64Attribute{
				Description: "Verbosity 0-4, adds -v..-vvvv to ansible-inventory. Defaults to 0.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
			},
			"group_by_instance_id": schema.BoolAttribute{
				Description:   "Group discovered hosts by instance ID. When omitted, a new source uses the server default and an existing source keeps its value.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"group_by_region": schema.BoolAttribute{
				Description:   "Group discovered hosts by region. When omitted, a new source uses the server default and an existing source keeps its value.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"group_by_availability_zone": schema.BoolAttribute{
				Description:   "Group discovered hosts by availability zone. When omitted, a new source uses the server default and an existing source keeps its value.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"group_by_tag": schema.StringAttribute{
				Description:   "Tag key to group discovered hosts by, such as Environment. Set an empty string to clear it. When omitted, a new source uses the server default and an existing source keeps its value.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"hostname_var": schema.StringAttribute{
				Description: "Address that jobs connect to. An aws, azure or gcp source takes auto, public_ip, private_ip, name or dns_name. Left out, a new source gets what Stackweaver chooses, auto for those types and public_ip for the others, and an existing one keeps what it has.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"instance_filters": schema.StringAttribute{
				Description:   "JSON array of instance filters. Deprecated for aws, azure and gcp sources: Stackweaver refuses nonempty filters on those types. Set the filters in config. When omitted, a new source uses the server default and an existing source keeps its value.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the source is enabled. Disabled sources reject sync. Defaults to true.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"sync_timeout": schema.Int64Attribute{
				Description: "Sync timeout in seconds, from 0 to 86400. 0, the default, inherits the timeout of the project, organization or deployment; removing it returns to 0.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
				Validators:  []validator.Int64{syncTimeoutRange{}},
			},
			"run_image_id": schema.StringAttribute{
				Description: "ID of an Ansible run image of the organization that this source's syncs run in. " +
					"Leave unset to inherit; removing it returns to inheriting.",
				Optional:   true,
				Validators: []validator.String{levelReference{}},
			},
			"identity_binding_id": schema.StringAttribute{
				Description: "ID of the identity binding this source's syncs run as. Leave unset to inherit; removing it returns to inheriting.",
				Optional:    true,
				Validators:  []validator.String{levelReference{}},
			},
			"enabled_var": schema.StringAttribute{
				Description: "Host variable that decides at each sync whether a host is enabled, for example \"state.name\" on AWS. " +
					"A host without the variable is left as it is. Removing it clears it, and hosts keep their enabled state.",
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString(""),
			},
			"enabled_value": schema.StringAttribute{
				Description: "Value of enabled_var that enables a host; any other value disables it. " +
					"Without it, a host is enabled unless its variable is false, zero, empty or null. Needs enabled_var. Removing it clears it.",
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString(""),
			},
			"status": schema.StringAttribute{
				Description: "Sync status: never_synced, syncing, successful, or failed.",
				Computed:    true,
			},
			"last_sync_at": schema.StringAttribute{
				Description: "Timestamp of the most recent sync.",
				Computed:    true,
			},
			"last_sync_error": schema.StringAttribute{
				Description: "Error from the most recent sync, if any.",
				Computed:    true,
			},
			"last_sync_log": schema.StringAttribute{
				Description: "Stderr/warnings captured from the most recent sync.",
				Computed:    true,
			},
			"hosts_count": schema.Int64Attribute{
				Description: "Number of hosts discovered by the most recent sync.",
				Computed:    true,
			},
		},
	}
}

// ValidateConfig implements resource.ResourceWithValidateConfig: a value without a variable is
// refused at plan when both are known.
func (r *resourceStackweaverAnsibleInventorySource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var variable, value types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("enabled_var"), &variable)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("enabled_value"), &value)...)
	if msg := enabledValueError(variable, value); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("enabled_value"), "Invalid enabled_value", msg)
	}
}

// enabledValueError refuses an enabled_value without an enabled_var, or returns "". Stackweaver
// clears the value with the variable, so such a configuration would plan the same change forever.
func enabledValueError(variable, value types.String) string {
	if variable.IsUnknown() || variable.ValueString() != "" || value.ValueString() == "" {
		return ""
	}
	return "enabled_value needs enabled_var, the host variable it is compared with. Set enabled_var or remove enabled_value."
}

// service returns the native inventory-sources service, or an error diagnostic
// when the provider was configured without a hostname/token.
func (r *resourceStackweaverAnsibleInventorySource) service() (*stackweaver.AnsibleInventorySourcesService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_inventory_source resources")
	}
	return stackweaver.NewAnsibleInventorySourcesService(r.config.Stackweaver), nil
}

// boolPtr returns a pointer to the bool value, or nil when the value is
// null/unknown (so an unset field falls through to the server default).
func boolPtr(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

// int64Ptr returns a pointer to the int64 value, or nil when null/unknown.
func int64Ptr(v types.Int64) *int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	i := v.ValueInt64()
	return &i
}

// Create implements resource.Resource.
func (r *resourceStackweaverAnsibleInventorySource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleInventorySource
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
	if msg := syncTimeoutError(plan.SyncTimeout); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("sync_timeout"), "Invalid sync_timeout", msg)
		return
	}
	if d := jsonNumbersCheck(path.Root("config"), plan.Config); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	if msg := enabledValueError(plan.EnabledVar, plan.EnabledValue); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("enabled_value"), "Invalid enabled_value", msg)
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	options := stackweaver.AnsibleInventorySourceCreateOptions{
		InventoryID:             plan.InventoryID.ValueString(),
		Name:                    plan.Name.ValueString(),
		Description:             plan.Description.ValueString(),
		Type:                    plan.SourceType.ValueString(),
		CredentialID:            plan.CredentialID.ValueString(),
		Config:                  plan.Config.ValueString(),
		GroupByTag:              changedStringPtr(plan.GroupByTag, types.StringNull()),
		HostnameVar:             plan.HostnameVar.ValueString(),
		InstanceFilters:         changedStringPtr(plan.InstanceFilters, types.StringNull()),
		UpdateOnLaunch:          boolPtr(plan.UpdateOnLaunch),
		UpdateCacheTimeout:      int64Ptr(plan.UpdateCacheTimeout),
		Overwrite:               boolPtr(plan.Overwrite),
		OverwriteVars:           boolPtr(plan.OverwriteVars),
		Verbosity:               int64Ptr(plan.Verbosity),
		GroupByInstanceID:       boolPtr(plan.GroupByInstanceID),
		GroupByRegion:           boolPtr(plan.GroupByRegion),
		GroupByAvailabilityZone: boolPtr(plan.GroupByAvailabilityZone),
		Enabled:                 boolPtr(plan.Enabled),
		SyncTimeout:             syncTimeoutPtr(plan.SyncTimeout),
		RunImageID:              plan.RunImageID.ValueString(),
		IdentityBindingID:       plan.IdentityBindingID.ValueString(),
		EnabledVar:              plan.EnabledVar.ValueString(),
		EnabledValue:            plan.EnabledValue.ValueString(),
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible inventory source %s", options.Name))
	source, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible inventory source", err.Error())
		return
	}

	plan.applyServer(source)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverAnsibleInventorySource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleInventorySource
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
	tflog.Debug(ctx, fmt.Sprintf("Read ansible inventory source %s", id))
	source, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible inventory source %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible inventory source", err.Error())
		return
	}

	state.applyServer(source)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverAnsibleInventorySource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleInventorySource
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
	if msg := syncTimeoutError(plan.SyncTimeout); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("sync_timeout"), "Invalid sync_timeout", msg)
		return
	}
	if d := jsonNumbersCheck(path.Root("config"), plan.Config); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	if msg := enabledValueError(plan.EnabledVar, plan.EnabledValue); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("enabled_value"), "Invalid enabled_value", msg)
		return
	}

	var state modelStackweaverAnsibleInventorySource
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	// Only a known planned value that differs from state is sent, so a value another writer stored
	// since the plan stays.
	options := stackweaver.AnsibleInventorySourceUpdateOptions{
		Name:                    changedStringPtr(plan.Name, state.Name),
		Description:             changedStringPtr(plan.Description, state.Description),
		Config:                  changedStringPtr(plan.Config, state.Config),
		GroupByTag:              changedStringPtr(plan.GroupByTag, state.GroupByTag),
		HostnameVar:             changedStringPtr(plan.HostnameVar, state.HostnameVar),
		InstanceFilters:         changedStringPtr(plan.InstanceFilters, state.InstanceFilters),
		UpdateOnLaunch:          changedBoolPtr(plan.UpdateOnLaunch, state.UpdateOnLaunch),
		UpdateCacheTimeout:      changedInt64Ptr(plan.UpdateCacheTimeout, state.UpdateCacheTimeout),
		Overwrite:               changedBoolPtr(plan.Overwrite, state.Overwrite),
		OverwriteVars:           changedBoolPtr(plan.OverwriteVars, state.OverwriteVars),
		Verbosity:               changedInt64Ptr(plan.Verbosity, state.Verbosity),
		GroupByInstanceID:       changedBoolPtr(plan.GroupByInstanceID, state.GroupByInstanceID),
		GroupByRegion:           changedBoolPtr(plan.GroupByRegion, state.GroupByRegion),
		GroupByAvailabilityZone: changedBoolPtr(plan.GroupByAvailabilityZone, state.GroupByAvailabilityZone),
		Enabled:                 changedBoolPtr(plan.Enabled, state.Enabled),
		SyncTimeout:             changedIntPtr(plan.SyncTimeout, state.SyncTimeout),
		EnabledVar:              changedStringPtr(plan.EnabledVar, state.EnabledVar),
		EnabledValue:            changedStringPtr(plan.EnabledValue, state.EnabledValue),
	}
	if idChanged(plan.RunImageID, state.RunImageID) {
		options.RunImageID = levelRefForUpdate(plan.RunImageID, state.RunImageID)
	}
	if idChanged(plan.IdentityBindingID, state.IdentityBindingID) {
		options.IdentityBindingID = levelRefForUpdate(plan.IdentityBindingID, state.IdentityBindingID)
	}
	// A null or empty credential_id clears the credential (switch to OIDC).
	if idChanged(plan.CredentialID, state.CredentialID) {
		credential := plan.CredentialID.ValueString()
		options.CredentialID = &credential
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Update ansible inventory source %s", id))
	source, err := svc.Update(ctx, id, options)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible inventory source", err.Error())
		return
	}

	// Every attribute the plan knew keeps its planned value, so another writer's change to an unsent
	// one does not fail the apply; the next refresh shows it.
	planned := plan
	plan.applyServer(source)
	keepKnownPlanned(&plan, planned)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverAnsibleInventorySource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleInventorySource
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
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible inventory source %s", id))
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible inventory source", err.Error())
		return
	}
}

// ImportState implements resource.ResourceWithImportState (import by id).
func (r *resourceStackweaverAnsibleInventorySource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// syncTimeoutPtr is the sync-timeout to send: the planned value, which the schema defaults to 0.
func syncTimeoutPtr(v types.Int64) *int {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	n := int(v.ValueInt64())
	return &n
}

// syncTimeoutError states the API's rule for sync-timeout (CheckRunTimeout in core/settings/timeout.go
// at 70610744d) when a known value is outside 0 to 86400, or returns "".
func syncTimeoutError(v types.Int64) string {
	if v.IsNull() || v.IsUnknown() || (v.ValueInt64() >= 0 && v.ValueInt64() <= 86400) {
		return ""
	}
	return "sync-timeout must be zero (inherit) or a number of seconds up to 86400 (24 hours). Set sync_timeout between 0 and 86400."
}

// syncTimeoutRange refuses a sync_timeout outside 0 to 86400 at plan with the API's sentence; a value
// only known at apply is refused there, before any request (R-13 F-01).
type syncTimeoutRange struct{}

func (syncTimeoutRange) Description(context.Context) string {
	return "must be zero (inherit) or a number of seconds up to 86400 (24 hours)"
}

func (v syncTimeoutRange) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (syncTimeoutRange) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if msg := syncTimeoutError(req.ConfigValue); msg != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid sync_timeout", msg)
	}
}
