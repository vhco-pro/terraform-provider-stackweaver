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
// managed only while the configuration sets it: leaving it out or removing it leaves the server's
// value unchanged and plans nothing. Registered only as stackweaver_admin_organization_settings.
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

func adminOrgSettingsCheckStorageLimit(diags *diag.Diagnostics, sent int64, org *stackweaver.AdminOrganization) {
	at := path.Root("registry_storage_limit")
	switch {
	case org.RegistryStorageLimit == nil:
		diags.AddAttributeError(
			at,
			"Registry storage limit is not available",
			"This Stackweaver server did not return registry_storage_limit on the administrator organization route. Upgrade Stackweaver, or remove the argument.",
		)
	case *org.RegistryStorageLimit != sent:
		diags.AddAttributeError(
			at,
			"Registry storage limit was not stored as sent",
			fmt.Sprintf("Stackweaver was sent %d and answered with %d. Another client may have changed the organization at the same time. Plan again to see what it holds.", sent, *org.RegistryStorageLimit),
		)
	}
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

	var org *stackweaver.AdminOrganization
	var err error
	if !config.RegistryStorageLimit.IsNull() && !plan.RegistryStorageLimit.IsNull() && !plan.RegistryStorageLimit.IsUnknown() {
		limit := plan.RegistryStorageLimit.ValueInt64()
		org, err = svc.UpdateAdminOrganization(ctx, orgName, stackweaver.AdminOrganizationUpdateOptions{
			RegistryStorageLimit: &limit,
		})
		if err != nil {
			adminOrgSettingsAddError(&resp.Diagnostics, "Error updating administrator organization settings", err)
			return
		}
		adminOrgSettingsCheckStorageLimit(&resp.Diagnostics, limit, org)
		if resp.Diagnostics.HasError() {
			return
		}
	} else {
		org, err = svc.ReadAdminOrganization(ctx, orgName)
		if err != nil {
			adminOrgSettingsAddError(&resp.Diagnostics, "Error reading administrator organization settings", err)
			return
		}
	}

	state := modelStackweaverAdminOrganizationSettings{
		ID:                   types.StringValue(orgName),
		Organization:         types.StringValue(orgName),
		RegistryStorageLimit: types.Int64PointerValue(org.RegistryStorageLimit),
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
		var apiErr *stackweaver.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && apiErr.Detail != "" {
			resp.State.RemoveResource(ctx)
			return
		}
		adminOrgSettingsAddError(&resp.Diagnostics, "Error reading administrator organization settings", err)
		return
	}

	state.ID = types.StringValue(orgName)
	state.Organization = types.StringValue(orgName)
	state.RegistryStorageLimit = types.Int64PointerValue(org.RegistryStorageLimit)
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

	if !config.RegistryStorageLimit.IsNull() && !plan.RegistryStorageLimit.IsNull() && !plan.RegistryStorageLimit.IsUnknown() &&
		!plan.RegistryStorageLimit.Equal(state.RegistryStorageLimit) {
		limit := plan.RegistryStorageLimit.ValueInt64()
		org, err := svc.UpdateAdminOrganization(ctx, orgName, stackweaver.AdminOrganizationUpdateOptions{
			RegistryStorageLimit: &limit,
		})
		if err != nil {
			adminOrgSettingsAddError(&resp.Diagnostics, "Error updating administrator organization settings", err)
			return
		}
		adminOrgSettingsCheckStorageLimit(&resp.Diagnostics, limit, org)
		if resp.Diagnostics.HasError() {
			return
		}
		state.RegistryStorageLimit = types.Int64PointerValue(org.RegistryStorageLimit)
	}

	state.ID = types.StringValue(orgName)
	state.Organization = types.StringValue(orgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete removes the resource from Terraform state and leaves the organization's settings intact.
func (r *resourceStackweaverAdminOrganizationSettings) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState imports by organization name.
func (r *resourceStackweaverAdminOrganizationSettings) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), req.ID)...)
}
