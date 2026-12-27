// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Lists the published versions of a
// provider in an organization's private registry along with each version's stored size in bytes.
var (
	_ datasource.DataSource                   = &dataSourceStackweaverRegistryProviderVersions{}
	_ datasource.DataSourceWithConfigure      = &dataSourceStackweaverRegistryProviderVersions{}
	_ datasource.DataSourceWithValidateConfig = &dataSourceStackweaverRegistryProviderVersions{}
)

// NewRegistryProviderVersionsDataSource is the factory registered in frameworkDataSources.
func NewRegistryProviderVersionsDataSource() datasource.DataSource {
	return &dataSourceStackweaverRegistryProviderVersions{}
}

type dataSourceStackweaverRegistryProviderVersions struct {
	config ConfiguredClient
}

type modelStackweaverRegistryProviderVersions struct {
	ID           types.String `tfsdk:"id"`
	Organization types.String `tfsdk:"organization"`
	RegistryName types.String `tfsdk:"registry_name"`
	Namespace    types.String `tfsdk:"namespace"`
	Name         types.String `tfsdk:"name"`
	Versions     types.List   `tfsdk:"versions"`
}

func registryProviderVersionAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"id":                   types.StringType,
		"version":              types.StringType,
		"key_id":               types.StringType,
		"protocols":            types.ListType{ElemType: types.StringType},
		"shasums_uploaded":     types.BoolType,
		"shasums_sig_uploaded": types.BoolType,
		"size_bytes":           types.Int64Type,
		"created_at":           types.StringType,
		"updated_at":           types.StringType,
	}
}

func (d *dataSourceStackweaverRegistryProviderVersions) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_registry_provider_versions"
}

func (d *dataSourceStackweaverRegistryProviderVersions) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists the published versions of a provider in an organization's private registry, with each version's stored size in bytes.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Composite identifier <organization>/<registry_name>/<namespace>/<name>.",
				Computed:    true,
			},
			"organization": schema.StringAttribute{
				Description: "Name of the organization. Defaults to the provider's organization.",
				Optional:    true,
				Computed:    true,
			},
			"registry_name": schema.StringAttribute{
				Description: "Whether the provider is public or private. Defaults to private.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{stringvalidator.OneOf("private", "public")},
			},
			"namespace": schema.StringAttribute{
				Description: "Namespace of the provider. Required for public providers and omitted for private providers, where it equals the organization.",
				Optional:    true,
				Computed:    true,
			},
			"name": schema.StringAttribute{
				Description: "Name of the provider.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"versions": schema.ListNestedAttribute{
				Description: "Published versions of the provider.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							Description: "Version identifier.",
							Computed:    true,
						},
						"version": schema.StringAttribute{
							Description: "Semantic version string.",
							Computed:    true,
						},
						"key_id": schema.StringAttribute{
							Description: "GPG key ID that signed the version.",
							Computed:    true,
						},
						"protocols": schema.ListAttribute{
							Description: "Terraform plugin protocol versions the release supports.",
							Computed:    true,
							ElementType: types.StringType,
						},
						"shasums_uploaded": schema.BoolAttribute{
							Description: "Whether the SHA256SUMS file is uploaded.",
							Computed:    true,
						},
						"shasums_sig_uploaded": schema.BoolAttribute{
							Description: "Whether the SHA256SUMS signature is uploaded.",
							Computed:    true,
						},
						"size_bytes": schema.Int64Attribute{
							Description: "Stored size of the version's binaries and checksum files, in bytes.",
							Computed:    true,
						},
						"created_at": schema.StringAttribute{
							Description: "When the version was created.",
							Computed:    true,
						},
						"updated_at": schema.StringAttribute{
							Description: "When the version was last updated.",
							Computed:    true,
						},
					},
				},
			},
		},
	}
}

func (d *dataSourceStackweaverRegistryProviderVersions) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var config modelStackweaverRegistryProviderVersions
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.RegistryName.ValueString() == "public" && config.Namespace.IsNull() {
		resp.Diagnostics.AddAttributeError(
			path.Root("namespace"),
			"Missing Attribute Configuration",
			"Expected namespace to be configured when registry_name is \"public\".",
		)
	} else if (config.RegistryName.IsNull() || config.RegistryName.ValueString() == "private") && !config.Namespace.IsNull() && !config.Namespace.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("namespace"),
			"Invalid Attribute Combination",
			"The namespace attribute cannot be configured when registry_name is \"private\".",
		)
	}
}

func (d *dataSourceStackweaverRegistryProviderVersions) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func (d *dataSourceStackweaverRegistryProviderVersions) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m modelStackweaverRegistryProviderVersions
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "The provider must be configured with a hostname and token to read stackweaver_registry_provider_versions.")
		return
	}
	org := m.Organization.ValueString()
	if m.Organization.IsNull() || m.Organization.IsUnknown() || org == "" {
		org = d.config.Organization
	}
	if org == "" {
		resp.Diagnostics.AddError("No organization", "Set organization on the data source or on the provider.")
		return
	}
	registryName := "private"
	if !m.RegistryName.IsNull() && !m.RegistryName.IsUnknown() {
		registryName = m.RegistryName.ValueString()
	}
	namespace := org
	if registryName != "private" {
		namespace = m.Namespace.ValueString()
	}
	name := m.Name.ValueString()

	versions, err := stackweaver.NewRegistryService(d.config.Stackweaver).ListProviderVersions(ctx, org, registryName, namespace, name)
	if err != nil {
		resp.Diagnostics.AddError("Error listing registry provider versions", fmt.Sprintf("%s/%s/%s in organization %q: %s", registryName, namespace, name, org, err))
		return
	}

	elemType := types.ObjectType{AttrTypes: registryProviderVersionAttrTypes()}
	elems := make([]attr.Value, 0, len(versions))
	for _, v := range versions {
		protocols, diags := platformStringList(v.Protocols)
		resp.Diagnostics.Append(diags...)
		obj, diags := types.ObjectValue(elemType.AttrTypes, map[string]attr.Value{
			"id":                   types.StringValue(v.ID),
			"version":              types.StringValue(v.Version),
			"key_id":               types.StringValue(v.KeyID),
			"protocols":            protocols,
			"shasums_uploaded":     types.BoolValue(v.ShasumsUploaded),
			"shasums_sig_uploaded": types.BoolValue(v.ShasumsSigUploaded),
			"size_bytes":           types.Int64Value(v.SizeBytes),
			"created_at":           types.StringValue(v.CreatedAt),
			"updated_at":           types.StringValue(v.UpdatedAt),
		})
		resp.Diagnostics.Append(diags...)
		elems = append(elems, obj)
	}
	list, diags := types.ListValue(elemType, elems)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	m.ID = types.StringValue(fmt.Sprintf("%s/%s/%s/%s", org, registryName, namespace, name))
	m.Organization = types.StringValue(org)
	m.RegistryName = types.StringValue(registryName)
	m.Namespace = types.StringValue(namespace)
	m.Name = types.StringValue(name)
	m.Versions = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
