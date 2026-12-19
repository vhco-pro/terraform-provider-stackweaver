// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads an Ansible inventory by id, so a
// configuration can check whether an inventory_sync schedule may target it before creating one (#82).
var (
	_ datasource.DataSource              = &dataSourceStackweaverAnsibleInventory{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverAnsibleInventory{}
)

// NewAnsibleInventoryDataSource is the factory registered in frameworkDataSources.
func NewAnsibleInventoryDataSource() datasource.DataSource {
	return &dataSourceStackweaverAnsibleInventory{}
}

type dataSourceStackweaverAnsibleInventory struct {
	config ConfiguredClient
}

type modelStackweaverAnsibleInventoryDataSource struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Description     types.String `tfsdk:"description"`
	Type            types.String `tfsdk:"type"`
	ProjectID       types.String `tfsdk:"project_id"`
	SyncSchedulable types.Bool   `tfsdk:"sync_schedulable"`
}

// Metadata implements datasource.DataSource.
func (d *dataSourceStackweaverAnsibleInventory) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_inventory"
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverAnsibleInventory) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an Ansible inventory by id, including whether an inventory_sync schedule may target it.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Description: "ID of the inventory.", Required: true},
			"name":        schema.StringAttribute{Description: "Name of the inventory.", Computed: true},
			"description": schema.StringAttribute{Description: "Description of the inventory.", Computed: true},
			"type":        schema.StringAttribute{Description: "Inventory type: static, dynamic, vcs or constructed.", Computed: true},
			"project_id": schema.StringAttribute{
				Description: "ID of the inventory's project. Null for an inventory without a project, and on a Stackweaver API that does not report it.",
				Computed:    true,
			},
			"sync_schedulable": schema.BoolAttribute{
				Description: "Whether an inventory_sync schedule may target the inventory: a VCS inventory with a connection, repository and path whose file sync has applied once. Null on a Stackweaver API that does not report it.",
				Computed:    true,
			},
		},
	}
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverAnsibleInventory) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected data source Configure type",
			fmt.Sprintf("Expected provider.ConfiguredClient, got %T. This is a bug in the provider, so please report it on GitHub.", req.ProviderData),
		)
		return
	}
	d.config = client
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverAnsibleInventory) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m modelStackweaverAnsibleInventoryDataSource
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_ansible_inventory")
		return
	}
	inv, err := stackweaver.NewAnsibleInventoriesService(d.config.Stackweaver).Read(ctx, m.ID.ValueString())
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			resp.Diagnostics.AddError("Ansible inventory not found", fmt.Sprintf("no Ansible inventory has id %q", m.ID.ValueString()))
			return
		}
		resp.Diagnostics.AddError("Error reading ansible inventory", err.Error())
		return
	}
	m.Name = types.StringValue(inv.Name)
	m.Description = types.StringValue(inv.Description)
	m.Type = types.StringValue(inv.Type)
	m.ProjectID = stringOrNull(inv.ProjectID)
	m.SyncSchedulable = types.BoolPointerValue(inv.SyncSchedulable)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
