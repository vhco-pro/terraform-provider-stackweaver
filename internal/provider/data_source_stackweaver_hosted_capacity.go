// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads an organization's hosted
// capacity as a member of the organization; the API's refusals reach the diagnostic unchanged.
var (
	_ datasource.DataSource              = &dataSourceStackweaverHostedCapacity{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverHostedCapacity{}
)

// NewHostedCapacityDataSource is the factory registered in frameworkDataSources.
func NewHostedCapacityDataSource() datasource.DataSource {
	return &dataSourceStackweaverHostedCapacity{}
}

type dataSourceStackweaverHostedCapacity struct {
	config ConfiguredClient
}

type modelStackweaverHostedCapacity struct {
	Organization      types.String `tfsdk:"organization"`
	ID                types.String `tfsdk:"id"`
	PoolID            types.String `tfsdk:"pool_id"`
	MaxConcurrentJobs types.Int64  `tfsdk:"max_concurrent_jobs"`
	PlacementGroup    types.String `tfsdk:"placement_group"`
	InFlight          types.Int64  `tfsdk:"in_flight"`
	Queued            types.Int64  `tfsdk:"queued"`
	LaunchersOnline   types.Int64  `tfsdk:"launchers_online"`
	QueueReason       types.String `tfsdk:"queue_reason"`
}

// Metadata implements datasource.DataSource.
func (d *dataSourceStackweaverHostedCapacity) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosted_capacity"
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverHostedCapacity) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an organization's hosted capacity: the limit and placement group a platform administrator set, the work in flight and queued, and the hosted launchers online.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Description: "Name of the organization. Defaults to the provider's organization.",
				Optional:    true,
				Computed:    true,
			},
			"id":                  schema.StringAttribute{Description: "The organization's name.", Computed: true},
			"pool_id":             schema.StringAttribute{Description: "ID of the organization's hosted pool.", Computed: true},
			"max_concurrent_jobs": schema.Int64Attribute{Description: "How many jobs the hosted capacity runs at once.", Computed: true},
			"placement_group":     schema.StringAttribute{Description: "The placement group the hosted launchers belong to.", Computed: true},
			"in_flight":           schema.Int64Attribute{Description: "Jobs running now.", Computed: true},
			"queued":              schema.Int64Attribute{Description: "Jobs waiting for capacity.", Computed: true},
			"launchers_online":    schema.Int64Attribute{Description: "Hosted launchers of the placement group online.", Computed: true},
			"queue_reason":        schema.StringAttribute{Description: "Why work is queued, when it is.", Computed: true},
		},
	}
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverHostedCapacity) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected data source configure type",
			fmt.Sprintf("Expected ConfiguredClient, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	d.config = c
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverHostedCapacity) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m modelStackweaverHostedCapacity
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_hosted_capacity")
		return
	}
	org := m.Organization.ValueString()
	if m.Organization.IsNull() || m.Organization.IsUnknown() || org == "" {
		org = d.config.Organization
	}
	if org == "" {
		resp.Diagnostics.AddError("No organization", "set organization on the data source or on the provider")
		return
	}
	hc, err := stackweaver.NewRunnerSettingsService(d.config.Stackweaver).ReadHostedCapacity(ctx, org)
	if err != nil {
		resp.Diagnostics.AddError("Error reading hosted capacity", fmt.Sprintf("organization %q: %s", org, err))
		return
	}
	m.Organization = types.StringValue(org)
	m.ID = types.StringValue(org)
	m.PoolID = types.StringValue(hc.PoolID)
	m.MaxConcurrentJobs = types.Int64Value(hc.MaxConcurrentJobs)
	m.PlacementGroup = types.StringValue(hc.PlacementGroup)
	m.InFlight = types.Int64Value(hc.InFlight)
	m.Queued = types.Int64Value(hc.Queued)
	m.LaunchersOnline = types.Int64Value(hc.LaunchersOnline)
	m.QueueReason = stringOrNull(hc.QueueReason)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
