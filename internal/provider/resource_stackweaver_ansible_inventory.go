// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/provider/planmodifiers"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Served by the native
// internal/stackweaver client and registered only under its primary
// "stackweaver_ansible_inventory" name (native resources get NO tfe_ alias).
var (
	_ resource.Resource                   = &resourceStackweaverAnsibleInventory{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverAnsibleInventory{}
	_ resource.ResourceWithImportState    = &resourceStackweaverAnsibleInventory{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverAnsibleInventory{}
	_ resource.ResourceWithUpgradeState   = &resourceStackweaverAnsibleInventory{}
)

// NewAnsibleInventoryResource is the factory registered in frameworkResources.
func NewAnsibleInventoryResource() resource.Resource {
	return &resourceStackweaverAnsibleInventory{}
}

type resourceStackweaverAnsibleInventory struct {
	config ConfiguredClient
}

// modelStackweaverAnsibleInventory maps the resource schema to a struct.
type modelStackweaverAnsibleInventory struct {
	ID                      types.String  `tfsdk:"id"`
	Organization            types.String  `tfsdk:"organization"`
	ProjectID               types.String  `tfsdk:"project_id"`
	Name                    types.String  `tfsdk:"name"`
	Description             types.String  `tfsdk:"description"`
	Type                    types.String  `tfsdk:"type"`
	Variables               types.Dynamic `tfsdk:"variables"`
	Source                  types.String  `tfsdk:"source"`
	VCSConnectionID         types.String  `tfsdk:"vcs_connection_id"`
	VCSRepository           types.String  `tfsdk:"vcs_repository"`
	VCSBranch               types.String  `tfsdk:"vcs_branch"`
	InventoryPath           types.String  `tfsdk:"inventory_path"`
	SourceVars              types.String  `tfsdk:"source_vars"`
	ConstructedLimit        types.String  `tfsdk:"constructed_limit"`
	ConstructedCacheTimeout types.Int64   `tfsdk:"constructed_cache_timeout"`
	InputInventoryIDs       types.List    `tfsdk:"input_inventory_ids"`
	LastSyncAt              types.String  `tfsdk:"last_sync_at"`
	LastSyncStatus          types.String  `tfsdk:"last_sync_status"`
	LastSyncError           types.String  `tfsdk:"last_sync_error"`
	LastSyncHostsDiscovered types.Int64   `tfsdk:"last_sync_hosts_discovered"`
	LastSyncLog             types.String  `tfsdk:"last_sync_log"`
	CreatedAt               types.String  `tfsdk:"created_at"`
	UpdatedAt               types.String  `tfsdk:"updated_at"`
	IdentityBindingID       types.String  `tfsdk:"identity_binding_id"`
	SyncSchedulable         types.Bool    `tfsdk:"sync_schedulable"`
	UpdateOnLaunch          types.Bool    `tfsdk:"update_on_launch"`
	UpdateCacheTimeout      types.Int64   `tfsdk:"update_cache_timeout"`
	RequireRefresh          types.Bool    `tfsdk:"require_refresh"`
	CredentialID            types.String  `tfsdk:"credential_id"`
}

// modelFromInventory overlays the server-derived fields of inv onto base, which
// carries the attributes the backend never echoes (organization name, project id,
// and - for non-constructed inventories - input_inventory_ids), preserving them
// across reads without producing drift. A variables value equal to base's as JSON keeps base's type (D3).
func modelFromInventory(ctx context.Context, inv *stackweaver.AnsibleInventory, base modelStackweaverAnsibleInventory) (modelStackweaverAnsibleInventory, diag.Diagnostics) {
	var diags diag.Diagnostics

	vars, err := ansibleVarsFromJSON(inv.Variables, base.Variables)
	if err != nil {
		diags.AddError("Error reading the inventory's variables", err.Error())
	}

	m := modelStackweaverAnsibleInventory{
		ID:                      types.StringValue(inv.ID),
		Organization:            base.Organization,
		ProjectID:               base.ProjectID,
		Name:                    types.StringValue(inv.Name),
		Description:             types.StringValue(inv.Description),
		Type:                    types.StringValue(inv.Type),
		Variables:               vars,
		Source:                  types.StringValue(inv.Source),
		VCSConnectionID:         types.StringValue(inv.VCSConnectionID),
		VCSRepository:           types.StringValue(inv.VCSRepository),
		VCSBranch:               types.StringValue(inv.VCSBranch),
		InventoryPath:           types.StringValue(inv.InventoryPath),
		SourceVars:              types.StringValue(inv.SourceVars),
		ConstructedLimit:        types.StringValue(inv.ConstructedLimit),
		ConstructedCacheTimeout: types.Int64Value(inv.ConstructedCacheTimeout),
		InputInventoryIDs:       base.InputInventoryIDs,
		LastSyncAt:              types.StringValue(inv.LastSyncAt),
		LastSyncStatus:          types.StringValue(inv.LastSyncStatus),
		LastSyncError:           types.StringValue(inv.LastSyncError),
		LastSyncHostsDiscovered: types.Int64Value(inv.LastSyncHostsDiscovered),
		LastSyncLog:             types.StringValue(inv.LastSyncLog),
		CreatedAt:               types.StringValue(inv.CreatedAt),
		UpdatedAt:               types.StringValue(inv.UpdatedAt),
		SyncSchedulable:         types.BoolPointerValue(inv.SyncSchedulable),
	}

	// The backend reports input-inventories only for constructed inventories
	// (via GET). When present it is authoritative; otherwise base (plan/state)
	// is preserved above.
	if inv.InputInventoryIDs != nil {
		ids, d := types.ListValueFrom(ctx, types.StringType, inv.InputInventoryIDs)
		diags.Append(d...)
		m.InputInventoryIDs = ids
	}

	m.IdentityBindingID = keepIDSpelling(base.IdentityBindingID, levelRefValue(inv.IdentityBindingID))
	m.CredentialID = keepIDSpelling(base.CredentialID, stringOrNull(inv.CredentialID))
	m.ProjectID = inventoryProjectID(inv, base.ProjectID)
	m.UpdateOnLaunch, m.UpdateCacheTimeout = inventoryUpdateOnLaunchState(inv)
	m.RequireRefresh = inventoryRequireRefreshState(inv)

	return m, diags
}

// inventoryProjectID is project_id after a read: the API's project relationship when the response
// carries it, a project or null, keeping prior's spelling of the same id; prior when an older API leaves
// the member out, so a refresh never empties it, or null when prior is unknown (#84).
func inventoryProjectID(inv *stackweaver.AnsibleInventory, prior types.String) types.String {
	if inv.ProjectReported {
		return keepIDSpelling(prior, stringOrNull(inv.ProjectID))
	}
	if prior.IsUnknown() {
		return types.StringNull()
	}
	return prior
}

// inventoryIdentityRule is the API's exact sentence for identity-binding-id
// (backend/internal/api/v2/handlers/ansible/inventories.go), followed by what to do in Terraform,
// which a configuration that breaks it gets at plan time.
const inventoryIdentityRule = "identity-binding-id is set only on an inventory of type vcs; every file sync, of any inventory type, inherits the binding of its project or organization. " +
	"Remove identity_binding_id, or set type = \"vcs\"."

// inventoryIdentityConfigError returns inventoryIdentityRule when the configuration sets
// identity_binding_id on an inventory whose type is not vcs (a null type is the default, static),
// or "" otherwise. Unknown values are not judged at plan time.
func inventoryIdentityConfigError(typ, binding types.String) string {
	if typ.IsUnknown() || binding.IsUnknown() || binding.IsNull() {
		return ""
	}
	if typ.IsNull() || typ.ValueString() != "vcs" {
		return inventoryIdentityRule
	}
	return ""
}

// inventoryIdentityForUpdate is what an update sends for identity_binding_id (D3): the value on a
// vcs inventory, JSON null (clear) when the configuration removed a value the state holds, and
// nothing on any other type, because the API refuses the key there even when it is null.
func inventoryIdentityForUpdate(typ string, plan, state types.String) (*string, bool) {
	if typ != "vcs" {
		return nil, false
	}
	if !plan.IsNull() && !plan.IsUnknown() {
		v := plan.ValueString()
		return &v, false
	}
	if plan.IsNull() && !state.IsNull() && state.ValueString() != "" {
		return nil, true
	}
	return nil, false
}

var _ resource.ResourceWithModifyPlan = &resourceStackweaverAnsibleInventory{}

// knownOrNull is v, or null when v is unknown (a computed type the API fills on create).
func knownOrNull(v types.String) types.String {
	if v.IsUnknown() {
		return types.StringNull()
	}
	return v
}

// inventoryEffectiveType is the type the binding rule judges: the configured type, else the state's
// type on an update (type is Optional and Computed, so an omitted one keeps the stored type), else
// the static default on a create (R-17 F-04).
func inventoryEffectiveType(config, state types.String) types.String {
	if !config.IsNull() {
		return config
	}
	if !state.IsNull() && !state.IsUnknown() {
		return state
	}
	return types.StringValue("static")
}

// ValidateConfig refuses identity_binding_id with an explicit type other than vcs; with the type
// omitted, ModifyPlan judges the effective type.
func (r *resourceStackweaverAnsibleInventory) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var vars types.Dynamic
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("variables"), &vars)...)
	resp.Diagnostics.Append(ansibleVarsValidate("variables", vars)...)
	var typ, binding types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("identity_binding_id"), &binding)...)
	if resp.Diagnostics.HasError() || typ.IsNull() {
		return
	}
	if msg := inventoryIdentityConfigError(typ, binding); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("identity_binding_id"), "Invalid identity_binding_id", msg)
	}
}

// ModifyPlan refuses an empty connection for a VCS inventory that has one and keeps its identity, and
// update on launch and a credential on an inventory whose effective type is not vcs, and
// identity_binding_id when the configuration omits type and the effective type, the stored one on an
// update or static on a create, is not vcs.
func (r *resourceStackweaverAnsibleInventory) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	if !req.State.Raw.IsNull() {
		var plan, state modelStackweaverAnsibleInventory
		resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		// A replacement creates an inventory without the connection.
		if plan.Type.Equal(state.Type) && plan.Organization.Equal(state.Organization) && plan.ProjectID.Equal(state.ProjectID) {
			resp.Diagnostics.Append(inventoryDetachRefused(state.Type, plan.VCSConnectionID, state.VCSConnectionID)...)
		}
		// Another type replaces the inventory, and only a constructed one needs inputs.
		var hadType, plannedType types.String
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("type"), &hadType)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("type"), &plannedType)...)
		var had, inputs types.List
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("input_inventory_ids"), &had)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("input_inventory_ids"), &inputs)...)
		if plannedType.Equal(hadType) && len(had.Elements()) > 0 && !inputs.IsUnknown() && len(inputs.Elements()) == 0 {
			resp.Diagnostics.AddAttributeError(path.Root("input_inventory_ids"), "A constructed inventory needs an input",
				"Stackweaver refuses to remove the last input inventory. Keep at least one, or remove the inventory.")
		}
	}
	var configType, binding types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &configType)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("identity_binding_id"), &binding)...)
	stateType := types.StringNull()
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("type"), &stateType)...)
	}
	resp.Diagnostics.Append(checkInventoryUpdateOnLaunch(ctx, req.Config, inventoryEffectiveType(configType, stateType))...)
	resp.Diagnostics.Append(checkInventoryCredential(ctx, req.Config, inventoryEffectiveType(configType, stateType))...)
	if resp.Diagnostics.HasError() || !configType.IsNull() {
		return
	}
	if msg := inventoryIdentityConfigError(inventoryEffectiveType(configType, stateType), binding); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("identity_binding_id"), "Invalid identity_binding_id", msg)
	}
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverAnsibleInventory) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverAnsibleInventory) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_inventory"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverAnsibleInventory) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// Version 1: variables became a dynamic value (plan/features/ansible-variable-types.md, D5).
		Version:     1,
		Description: "Manages an Ansible inventory: a named collection of hosts and groups, either organization- or project-scoped, of one of four types (static, dynamic, vcs, constructed).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Service-generated identifier for the inventory.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"organization": schema.StringAttribute{
				Description: "Name of the owning organization. Changing this forces a new inventory.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"project_id": schema.StringAttribute{
				Description: "ID of the owning project. Left out, Stackweaver places the inventory in the organization's default project, which this attribute then reads. " +
					"An inventory's project cannot change, so setting a different project forces a new inventory.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"name": schema.StringAttribute{
				Description: "Name of the inventory, unique within the organization.",
				Required:    true,
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the inventory.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"identity_binding_id": schema.StringAttribute{
				Description: "ID of the identity binding the inventory's file syncs run as. Only an inventory of type vcs accepts it; " +
					"leave it unset to inherit the binding of the project or organization, and remove it to return to inheriting.",
				Optional:   true,
				Validators: []validator.String{levelReference{}},
			},
			"type": schema.StringAttribute{
				Description: "Inventory type: \"static\" (default), \"dynamic\", \"vcs\", or \"constructed\". Changing this forces a new inventory.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"sync_schedulable": schema.BoolAttribute{
				Description: "Whether an inventory_sync schedule may target the inventory: a VCS inventory with a connection, repository and path whose file sync has applied once. Null on a Stackweaver API that does not report it.",
				Computed:    true,
			},
			"credential_id":        inventoryCredentialAttribute(),
			"update_on_launch":     inventoryUpdateOnLaunchAttribute(),
			"update_cache_timeout": inventoryUpdateCacheTimeoutAttribute(),
			"require_refresh":      inventoryRequireRefreshAttribute(),
			"variables":            ansibleVarsAttributeWithDefault("Global inventory variables, as an object of variable names to values."),
			"source": schema.StringAttribute{
				Description: "Plugin config / legacy VCS URL (deprecated for VCS inventories).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"vcs_connection_id": schema.StringAttribute{
				Description: "ID of the VCS connection backing a vcs inventory. Left out, the inventory keeps the connection it has. An empty string detaches it, which Stackweaver refuses for a vcs inventory, so the plan fails there.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"vcs_repository": schema.StringAttribute{
				Description: "Full name of the repository (\"owner/repo\") for a vcs inventory.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"vcs_branch": schema.StringAttribute{
				Description: "Branch to pull for a vcs inventory. Left out, the default branch of the repository, read when the resource is created and when vcs_repository changes.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					planmodifiers.KeepStateWhileUnchanged("vcs_repository"),
				},
			},
			"inventory_path": schema.StringAttribute{
				Description: "Path to the inventory file within the repository.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"source_vars": schema.StringAttribute{
				Description: "Constructed inventory: YAML compose/groups/keyed_groups rules.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"constructed_limit": schema.StringAttribute{
				Description: "Constructed inventory: host limit expression.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"constructed_cache_timeout": schema.Int64Attribute{
				Description: "Constructed inventory: rebuild cache TTL in seconds (0 = always rebuild).",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
			},
			"input_inventory_ids": schema.ListAttribute{
				Description: "Constructed inventory: ordered input inventory ids.",
				ElementType: types.StringType,
				Optional:    true,
			},
			"last_sync_at": schema.StringAttribute{
				Description: "Timestamp of the most recent sync.",
				Computed:    true,
			},
			"last_sync_status": schema.StringAttribute{
				Description: "Status of the most recent sync (syncing | successful | failed).",
				Computed:    true,
			},
			"last_sync_error": schema.StringAttribute{
				Description: "Error message from the most recent sync, if any.",
				Computed:    true,
			},
			"last_sync_hosts_discovered": schema.Int64Attribute{
				Description: "Number of hosts discovered during the most recent sync.",
				Computed:    true,
			},
			"last_sync_log": schema.StringAttribute{
				Description: "ansible-inventory stderr/warnings from the most recent sync.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description: "Timestamp the inventory was created.",
				Computed:    true,
			},
			"updated_at": schema.StringAttribute{
				Description: "Timestamp the inventory was last updated.",
				Computed:    true,
			},
		},
	}
}

// service returns the native inventories service, or an error diagnostic when the
// provider was configured without a hostname/token.
func (r *resourceStackweaverAnsibleInventory) service() (*stackweaver.AnsibleInventoriesService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_inventory resources")
	}
	return stackweaver.NewAnsibleInventoriesService(r.config.Stackweaver), nil
}

// sentIfSet is v as a create sends it, or nil for "", which a create leaves out.
func sentIfSet(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// listStrings extracts a types.List into a []string, or nil when null/unknown.
func listStrings(ctx context.Context, l types.List) ([]string, diag.Diagnostics) {
	if l.IsNull() || l.IsUnknown() {
		return nil, nil
	}
	var out []string
	diags := l.ElementsAs(ctx, &out, false)
	return out, diags
}

// Create implements resource.Resource.
func (r *resourceStackweaverAnsibleInventory) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleInventory
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A refusal Terraform could not make at plan, because a value was unknown then, is made
	// here before any request (R-12 F-02). The inventory-type rule comes first: the API refuses the
	// key itself on a non-VCS inventory, "" included, so its sentence is the one to show (R-33 F-01).
	if msg := inventoryIdentityConfigError(inventoryEffectiveType(knownOrNull(plan.Type), types.StringNull()), plan.IdentityBindingID); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("identity_binding_id"), "Invalid identity_binding_id", msg)
		return
	}
	if d := levelReferencesAtApply(map[string]types.String{"identity_binding_id": plan.IdentityBindingID}); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	// A number that became known only now is checked before any request (D4).
	if d := ansibleVarsValidate("variables", plan.Variables); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	vars, err := ansibleVarsToRequest(plan.Variables)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("variables"), "Invalid variables", err.Error())
		return
	}
	inputs, d := listStrings(ctx, plan.InputInventoryIDs)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}

	options := stackweaver.AnsibleInventoryCreateOptions{
		Organization:            plan.Organization.ValueString(),
		ProjectID:               plan.ProjectID.ValueString(),
		Name:                    plan.Name.ValueString(),
		Description:             plan.Description.ValueString(),
		Type:                    plan.Type.ValueString(),
		Source:                  plan.Source.ValueString(),
		Variables:               vars,
		VCSConnectionID:         plan.VCSConnectionID.ValueString(),
		VCSRepository:           plan.VCSRepository.ValueString(),
		VCSBranch:               plan.VCSBranch.ValueString(),
		InventoryPath:           plan.InventoryPath.ValueString(),
		SourceVars:              plan.SourceVars.ValueString(),
		ConstructedLimit:        plan.ConstructedLimit.ValueString(),
		ConstructedCacheTimeout: plan.ConstructedCacheTimeout.ValueInt64(),
		InputInventoryIDs:       inputs,
		UpdateOnLaunch:          changedBoolPtr(plan.UpdateOnLaunch, types.BoolValue(false)),
		UpdateCacheTimeout:      changedInt64Ptr(plan.UpdateCacheTimeout, types.Int64Value(0)),
		RequireRefresh:          changedBoolPtr(plan.RequireRefresh, types.BoolValue(false)),
		CredentialID:            plan.CredentialID.ValueString(),
	}
	if plan.Type.ValueString() == "vcs" {
		options.IdentityBindingID = plan.IdentityBindingID.ValueString()
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible inventory %s", options.Name))
	inventory, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible inventory", err.Error())
		return
	}

	model, d := modelFromInventory(ctx, inventory, plan)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if model.Variables, err = ansibleVarsAfterWrite(plan.Variables, inventory.Variables); err != nil {
		resp.Diagnostics.AddError("Error reading the inventory's variables", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
	resp.Diagnostics.Append(inventorySourceNotStored(inventorySource{
		connection: sentIfSet(options.VCSConnectionID), repository: sentIfSet(options.VCSRepository),
		branch: sentIfSet(options.VCSBranch), path: sentIfSet(options.InventoryPath),
	}, inventory)...)
	resp.Diagnostics.Append(inventoryUpdateOnLaunchIgnored(plan, inventory)...)
	resp.Diagnostics.Append(inventoryRequireRefreshIgnored(plan, inventory)...)
	resp.Diagnostics.Append(inventoryCredentialIgnored(plan, inventory)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverAnsibleInventory) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleInventory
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
	tflog.Debug(ctx, fmt.Sprintf("Read ansible inventory %s", id))
	inventory, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible inventory %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible inventory", err.Error())
		return
	}

	model, d := modelFromInventory(ctx, inventory, state)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverAnsibleInventory) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleInventory
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A refusal Terraform could not make at plan, because a value was unknown then, is made
	// here before any request (R-12 F-02). The inventory-type rule comes first: the API refuses the
	// key itself on a non-VCS inventory, "" included, so its sentence is the one to show (R-33 F-01).
	if msg := inventoryIdentityConfigError(inventoryEffectiveType(knownOrNull(plan.Type), types.StringNull()), plan.IdentityBindingID); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("identity_binding_id"), "Invalid identity_binding_id", msg)
		return
	}
	if d := levelReferencesAtApply(map[string]types.String{"identity_binding_id": plan.IdentityBindingID}); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	// A number that became known only now is checked before any request (D4).
	if d := ansibleVarsValidate("variables", plan.Variables); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}

	var state modelStackweaverAnsibleInventory
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The plan refuses it too, unless the value was unknown then.
	if d := inventoryDetachRefused(state.Type, plan.VCSConnectionID, state.VCSConnectionID); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	vars, err := ansibleVarsToRequest(plan.Variables)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("variables"), "Invalid variables", err.Error())
		return
	}
	inputs, d := listStrings(ctx, plan.InputInventoryIDs)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()
	// Only an attribute whose planned value differs from state is sent, a configured, unchanged one
	// included, so a value another writer stored since the plan stays (#63).
	options := stackweaver.AnsibleInventoryUpdateOptions{
		Name:             changedStringPtr(plan.Name, state.Name),
		Description:      changedStringPtr(plan.Description, state.Description),
		Source:           changedStringPtr(plan.Source, state.Source),
		VCSRepository:    changedStringPtr(plan.VCSRepository, state.VCSRepository),
		VCSBranch:        branchForUpdate(plan.VCSBranch, state.VCSBranch, plan.VCSRepository, state.VCSRepository),
		InventoryPath:    changedStringPtr(plan.InventoryPath, state.InventoryPath),
		SourceVars:       changedStringPtr(plan.SourceVars, state.SourceVars),
		ConstructedLimit: changedStringPtr(plan.ConstructedLimit, state.ConstructedLimit),

		UpdateOnLaunch:     changedBoolPtr(plan.UpdateOnLaunch, state.UpdateOnLaunch),
		UpdateCacheTimeout: changedInt64Ptr(plan.UpdateCacheTimeout, state.UpdateCacheTimeout),
		RequireRefresh:     changedBoolPtr(plan.RequireRefresh, state.RequireRefresh),
	}
	if idChanged(plan.VCSConnectionID, state.VCSConnectionID) {
		v := plan.VCSConnectionID.ValueString()
		options.VCSConnectionID = &v
	}
	if !plan.ConstructedCacheTimeout.IsUnknown() && !plan.ConstructedCacheTimeout.Equal(state.ConstructedCacheTimeout) {
		v := plan.ConstructedCacheTimeout.ValueInt64()
		options.ConstructedCacheTimeout = &v
	}
	if !plan.Variables.IsUnknown() && !plan.Variables.Equal(state.Variables) {
		if vars == nil {
			vars = map[string]any{}
		}
		options.Variables = vars
	}
	if !plan.InputInventoryIDs.IsUnknown() && !plan.InputInventoryIDs.Equal(state.InputInventoryIDs) {
		if inputs == nil {
			inputs = []string{}
		}
		options.InputInventoryIDs = inputs
	}
	if idChanged(plan.IdentityBindingID, state.IdentityBindingID) {
		options.IdentityBindingID, options.ClearIdentityBinding = inventoryIdentityForUpdate(
			state.Type.ValueString(), plan.IdentityBindingID, state.IdentityBindingID)
	}
	if idChanged(plan.CredentialID, state.CredentialID) {
		v := plan.CredentialID.ValueString()
		options.CredentialID = &v
	}

	tflog.Debug(ctx, fmt.Sprintf("Update ansible inventory %s", id))
	inventory, err := svc.Update(ctx, id, options)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible inventory", err.Error())
		return
	}

	model, d := modelFromInventory(ctx, inventory, plan)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if model.Variables, err = ansibleVarsAfterWrite(plan.Variables, inventory.Variables); err != nil {
		resp.Diagnostics.AddError("Error reading the inventory's variables", err.Error())
		return
	}
	// Every attribute the plan knew keeps its planned value, so another writer's change to an unsent
	// one does not fail the apply; the next refresh shows it (#63).
	if d := append(inventoryUpdateOnLaunchIgnored(plan, inventory), inventoryCredentialIgnored(plan, inventory)...); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	if d := inventorySourceNotStored(inventorySource{
		connection: options.VCSConnectionID, repository: options.VCSRepository,
		branch: options.VCSBranch, path: options.InventoryPath,
	}, inventory); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	if d := inventoryRequireRefreshIgnored(plan, inventory); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	keepKnownPlanned(&model, plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverAnsibleInventory) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleInventory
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
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible inventory %s", id))
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible inventory", err.Error())
		return
	}
}

// UpgradeState upgrades schema version 0 state, whose variables are a string map (D5).
func (r *resourceStackweaverAnsibleInventory) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	return map[int64]resource.StateUpgrader{0: ansibleVarsStringMapUpgrader(ansibleVarsPriorSchema(sr.Schema, "variables"), "variables")}
}

// ImportState implements resource.ResourceWithImportState (import by id). The
// organization name comes from the qualified import ID or provider configuration.
// The optional project ID is not returned by the native API.
func (r *resourceStackweaverAnsibleInventory) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAnsibleOrganization(ctx, req, resp, r.config.Organization)
}
