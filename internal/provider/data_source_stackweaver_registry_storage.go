// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads an organization's private
// registry storage usage and effective limit (GET /organizations/:name/registry/storage).
var (
	_ datasource.DataSource              = &dataSourceStackweaverRegistryStorage{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverRegistryStorage{}
)

// NewRegistryStorageDataSource is the factory registered in frameworkDataSources.
func NewRegistryStorageDataSource() datasource.DataSource {
	return &dataSourceStackweaverRegistryStorage{}
}

type dataSourceStackweaverRegistryStorage struct {
	config ConfiguredClient
}

type modelStackweaverRegistryStorage struct {
	ID            types.String `tfsdk:"id"`
	Organization  types.String `tfsdk:"organization"`
	UsedBytes     types.Int64  `tfsdk:"used_bytes"`
	RemovingBytes types.Int64  `tfsdk:"removing_bytes"`
	LimitBytes    types.Int64  `tfsdk:"limit_bytes"`
	LimitLevel    types.String `tfsdk:"limit_level"`
}

func (d *dataSourceStackweaverRegistryStorage) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_registry_storage"
}

func (d *dataSourceStackweaverRegistryStorage) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an organization's private registry storage usage and effective storage limit.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Description: "Name of the organization. Defaults to the provider's organization when omitted.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"id": schema.StringAttribute{
				Description: "The organization's name.",
				Computed:    true,
			},
			"used_bytes": schema.Int64Attribute{
				Description: "Bytes held in storage by the organization's published modules and providers, including files awaiting removal. Null when not reported by the server.",
				Computed:    true,
			},
			"removing_bytes": schema.Int64Attribute{
				Description: "Part of used_bytes awaiting removal from storage. Null when not reported by the server.",
				Computed:    true,
			},
			"limit_bytes": schema.Int64Attribute{
				Description: "Effective registry storage limit of the organization, in bytes. Null when not reported by the server.",
				Computed:    true,
			},
			"limit_level": schema.StringAttribute{
				Description: "Where the effective limit comes from: organization or deployment.",
				Computed:    true,
			},
		},
	}
}

func (d *dataSourceStackweaverRegistryStorage) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

// resolveRegistryOrganization resolves an Optional+Computed organization attribute on a registry
// data source. It defaults to defaultOrg only when attr is null; an unknown value or a configured
// blank or padded value produces an attribute error rather than querying another tenant.
func resolveRegistryOrganization(attr types.String, defaultOrg string) (string, diag.Diagnostics) {
	var diags diag.Diagnostics
	p := path.Root("organization")
	if attr.IsUnknown() {
		diags.AddAttributeError(p, "Unknown organization", "The organization attribute is not yet known and cannot default to the provider's organization.")
		return "", diags
	}
	if attr.IsNull() {
		if strings.TrimSpace(defaultOrg) == "" {
			diags.AddAttributeError(p, "No organization", "Set organization on the data source or on the provider.")
			return "", diags
		}
		return defaultOrg, diags
	}
	org := attr.ValueString()
	if org == "" || strings.TrimSpace(org) != org {
		diags.AddAttributeError(p, "Invalid value", "organization "+trimmedValueMessage+".")
		return "", diags
	}
	return org, diags
}

func (d *dataSourceStackweaverRegistryStorage) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m modelStackweaverRegistryStorage
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "The provider must be configured with a hostname and token to read stackweaver_registry_storage.")
		return
	}
	org, diags := resolveRegistryOrganization(m.Organization, d.config.Organization)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	st, err := stackweaver.NewRegistryService(d.config.Stackweaver).ReadStorage(ctx, org)
	if err != nil {
		resp.Diagnostics.AddError("Error reading registry storage", fmt.Sprintf("organization %q: %s", org, err))
		return
	}

	m.ID = types.StringValue(org)
	m.Organization = types.StringValue(org)
	m.UsedBytes = types.Int64PointerValue(st.UsedBytes)
	m.RemovingBytes = types.Int64PointerValue(st.RemovingBytes)
	m.LimitBytes = types.Int64PointerValue(st.LimitBytes)
	m.LimitLevel = types.StringValue(st.LimitLevel)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
