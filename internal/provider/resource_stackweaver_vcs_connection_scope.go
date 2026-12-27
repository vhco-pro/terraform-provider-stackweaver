// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Manages the project scope of a VCS
// connection through PATCH /api/v2/vcs-connections/:id. Destroying it restores organization scope
// and leaves the connection in place.
var (
	_ resource.Resource                = &resourceStackweaverVCSConnectionScope{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverVCSConnectionScope{}
	_ resource.ResourceWithImportState = &resourceStackweaverVCSConnectionScope{}
)

// NewVCSConnectionScopeResource is the factory registered in frameworkResources.
func NewVCSConnectionScopeResource() resource.Resource {
	return &resourceStackweaverVCSConnectionScope{}
}

type resourceStackweaverVCSConnectionScope struct {
	config ConfiguredClient
}

type modelStackweaverVCSConnectionScope struct {
	ID                 types.String `tfsdk:"id"`
	VCSConnectionID    types.String `tfsdk:"vcs_connection_id"`
	OrganizationScoped types.Bool   `tfsdk:"organization_scoped"`
	ProjectIDs         types.Set    `tfsdk:"project_ids"`
}

func (m *modelStackweaverVCSConnectionScope) applyServer(s *stackweaver.VCSConnectionScope) {
	m.ID = types.StringValue(s.ID)
	m.VCSConnectionID = types.StringValue(s.ID)
	m.OrganizationScoped = types.BoolValue(*s.OrganizationScoped)
	m.ProjectIDs = gitCredentialIDSet(s.ProjectIDs, m.ProjectIDs)
}

func checkVCSScopeSupported(s *stackweaver.VCSConnectionScope, id string, diags *diag.Diagnostics) bool {
	if s.OrganizationScoped != nil {
		return true
	}
	diags.AddError(
		"VCS connection project scope not supported",
		fmt.Sprintf("The Stackweaver server did not report organization-scoped for VCS connection %s. Managing VCS connection project scope requires the Stackweaver release after 5.192.0.", id),
	)
	return false
}

func vcsScopeWriteOptions(plan modelStackweaverVCSConnectionScope) stackweaver.VCSConnectionScopeOptions {
	orgScoped := plan.OrganizationScoped.ValueBool()
	ids := setStrings(plan.ProjectIDs)
	if ids == nil {
		ids = []string{}
	}
	return stackweaver.VCSConnectionScopeOptions{
		OrganizationScoped: &orgScoped,
		ProjectIDs:         ids,
	}
}

func vcsScopeEqualIDs(a, b types.Set) bool {
	sa := setStrings(a)
	sb := setStrings(b)
	sort.Strings(sa)
	sort.Strings(sb)
	return slices.Equal(sa, sb)
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverVCSConnectionScope) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *resourceStackweaverVCSConnectionScope) service(diags *diag.Diagnostics) *stackweaver.VCSConnectionScopeService {
	if r.config.Stackweaver == nil {
		diags.AddError("Provider not configured", "The Stackweaver API client is not configured. Set the provider hostname and token.")
		return nil
	}
	return stackweaver.NewVCSConnectionScopeService(r.config.Stackweaver)
}

// Metadata implements resource.Resource.
func (r *resourceStackweaverVCSConnectionScope) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vcs_connection_scope"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverVCSConnectionScope) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the project scope of a VCS connection: whether it is available to the whole organization or only to selected projects. Destroying this resource sets the connection back to organization-scoped and leaves the connection in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The VCS connection's ID.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"vcs_connection_id": schema.StringAttribute{
				Description:   "ID of the VCS connection whose scope this resource manages. Changing it replaces the resource.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{canonicalID()},
			},
			"organization_scoped": schema.BoolAttribute{
				Description: "Whether the connection is available to every project of the organization and to organization-wide resources. Defaults to false, which limits the connection to project_ids.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"project_ids": schema.SetAttribute{
				Description: "IDs of the projects allowed to use the connection while organization_scoped is false. Removing this argument or setting an empty set clears the allowed projects.",
				Optional:    true,
				ElementType: types.StringType,
				Validators:  []validator.Set{setvalidator.ValueStringsAre(canonicalID())},
			},
		},
	}
}

// Create implements resource.Resource.
func (r *resourceStackweaverVCSConnectionScope) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverVCSConnectionScope
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	id := plan.VCSConnectionID.ValueString()
	scope, err := svc.Update(ctx, id, vcsScopeWriteOptions(plan))
	if err != nil {
		resp.Diagnostics.AddError("Error setting VCS connection scope", err.Error())
		return
	}
	if !checkVCSScopeSupported(scope, id, &resp.Diagnostics) {
		return
	}
	plan.applyServer(scope)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverVCSConnectionScope) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverVCSConnectionScope
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	id := state.VCSConnectionID.ValueString()
	if id == "" {
		id = state.ID.ValueString()
	}
	scope, err := svc.Read(ctx, id)
	if errors.Is(err, stackweaver.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading VCS connection scope", err.Error())
		return
	}
	if !checkVCSScopeSupported(scope, id, &resp.Diagnostics) {
		return
	}
	state.applyServer(scope)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverVCSConnectionScope) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state modelStackweaverVCSConnectionScope
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.OrganizationScoped.Equal(state.OrganizationScoped) && vcsScopeEqualIDs(plan.ProjectIDs, state.ProjectIDs) {
		plan.ID = state.ID
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	id := state.VCSConnectionID.ValueString()
	scope, err := svc.Update(ctx, id, vcsScopeWriteOptions(plan))
	if err != nil {
		resp.Diagnostics.AddError("Error updating VCS connection scope", err.Error())
		return
	}
	if !checkVCSScopeSupported(scope, id, &resp.Diagnostics) {
		return
	}
	plan.applyServer(scope)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource. It restores organization scope on the connection and leaves
// the connection itself in place.
func (r *resourceStackweaverVCSConnectionScope) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverVCSConnectionScope
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	yes := true
	id := state.VCSConnectionID.ValueString()
	if id == "" {
		id = state.ID.ValueString()
	}
	if _, err := svc.Update(ctx, id, stackweaver.VCSConnectionScopeOptions{OrganizationScoped: &yes}); err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error resetting VCS connection scope", err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState. The import ID is the VCS connection ID.
func (r *resourceStackweaverVCSConnectionScope) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID == "" {
		resp.Diagnostics.AddError("Invalid import ID", "Expected a VCS connection ID, got an empty string.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vcs_connection_id"), req.ID)...)
}
