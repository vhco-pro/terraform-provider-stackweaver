// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Lists every platform administrator
// (GET /admin/users?filter[admin]=true, every page). Needs the same user token as
// stackweaver_platform_admin, and gives the same missing-token error without one.
var (
	_ datasource.DataSource              = &dataSourceStackweaverPlatformAdmins{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverPlatformAdmins{}
)

// NewPlatformAdminsDataSource is the factory registered in frameworkDataSources.
func NewPlatformAdminsDataSource() datasource.DataSource {
	return &dataSourceStackweaverPlatformAdmins{}
}

type dataSourceStackweaverPlatformAdmins struct {
	config ConfiguredClient
}

type modelStackweaverPlatformAdmins struct {
	ID     types.String `tfsdk:"id"`
	Admins types.List   `tfsdk:"admins"`
}

// platformAdminsElemAttrTypes is the attribute-type map of one admins element.
func platformAdminsElemAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"email":    types.StringType,
		"username": types.StringType,
		"declared": types.BoolType,
	}
}

func (d *dataSourceStackweaverPlatformAdmins) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_platform_admins"
}

func (d *dataSourceStackweaverPlatformAdmins) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists every platform administrator. Needs a user token minted with the platform administrator checkbox.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "Always platform-admins.",
			},
			"admins": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The platform administrators.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"email":    schema.StringAttribute{Computed: true, Description: "Email address of the administrator."},
						"username": schema.StringAttribute{Computed: true, Description: "Username of the administrator."},
						"declared": schema.BoolAttribute{Computed: true, Description: "Whether the deployment declares the administrator, who then cannot be revoked through the API."},
					},
				},
			},
		},
	}
}

func (d *dataSourceStackweaverPlatformAdmins) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func (d *dataSourceStackweaverPlatformAdmins) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	svc := platformService(d.config, &resp.Diagnostics)
	if svc == nil {
		return
	}
	admins, err := svc.ListAdmins(ctx)
	if err != nil {
		if errors.Is(err, stackweaver.ErrPlatformAdminTokenRequired) {
			resp.Diagnostics.AddError("Platform administrator token required", err.Error())
			return
		}
		resp.Diagnostics.AddError("Error listing platform administrators", err.Error())
		return
	}
	elemType := types.ObjectType{AttrTypes: platformAdminsElemAttrTypes()}
	elems := make([]attr.Value, 0, len(admins))
	for _, a := range admins {
		obj, diags := types.ObjectValue(elemType.AttrTypes, map[string]attr.Value{
			"email":    types.StringValue(a.Email),
			"username": types.StringValue(a.Username),
			"declared": types.BoolValue(a.Declared),
		})
		resp.Diagnostics.Append(diags...)
		elems = append(elems, obj)
	}
	list, diags := types.ListValue(elemType, elems)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state := modelStackweaverPlatformAdmins{ID: types.StringValue("platform-admins"), Admins: list}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
