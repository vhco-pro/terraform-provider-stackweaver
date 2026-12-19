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

// Native data source - no terraform-provider-tfe equivalent. Reads a Git credential by name within
// an organization. No token or private key is ever read.
var (
	_ datasource.DataSource              = &dataSourceStackweaverGitCredential{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverGitCredential{}
)

// NewGitCredentialDataSource is the factory registered in frameworkDataSources.
func NewGitCredentialDataSource() datasource.DataSource {
	return &dataSourceStackweaverGitCredential{}
}

type dataSourceStackweaverGitCredential struct {
	config ConfiguredClient
}

type modelStackweaverGitCredentialDataSource struct {
	ID              types.String `tfsdk:"id"`
	Organization    types.String `tfsdk:"organization"`
	Name            types.String `tfsdk:"name"`
	Kind            types.String `tfsdk:"kind"`
	Host            types.String `tfsdk:"host"`
	PathPrefix      types.String `tfsdk:"path_prefix"`
	Username        types.String `tfsdk:"username"`
	KnownHosts      types.String `tfsdk:"known_hosts"`
	Global          types.Bool   `tfsdk:"global"`
	VCSConnectionID types.String `tfsdk:"vcs_connection_id"`
	WorkspaceIDs    types.Set    `tfsdk:"workspace_ids"`
	ProjectIDs      types.Set    `tfsdk:"project_ids"`
	SecretSet       types.Bool   `tfsdk:"secret_set"`
}

// applyServer stores credential g with the resource's read mappings; grants are always a set.
func (m *modelStackweaverGitCredentialDataSource) applyServer(g *stackweaver.GitCredential) {
	empty := types.SetValueMust(types.StringType, nil)
	m.ID = types.StringValue(g.ID)
	m.Name = types.StringValue(g.Name)
	m.Kind = types.StringValue(g.Kind)
	m.Host = stringOrNull(g.Host)
	m.PathPrefix = stringOrNull(g.PathPrefix)
	m.Username = stringOrNull(g.Username)
	m.KnownHosts = stringOrNull(g.KnownHosts)
	m.Global = types.BoolValue(g.Global)
	m.VCSConnectionID = stringOrNull(g.VCSConnectionID)
	m.WorkspaceIDs = gitCredentialIDSet(g.WorkspaceIDs, empty)
	m.ProjectIDs = gitCredentialIDSet(g.ProjectIDs, empty)
	m.SecretSet = types.BoolValue(g.SecretSet)
}

// findGitCredential finds the credential named name among every page of organization org's
// credentials.
func findGitCredential(ctx context.Context, svc *stackweaver.GitCredentialsService, org, name string) (*stackweaver.GitCredential, error) {
	all, err := svc.List(ctx, org)
	if err != nil {
		return nil, fmt.Errorf("listing the Git credentials of organization %q: %w", org, err)
	}
	for _, g := range all {
		if g.Name == name {
			return g, nil
		}
	}
	return nil, fmt.Errorf("organization %q has no Git credential named %q", org, name)
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverGitCredential) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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
func (d *dataSourceStackweaverGitCredential) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_git_credential"
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverGitCredential) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads a Git credential by name within an organization. No token or private key is ever read.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Description: "The name of the organization to find the credential in.", Required: true},
			"name":         schema.StringAttribute{Description: "The credential's name.", Required: true},
			"id":           schema.StringAttribute{Description: "The credential's id.", Computed: true},
			"kind":         schema.StringAttribute{Description: "The kind of credential: github-app, https-token or ssh-key.", Computed: true},
			"host":         schema.StringAttribute{Description: "The host the credential serves; null for an ssh-key credential that serves any pinned host.", Computed: true},
			"path_prefix":  schema.StringAttribute{Description: "The repository path the credential is limited to; null when unlimited.", Computed: true},
			"username":     schema.StringAttribute{Description: "The username of an https-token credential.", Computed: true},
			"known_hosts":  schema.StringAttribute{Description: "The OpenSSH known_hosts lines of an ssh-key credential.", Computed: true},
			"global":       schema.BoolAttribute{Description: "Whether the credential is granted to every workspace of the organization.", Computed: true},
			"vcs_connection_id": schema.StringAttribute{
				Description: "The GitHub App VCS connection of a github-app credential.",
				Computed:    true,
			},
			"workspace_ids": schema.SetAttribute{Description: "The workspaces the credential is granted to.", Computed: true, ElementType: types.StringType},
			"project_ids":   schema.SetAttribute{Description: "The projects the credential is granted to.", Computed: true, ElementType: types.StringType},
			"secret_set":    schema.BoolAttribute{Description: "Whether Stackweaver holds a token or private key for the credential.", Computed: true},
		},
	}
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverGitCredential) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg modelStackweaverGitCredentialDataSource
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_git_credential data sources")
		return
	}
	g, err := findGitCredential(ctx, stackweaver.NewGitCredentialsService(d.config.Stackweaver),
		cfg.Organization.ValueString(), cfg.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading Git credential", err.Error())
		return
	}
	cfg.applyServer(g)
	resp.Diagnostics.Append(resp.State.Set(ctx, cfg)...)
}
