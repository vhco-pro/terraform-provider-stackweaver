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
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads where a run's latest attempt
// was placed (GET /runs/:id/placement, JSON:API type placements).
var (
	_ datasource.DataSource              = &dataSourceStackweaverRunPlacement{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverRunPlacement{}
)

// NewRunPlacementDataSource is the factory registered in frameworkDataSources.
func NewRunPlacementDataSource() datasource.DataSource {
	return &dataSourceStackweaverRunPlacement{}
}

type dataSourceStackweaverRunPlacement struct {
	config ConfiguredClient
}

type modelStackweaverRunPlacement struct {
	ID                types.String `tfsdk:"id"`
	RunID             types.String `tfsdk:"run_id"`
	Attempt           types.Int64  `tfsdk:"attempt"`
	Driver            types.String `tfsdk:"driver"`
	PlacementID       types.String `tfsdk:"placement_id"`
	Image             types.String `tfsdk:"image"`
	ImageDigest       types.String `tfsdk:"image_digest"`
	ImageLevel        types.String `tfsdk:"image_level"`
	IdentityBindingID types.String `tfsdk:"identity_binding_id"`
	Node              types.String `tfsdk:"node"`
	QueueReason       types.String `tfsdk:"queue_reason"`
	QueueCap          types.Int64  `tfsdk:"queue_cap"`
	QueueInFlight     types.Int64  `tfsdk:"queue_in_flight"`
	QueuePosition     types.Int64  `tfsdk:"queue_position"`
	ProviderLock      types.Object `tfsdk:"provider_lock"`
}

// platformPlacementDescriptions describes each member of the placement record, wherever it
// appears.
var platformPlacementDescriptions = map[string]string{
	"attempt":             "Attempt number of the placement.",
	"driver":              "Driver that placed the work: in-process, container or Kubernetes.",
	"placement_id":        "Identifier the driver gave the placed executor.",
	"image":               "Image the work ran in.",
	"image_digest":        "Digest of the image the work ran in.",
	"image_level":         "Level the image setting came from.",
	"identity_binding_id": "Identity binding the work ran with. Null when none applies.",
	"node":                "Node the work ran on.",
	"queue_reason":        "Why waiting work on a hosted pool has not started, empty otherwise.",
	"queue_cap":           "The hosted pool's concurrency cap, 0 for unlimited. Null off a hosted pool.",
	"queue_in_flight":     "Work in flight on the hosted pool. Null off a hosted pool.",
	"queue_position":      "Place in the hosted pool's queue, 1 for the next to start. Null off a hosted pool or when not waiting.",
}

// platformPlacementAttrTypes is the attribute-type map of the placement object.
func platformPlacementAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"attempt":             types.Int64Type,
		"driver":              types.StringType,
		"placement_id":        types.StringType,
		"image":               types.StringType,
		"image_digest":        types.StringType,
		"image_level":         types.StringType,
		"identity_binding_id": types.StringType,
		"node":                types.StringType,
		"queue_reason":        types.StringType,
		"queue_cap":           types.Int64Type,
		"queue_in_flight":     types.Int64Type,
		"queue_position":      types.Int64Type,
	}
}

// platformPlacementDataSourceAttributes returns the computed data source attributes of the
// placement record.
func platformPlacementDataSourceAttributes() map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{}
	for name, typ := range platformPlacementAttrTypes() {
		if typ == types.Int64Type {
			attrs[name] = schema.Int64Attribute{Computed: true, Description: platformPlacementDescriptions[name]}
		} else {
			attrs[name] = schema.StringAttribute{Computed: true, Description: platformPlacementDescriptions[name]}
		}
	}
	return attrs
}

// platformPlacementValues maps a placement record to attribute values, keeping a null pointer
// null: a null queue_cap never reads as 0, which means unlimited.
func platformPlacementValues(p stackweaver.PlacementRecord) map[string]attr.Value {
	return map[string]attr.Value{
		"attempt":             types.Int64Value(p.Attempt),
		"driver":              types.StringValue(p.Driver),
		"placement_id":        types.StringValue(p.PlacementID),
		"image":               types.StringValue(p.Image),
		"image_digest":        types.StringValue(p.ImageDigest),
		"image_level":         types.StringValue(p.ImageLevel),
		"identity_binding_id": types.StringPointerValue(p.IdentityBindingID),
		"node":                types.StringValue(p.Node),
		"queue_reason":        types.StringValue(p.QueueReason),
		"queue_cap":           types.Int64PointerValue(p.QueueCap),
		"queue_in_flight":     types.Int64PointerValue(p.QueueInFlight),
		"queue_position":      types.Int64PointerValue(p.QueuePosition),
	}
}

// platformPlacementObject maps a placement record to the placement object.
func platformPlacementObject(p stackweaver.PlacementRecord) (types.Object, diag.Diagnostics) {
	return types.ObjectValue(platformPlacementAttrTypes(), platformPlacementValues(p))
}

// platformConfigure is the Configure of every platform discovery data source.
func platformConfigure(req datasource.ConfigureRequest, resp *datasource.ConfigureResponse, target *ConfiguredClient) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected provider.ConfiguredClient, got %T. This is a bug in the provider, so please report it on GitHub.", req.ProviderData),
		)
		return
	}
	*target = client
}

// platformService returns the platform service of config, or adds an error when the provider has
// no Stackweaver connection.
func platformService(config ConfiguredClient, diags *diag.Diagnostics) *stackweaver.PlatformService {
	if config.Stackweaver == nil {
		diags.AddError("Provider not configured", "The Stackweaver API client is not configured. Set the provider hostname and token.")
		return nil
	}
	return stackweaver.NewPlatformService(config.Stackweaver)
}

func (d *dataSourceStackweaverRunPlacement) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_run_placement"
}

func (d *dataSourceStackweaverRunPlacement) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := platformPlacementDataSourceAttributes()
	attrs["id"] = schema.StringAttribute{Computed: true, Description: "The run's identifier."}
	attrs["provider_lock"] = runProviderLockSchema()
	attrs["run_id"] = schema.StringAttribute{Required: true, Description: "Identifier of the run."}
	resp.Schema = schema.Schema{
		Description: "Reads where a run's latest attempt was placed: the driver, image and node, and the hosted pool's queue state while it waits. It also reads which providers the run used and whether the committed lock file covers them.",
		Attributes:  attrs,
	}
}

func (d *dataSourceStackweaverRunPlacement) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func (d *dataSourceStackweaverRunPlacement) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data modelStackweaverRunPlacement
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := platformService(d.config, &resp.Diagnostics)
	if svc == nil {
		return
	}
	runID := data.RunID.ValueString()
	p, err := svc.ReadRunPlacement(ctx, runID)
	if err != nil {
		resp.Diagnostics.AddError("Error reading run placement", fmt.Sprintf("Reading the placement of run %s: %v", runID, err))
		return
	}
	lock, err := svc.ReadRunProviderLock(ctx, runID)
	if err != nil {
		resp.Diagnostics.AddError("Error reading the run's provider lock", fmt.Sprintf("Reading the provider lock record of run %s: %v", runID, err))
		return
	}
	providerLock, diags := runProviderLockObject(lock)
	resp.Diagnostics.Append(diags...)
	state := modelStackweaverRunPlacement{
		ProviderLock:      providerLock,
		ID:                types.StringValue(runID),
		RunID:             types.StringValue(runID),
		Attempt:           types.Int64Value(p.Attempt),
		Driver:            types.StringValue(p.Driver),
		PlacementID:       types.StringValue(p.PlacementID),
		Image:             types.StringValue(p.Image),
		ImageDigest:       types.StringValue(p.ImageDigest),
		ImageLevel:        types.StringValue(p.ImageLevel),
		IdentityBindingID: types.StringPointerValue(p.IdentityBindingID),
		Node:              types.StringValue(p.Node),
		QueueReason:       types.StringValue(p.QueueReason),
		QueueCap:          types.Int64PointerValue(p.QueueCap),
		QueueInFlight:     types.Int64PointerValue(p.QueueInFlight),
		QueuePosition:     types.Int64PointerValue(p.QueuePosition),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
