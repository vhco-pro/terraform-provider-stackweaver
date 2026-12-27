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

// Native data source - no terraform-provider-tfe equivalent. Reads an Ansible credential type by name
// within an organization.
var (
	_ datasource.DataSource              = &dataSourceStackweaverAnsibleCredentialType{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverAnsibleCredentialType{}
)

// NewAnsibleCredentialTypeDataSource is the factory registered in frameworkDataSources.
func NewAnsibleCredentialTypeDataSource() datasource.DataSource {
	return &dataSourceStackweaverAnsibleCredentialType{}
}

type dataSourceStackweaverAnsibleCredentialType struct {
	config ConfiguredClient
}

type modelStackweaverAnsibleCredentialTypeDataSource struct {
	ID              types.String `tfsdk:"id"`
	Organization    types.String `tfsdk:"organization"`
	Name            types.String `tfsdk:"name"`
	Description     types.String `tfsdk:"description"`
	Inputs          types.String `tfsdk:"inputs"`
	Injectors       types.String `tfsdk:"injectors"`
	CredentialCount types.Int64  `tfsdk:"credential_count"`
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverAnsibleCredentialType) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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
func (d *dataSourceStackweaverAnsibleCredentialType) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_credential_type"
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverAnsibleCredentialType) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads an Ansible credential type by name within an organization. A type holds no secret.",
		Attributes: map[string]schema.Attribute{
			"organization":     schema.StringAttribute{Description: "The name of the organization to find the credential type in.", Required: true},
			"name":             schema.StringAttribute{Description: "The credential type's name.", Required: true},
			"id":               schema.StringAttribute{Description: "The credential type's id.", Computed: true},
			"description":      schema.StringAttribute{Description: "The credential type's description.", Computed: true},
			"inputs":           schema.StringAttribute{Description: "The fields of a credential as a JSON object with AWX's members.", Computed: true},
			"injectors":        schema.StringAttribute{Description: "How the values reach a job as a JSON object with AWX's members.", Computed: true},
			"credential_count": schema.Int64Attribute{Description: "How many credentials use the type. While any does, its inputs cannot change and it cannot be deleted.", Computed: true},
		},
	}
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverAnsibleCredentialType) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg modelStackweaverAnsibleCredentialTypeDataSource
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_ansible_credential_type data sources")
		return
	}
	all, err := stackweaver.NewAnsibleCredentialTypesService(d.config.Stackweaver).List(ctx, cfg.Organization.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading ansible credential type", err.Error())
		return
	}
	for _, t := range all {
		if t.Name != cfg.Name.ValueString() {
			continue
		}
		cfg.ID, cfg.Description = types.StringValue(t.ID), types.StringValue(t.Description)
		cfg.Inputs, cfg.Injectors = keepJSONSpelling(types.StringNull(), t.Inputs), keepJSONSpelling(types.StringNull(), t.Injectors)
		cfg.CredentialCount = types.Int64Value(t.CredentialCount)
		resp.Diagnostics.Append(resp.State.Set(ctx, cfg)...)
		return
	}
	resp.Diagnostics.AddError("Error reading ansible credential type",
		fmt.Sprintf("organization %q has no credential type named %q", cfg.Organization.ValueString(), cfg.Name.ValueString()))
}
