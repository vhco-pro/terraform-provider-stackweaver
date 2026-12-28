// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Finds one VCS connection of an
// organization by provider and account name, or by installation id. The API's provider member is
// exposed as vcs_provider, since Terraform reserves provider as a meta-argument.
var (
	_ datasource.DataSource                   = &dataSourceStackweaverVCSConnection{}
	_ datasource.DataSourceWithConfigure      = &dataSourceStackweaverVCSConnection{}
	_ datasource.DataSourceWithValidateConfig = &dataSourceStackweaverVCSConnection{}
)

// NewVCSConnectionDataSource is the factory registered in frameworkDataSources.
func NewVCSConnectionDataSource() datasource.DataSource {
	return &dataSourceStackweaverVCSConnection{}
}

type dataSourceStackweaverVCSConnection struct {
	config ConfiguredClient
}

type modelStackweaverVCSConnection struct {
	ID                 types.String `tfsdk:"id"`
	Organization       types.String `tfsdk:"organization"`
	VCSProvider        types.String `tfsdk:"vcs_provider"`
	AccountName        types.String `tfsdk:"account_name"`
	AccountType        types.String `tfsdk:"account_type"`
	InstallationID     types.String `tfsdk:"installation_id"`
	HealthStatus       types.String `tfsdk:"health_status"`
	URL                types.String `tfsdk:"url"`
	PublicKey          types.String `tfsdk:"public_key"`
	VerifiedAt         types.String `tfsdk:"verified_at"`
	Capabilities       types.List   `tfsdk:"capabilities"`
	OrganizationScoped types.Bool   `tfsdk:"organization_scoped"`
	ProjectIDs         types.Set    `tfsdk:"project_ids"`
}

func (d *dataSourceStackweaverVCSConnection) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vcs_connection"
}

func (d *dataSourceStackweaverVCSConnection) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Finds one VCS connection of an organization, by `vcs_provider` and `account_name` or by `installation_id`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The VCS connection's identifier.",
			},
			"organization": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Name of the organization. Defaults to the provider's default organization.",
			},
			"vcs_provider": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "VCS provider of the connection, `github`, `azure_devops` or `git`. Required with `account_name`.",
			},
			"account_name": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Account name of the connection, compared without regard to letter case. Required with `vcs_provider`.",
			},
			"account_type": schema.StringAttribute{
				Computed:    true,
				Description: "Account type of the connection.",
			},
			"installation_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Installation id of the connection. Set instead of `vcs_provider` and `account_name`.",
			},
			"health_status": schema.StringAttribute{
				Computed:    true,
				Description: "Health of the connection: `healthy`, `degraded`, `exhausted`, `failing` or `unknown`. Null when the Stackweaver server does not report it.",
			},
			"url": schema.StringAttribute{
				Computed:    true,
				Description: "Server address of a Generic Git connection. Null for others.",
			},
			"public_key": schema.StringAttribute{
				Computed:    true,
				Description: "Public half of a Generic Git connection's SSH key. Null for others.",
			},
			"verified_at": schema.StringAttribute{
				Computed:    true,
				Description: "When a Generic Git connection last passed a test. Null until then, and for others.",
			},
			"capabilities": schema.ListAttribute{
				Computed:    true,
				ElementType: types.StringType,
				Description: "What the connection can do: `repository-listing`, `file-browsing`, `branch-listing`, `pull-requests`, `commit-statuses` and `webhooks`. Null when the Stackweaver server does not report it.",
			},
			"organization_scoped": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the connection is available to every project of the organization. Null when the Stackweaver server does not report it.",
			},
			"project_ids": schema.SetAttribute{
				Computed:    true,
				ElementType: types.StringType,
				Description: "IDs of the projects allowed to use the connection when `organization_scoped` is false. Callers without permission to manage VCS settings receive only the allowed projects they can read, which may be fewer than the full allowlist. Null when the Stackweaver server does not report it.",
			},
		},
	}
}

func (d *dataSourceStackweaverVCSConnection) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

// platformVCSLookupError returns why the arguments of data name no single lookup, or "" when they
// name exactly one: vcs_provider with account_name, or installation_id alone. Unknown values pass.
func platformVCSLookupError(data modelStackweaverVCSConnection) string {
	if data.VCSProvider.IsUnknown() || data.AccountName.IsUnknown() || data.InstallationID.IsUnknown() {
		return ""
	}
	byName := !data.VCSProvider.IsNull() || !data.AccountName.IsNull()
	byInstallation := !data.InstallationID.IsNull()
	switch {
	case byName && byInstallation:
		return "Set either vcs_provider with account_name, or installation_id, not both."
	case byName && (data.VCSProvider.IsNull() || data.AccountName.IsNull()):
		return "vcs_provider and account_name must be set together."
	case !byName && !byInstallation:
		return "Set vcs_provider with account_name, or installation_id."
	}
	return ""
}

func (d *dataSourceStackweaverVCSConnection) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var data modelStackweaverVCSConnection
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := platformVCSLookupError(data); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("vcs_provider"), "Invalid VCS connection lookup", msg)
	}
}

// platformFindVCSConnection returns the one connection of connections matching provider and
// account (case-insensitively) or, when installation is set, matching installation. No match and
// several matches are errors, the second listing the matches.
func platformFindVCSConnection(connections []*stackweaver.PlatformVCSConnection, organization, provider, account, installation string) (*stackweaver.PlatformVCSConnection, error) {
	var matches []*stackweaver.PlatformVCSConnection
	for _, c := range connections {
		if installation != "" {
			if c.InstallationID == installation {
				matches = append(matches, c)
			}
		} else if c.Provider == provider && strings.EqualFold(c.AccountName, account) {
			matches = append(matches, c)
		}
	}
	what := fmt.Sprintf("vcs_provider %q and account_name %q", provider, account)
	if installation != "" {
		what = fmt.Sprintf("installation_id %q", installation)
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return nil, fmt.Errorf("no VCS connection of organization %s has %s", organization, what)
	}
	listed := make([]string, 0, len(matches))
	for _, m := range matches {
		listed = append(listed, fmt.Sprintf("%s (%s %s)", m.ID, m.Provider, m.AccountName))
	}
	return nil, fmt.Errorf("%d VCS connections of organization %s have %s: %s; look the connection up by installation_id",
		len(matches), organization, what, strings.Join(listed, ", "))
}

func (d *dataSourceStackweaverVCSConnection) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data modelStackweaverVCSConnection
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := platformVCSLookupError(data); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("vcs_provider"), "Invalid VCS connection lookup", msg)
		return
	}
	var organization string
	resp.Diagnostics.Append(d.config.dataOrDefaultOrganization(ctx, req.Config, &organization)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := platformService(d.config, &resp.Diagnostics)
	if svc == nil {
		return
	}
	connections, err := svc.ListVCSConnections(ctx, organization)
	if err != nil {
		resp.Diagnostics.AddError("Error listing VCS connections", fmt.Sprintf("Listing the VCS connections of organization %s: %v", organization, err))
		return
	}
	found, err := platformFindVCSConnection(connections, organization, data.VCSProvider.ValueString(), data.AccountName.ValueString(), data.InstallationID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("VCS connection not found", err.Error())
		return
	}
	state := platformVCSConnectionState(data, organization, found)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// platformVCSConnectionState is the state of a found connection. A configured account_name keeps
// the configuration's spelling, because the match ignores letter case and Terraform refuses a data
// source that changes a value the configuration set; a lookup by installation id reports the API's.
func platformVCSConnectionState(cfg modelStackweaverVCSConnection, organization string, found *stackweaver.PlatformVCSConnection) modelStackweaverVCSConnection {
	state := modelStackweaverVCSConnection{
		ID:                 types.StringValue(found.ID),
		Organization:       types.StringValue(organization),
		VCSProvider:        types.StringValue(found.Provider),
		AccountName:        types.StringValue(found.AccountName),
		AccountType:        types.StringValue(found.AccountType),
		InstallationID:     types.StringValue(found.InstallationID),
		HealthStatus:       types.StringPointerValue(found.HealthStatus),
		URL:                stringOrNull(found.URL),
		PublicKey:          stringOrNull(found.PublicKey),
		VerifiedAt:         types.StringPointerValue(found.VerifiedAt),
		Capabilities:       capabilityList(found.Capabilities),
		OrganizationScoped: types.BoolPointerValue(found.OrganizationScoped),
		ProjectIDs:         vcsConnectionProjectSet(found.ProjectIDs),
	}
	if !cfg.AccountName.IsNull() && !cfg.AccountName.IsUnknown() {
		state.AccountName = cfg.AccountName
	}
	return state
}

// vcsConnectionProjectSet keeps a nil slice (an older API without allowed-projects) null, and maps
// a reported empty slice to an empty set.
func vcsConnectionProjectSet(ids []string) types.Set {
	if ids == nil {
		return types.SetNull(types.StringType)
	}
	elems := make([]attr.Value, 0, len(ids))
	for _, id := range ids {
		elems = append(elems, types.StringValue(id))
	}
	return types.SetValueMust(types.StringType, elems)
}
