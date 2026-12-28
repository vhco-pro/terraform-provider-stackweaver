// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Registered only under
// its primary "stackweaver_ansible_host" name (native resources get NO tfe_
// alias).
var (
	_ resource.Resource                   = &resourceStackweaverAnsibleHost{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverAnsibleHost{}
	_ resource.ResourceWithImportState    = &resourceStackweaverAnsibleHost{}
	_ resource.ResourceWithModifyPlan     = &resourceStackweaverAnsibleHost{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverAnsibleHost{}
	_ resource.ResourceWithUpgradeState   = &resourceStackweaverAnsibleHost{}
)

// NewAnsibleHostResource is the factory registered in frameworkResources.
func NewAnsibleHostResource() resource.Resource {
	return &resourceStackweaverAnsibleHost{}
}

type resourceStackweaverAnsibleHost struct {
	config ConfiguredClient
}

// modelStackweaverAnsibleHost maps the resource schema to a struct.
type modelStackweaverAnsibleHost struct {
	ID          types.String  `tfsdk:"id"`
	InventoryID types.String  `tfsdk:"inventory_id"`
	Name        types.String  `tfsdk:"name"`
	Description types.String  `tfsdk:"description"`
	Hostname    types.String  `tfsdk:"hostname"`
	Port        types.Int64   `tfsdk:"port"`
	Variables   types.Dynamic `tfsdk:"variables"`
	Enabled     types.Bool    `tfsdk:"enabled"`
	SourceID    types.String  `tfsdk:"source_id"`
	CreatedAt   types.String  `tfsdk:"created_at"`
	UpdatedAt   types.String  `tfsdk:"updated_at"`
}

// modelFromHost maps a native host into the resource model. source_id is never
// echoed by the backend (it marks dynamic-source provenance), so it always reads
// back null for a Terraform-managed host. A variables value equal to prior as JSON
// keeps prior's type (D3).
func modelFromHost(_ context.Context, h *stackweaver.AnsibleHost, prior types.Dynamic) (modelStackweaverAnsibleHost, diag.Diagnostics) {
	var diags diag.Diagnostics
	vars, err := ansibleVarsFromJSON(h.Variables, prior)
	if err != nil {
		diags.AddError("Error reading the host's variables", err.Error())
	}
	return modelStackweaverAnsibleHost{
		ID:          types.StringValue(h.ID),
		InventoryID: types.StringValue(h.InventoryID),
		Name:        types.StringValue(h.Name),
		Description: types.StringValue(h.Description),
		Hostname:    types.StringValue(h.Hostname),
		Port:        types.Int64PointerValue(h.Port),
		Variables:   vars,
		Enabled:     types.BoolValue(h.Enabled),
		SourceID:    types.StringNull(),
		CreatedAt:   types.StringValue(h.CreatedAt),
		UpdatedAt:   types.StringValue(h.UpdatedAt),
	}, diags
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverAnsibleHost) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverAnsibleHost) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_host"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverAnsibleHost) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// Version 1: variables became a dynamic value (plan/features/ansible-variable-types.md, D5).
		Version:     1,
		Description: "Manages a single host within a stackweaver_ansible_inventory: a named target with an optional distinct hostname/IP, SSH port, per-host variables, and an enabled flag. On a VCS inventory the API refuses creating a host, renaming it and changing its hostname or variables; a constructed inventory refuses creating one. Hosts of a VCS inventory belong in its repository file, not in Terraform.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Service-generated identifier for the host.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"inventory_id": schema.StringAttribute{
				Description: "ID of the owning inventory. Moving to a VCS or constructed inventory fails at plan. Changing it to another eligible inventory forces a new host, which removes the host's group memberships; another spelling of the same inventory UUID known at plan does not, and state keeps the configured spelling. For an existing host, a value unknown at plan fails at plan, because it would replace the host and drop its group memberships even when it resolves to the same inventory: take it from a value known at plan. A first create may use a value only known during apply.",
				Required:    true,
				// Two spellings of one inventory UUID are the same inventory: only another inventory
				// replaces the host, as for groups (#69).
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIf(
						func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
							resp.RequiresReplace = inventoryChangeReplaces(req.StateValue, req.PlanValue)
						},
						"Moving the host to another inventory replaces it; another spelling of the same inventory UUID does not.",
						"Moving the host to another inventory replaces it; another spelling of the same inventory UUID does not.",
					),
				},
			},
			"name": schema.StringAttribute{
				Description: "Name of the host, unique within the inventory.",
				Required:    true,
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the host.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"hostname": schema.StringAttribute{
				Description: "Actual hostname/IP if different from name.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"port": schema.Int64Attribute{
				Description: "SSH port, 1 to 65535. Left out, the host names no port: the port of the machine credential, of ansible.cfg or Ansible's default applies.",
				Optional:    true,
				Validators:  []validator.Int64{int64validator.Between(1, 65535)},
			},
			"variables": ansibleVarsAttribute("Host-specific variables, as an object of variable names to values."),
			"enabled": schema.BoolAttribute{
				Description: "Whether the host is included at run time. Defaults to true.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"source_id": schema.StringAttribute{
				Description: "Always null: Stackweaver does not return which dynamic inventory source owns the object, so this attribute cannot tell a source-owned object from one managed by hand.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description: "Timestamp the host was created.",
				Computed:    true,
			},
			"updated_at": schema.StringAttribute{
				Description: "Timestamp the host was last updated.",
				Computed:    true,
			},
		},
	}
}

// service returns the native hosts service, or an error diagnostic when the
// provider was configured without a hostname/token.
func (r *resourceStackweaverAnsibleHost) service() (*stackweaver.AnsibleHostsService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_host resources")
	}
	return stackweaver.NewAnsibleHostsService(r.config.Stackweaver), nil
}

// Create implements resource.Resource.
func (r *resourceStackweaverAnsibleHost) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleHost
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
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

	options := stackweaver.AnsibleHostCreateOptions{
		InventoryID: plan.InventoryID.ValueString(),
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueString(),
		Hostname:    plan.Hostname.ValueString(),
		Port:        plan.Port.ValueInt64Pointer(),
		Variables:   vars,
		Enabled:     boolPointer(plan.Enabled),
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible host %s", options.Name))
	host, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible host", err.Error())
		return
	}

	model, d := modelFromHost(ctx, host, plan.Variables)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if model.Variables, err = ansibleVarsAfterWrite(plan.Variables, host.Variables); err != nil {
		resp.Diagnostics.AddError("Error reading the host's variables", err.Error())
		return
	}
	// The API answers canonical ids; a configured spelling of the same UUID stays (#69).
	model.InventoryID = keepIDSpelling(plan.InventoryID, model.InventoryID)
	model.Port = plan.Port
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
	if plan.Port.IsNull() {
		resp.Diagnostics.Append(hostPortStillSet(host)...)
	}
}

// Read implements resource.Resource.
func (r *resourceStackweaverAnsibleHost) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleHost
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
	tflog.Debug(ctx, fmt.Sprintf("Read ansible host %s", id))
	host, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible host %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible host", err.Error())
		return
	}

	model, d := modelFromHost(ctx, host, state.Variables)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	model.InventoryID = keepIDSpelling(state.InventoryID, model.InventoryID)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverAnsibleHost) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleHost
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A number that became known only now is checked before any request (D4).
	if d := ansibleVarsValidate("variables", plan.Variables); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}

	var state modelStackweaverAnsibleHost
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
	options, d := hostUpdateOptions(plan, state)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Debug(ctx, fmt.Sprintf("Update ansible host %s", id))
	host, err := svc.Update(ctx, id, options)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible host", err.Error())
		return
	}

	model, d := modelFromHost(ctx, host, plan.Variables)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, hostStateAfterUpdate(plan, model))...)
	if options.ClearPort {
		resp.Diagnostics.Append(hostPortStillSet(host)...)
	}
}

// hostPortStillSet is an error when a host that was written without a port has one: that Stackweaver
// gives every host port 22, which must not pass for a host without a port.
func hostPortStillSet(host *stackweaver.AnsibleHost) diag.Diagnostics {
	var diags diag.Diagnostics
	if host.Port != nil {
		diags.AddAttributeError(path.Root("port"), "A host without a port is not available",
			fmt.Sprintf("This Stackweaver keeps port %d on a host that names none. Upgrade Stackweaver, or set port.", *host.Port))
	}
	return diags
}

// hostUpdateOptions sends only the attributes whose known planned value differs from the state
// (D9), so an update never overwrites a value another writer, such as a sync, stored since.
func hostUpdateOptions(plan, state modelStackweaverAnsibleHost) (stackweaver.AnsibleHostUpdateOptions, diag.Diagnostics) {
	var opts stackweaver.AnsibleHostUpdateOptions
	var diags diag.Diagnostics
	opts.Name = changedString(plan.Name, state.Name)
	opts.Description = changedString(plan.Description, state.Description)
	opts.Hostname = changedString(plan.Hostname, state.Hostname)
	if !plan.Port.Equal(state.Port) {
		opts.Port, opts.ClearPort = plan.Port.ValueInt64Pointer(), plan.Port.IsNull()
	}
	if !plan.Enabled.IsUnknown() && !plan.Enabled.Equal(state.Enabled) {
		opts.Enabled = boolPointer(plan.Enabled)
	}
	if !plan.Variables.IsUnknown() && !plan.Variables.Equal(state.Variables) {
		vars, err := ansibleVarsToRequest(plan.Variables)
		if err != nil {
			diags.AddAttributeError(path.Root("variables"), "Invalid variables", err.Error())
		}
		if vars == nil {
			vars = map[string]any{}
		}
		opts.Variables = vars
	}
	return opts, diags
}

// hostStateAfterUpdate is the state an update writes (D9): every attribute known in the plan keeps
// its planned value, and the response supplies the computed fields and any planned-unknown
// attribute. Taking the whole response would fail the apply with Terraform's inconsistent-result
// error when another writer changed an unsent attribute between plan and apply; the next refresh
// shows that writer's value instead.
func hostStateAfterUpdate(plan, response modelStackweaverAnsibleHost) modelStackweaverAnsibleHost {
	m := plan
	m.ID, m.CreatedAt, m.UpdatedAt, m.SourceID = response.ID, response.CreatedAt, response.UpdatedAt, response.SourceID
	m.InventoryID = keepIDSpelling(plan.InventoryID, response.InventoryID)
	if plan.Name.IsUnknown() {
		m.Name = response.Name
	}
	if plan.Description.IsUnknown() {
		m.Description = response.Description
	}
	if plan.Hostname.IsUnknown() {
		m.Hostname = response.Hostname
	}
	if plan.Variables.IsUnknown() {
		m.Variables = response.Variables
	}
	if plan.Enabled.IsUnknown() {
		m.Enabled = response.Enabled
	}
	return m
}

// changedString returns the planned value to send when it is known and differs from the state
// ("" for a removed value), or nil.
func changedString(plan, state types.String) *string {
	if plan.IsUnknown() || plan.Equal(state) {
		return nil
	}
	v := plan.ValueString()
	return &v
}

// Delete implements resource.Resource.
func (r *resourceStackweaverAnsibleHost) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleHost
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
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible host %s", id))
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible host", err.Error())
		return
	}
}

// hostUnknownInventoryError refuses an existing host's inventory_id that is unknown at plan. Terraform
// cannot compare it with state, so it would replace the host, and the replacement drops the host's
// group memberships even when the value resolves to the same inventory; a first create, which has no
// state, may use an unknown id (#69, the group rule of groupUnknownInventoryError).
func hostUnknownInventoryError(state, plan types.String) string {
	if state.IsNull() || !plan.IsUnknown() {
		return ""
	}
	return "inventory_id must be known at plan for an existing host: an unknown value would replace the host, " +
		"removing its group memberships, even if it resolves to the same inventory. " +
		"Take the inventory id from a value known at plan (apply its source first, for example with -target); " +
		"to move the host, give the destination's id as a known value."
}

// ModifyPlan checks that a move has a known destination that accepts manual hosts.
func (r *resourceStackweaverAnsibleHost) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var state, plan types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("inventory_id"), &state)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("inventory_id"), &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := hostUnknownInventoryError(state, plan); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("inventory_id"), "Inventory id unknown at plan", msg)
		return
	}
	if inventoryChangeReplaces(state, plan) {
		checkAnsibleMoveDestination(ctx, r.config.Stackweaver, plan, &resp.Diagnostics)
	}
}

// ValidateConfig refuses variables that are not an object, and a known number in them that Stackweaver
// cannot store exactly (D4).
func (r *resourceStackweaverAnsibleHost) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var vars types.Dynamic
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("variables"), &vars)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(ansibleVarsValidate("variables", vars)...)
}

// UpgradeState upgrades schema version 0 state, whose variables are a string map (D5).
func (r *resourceStackweaverAnsibleHost) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	return map[int64]resource.StateUpgrader{0: ansibleVarsStringMapUpgrader(ansibleVarsPriorSchema(sr.Schema, "variables"), "variables")}
}

// ImportState implements resource.ResourceWithImportState (import by id).
func (r *resourceStackweaverAnsibleHost) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// boolPointer returns a *bool for a types.Bool, or nil when null/unknown so the
// server applies its default (enabled = true).
func boolPointer(b types.Bool) *bool {
	if b.IsNull() || b.IsUnknown() {
		return nil
	}
	v := b.ValueBool()
	return &v
}
