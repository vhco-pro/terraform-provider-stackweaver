// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads a pull Secret by id, or by
// name within an agent pool.
var (
	_ datasource.DataSource                     = &dataSourceStackweaverPullSecret{}
	_ datasource.DataSourceWithConfigure        = &dataSourceStackweaverPullSecret{}
	_ datasource.DataSourceWithConfigValidators = &dataSourceStackweaverPullSecret{}
)

// NewPullSecretDataSource is the factory registered in frameworkDataSources.
func NewPullSecretDataSource() datasource.DataSource {
	return &dataSourceStackweaverPullSecret{}
}

type dataSourceStackweaverPullSecret struct {
	config ConfiguredClient
}

type modelStackweaverPullSecretDataSource struct {
	ID                   types.String `tfsdk:"id"`
	AgentPoolID          types.String `tfsdk:"agent_pool_id"`
	Name                 types.String `tfsdk:"name"`
	SecretName           types.String `tfsdk:"secret_name"`
	Registry             types.String `tfsdk:"registry"`
	RegistryCredentialID types.String `tfsdk:"registry_credential_id"`
	Reference            types.Bool   `tfsdk:"reference"`
	DeclaredExternally   types.Bool   `tfsdk:"declared_externally"`
	ExternalManager      types.String `tfsdk:"external_manager"`
	ObjectPresent        types.Bool   `tfsdk:"object_present"`
}

// applyServer stores pull Secret p with the resource's read mappings.
func (m *modelStackweaverPullSecretDataSource) applyServer(p *stackweaver.PullSecret) {
	m.ID = types.StringValue(p.ID)
	m.AgentPoolID = stringOrNull(p.AgentPoolID)
	m.Name = types.StringValue(p.Name)
	m.SecretName = types.StringValue(p.SecretName)
	m.Registry = types.StringValue(p.Registry)
	m.RegistryCredentialID = stringOrNull(p.RegistryCredentialID)
	m.Reference = types.BoolValue(p.Reference)
	m.DeclaredExternally = types.BoolValue(p.DeclaredExternally)
	m.ExternalManager = stringOrNull(p.ExternalManager)
	m.ObjectPresent = types.BoolPointerValue(p.ObjectPresent)
}

// findPullSecret reads pull Secret id when it is set, or otherwise finds the pull Secret named
// name among every page of pool poolID's pull Secrets.
func findPullSecret(ctx context.Context, svc *stackweaver.PullSecretsService, id, name, poolID string) (*stackweaver.PullSecret, error) {
	if id != "" {
		p, err := svc.Read(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("reading pull Secret %q: %w", id, err)
		}
		return p, nil
	}
	all, err := svc.List(ctx, poolID)
	if err != nil {
		return nil, fmt.Errorf("listing the pull Secrets of agent pool %q: %w", poolID, err)
	}
	var matches []*stackweaver.PullSecret
	for _, p := range all {
		if p.Name == name {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("agent pool %q has no pull Secret named %q", poolID, name)
	case 1:
		return matches[0], nil
	}
	return nil, fmt.Errorf("agent pool %q has %d pull Secrets named %q; look it up by id", poolID, len(matches), name)
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverPullSecret) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

// Metadata implements datasource.DataSource.
func (d *dataSourceStackweaverPullSecret) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_pull_secret"
}

// ConfigValidators implements datasource.DataSourceWithConfigValidators: an id, or a name with
// agent_pool_id.
func (d *dataSourceStackweaverPullSecret) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
		datasourcevalidator.Conflicting(path.MatchRoot("id"), path.MatchRoot("agent_pool_id")),
		datasourcevalidator.RequiredTogether(path.MatchRoot("name"), path.MatchRoot("agent_pool_id")),
	}
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverPullSecret) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads a pull Secret by id, or by name within an agent pool.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The pull Secret's id. Set it, or name with agent_pool_id.",
				Optional:    true,
				Computed:    true,
			},
			"name": schema.StringAttribute{
				Description: "The pull Secret's name. Set it with agent_pool_id, or set id.",
				Optional:    true,
				Computed:    true,
			},
			"agent_pool_id": schema.StringAttribute{
				Description: "The agent pool to find name in.",
				Optional:    true,
				Computed:    true,
			},
			"secret_name":            schema.StringAttribute{Description: "The Kubernetes Secret's name.", Computed: true},
			"registry":               schema.StringAttribute{Description: "The registry host.", Computed: true},
			"registry_credential_id": schema.StringAttribute{Description: "The registry credential Stackweaver builds the Secret from.", Computed: true},
			"reference":              schema.BoolAttribute{Description: "Whether the Secret is declared outside Stackweaver.", Computed: true},
			"declared_externally":    schema.BoolAttribute{Description: "Whether the pull Secret is declared outside Stackweaver.", Computed: true},
			"external_manager":       schema.StringAttribute{Description: "The tool that declares the pull Secret when it is declared outside Stackweaver.", Computed: true},
			"object_present":         schema.BoolAttribute{Description: "Whether the launcher reports the Secret present; null until it reports.", Computed: true},
		},
	}
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverPullSecret) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg modelStackweaverPullSecretDataSource
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_pull_secret data sources")
		return
	}
	p, err := findPullSecret(ctx, stackweaver.NewPullSecretsService(d.config.Stackweaver),
		cfg.ID.ValueString(), cfg.Name.ValueString(), cfg.AgentPoolID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading pull Secret", err.Error())
		return
	}
	cfg.applyServer(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, cfg)...)
}
