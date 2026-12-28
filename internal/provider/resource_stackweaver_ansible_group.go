// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Registered only under
// its primary "stackweaver_ansible_group" name (native resources get NO tfe_
// alias).
var (
	_ resource.Resource                   = &resourceStackweaverAnsibleGroup{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverAnsibleGroup{}
	_ resource.ResourceWithImportState    = &resourceStackweaverAnsibleGroup{}
	_ resource.ResourceWithModifyPlan     = &resourceStackweaverAnsibleGroup{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverAnsibleGroup{}
	_ resource.ResourceWithUpgradeState   = &resourceStackweaverAnsibleGroup{}
)

// NewAnsibleGroupResource is the factory registered in frameworkResources.
func NewAnsibleGroupResource() resource.Resource {
	return &resourceStackweaverAnsibleGroup{}
}

type resourceStackweaverAnsibleGroup struct {
	config ConfiguredClient
}

// modelStackweaverAnsibleGroup maps the resource schema to a struct.
type modelStackweaverAnsibleGroup struct {
	ID          types.String  `tfsdk:"id"`
	InventoryID types.String  `tfsdk:"inventory_id"`
	Name        types.String  `tfsdk:"name"`
	Description types.String  `tfsdk:"description"`
	Variables   types.Dynamic `tfsdk:"variables"`
	ParentID    types.String  `tfsdk:"parent_id"`
	SourceID    types.String  `tfsdk:"source_id"`
	CreatedAt   types.String  `tfsdk:"created_at"`
	UpdatedAt   types.String  `tfsdk:"updated_at"`
}

// modelFromGroup maps a native group into the resource model. source_id is never
// echoed by the backend (dynamic-source provenance), so it always reads back null
// for a Terraform-managed group; parent_id reads back null when the group is
// top-level. A variables value equal to prior as JSON keeps prior's type (D3).
func modelFromGroup(_ context.Context, g *stackweaver.AnsibleGroup, prior types.Dynamic) (modelStackweaverAnsibleGroup, diag.Diagnostics) {
	var diags diag.Diagnostics
	vars, err := ansibleVarsFromJSON(g.Variables, prior)
	if err != nil {
		diags.AddError("Error reading the group's variables", err.Error())
	}
	m := modelStackweaverAnsibleGroup{
		ID:          types.StringValue(g.ID),
		InventoryID: types.StringValue(g.InventoryID),
		Name:        types.StringValue(g.Name),
		Description: types.StringValue(g.Description),
		Variables:   vars,
		ParentID:    types.StringNull(),
		SourceID:    types.StringNull(),
		CreatedAt:   types.StringValue(g.CreatedAt),
		UpdatedAt:   types.StringValue(g.UpdatedAt),
	}
	if g.ParentID != "" {
		m.ParentID = types.StringValue(g.ParentID)
	}
	return m, diags
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverAnsibleGroup) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverAnsibleGroup) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_group"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverAnsibleGroup) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// Version 1: variables became a dynamic value (plan/features/ansible-variable-types.md, D5).
		Version:     1,
		Description: "Manages a group within a stackweaver_ansible_inventory: a named grouping of hosts with group-level variables, optionally nested under a parent group. On a VCS inventory the API refuses creating a group, renaming it and changing its parent_id; a constructed inventory refuses creating one or changing its parent_id. Groups of a VCS inventory belong in its repository file, not in Terraform.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Service-generated identifier for the group.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"inventory_id": schema.StringAttribute{
				Description: "ID of the owning inventory, a UUID: a malformed value fails at plan with Stackweaver's \"Invalid inventory ID\". Moving to a VCS or constructed inventory fails at plan. Changing it to another eligible inventory forces a new group; another spelling of the same inventory UUID known at plan does not, and state keeps the configured spelling. For an existing group, a value unknown at plan fails at plan, because it would replace the group and drop its links even when it resolves to the same inventory: take it from a value known at plan. A first create may use a value only known during apply.",
				Required:    true,
				Validators:  []validator.String{groupInventoryIDSyntax},
				// Two spellings of one inventory UUID are the same inventory: only another inventory
				// replaces the group (R-24 F-02).
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIf(
						func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
							resp.RequiresReplace = inventoryChangeReplaces(req.StateValue, req.PlanValue)
						},
						"Moving the group to another inventory replaces it; another spelling of the same inventory UUID does not.",
						"Moving the group to another inventory replaces it; another spelling of the same inventory UUID does not.",
					),
				},
			},
			"name": schema.StringAttribute{
				Description: "Name of the group, unique within the inventory, 1 to 255 characters (Unicode code points). A known name of another length fails at plan and keeps the group. A name only known during apply is checked before the create or update request, but in a move Terraform's default order has already destroyed the source group by then. Stackweaver refuses an empty name and stores at most 255 characters.",
				Required:    true,
				Validators:  []validator.String{groupNameLength},
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the group.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"variables": ansibleVarsAttribute("Group-specific variables, as an object of variable names to values."),
			"parent_id": schema.StringAttribute{
				Description: "ID of the parent group for nested groups. Changing it moves the group in place; never choose the group itself or one of its descendants: Stackweaver accepts that and the rendered inventory gets a cycle (michielvha/stackweaver#1332). On an in-place update, removing it from an existing group fails at plan, because Stackweaver cannot detach a group from its parent in place, and the group stays under its parent. Changing inventory_id to another inventory replaces the group, so leaving parent_id out then creates a top-level group in the new inventory, when that inventory accepts manual groups (static or dynamic; Stackweaver refuses VCS and constructed inventories), any parent_id names a group of that inventory, and no group there has the same name. The plan checks the destination's inventory type. Check the parent and name before moving: if the API refuses either at apply, Terraform's default order has already deleted the old group. A successful move also deletes the source group, so its host memberships and its children's parent links are gone and the new group has none: record them first and add them again in the destination. \"\" names no group and fails on every create and update, at plan or at apply before any request, top-level groups included. A malformed value fails at plan with Stackweaver's \"Invalid parent group ID\". State keeps the configured spelling of the parent's UUID, and a spelling-only change sends no parent, so it cannot move back a group another writer moved. When a replacement's parent_id resolves to \"\" only at apply, Terraform's default order destroys the old group (its host memberships and its children's parent links with it) before the new one is refused; make parent_id known at plan. With create_before_destroy the failed apply leaves the old group deposed, and the next plan deletes it; check that plan for the deletion.",
				Validators:  []validator.String{groupParentNotEmpty{}, groupParentIDSyntax},
				Optional:    true,
			},
			"source_id": schema.StringAttribute{
				Description: "Always null: Stackweaver does not return which dynamic inventory source owns the object, so this attribute cannot tell a source-owned object from one managed by hand.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description: "Timestamp the group was created.",
				Computed:    true,
			},
			"updated_at": schema.StringAttribute{
				Description: "Timestamp the group was last updated.",
				Computed:    true,
			},
		},
	}
}

// service returns the native groups service, or an error diagnostic when the
// provider was configured without a hostname/token.
func (r *resourceStackweaverAnsibleGroup) service() (*stackweaver.AnsibleGroupsService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_group resources")
	}
	return stackweaver.NewAnsibleGroupsService(r.config.Stackweaver), nil
}

// Create implements resource.Resource.
func (r *resourceStackweaverAnsibleGroup) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleGroup
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A name or parent_id unknown at plan and "" at apply is refused here before any request
	// (R-12 F-02, R-23 F-01).
	if msg := groupNameLength.errorFor(plan.Name); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid name", msg)
		return
	}
	for name, check := range map[string]struct {
		v types.String
		u uuidSyntax
	}{"inventory_id": {plan.InventoryID, groupInventoryIDSyntax}, "parent_id": {plan.ParentID, groupParentIDSyntax}} {
		if msg := check.u.errorFor(check.v); msg != "" {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid id", msg)
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.ParentID.IsNull() && !plan.ParentID.IsUnknown() && plan.ParentID.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("parent_id"), "Empty parent group", groupParentEmptyMessage+groupParentDetachMessage)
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

	options := stackweaver.AnsibleGroupCreateOptions{
		InventoryID: plan.InventoryID.ValueString(),
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueString(),
		Variables:   vars,
		ParentID:    plan.ParentID.ValueString(),
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible group %s", options.Name))
	group, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible group", err.Error())
		return
	}

	model, d := modelFromGroup(ctx, group, plan.Variables)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if model.Variables, err = ansibleVarsAfterWrite(plan.Variables, group.Variables); err != nil {
		resp.Diagnostics.AddError("Error reading the group's variables", err.Error())
		return
	}
	// The API answers canonical ids; a configured spelling of the same UUID stays (R-24 F-02).
	model.InventoryID = keepIDSpelling(plan.InventoryID, model.InventoryID)
	model.ParentID = keepIDSpelling(plan.ParentID, model.ParentID)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverAnsibleGroup) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleGroup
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
	tflog.Debug(ctx, fmt.Sprintf("Read ansible group %s", id))
	group, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible group %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible group", err.Error())
		return
	}

	model, d := modelFromGroup(ctx, group, state.Variables)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	model.InventoryID = keepIDSpelling(state.InventoryID, model.InventoryID)
	model.ParentID = keepIDSpelling(state.ParentID, model.ParentID)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverAnsibleGroup) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleGroup
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A number that became known only now is checked before any request (D4).
	if d := ansibleVarsValidate("variables", plan.Variables); d.HasError() {
		resp.Diagnostics.Append(d...)
		return
	}
	// A parent removal Terraform could not see at plan, because parent_id was unknown then, is
	// refused here before any request (R-12 F-02).
	if msg := groupNameLength.errorFor(plan.Name); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid name", msg)
		return
	}
	var priorParent types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("parent_id"), &priorParent)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := groupParentIDSyntax.errorFor(plan.ParentID); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("parent_id"), "Invalid id", msg)
		return
	}
	// "" names no group on every update, a top-level group's included (R-24 F-06).
	if !plan.ParentID.IsNull() && !plan.ParentID.IsUnknown() && plan.ParentID.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("parent_id"), "Empty parent group", groupParentEmptyMessage+groupParentDetachMessage)
		return
	}
	if msg := groupParentRemovalError(priorParent, plan.ParentID); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("parent_id"), "Cannot remove the parent group", msg)
		return
	}

	var state modelStackweaverAnsibleGroup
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
	options, d := groupUpdateOptions(plan, state)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Debug(ctx, fmt.Sprintf("Update ansible group %s", id))
	group, err := svc.Update(ctx, id, options)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible group", err.Error())
		return
	}

	model, d := modelFromGroup(ctx, group, plan.Variables)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, groupStateAfterUpdate(plan, model))...)
}

// groupParentRemovalError states why removing an existing parent_id cannot apply, or "" when the
// planned parent can: the API has no way to detach a group from its parent in place (its group
// update never clears the parent), so the removal would otherwise apply as a no-op and the parent
// would return on the next refresh (R-7 F-01). Reparenting to another group works in place.
// An explicit "" counts as a removal (R-8 F-05).
func groupParentRemovalError(state, plan types.String) string {
	if state.IsNull() || state.IsUnknown() || state.ValueString() == "" || plan.IsUnknown() ||
		(!plan.IsNull() && plan.ValueString() != "") {
		return ""
	}
	return groupParentDetachMessage
}

// inventoryChangeReplaces reports whether a planned inventory_id replaces a group or host (ForceNew): a known value
// naming a different inventory UUID, or an unknown one; two spellings of one UUID are one inventory
// (R-24 F-02, #69). For an existing group or host ModifyPlan refuses an unknown value before this matters
// (groupUnknownInventoryError, hostUnknownInventoryError, R-26 F-01), so a replacement happens only on a known move. The
// null-parent refusal is for in-place updates only, because a create takes an omitted parent and
// makes a top-level group (R-20 F-02).
func inventoryChangeReplaces(state, plan types.String) bool {
	return plan.IsUnknown() || !keepIDSpelling(state, plan).Equal(state)
}

// groupParentDetachMessage says why a group cannot lose its parent in place and what to do instead.
const groupParentDetachMessage = "Stackweaver cannot detach a group from its parent in place. Keep parent_id, or set it to " +
	"another group of the inventory, not the group itself or one of its descendants, which Stackweaver does not refuse yet " +
	"and which makes a cycle. To make it a top-level group, remove its resource block and apply, which deletes the " +
	"group (its host memberships are removed and its child groups become top-level groups), then add the block back " +
	"without parent_id and apply again."

// groupParentNotEmpty refuses parent_id = "" at plan on every group: "" names no group, so on an
// attached group it would apply as a no-op that leaves the parent, and on a new group it would read
// back null (R-8 F-05).
type groupParentNotEmpty struct{}

const groupParentEmptyMessage = "parent_id must name a group; leave parent_id out for a group without a parent. "

func (groupParentNotEmpty) Description(context.Context) string {
	return groupParentEmptyMessage + groupParentDetachMessage
}

func (v groupParentNotEmpty) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (groupParentNotEmpty) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.ValueString() != "" {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Empty parent group", groupParentEmptyMessage+groupParentDetachMessage)
}

// groupUnknownInventoryError refuses an existing group's inventory_id that is unknown at plan.
// Terraform cannot compare it with state, so it would replace the group, and the replacement drops
// the group's host memberships and child links even when the value resolves to the same inventory;
// a first create, which has no state, may use an unknown id (R-26 F-01).
func groupUnknownInventoryError(state, plan types.String) string {
	if state.IsNull() || !plan.IsUnknown() {
		return ""
	}
	return "inventory_id must be known at plan for an existing group: an unknown value would replace the group, " +
		"removing its host memberships and its child groups' parent links, even if it resolves to the same inventory. " +
		"Take the inventory id from a value known at plan (apply its source first, for example with -target); " +
		"to move the group, give the destination's id as a known value."
}

// ModifyPlan refuses an existing group's inventory_id that is unknown at plan
// (groupUnknownInventoryError) and removing an existing parent_id on an in-place update (groupParentRemovalError).
// For a move, it checks that the destination accepts manual groups.
func (r *resourceStackweaverAnsibleGroup) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var state, plan types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("parent_id"), &state)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("parent_id"), &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var stateInventory, planInventory types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("inventory_id"), &stateInventory)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("inventory_id"), &planInventory)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := groupUnknownInventoryError(stateInventory, planInventory); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("inventory_id"), "Inventory id unknown at plan", msg)
		return
	}
	if inventoryChangeReplaces(stateInventory, planInventory) {
		checkAnsibleMoveDestination(ctx, r.config.Stackweaver, planInventory, &resp.Diagnostics)
		return
	}
	if msg := groupParentRemovalError(state, plan); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("parent_id"), "Cannot remove the parent group", msg)
	}
}

// checkAnsibleMoveDestination reads the destination before Terraform can delete the source object.
func checkAnsibleMoveDestination(ctx context.Context, client *stackweaver.Client, id types.String, diags *diag.Diagnostics) {
	if id.IsNull() {
		return
	}
	inventoryPath := path.Root("inventory_id")
	if client == nil {
		diags.AddAttributeError(inventoryPath, "Provider not configured", "Configure a hostname and token to check the destination inventory.")
		return
	}
	inventory, err := stackweaver.NewAnsibleInventoriesService(client).Read(ctx, id.ValueString())
	if err != nil {
		diags.AddAttributeError(inventoryPath, "Cannot read the destination inventory", err.Error())
		return
	}
	switch inventory.Type {
	case "vcs", "constructed":
		diags.AddAttributeError(inventoryPath, "Cannot move to this inventory",
			fmt.Sprintf("A %s inventory does not accept manually added hosts or groups. Choose a static or dynamic inventory.", inventory.Type))
	}
}

// groupUpdateOptions sends only the attributes whose known planned value differs from the state
// (D9). A removed parent never reaches here: ModifyPlan refuses it, because the API has no way to
// detach a group.
func groupUpdateOptions(plan, state modelStackweaverAnsibleGroup) (stackweaver.AnsibleGroupUpdateOptions, diag.Diagnostics) {
	var opts stackweaver.AnsibleGroupUpdateOptions
	var diags diag.Diagnostics
	opts.Name = changedString(plan.Name, state.Name)
	opts.Description = changedString(plan.Description, state.Description)
	// Two spellings of one parent UUID are the same parent: sending it would move back a group
	// another writer moved after the plan (R-25 F-04).
	if !keepIDSpelling(state.ParentID, plan.ParentID).Equal(state.ParentID) {
		opts.ParentID = changedString(plan.ParentID, state.ParentID)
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

// groupStateAfterUpdate keeps every known planned value and takes the computed fields and any
// planned-unknown attribute from the response, as hostStateAfterUpdate does.
func groupStateAfterUpdate(plan, response modelStackweaverAnsibleGroup) modelStackweaverAnsibleGroup {
	m := plan
	m.ID, m.CreatedAt, m.UpdatedAt, m.SourceID = response.ID, response.CreatedAt, response.UpdatedAt, response.SourceID
	m.InventoryID = keepIDSpelling(plan.InventoryID, response.InventoryID)
	if plan.Name.IsUnknown() {
		m.Name = response.Name
	}
	if plan.Description.IsUnknown() {
		m.Description = response.Description
	}
	if plan.ParentID.IsUnknown() {
		m.ParentID = response.ParentID
	}
	if plan.Variables.IsUnknown() {
		m.Variables = response.Variables
	}
	return m
}

// Delete implements resource.Resource.
func (r *resourceStackweaverAnsibleGroup) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleGroup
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
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible group %s", id))
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible group", err.Error())
		return
	}
}

// ValidateConfig refuses variables that are not an object, and a known number in them that Stackweaver
// cannot store exactly (D4).
func (r *resourceStackweaverAnsibleGroup) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var vars types.Dynamic
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("variables"), &vars)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(ansibleVarsValidate("variables", vars)...)
}

// UpgradeState upgrades schema version 0 state, whose variables are a string map (D5).
func (r *resourceStackweaverAnsibleGroup) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)
	return map[int64]resource.StateUpgrader{0: ansibleVarsStringMapUpgrader(ansibleVarsPriorSchema(sr.Schema, "variables"), "variables")}
}

// ImportState implements resource.ResourceWithImportState (import by id).
func (r *resourceStackweaverAnsibleGroup) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
