// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads the platform settings
// (GET /platform/settings, JSON:API type platform-settings): the organization creation policy and
// the read-only deployment block. Mirror secrets appear only as whether they are set.
var (
	_ datasource.DataSource              = &dataSourceStackweaverPlatformSettings{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverPlatformSettings{}
)

// NewPlatformSettingsDataSource is the factory registered in frameworkDataSources.
func NewPlatformSettingsDataSource() datasource.DataSource {
	return &dataSourceStackweaverPlatformSettings{}
}

type dataSourceStackweaverPlatformSettings struct {
	config ConfiguredClient
}

type modelStackweaverPlatformSettings struct {
	ID                   types.String `tfsdk:"id"`
	OrganizationCreation types.String `tfsdk:"organization_creation"`
	Deployment           types.Object `tfsdk:"deployment"`
}

func platformRateBudgetAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{"rps": types.Int64Type, "burst": types.Int64Type}
}

func platformGalaxyServerAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{"name": types.StringType, "url": types.StringType, "has_token": types.BoolType}
}

func platformMirrorAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"tofu_releases_url":       types.StringType,
		"tofu_version_index_url":  types.StringType,
		"provider_network_mirror": types.StringType,
		"galaxy_servers":          types.ListType{ElemType: types.ObjectType{AttrTypes: platformGalaxyServerAttrTypes()}},
		"pip_index_url":           types.StringType,
		"pip_trusted_host":        types.StringType,
		"http_proxy":              types.StringType,
		"https_proxy":             types.StringType,
		"no_proxy":                types.StringType,
		"has_ca_certificates":     types.BoolType,
	}
}

func platformDeploymentAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"images_allowed_registries":                          types.ListType{ElemType: types.StringType},
		"hosted_default_max_concurrent_jobs":                 types.Int64Type,
		"provider_lock_mode_default":                         types.StringType,
		"run_timeout_default":                                types.Int64Type,
		"sync_timeout":                                       types.Int64Type,
		"job_log_max_bytes":                                  types.Int64Type,
		"cache_size_limit":                                   types.Int64Type,
		"registry_storage_limit":                             types.Int64Type,
		"registry_max_concurrent_publishes":                  types.Int64Type,
		"registry_max_concurrent_publishes_per_organization": types.Int64Type,
		"storage_quota":                                      types.Int64Type,
		"runner_rate_limit":                                  types.ObjectType{AttrTypes: platformRateBudgetAttrTypes()},
		"job_rate_limit":                                     types.ObjectType{AttrTypes: platformRateBudgetAttrTypes()},
		"mirror":                                             types.ObjectType{AttrTypes: platformMirrorAttrTypes()},
	}
}

func platformRateBudgetSchema(description string) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Computed:    true,
		Description: description,
		Attributes: map[string]schema.Attribute{
			"rps":   schema.Int64Attribute{Computed: true, Description: "Requests per second."},
			"burst": schema.Int64Attribute{Computed: true, Description: "Burst size."},
		},
	}
}

func (d *dataSourceStackweaverPlatformSettings) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_platform_settings"
}

func (d *dataSourceStackweaverPlatformSettings) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: description}
	}
	num := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{Computed: true, Description: description}
	}
	resp.Schema = schema.Schema{
		Description: "Reads the platform settings: who may create organizations, and the read-only deployment settings the operator configures for the whole installation.",
		Attributes: map[string]schema.Attribute{
			"id":                    str("Always platform-settings."),
			"organization_creation": str("Who may create organizations."),
			"deployment": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "Settings the deployment configures, read-only through the API.",
				Attributes: map[string]schema.Attribute{
					"images_allowed_registries": schema.ListAttribute{
						Computed:    true,
						ElementType: types.StringType,
						Description: "Registries job images may come from.",
					},
					"hosted_default_max_concurrent_jobs":                 num("Default concurrency cap of an organization's hosted capacity, 0 for unlimited."),
					"provider_lock_mode_default":                         str("Provider lock mode of a workspace when its organization, project and itself set none: update or readonly. Null when the Stackweaver server does not report it."),
					"run_timeout_default":                                num("Default run timeout in seconds."),
					"sync_timeout":                                       num("Timeout of a sync in seconds."),
					"job_log_max_bytes":                                  num("Largest job log kept, in bytes."),
					"cache_size_limit":                                   num("Size limit of the cache, in bytes."),
					"registry_storage_limit":                             num("Default registry storage limit of an organization when it sets none, in bytes. Null when the Stackweaver server does not report it."),
					"registry_max_concurrent_publishes":                  num("Maximum registry publishes one API replica handles at once. Null when the Stackweaver server does not report it."),
					"registry_max_concurrent_publishes_per_organization": num("Maximum registry publishes of one organization one API replica handles at once. Null when the Stackweaver server does not report it."),
					"storage_quota":                                      num("Default storage quota of an organization that sets none, in bytes, 0 for no quota. Null when the Stackweaver server does not report it."),
					"runner_rate_limit":                                  platformRateBudgetSchema("Request budget of a launcher on the runner control plane."),
					"job_rate_limit":                                     platformRateBudgetSchema("Request budget of a job on the runner control plane."),
					"mirror": schema.SingleNestedAttribute{
						Computed:    true,
						Description: "Mirrors and proxies jobs use. Null when the deployment configures none, so jobs use the public upstreams. URLs carry no user information, and secrets appear only as whether they are set.",
						Attributes: map[string]schema.Attribute{
							"tofu_releases_url":       str("Mirror of the OpenTofu releases."),
							"tofu_version_index_url":  str("Mirror of the OpenTofu version index."),
							"provider_network_mirror": str("Provider network mirror."),
							"galaxy_servers": schema.ListNestedAttribute{
								Computed:    true,
								Description: "Galaxy servers, in order.",
								NestedObject: schema.NestedAttributeObject{
									Attributes: map[string]schema.Attribute{
										"name":      str("Name of the Galaxy server."),
										"url":       str("URL of the Galaxy server."),
										"has_token": schema.BoolAttribute{Computed: true, Description: "Whether the server has a token."},
									},
								},
							},
							"pip_index_url":       str("Python package index."),
							"pip_trusted_host":    str("Trusted host of the Python package index."),
							"http_proxy":          str("HTTP proxy of jobs."),
							"https_proxy":         str("HTTPS proxy of jobs."),
							"no_proxy":            str("Hosts jobs reach without the proxy."),
							"has_ca_certificates": schema.BoolAttribute{Computed: true, Description: "Whether jobs trust extra CA certificates."},
						},
					},
				},
			},
		},
	}
}

func (d *dataSourceStackweaverPlatformSettings) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func platformRateBudgetObject(b stackweaver.PlatformRateBudget) (types.Object, diag.Diagnostics) {
	return types.ObjectValue(platformRateBudgetAttrTypes(), map[string]attr.Value{
		"rps":   types.Int64Value(b.RPS),
		"burst": types.Int64Value(b.Burst),
	})
}

// platformStringList maps a slice to a list, keeping a nil slice (null on the wire) null.
func platformStringList(values []string) (types.List, diag.Diagnostics) {
	if values == nil {
		return types.ListNull(types.StringType), nil
	}
	elems := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	return types.ListValue(types.StringType, elems)
}

// platformMirrorObject maps the mirror block, which is null when the deployment configures none.
func platformMirrorObject(m *stackweaver.PlatformMirror) (types.Object, diag.Diagnostics) {
	if m == nil {
		return types.ObjectNull(platformMirrorAttrTypes()), nil
	}
	var diags diag.Diagnostics
	serverType := types.ObjectType{AttrTypes: platformGalaxyServerAttrTypes()}
	servers := types.ListNull(serverType)
	if m.GalaxyServers != nil {
		elems := make([]attr.Value, 0, len(m.GalaxyServers))
		for _, s := range m.GalaxyServers {
			obj, d := types.ObjectValue(serverType.AttrTypes, map[string]attr.Value{
				"name":      types.StringValue(s.Name),
				"url":       types.StringValue(s.URL),
				"has_token": types.BoolValue(s.HasToken),
			})
			diags.Append(d...)
			elems = append(elems, obj)
		}
		list, d := types.ListValue(serverType, elems)
		diags.Append(d...)
		servers = list
	}
	obj, d := types.ObjectValue(platformMirrorAttrTypes(), map[string]attr.Value{
		"tofu_releases_url":       types.StringValue(m.TofuReleasesURL),
		"tofu_version_index_url":  types.StringValue(m.TofuVersionIndexURL),
		"provider_network_mirror": types.StringValue(m.ProviderNetworkMirror),
		"galaxy_servers":          servers,
		"pip_index_url":           types.StringValue(m.PipIndexURL),
		"pip_trusted_host":        types.StringValue(m.PipTrustedHost),
		"http_proxy":              types.StringValue(m.HTTPProxy),
		"https_proxy":             types.StringValue(m.HTTPSProxy),
		"no_proxy":                types.StringValue(m.NoProxy),
		"has_ca_certificates":     types.BoolValue(m.HasCACertificates),
	})
	diags.Append(d...)
	return obj, diags
}

// platformDeploymentObject maps the deployment block.
func platformDeploymentObject(dep stackweaver.PlatformDeployment) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	registries, d := platformStringList(dep.ImagesAllowedRegistries)
	diags.Append(d...)
	runner, d := platformRateBudgetObject(dep.RunnerRateLimit)
	diags.Append(d...)
	job, d := platformRateBudgetObject(dep.JobRateLimit)
	diags.Append(d...)
	mirror, d := platformMirrorObject(dep.Mirror)
	diags.Append(d...)
	obj, d := types.ObjectValue(platformDeploymentAttrTypes(), map[string]attr.Value{
		"images_allowed_registries":                          registries,
		"hosted_default_max_concurrent_jobs":                 types.Int64Value(dep.HostedDefaultMaxConcurrentJobs),
		"provider_lock_mode_default":                         types.StringPointerValue(dep.ProviderLockModeDefault),
		"run_timeout_default":                                types.Int64Value(dep.RunTimeoutDefault),
		"sync_timeout":                                       types.Int64Value(dep.SyncTimeout),
		"job_log_max_bytes":                                  types.Int64Value(dep.JobLogMaxBytes),
		"cache_size_limit":                                   types.Int64Value(dep.CacheSizeLimit),
		"registry_storage_limit":                             types.Int64PointerValue(dep.RegistryStorageLimit),
		"registry_max_concurrent_publishes":                  types.Int64PointerValue(dep.RegistryMaxConcurrentPublishes),
		"registry_max_concurrent_publishes_per_organization": types.Int64PointerValue(dep.RegistryMaxConcurrentPublishesPerOrganization),
		"storage_quota":                                      types.Int64PointerValue(dep.StorageQuota),
		"runner_rate_limit":                                  runner,
		"job_rate_limit":                                     job,
		"mirror":                                             mirror,
	})
	diags.Append(d...)
	return obj, diags
}

func (d *dataSourceStackweaverPlatformSettings) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	svc := platformService(d.config, &resp.Diagnostics)
	if svc == nil {
		return
	}
	settings, err := svc.ReadSettings(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading platform settings", fmt.Sprintf("Reading the platform settings: %v", err))
		return
	}
	deployment, diags := platformDeploymentObject(settings.Deployment)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state := modelStackweaverPlatformSettings{
		ID:                   types.StringValue("platform-settings"),
		OrganizationCreation: types.StringValue(settings.OrganizationCreation),
		Deployment:           deployment,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
