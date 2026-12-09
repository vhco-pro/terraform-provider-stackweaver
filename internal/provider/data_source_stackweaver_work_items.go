// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Lists the newest work items of an
// organization (GET /organizations/:name/work-items), bounded by limit and filtered by kind
// within that window, since the API has no kind filter.
var (
	_ datasource.DataSource              = &dataSourceStackweaverWorkItems{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverWorkItems{}
)

// workItemsDefaultLimit is the window read when limit is not set.
const workItemsDefaultLimit = 100

// NewWorkItemsDataSource is the factory registered in frameworkDataSources.
func NewWorkItemsDataSource() datasource.DataSource {
	return &dataSourceStackweaverWorkItems{}
}

type dataSourceStackweaverWorkItems struct {
	config ConfiguredClient
}

type modelStackweaverWorkItems struct {
	ID           types.String `tfsdk:"id"`
	Organization types.String `tfsdk:"organization"`
	Kind         types.String `tfsdk:"kind"`
	Limit        types.Int64  `tfsdk:"limit"`
	Items        types.List   `tfsdk:"items"`
}

func (d *dataSourceStackweaverWorkItems) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_work_items"
}

func (d *dataSourceStackweaverWorkItems) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists the newest work items of an organization. It reads at most the newest `limit` work items and filters them by `kind` within that window.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The organization name.",
			},
			"organization": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Name of the organization. Defaults to the provider's default organization.",
			},
			"kind": schema.StringAttribute{
				Optional:    true,
				Description: "Return only work items of this kind, among the newest `limit`.",
			},
			"limit": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Description: fmt.Sprintf("Number of newest work items to read, from 1 to %d. Defaults to %d. The `kind` filter applies within this window.", stackweaver.WorkItemListMaxLimit, workItemsDefaultLimit),
				Validators:  []validator.Int64{int64validator.Between(1, stackweaver.WorkItemListMaxLimit)},
			},
			"items": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The work items, newest first. The list does not carry output; read a work item with stackweaver_work_item for it.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: workItemDataSourceAttributes(),
				},
			},
		},
	}
}

func (d *dataSourceStackweaverWorkItems) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func (d *dataSourceStackweaverWorkItems) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data modelStackweaverWorkItems
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var organization string
	resp.Diagnostics.Append(d.config.dataOrDefaultOrganization(ctx, req.Config, &organization)...)
	if resp.Diagnostics.HasError() {
		return
	}
	limit := int64(workItemsDefaultLimit)
	if !data.Limit.IsNull() && !data.Limit.IsUnknown() {
		limit = data.Limit.ValueInt64()
	}
	if limit < 1 || limit > stackweaver.WorkItemListMaxLimit {
		resp.Diagnostics.AddAttributeError(path.Root("limit"), "Invalid limit",
			fmt.Sprintf("limit must be from 1 to %d, got %d.", stackweaver.WorkItemListMaxLimit, limit))
		return
	}
	svc := platformService(d.config, &resp.Diagnostics)
	if svc == nil {
		return
	}
	items, err := svc.ListWorkItems(ctx, stackweaver.WorkItemListOptions{
		Organization: organization,
		Kind:         data.Kind.ValueString(),
		Limit:        int(limit),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error listing work items", fmt.Sprintf("Listing the work items of organization %s: %v", organization, err))
		return
	}

	elemType := types.ObjectType{AttrTypes: workItemAttrTypes()}
	elems := make([]attr.Value, 0, len(items))
	for _, item := range items {
		values, diags := workItemValues(item)
		resp.Diagnostics.Append(diags...)
		obj, diags := types.ObjectValue(elemType.AttrTypes, values)
		resp.Diagnostics.Append(diags...)
		elems = append(elems, obj)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	list, diags := types.ListValue(elemType, elems)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ID = types.StringValue(organization)
	data.Organization = types.StringValue(organization)
	data.Limit = types.Int64Value(limit)
	data.Items = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
