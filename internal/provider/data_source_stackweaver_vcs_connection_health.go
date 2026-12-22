// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Native data source - no terraform-provider-tfe equivalent. Reads how Stackweaver's calls to the
// VCS provider go for one connection.
var (
	_ datasource.DataSource              = &dataSourceStackweaverVCSConnectionHealth{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverVCSConnectionHealth{}
)

// NewVCSConnectionHealthDataSource is the factory registered in frameworkDataSources.
func NewVCSConnectionHealthDataSource() datasource.DataSource {
	return &dataSourceStackweaverVCSConnectionHealth{}
}

type dataSourceStackweaverVCSConnectionHealth struct {
	config ConfiguredClient
}

type modelStackweaverVCSConnectionHealth struct {
	ID              types.String `tfsdk:"id"`
	VCSConnectionID types.String `tfsdk:"vcs_connection_id"`
	Status          types.String `tfsdk:"status"`
	RateLimit       types.Int64  `tfsdk:"rate_limit"`
	RateRemaining   types.Int64  `tfsdk:"rate_remaining"`
	RateResetAt     types.String `tfsdk:"rate_reset_at"`
	RateObservedAt  types.String `tfsdk:"rate_observed_at"`
	LastSuccessAt   types.String `tfsdk:"last_success_at"`
	LastErrorClass  types.String `tfsdk:"last_error_class"`
	LastErrorStatus types.Int64  `tfsdk:"last_error_status"`
	LastErrorAt     types.String `tfsdk:"last_error_at"`
	LastWebhookAt   types.String `tfsdk:"last_webhook_at"`
	LastPollAt      types.String `tfsdk:"last_poll_at"`
	PollingEnabled  types.Bool   `tfsdk:"polling_enabled"`
	PollTargetCount types.Int64  `tfsdk:"poll_target_count"`
}

func (d *dataSourceStackweaverVCSConnectionHealth) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vcs_connection_health"
}

func (d *dataSourceStackweaverVCSConnectionHealth) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	text := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: description}
	}
	number := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{Computed: true, Description: description}
	}
	resp.Schema = schema.Schema{
		Description: "Reads the health of a VCS connection: how calls to the provider go, the requests left, and when a webhook and a poll last arrived.",
		Attributes: map[string]schema.Attribute{
			"id":                text("The VCS connection's identifier."),
			"vcs_connection_id": schema.StringAttribute{Required: true, Description: "Identifier of the VCS connection."},
			"status":            text("Health of the connection: `healthy`, `degraded`, `exhausted`, `failing` or `unknown`."),
			"rate_limit":        number("Requests the provider allows per window. Null when the provider reports none."),
			"rate_remaining":    number("Requests left in the current window. Null when the provider reports none."),
			"rate_reset_at":     text("When the window resets. Null when not known."),
			"rate_observed_at":  text("When the provider last reported its limit. Null when it has not."),
			"last_success_at":   text("When a call to the provider last succeeded. Null before the first."),
			"last_error_class":  text("Class of the last failed call: `auth`, `rate_limited`, `not_found`, `server` or `network`. Null when none failed."),
			"last_error_status": number("HTTP status of the last failed call. Null when none failed or no answer came."),
			"last_error_at":     text("When a call to the provider last failed. Null when none failed."),
			"last_webhook_at":   text("When a webhook last arrived. Null before the first."),
			"last_poll_at":      text("When a repository of the connection was last polled. Null before the first."),
			"polling_enabled":   schema.BoolAttribute{Computed: true, Description: "Whether the Stackweaver installation polls repositories."},
			"poll_target_count": number("Number of repositories followed through the connection."),
		},
	}
}

func (d *dataSourceStackweaverVCSConnectionHealth) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func (d *dataSourceStackweaverVCSConnectionHealth) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data modelStackweaverVCSConnectionHealth
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := platformService(d.config, &resp.Diagnostics)
	if svc == nil {
		return
	}
	id := data.VCSConnectionID.ValueString()
	health, err := svc.ReadVCSConnectionHealth(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error reading VCS connection health", fmt.Sprintf("Reading the health of VCS connection %s: %v", id, err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &modelStackweaverVCSConnectionHealth{
		ID:              data.VCSConnectionID,
		VCSConnectionID: data.VCSConnectionID,
		Status:          types.StringValue(health.Status),
		RateLimit:       types.Int64PointerValue(health.RateLimit),
		RateRemaining:   types.Int64PointerValue(health.RateRemaining),
		RateResetAt:     types.StringPointerValue(health.RateResetAt),
		RateObservedAt:  types.StringPointerValue(health.RateObservedAt),
		LastSuccessAt:   types.StringPointerValue(health.LastSuccessAt),
		LastErrorClass:  types.StringPointerValue(health.LastErrorClass),
		LastErrorStatus: types.Int64PointerValue(health.LastErrorStatus),
		LastErrorAt:     types.StringPointerValue(health.LastErrorAt),
		LastWebhookAt:   types.StringPointerValue(health.LastWebhookAt),
		LastPollAt:      types.StringPointerValue(health.LastPollAt),
		PollingEnabled:  types.BoolValue(health.PollingEnabled),
		PollTargetCount: types.Int64Value(health.PollTargetCount),
	})...)
}
