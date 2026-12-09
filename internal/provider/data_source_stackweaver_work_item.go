// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads one work item, a sync of the
// platform's control plane (GET /work-items/:id, JSON:API type work-items), with its output.
var (
	_ datasource.DataSource              = &dataSourceStackweaverWorkItem{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverWorkItem{}
)

// NewWorkItemDataSource is the factory registered in frameworkDataSources.
func NewWorkItemDataSource() datasource.DataSource {
	return &dataSourceStackweaverWorkItem{}
}

type dataSourceStackweaverWorkItem struct {
	config ConfiguredClient
}

// workItemDescriptions describes each work item attribute shared by the single read and the list.
var workItemDescriptions = map[string]string{
	"id":                  "The work item's identifier.",
	"kind":                "Kind of sync, such as playbook_snapshot, inventory_file_sync, constructed_rebuild, dynamic_source_sync, configuration_snapshot or module_tag_snapshot.",
	"status":              "Status: pending, running, completed, failed or canceled.",
	"triggered_by":        "What requested the work item.",
	"image":               "Image the work item runs in.",
	"image_level":         "Level the image setting came from.",
	"timeout_seconds":     "Timeout of the work item in seconds.",
	"commit":              "Commit the work item captured, when it reads a repository.",
	"error_message":       "Error message of a failed work item.",
	"queued_at":           "When the work item was queued. Null until set.",
	"started_at":          "When the work item started. Null until set.",
	"finished_at":         "When the work item finished. Null until set.",
	"created_at":          "When the work item was created.",
	"placement":           "Where the work item was placed.",
	"organization_id":     "Identifier of the organization.",
	"agent_pool_id":       "Identifier of the agent pool it runs on. Empty when absent.",
	"playbook_id":         "Identifier of the playbook it syncs. Empty when absent.",
	"inventory_id":        "Identifier of the inventory it syncs. Empty when absent.",
	"inventory_source_id": "Identifier of the inventory source it syncs. Empty when absent.",
	"run_id":              "Identifier of the run it captures configuration for. Empty when absent.",
}

// workItemAttrTypes is the attribute-type map of a work item as the list returns it, without
// output.
func workItemAttrTypes() map[string]attr.Type {
	out := map[string]attr.Type{
		"timeout_seconds": types.Int64Type,
		"placement":       types.ObjectType{AttrTypes: platformPlacementAttrTypes()},
	}
	for name := range workItemDescriptions {
		if _, ok := out[name]; !ok {
			out[name] = types.StringType
		}
	}
	return out
}

// workItemDataSourceAttributes returns the computed data source attributes of a work item, without
// output and with id computed.
func workItemDataSourceAttributes() map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{}
	for name, typ := range workItemAttrTypes() {
		switch typ {
		case types.Int64Type:
			attrs[name] = schema.Int64Attribute{Computed: true, Description: workItemDescriptions[name]}
		case types.StringType:
			attrs[name] = schema.StringAttribute{Computed: true, Description: workItemDescriptions[name]}
		default:
			attrs[name] = schema.SingleNestedAttribute{
				Computed:    true,
				Description: workItemDescriptions[name],
				Attributes:  platformPlacementDataSourceAttributes(),
			}
		}
	}
	return attrs
}

// workItemValues maps a work item to attribute values, without output. A null timestamp stays
// null; an absent relationship is the empty string.
func workItemValues(w *stackweaver.WorkItem) (map[string]attr.Value, diag.Diagnostics) {
	placement, diags := platformPlacementObject(w.Placement)
	return map[string]attr.Value{
		"id":                  types.StringValue(w.ID),
		"kind":                types.StringValue(w.Kind),
		"status":              types.StringValue(w.Status),
		"triggered_by":        types.StringValue(w.TriggeredBy),
		"image":               types.StringValue(w.Image),
		"image_level":         types.StringValue(w.ImageLevel),
		"timeout_seconds":     types.Int64Value(w.TimeoutSeconds),
		"commit":              types.StringValue(w.Commit),
		"error_message":       types.StringValue(w.ErrorMessage),
		"queued_at":           types.StringPointerValue(w.QueuedAt),
		"started_at":          types.StringPointerValue(w.StartedAt),
		"finished_at":         types.StringPointerValue(w.FinishedAt),
		"created_at":          types.StringValue(w.CreatedAt),
		"placement":           placement,
		"organization_id":     types.StringValue(w.OrganizationID),
		"agent_pool_id":       types.StringValue(w.AgentPoolID),
		"playbook_id":         types.StringValue(w.PlaybookID),
		"inventory_id":        types.StringValue(w.InventoryID),
		"inventory_source_id": types.StringValue(w.InventorySourceID),
		"run_id":              types.StringValue(w.RunID),
	}, diags
}

func (d *dataSourceStackweaverWorkItem) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_work_item"
}

func (d *dataSourceStackweaverWorkItem) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := workItemDataSourceAttributes()
	attrs["id"] = schema.StringAttribute{Required: true, Description: "Identifier of the work item."}
	attrs["output"] = schema.StringAttribute{Computed: true, Description: "Output of the work item. Null when it has none."}
	resp.Schema = schema.Schema{
		Description: "Reads one work item, a sync of the platform's control plane such as a playbook snapshot or an inventory sync, with its status, output and placement.",
		Attributes:  attrs,
	}
}

func (d *dataSourceStackweaverWorkItem) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func (d *dataSourceStackweaverWorkItem) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := platformService(d.config, &resp.Diagnostics)
	if svc == nil {
		return
	}
	item, err := svc.ReadWorkItem(ctx, id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading work item", fmt.Sprintf("Reading work item %s: %v", id.ValueString(), err))
		return
	}
	values, diags := workItemValues(item)
	resp.Diagnostics.Append(diags...)
	values["output"] = types.StringPointerValue(item.Output)
	attrTypes := workItemAttrTypes()
	attrTypes["output"] = types.StringType
	obj, diags := types.ObjectValue(attrTypes, values)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, obj)...)
}
