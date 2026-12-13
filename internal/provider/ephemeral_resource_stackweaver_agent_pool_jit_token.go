// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native ephemeral resource - no terraform-provider-tfe equivalent. Each open mints a
// just-in-time launcher registration token, which registers one launcher once; nothing is stored
// in state.
var (
	_ ephemeral.EphemeralResource              = &ephemeralStackweaverAgentPoolJITToken{}
	_ ephemeral.EphemeralResourceWithConfigure = &ephemeralStackweaverAgentPoolJITToken{}
)

// NewAgentPoolJITTokenEphemeralResource is the factory registered in EphemeralResources.
func NewAgentPoolJITTokenEphemeralResource() ephemeral.EphemeralResource {
	return &ephemeralStackweaverAgentPoolJITToken{}
}

type ephemeralStackweaverAgentPoolJITToken struct {
	config ConfiguredClient
}

type modelStackweaverAgentPoolJITToken struct {
	AgentPoolID types.String `tfsdk:"agent_pool_id"`
	ExpiresIn   types.Int64  `tfsdk:"expires_in"`
	Token       types.String `tfsdk:"token"`
	ExpiresAt   types.String `tfsdk:"expires_at"`
}

// Metadata implements ephemeral.EphemeralResource.
func (e *ephemeralStackweaverAgentPoolJITToken) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_agent_pool_jit_token"
}

// Schema implements ephemeral.EphemeralResource.
func (e *ephemeralStackweaverAgentPoolJITToken) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Mints a just-in-time launcher registration token for an agent pool. The token registers one launcher once and is never stored in state.",
		Attributes: map[string]schema.Attribute{
			"agent_pool_id": schema.StringAttribute{
				Description: "ID of the agent pool the launcher registers with.",
				Required:    true,
			},
			"expires_in": schema.Int64Attribute{
				Description: "Lifetime of the token in seconds, from 1 to 3600. Stackweaver's default applies when omitted.",
				Optional:    true,
				Validators:  []validator.Int64{int64validator.Between(1, 3600)},
			},
			"token": schema.StringAttribute{
				Description: "The registration token.",
				Computed:    true,
				Sensitive:   true,
			},
			"expires_at": schema.StringAttribute{
				Description: "When the token expires (RFC 3339).",
				Computed:    true,
			},
		},
	}
}

// Configure implements ephemeral.EphemeralResourceWithConfigure.
func (e *ephemeralStackweaverAgentPoolJITToken) Configure(_ context.Context, req ephemeral.ConfigureRequest, resp *ephemeral.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected ephemeral resource configure type",
			fmt.Sprintf("Expected ConfiguredClient, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	e.config = c
}

// Open implements ephemeral.EphemeralResource.
func (e *ephemeralStackweaverAgentPoolJITToken) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var m modelStackweaverAgentPoolJITToken
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if e.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to open stackweaver_agent_pool_jit_token")
		return
	}
	var expiresIn *int64
	if !m.ExpiresIn.IsNull() && !m.ExpiresIn.IsUnknown() {
		n := m.ExpiresIn.ValueInt64()
		expiresIn = &n
	}
	tok, err := stackweaver.NewRunnerSettingsService(e.config.Stackweaver).CreateJITToken(ctx, m.AgentPoolID.ValueString(), expiresIn)
	if err != nil {
		resp.Diagnostics.AddError("Error minting a just-in-time token", fmt.Sprintf("agent pool %s: %s", m.AgentPoolID.ValueString(), err))
		return
	}
	m.Token = types.StringValue(tok.Token)
	m.ExpiresAt = types.StringValue(tok.ExpiresAt)
	resp.Diagnostics.Append(resp.Result.Set(ctx, m)...)
}
