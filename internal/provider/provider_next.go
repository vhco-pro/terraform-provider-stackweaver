// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/client"
)

// frameworkProvider is a type that implements the terraform-plugin-framework
// provider.Provider interface. Someday, this will probably encompass the entire
// behavior of the tfe provider. Today, it is a small but growing subset.
type frameworkProvider struct {
	defaultOrgName *string
}

// Compile-time interface check
var (
	_ provider.Provider                       = &frameworkProvider{}
	_ provider.ProviderWithEphemeralResources = &frameworkProvider{}
	_ provider.ProviderWithActions            = &frameworkProvider{}
)

// FrameworkProviderConfig is a helper type for extracting the provider
// configuration from the provider block.
type FrameworkProviderConfig struct {
	Hostname      types.String `tfsdk:"hostname"`
	Token         types.String `tfsdk:"token"`
	Organization  types.String `tfsdk:"organization"`
	SSLSkipVerify types.Bool   `tfsdk:"ssl_skip_verify"`
}

// NewFrameworkProvider is a helper function for initializing the portion of
// the tfe provider implemented via the terraform-plugin-framework.
func NewFrameworkProvider() provider.Provider {
	return &frameworkProvider{}
}

// NewFrameworkProviderWithDefaultOrg is a helper function for
// initializing a framework provider with a default organization name.
func NewFrameworkProviderWithDefaultOrg(defaultOrgName string) provider.Provider {
	return &frameworkProvider{defaultOrgName: &defaultOrgName}
}

// Metadata (a Provider interface function) lets the provider identify itself.
// Resources and data sources can access this information from their request
// objects.
func (p *frameworkProvider) Metadata(_ context.Context, _ provider.MetadataRequest, res *provider.MetadataResponse) {
	res.TypeName = "stackweaver"
}

// Schema (a Provider interface function) returns the schema for the Terraform
// block that configures the provider itself.
func (p *frameworkProvider) Schema(_ context.Context, _ provider.SchemaRequest, res *provider.SchemaResponse) {
	res.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"hostname": schema.StringAttribute{
				Description: descriptions["hostname"],
				Optional:    true,
			},
			"token": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: descriptions["token"],
			},
			"organization": schema.StringAttribute{
				Description: descriptions["organization"],
				Optional:    true,
			},
			"ssl_skip_verify": schema.BoolAttribute{
				Description: descriptions["ssl_skip_verify"],
				Optional:    true,
			},
		},
	}
}

// Configure (a Provider interface function) sets up the HCP Terraform client per the
// specified provider configuration block and env vars.
func (p *frameworkProvider) Configure(ctx context.Context, req provider.ConfigureRequest, res *provider.ConfigureResponse) {
	var data FrameworkProviderConfig
	diags := req.Config.Get(ctx, &data)

	res.Diagnostics.Append(diags...)
	if res.Diagnostics.HasError() {
		return
	}

	// TODO: add .IsUnknown() error handling in the case where user passed
	// unresolvable references for provider config values, c.f. what hashicups
	// does around
	// https://github.com/hashicorp/terraform-provider-hashicups-pf/blob/main/hashicups/provider.go#L79

	// Read default organization from environment if it wasn't set in the
	// config. All other env defaults are handled by getClient().
	if data.Organization.IsNull() {
		// Falling back to Getenv will collapse the new type system's handling
		// of null/unknown into a plain zero-value, but that's OK at this point.
		data.Organization = types.StringValue(os.Getenv("TFE_ORGANIZATION"))

		// Override if a default was passed to NewFrameworkProviderWithDefaultOrg.
		// This is primarily for acceptance testing purposes.
		if p.defaultOrgName != nil {
			data.Organization = types.StringValue(*p.defaultOrgName)
		}
	}

	providerClient, err := client.GetClient(data.Hostname.ValueString(), data.Token.ValueString(), data.SSLSkipVerify.ValueBool())
	if err != nil {
		res.Diagnostics.AddError("Failed to initialize HTTP client", err.Error())
		return
	}

	if providerClient.SendAuthenticationWarning() {
		res.Diagnostics.AddWarning("Authentication method has limited TFE provider permissions", "When running in HCP Terraform or Terraform Enterprise, the current authentication method may not have sufficient permissions for all TFE provider operations. Data sources and plans may work, but resource create, update, or delete operations can fail. To avoid this, authenticate using the provider token argument or the TFE_TOKEN environment variable.")
	}

	configuredClient := ConfiguredClient{
		Client:       providerClient.TfeClient,
		Organization: data.Organization.ValueString(),
		Stackweaver:  newNativeClient(data.Hostname.ValueString(), data.Token.ValueString(), data.SSLSkipVerify.ValueBool()),
	}

	res.DataSourceData = configuredClient
	res.ResourceData = configuredClient
	res.EphemeralResourceData = configuredClient
	res.ActionData = configuredClient
}

func (p *frameworkProvider) Actions(ctx context.Context) []func() action.Action {
	return []func() action.Action{
		NewQueryRunAction,
	}
}

// frameworkDataSources is the supported (kept) set of plugin-framework data
// sources, each producing its primary stackweaver_* type name (via the
// provider's "stackweaver" ProviderTypeName). Unsupported upstream data sources
// are intentionally unregistered here; their source files remain in the tree so
// upstream syncs still diff cleanly (see alias.go / plan.md §2-3).
func (p *frameworkProvider) frameworkDataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewCurrentUserDataSource,
		NewOrganizationRunTaskDataSource,
		NewOrganizationRunTaskGlobalSettingsDataSource,
		NewOutputsDataSource,
		NewProjectDataSource,
		NewProjectsDataSource,
		NewRegistryGPGKeyDataSource,
		NewRegistryGPGKeysDataSource,
		NewRegistryProviderDataSource,
		NewRegistryProvidersDataSource,
		NewVariablesDataSource,
		NewWorkspaceRunTaskDataSource,
		// Native Stackweaver data sources (stackweaver_* only, no tfe_ alias).
		NewRunnersDataSource,
		NewVCSRepositoriesDataSource,
		NewVCSRepositoryBranchesDataSource,
		NewVCSYamlFilesDataSource,
		NewAnsibleVCSPlaybookFilesDataSource,
		NewAnsibleInventorySyncsDataSource,
		NewAnsibleWorkflowJobDataSource,
		NewAnsibleCollectionsDataSource,
		NewAnsibleAdHocModulesDataSource,
		NewWebhookEventsDataSource,
		// Native runner surface (stackweaver_* only, no tfe_ alias).
		NewIdentityBindingDataSource,
		NewAnsibleInventoryDataSource,
		NewPullSecretDataSource,
		NewRunImageDataSource,
		NewHostedCapacityDataSource,
		NewOrganizationStorageDataSource,
		NewOrganizationUsageDataSource,
		NewEffectiveSettingsDataSource,
		NewPlatformAdminsDataSource,
		NewPlatformSettingsDataSource,
		NewVCSConnectionDataSource,
		NewVCSConnectionHealthDataSource,
		NewWorkItemDataSource,
		NewWorkItemsDataSource,
		NewRunPlacementDataSource,
		// Private Git module credentials (stackweaver_* only, no tfe_ alias).
		NewGitCredentialDataSource,
		NewAnsibleCredentialTypeDataSource,
		// Private registry storage and provider versions (stackweaver_* only, no tfe_ alias).
		NewRegistryStorageDataSource,
		NewRegistryProviderVersionsDataSource,
	}
}

func (p *frameworkProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	// Register each kept data source under its primary stackweaver_* name plus a
	// tfe_* alias (aliasDataSourceFactories, defined in alias.go).
	return append(p.frameworkDataSources(), aliasDataSourceFactories()...)
}

// frameworkResources is the supported (kept) set of plugin-framework resources.
// See frameworkDataSources for the strip/alias rationale.
func (p *frameworkProvider) frameworkResources() []func() resource.Resource {
	return []func() resource.Resource{
		NewAuditTrailTokenResource,
		NewOrganizationDefaultSettings,
		NewOrganizationRunTaskGlobalSettingsResource,
		NewOrganizationRunTaskResource,
		NewProjectResource,
		NewRegistryGPGKeyResource,
		NewRegistryProviderResource,
		NewSSHKey,
		NewResourceVariable,
		NewResourceWorkspaceSettings,
		NewTeamNotificationConfigurationResource,
		NewWorkspaceRunTaskResource,
		NewNotificationConfigurationResource,
		NewProjectNotificationConfigurationResource,
		NewTeamTokenResource,
		NewProjectSettingsResource,
		NewTerraformVersionResource,
		NewAWSOIDCConfigurationResource,
		NewGCPOIDCConfigurationResource,
		NewAzureOIDCConfigurationResource,
		NewVaultOIDCConfigurationResource,
		// Native resources (no terraform-provider-tfe equivalent) are served by
		// the internal/stackweaver client and registered ONLY under their
		// primary stackweaver_* name - they get no tfe_ alias, so they are not
		// added to aliasResourceFactories.
		NewAnsiblePlaybookResource,
		// Native Ansible surface (stackweaver_* only, no tfe_ alias).
		NewAnsibleInventoryResource,
		NewAnsibleHostResource,
		NewAnsibleGroupResource,
		NewAnsibleCredentialResource,
		NewAnsibleCredentialTypeResource,
		NewAnsibleConfigResource,
		NewAnsibleInventorySourceResource,
		NewAnsibleJobTemplateResource,
		NewAnsibleJobTemplateVariableResource,
		NewAnsibleJobTemplateCredentialResource,
		NewAnsibleNotificationTemplateResource,
		NewAnsibleNotificationAttachmentResource,
		NewAnsibleScheduleResource,
		NewAnsibleJobResource,
		// Native runner surface (stackweaver_* only, no tfe_ alias).
		NewIdentityBindingResource,
		NewPullSecretResource,
		NewRunImageResource,
		// Platform administration (stackweaver_* only, no tfe_ alias).
		NewPlatformAdminResource,
		NewAdminOrganizationSettingsResource,
		// Private Git module credentials (stackweaver_* only, no tfe_ alias).
		NewGitCredentialResource,
		// Generic Git connections (stackweaver_* only, no tfe_ alias).
		NewVCSConnectionResource,
		// VCS connection project scope (stackweaver_* only, no tfe_ alias).
		NewVCSConnectionScopeResource,
		// Workspace generator tool (stackweaver_* only, no tfe_ alias).
		NewWorkspacePreparationResource,
	}
}

func (p *frameworkProvider) Resources(ctx context.Context) []func() resource.Resource {
	// Register each kept resource under its primary stackweaver_* name plus a
	// tfe_* alias (aliasResourceFactories, defined in alias.go).
	return append(p.frameworkResources(), aliasResourceFactories()...)
}

func (p *frameworkProvider) EphemeralResources(ctx context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{
		NewAgentTokenEphemeralResource,
		NewOrganizationTokenEphemeralResource,
		NewOutputsEphemeralResource,
		NewTeamTokenEphemeralResource,
		NewAuditTrailTokenEphemeralResource,
		// Native runner surface (stackweaver_* only, no tfe_ alias).
		NewAgentPoolJITTokenEphemeralResource,
	}
}
