// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Manages organization settings that only
// a platform administrator may override without being a member of the organization. Each setting is
// managed only while the configuration sets it. Removing registry_storage_limit leaves the server's
// value unchanged and plans nothing; removing storage_quota, or destroying the resource while it
// sets one, returns the organization to the deployment's default quota. Registered only as stackweaver_admin_organization_settings.
var (
	_ resource.Resource                = &resourceStackweaverAdminOrganizationSettings{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverAdminOrganizationSettings{}
	_ resource.ResourceWithImportState = &resourceStackweaverAdminOrganizationSettings{}
)

// NewAdminOrganizationSettingsResource is the factory registered in frameworkResources.
func NewAdminOrganizationSettingsResource() resource.Resource {
	return &resourceStackweaverAdminOrganizationSettings{}
}

type resourceStackweaverAdminOrganizationSettings struct {
	config ConfiguredClient
}

type modelStackweaverAdminOrganizationSettings struct {
	ID                   types.String `tfsdk:"id"`
	Organization         types.String `tfsdk:"organization"`
	RegistryStorageLimit types.Int64  `tfsdk:"registry_storage_limit"`
	StorageQuota         types.Int64  `tfsdk:"storage_quota"`
}

func (r *resourceStackweaverAdminOrganizationSettings) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *resourceStackweaverAdminOrganizationSettings) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_admin_organization_settings"
}

func (r *resourceStackweaverAdminOrganizationSettings) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages administrator-level settings of an organization without requiring membership in it. Needs a user token minted with the platform administrator checkbox. Each setting is managed only while the configuration sets it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The name of the organization.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"organization": schema.StringAttribute{
				Description:   "Name of the organization. Changing it replaces the resource.",
				Required:      true,
				Validators:    []validator.String{trimmedValue()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"registry_storage_limit": schema.Int64Attribute{
				Description:   "Registry storage limit of the organization in bytes. Zero uses the installation's default. Only a platform administrator can set a limit above the default. Leaving it out keeps the organization's current limit.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{int64validator.AtLeast(0)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"storage_quota": schema.Int64Attribute{
				Description: "Storage quota of the organization in bytes. Zero means no quota for the organization. Leaving it out leaves the organization's quota as it is and keeps the attribute null. Removing it, or destroying the resource while it is set, returns the organization to the installation's default quota.",
				Optional:    true,
				Validators:  []validator.Int64{int64validator.AtLeast(0)},
			},
		},
	}
}

func (r *resourceStackweaverAdminOrganizationSettings) service(diags *diag.Diagnostics) *stackweaver.PlatformService {
	if r.config.Stackweaver == nil {
		diags.AddError("Provider not configured", "The provider must be configured with a hostname and token to manage stackweaver_admin_organization_settings.")
		return nil
	}
	return stackweaver.NewPlatformService(r.config.Stackweaver)
}

func adminOrgSettingsAddError(diags *diag.Diagnostics, summary string, err error) {
	if errors.Is(err, stackweaver.ErrPlatformAdminTokenRequired) {
		diags.AddError(
			"Platform administrator token required",
			"Managing an organization's administrator settings needs a user token minted with the platform administrator checkbox; "+
				"the API refused the configured token as it refuses an organization token, a user token without the platform:admin scope "+
				"and a user who is not a platform administrator.",
		)
		return
	}
	diags.AddError(summary, err.Error())
}

// adminOrgSettingsGone reports whether err says that the organization does not exist. A 404 without
// a detail is a refusal of the token instead.
func adminOrgSettingsGone(err error) bool {
	var apiErr *stackweaver.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && apiErr.Detail != ""
}

// adminOrgSettingsCheckStored reports a setting the server did not store as sent. A nil sent was
// not part of the request.
func adminOrgSettingsCheckStored(diags *diag.Diagnostics, attribute, name string, sent, stored *int64) {
	at := path.Root(attribute)
	switch {
	case sent == nil:
	case stored == nil:
		diags.AddAttributeError(
			at,
			name+" is not available",
			fmt.Sprintf("This Stackweaver server did not return %s on the administrator organization route. Upgrade Stackweaver, or remove the argument.", attribute),
		)
	case *stored != *sent:
		diags.AddAttributeError(
			at,
			name+" was not stored as sent",
			fmt.Sprintf("Stackweaver was sent %d and answered with %d. Another client may have changed the organization at the same time. Plan again to see what it holds.", *sent, *stored),
		)
	}
}

// adminOrgSettingsCheckReset reports a quota the server still holds after a reset.
func adminOrgSettingsCheckReset(diags *diag.Diagnostics, org *stackweaver.AdminOrganization) {
	if org.StorageQuota == nil {
		return
	}
	diags.AddAttributeError(
		path.Root("storage_quota"),
		"Storage quota was not reset",
		fmt.Sprintf("Stackweaver was asked to return the organization to the installation's default quota and answered with %d. Another client may have changed the organization at the same time. Plan again to see what it holds.", *org.StorageQuota),
	)
}

// update sends opts in one request and checks that the server stored them.
func (r *resourceStackweaverAdminOrganizationSettings) update(ctx context.Context, svc *stackweaver.PlatformService, orgName string, opts stackweaver.AdminOrganizationUpdateOptions, diags *diag.Diagnostics) *stackweaver.AdminOrganization {
	org, err := svc.UpdateAdminOrganization(ctx, orgName, opts)
	if err != nil {
		adminOrgSettingsAddError(diags, "Error updating administrator organization settings", err)
		return nil
	}
	adminOrgSettingsCheckStored(diags, "registry_storage_limit", "Registry storage limit", opts.RegistryStorageLimit, org.RegistryStorageLimit)
	adminOrgSettingsCheckStored(diags, "storage_quota", "Storage quota", opts.StorageQuota, org.StorageQuota)
	if opts.ResetStorageQuota {
		adminOrgSettingsCheckReset(diags, org)
	}
	return org
}

func (r *resourceStackweaverAdminOrganizationSettings) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config, plan modelStackweaverAdminOrganizationSettings
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	orgName := plan.Organization.ValueString()

	opts := stackweaver.AdminOrganizationUpdateOptions{StorageQuota: plan.StorageQuota.ValueInt64Pointer()}
	if !config.RegistryStorageLimit.IsNull() {
		opts.RegistryStorageLimit = plan.RegistryStorageLimit.ValueInt64Pointer()
	}
	var org *stackweaver.AdminOrganization
	if opts.RegistryStorageLimit != nil || opts.StorageQuota != nil {
		org = r.update(ctx, svc, orgName, opts, &resp.Diagnostics)
	} else {
		var err error
		if org, err = svc.ReadAdminOrganization(ctx, orgName); err != nil {
			adminOrgSettingsAddError(&resp.Diagnostics, "Error reading administrator organization settings", err)
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	state := modelStackweaverAdminOrganizationSettings{
		ID:                   types.StringValue(orgName),
		Organization:         types.StringValue(orgName),
		RegistryStorageLimit: types.Int64PointerValue(org.RegistryStorageLimit),
		StorageQuota:         plan.StorageQuota,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *resourceStackweaverAdminOrganizationSettings) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAdminOrganizationSettings
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	orgName := state.Organization.ValueString()
	if orgName == "" {
		orgName = state.ID.ValueString()
	}

	org, err := svc.ReadAdminOrganization(ctx, orgName)
	if err != nil {
		if adminOrgSettingsGone(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		adminOrgSettingsAddError(&resp.Diagnostics, "Error reading administrator organization settings", err)
		return
	}

	state.ID = types.StringValue(orgName)
	state.Organization = types.StringValue(orgName)
	state.RegistryStorageLimit = types.Int64PointerValue(org.RegistryStorageLimit)
	// A quota this resource does not manage stays null, so that destroy leaves it alone.
	if !state.StorageQuota.IsNull() {
		state.StorageQuota = types.Int64PointerValue(org.StorageQuota)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *resourceStackweaverAdminOrganizationSettings) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var config, plan, state modelStackweaverAdminOrganizationSettings
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	orgName := plan.Organization.ValueString()

	var opts stackweaver.AdminOrganizationUpdateOptions
	if !config.RegistryStorageLimit.IsNull() && !plan.RegistryStorageLimit.Equal(state.RegistryStorageLimit) {
		opts.RegistryStorageLimit = plan.RegistryStorageLimit.ValueInt64Pointer()
	}
	if !plan.StorageQuota.Equal(state.StorageQuota) {
		opts.StorageQuota = plan.StorageQuota.ValueInt64Pointer()
		opts.ResetStorageQuota = plan.StorageQuota.IsNull()
	}
	if opts != (stackweaver.AdminOrganizationUpdateOptions{}) {
		org := r.update(ctx, svc, orgName, opts, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if opts.RegistryStorageLimit != nil {
			state.RegistryStorageLimit = types.Int64PointerValue(org.RegistryStorageLimit)
		}
		state.StorageQuota = plan.StorageQuota
	}

	state.ID = types.StringValue(orgName)
	state.Organization = types.StringValue(orgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete returns a managed storage quota to the deployment's default and leaves the organization's
// other settings as they are.
func (r *resourceStackweaverAdminOrganizationSettings) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAdminOrganizationSettings
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || state.StorageQuota.IsNull() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	org, err := svc.UpdateAdminOrganization(ctx, state.Organization.ValueString(), stackweaver.AdminOrganizationUpdateOptions{ResetStorageQuota: true})
	switch {
	case err == nil:
		adminOrgSettingsCheckReset(&resp.Diagnostics, org)
	case !adminOrgSettingsGone(err):
		adminOrgSettingsAddError(&resp.Diagnostics, "Error resetting the organization's storage quota", err)
	}
}

// ImportState imports by organization name.
func (r *resourceStackweaverAdminOrganizationSettings) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), req.ID)...)
}
