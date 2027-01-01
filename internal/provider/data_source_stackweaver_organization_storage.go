// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads how much an organization stores
// and the storage quota in effect (GET /organizations/:name/storage, JSON:API type storage-usage).
var (
	_ datasource.DataSource              = &dataSourceStackweaverOrganizationStorage{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverOrganizationStorage{}
)

// NewOrganizationStorageDataSource is the factory registered in frameworkDataSources.
func NewOrganizationStorageDataSource() datasource.DataSource {
	return &dataSourceStackweaverOrganizationStorage{}
}

type dataSourceStackweaverOrganizationStorage struct {
	config ConfiguredClient
}

type modelStackweaverOrganizationStorage struct {
	ID                   types.String `tfsdk:"id"`
	Organization         types.String `tfsdk:"organization"`
	StateBytes           types.Int64  `tfsdk:"state_bytes"`
	ConfigurationBytes   types.Int64  `tfsdk:"configuration_bytes"`
	LogsBytes            types.Int64  `tfsdk:"logs_bytes"`
	ArtifactsBytes       types.Int64  `tfsdk:"artifacts_bytes"`
	CacheBytes           types.Int64  `tfsdk:"cache_bytes"`
	RegistryBytes        types.Int64  `tfsdk:"registry_bytes"`
	TotalBytes           types.Int64  `tfsdk:"total_bytes"`
	MeasuredAt           types.String `tfsdk:"measured_at"`
	Complete             types.Bool   `tfsdk:"complete"`
	UnsizedCount         types.Int64  `tfsdk:"unsized_count"`
	StorageQuota         types.Int64  `tfsdk:"storage_quota"`
	StorageQuotaLevel    types.String `tfsdk:"storage_quota_level"`
	OverQuota            types.Bool   `tfsdk:"over_quota"`
	CacheSizeLimit       types.Int64  `tfsdk:"cache_size_limit"`
	RegistryStorageLimit types.Int64  `tfsdk:"registry_storage_limit"`
}

// Metadata implements datasource.DataSource.
func (d *dataSourceStackweaverOrganizationStorage) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_storage"
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverOrganizationStorage) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	num := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{Computed: true, Description: description}
	}
	resp.Schema = schema.Schema{
		Description: "Reads how much an organization stores, split into six kinds, and the storage quota in effect.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Description: "Name of the organization. Defaults to the provider's organization when omitted.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"id":                  schema.StringAttribute{Computed: true, Description: "The organization's name."},
			"state_bytes":         num("Bytes of state versions."),
			"configuration_bytes": num("Bytes of configuration versions."),
			"logs_bytes":          num("Bytes of the logs of runs."),
			"artifacts_bytes":     num("Bytes of plan files, other run files and published playbook snapshots."),
			"cache_bytes":         num("Bytes of the organization's cache."),
			"registry_bytes":      num("Bytes of modules and providers in the private registry, including files awaiting removal."),
			"total_bytes":         num("Sum of the six kinds, in bytes."),
			"measured_at": schema.StringAttribute{
				Computed:    true,
				Description: "Time of the last measurement, in RFC 3339 and UTC. Null before the first measurement.",
			},
			"complete": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the last measurement knew the size of everything it counted. The figures are too low while this is false.",
			},
			"unsized_count": num("Number of stored items whose size is not known yet and which the figures leave out."),
			"storage_quota": num("Storage quota in effect, in bytes. Null when there is none."),
			"storage_quota_level": schema.StringAttribute{
				Computed:    true,
				Description: "Where the quota in effect comes from: organization, deployment or none.",
			},
			"over_quota": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the organization is at or over its quota. The API then refuses new configuration versions and registry publishes.",
			},
			"cache_size_limit":       num("Size limit of the organization's cache, in bytes. Null when the API reports none."),
			"registry_storage_limit": num("Registry storage limit in effect, in bytes."),
		},
	}
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverOrganizationStorage) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverOrganizationStorage) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m modelStackweaverOrganizationStorage
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "The provider must be configured with a hostname and token to read stackweaver_organization_storage.")
		return
	}
	org, diags := resolveRegistryOrganization(m.Organization, d.config.Organization)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	st, err := stackweaver.NewOrganizationStorageService(d.config.Stackweaver).Read(ctx, org)
	if err != nil {
		resp.Diagnostics.AddError("Error reading organization storage", fmt.Sprintf("organization %q: %s", org, err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &modelStackweaverOrganizationStorage{
		ID:                   types.StringValue(org),
		Organization:         types.StringValue(org),
		StateBytes:           types.Int64PointerValue(st.StateBytes),
		ConfigurationBytes:   types.Int64PointerValue(st.ConfigurationBytes),
		LogsBytes:            types.Int64PointerValue(st.LogsBytes),
		ArtifactsBytes:       types.Int64PointerValue(st.ArtifactsBytes),
		CacheBytes:           types.Int64PointerValue(st.CacheBytes),
		RegistryBytes:        types.Int64PointerValue(st.RegistryBytes),
		TotalBytes:           types.Int64PointerValue(st.TotalBytes),
		MeasuredAt:           types.StringPointerValue(st.MeasuredAt),
		Complete:             types.BoolPointerValue(st.Complete),
		UnsizedCount:         types.Int64PointerValue(st.UnsizedCount),
		StorageQuota:         types.Int64PointerValue(st.StorageQuota),
		StorageQuotaLevel:    types.StringPointerValue(st.StorageQuotaLevel),
		OverQuota:            types.BoolPointerValue(st.OverQuota),
		CacheSizeLimit:       types.Int64PointerValue(st.CacheSizeLimit),
		RegistryStorageLimit: types.Int64PointerValue(st.RegistryStorageLimit),
	})...)
}
