// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Looks an identity binding up by
// name across the organization, narrowed by agent pool or to the hosted binding.
var (
	_ datasource.DataSource                     = &dataSourceStackweaverIdentityBinding{}
	_ datasource.DataSourceWithConfigure        = &dataSourceStackweaverIdentityBinding{}
	_ datasource.DataSourceWithConfigValidators = &dataSourceStackweaverIdentityBinding{}
)

// NewIdentityBindingDataSource is the factory registered in frameworkDataSources.
func NewIdentityBindingDataSource() datasource.DataSource {
	return &dataSourceStackweaverIdentityBinding{}
}

type dataSourceStackweaverIdentityBinding struct {
	config ConfiguredClient
}

type modelStackweaverIdentityBindingDataSource struct {
	Organization       types.String `tfsdk:"organization"`
	Name               types.String `tfsdk:"name"`
	AgentPoolID        types.String `tfsdk:"agent_pool_id"`
	Hosted             types.Bool   `tfsdk:"hosted"`
	ID                 types.String `tfsdk:"id"`
	Mechanism          types.String `tfsdk:"mechanism"`
	ServiceAccount     types.String `tfsdk:"service_account"`
	Annotations        types.Map    `tfsdk:"annotations"`
	PerJobSA           types.Bool   `tfsdk:"per_job_sa"`
	Reference          types.Bool   `tfsdk:"reference"`
	DeclaredExternally types.Bool   `tfsdk:"declared_externally"`
	ExternalManager    types.String `tfsdk:"external_manager"`
	ObjectPresent      types.Bool   `tfsdk:"object_present"`
	DeploymentManaged  types.Bool   `tfsdk:"deployment_managed"`

	AzureSubscriptionID types.String `tfsdk:"azure_subscription_id"`
}

// applyServer stores binding b with the resource's read mappings, plus hosted and
// deployment_managed.
func (m *modelStackweaverIdentityBindingDataSource) applyServer(b *stackweaver.IdentityBinding) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(b.ID)
	m.AgentPoolID = stringOrNull(b.AgentPoolID)
	m.Name = types.StringValue(b.Name)
	m.Mechanism = types.StringValue(b.Mechanism)
	m.ServiceAccount = types.StringValue(b.ServiceAccount)
	m.Annotations, diags = stringMapOrNull(b.Annotations)
	m.PerJobSA = types.BoolValue(b.PerJobSA)
	m.Reference = types.BoolValue(b.Reference)
	m.DeclaredExternally = types.BoolValue(b.DeclaredExternally)
	m.ExternalManager = stringOrNull(b.ExternalManager)
	m.ObjectPresent = types.BoolPointerValue(b.ObjectPresent)
	m.Hosted = types.BoolValue(b.Hosted)
	m.DeploymentManaged = types.BoolValue(b.DeploymentManaged)
	m.AzureSubscriptionID = stringOrNull(b.AzureSubscriptionID)
	return diags
}

// findIdentityBinding reads every page of the organization's bindings and returns the one named
// name, narrowed to pool poolID when it is set, and by hosted: nil considers every binding, true only
// the hosted capacity's, false only customer pools'. No match, or more than one, is an error; when
// hosted is set and several customer bindings still match, the error asks for agent_pool_id in its
// place, because the two conflict.
func findIdentityBinding(ctx context.Context, svc *stackweaver.IdentityBindingsService, org, name, poolID string, hosted *bool) (*stackweaver.IdentityBinding, error) {
	all, err := svc.ListOrganization(ctx, org)
	if err != nil {
		return nil, fmt.Errorf("listing the identity bindings of organization %q: %w", org, err)
	}
	var matches []*stackweaver.IdentityBinding
	for _, b := range all {
		if b.Name != name || (poolID != "" && b.AgentPoolID != poolID) || (hosted != nil && b.Hosted != *hosted) {
			continue
		}
		matches = append(matches, b)
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("organization %q has no identity binding named %q", org, name)
	case 1:
		return matches[0], nil
	}
	pools := make([]string, 0, len(matches))
	for _, b := range matches {
		switch {
		case b.Hosted:
			pools = append(pools, "hosted")
		case b.AgentPoolName != "":
			pools = append(pools, b.AgentPoolName)
		default:
			pools = append(pools, b.AgentPoolID)
		}
	}
	choose := "set agent_pool_id or hosted to choose one"
	if hosted != nil {
		// hosted already narrowed the lookup and conflicts with agent_pool_id, so only a pool,
		// in its place, can choose among what is left.
		choose = "set agent_pool_id instead of hosted to choose one"
	}
	return nil, fmt.Errorf("organization %q has %d identity bindings named %q, on %s; %s",
		org, len(matches), name, strings.Join(pools, ", "), choose)
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverIdentityBinding) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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
func (d *dataSourceStackweaverIdentityBinding) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_identity_binding"
}

// ConfigValidators implements datasource.DataSourceWithConfigValidators.
func (d *dataSourceStackweaverIdentityBinding) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.Conflicting(path.MatchRoot("agent_pool_id"), path.MatchRoot("hosted")),
	}
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverIdentityBinding) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Looks an identity binding up by name across an organization's agent pools and its hosted capacity.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Description: "The organization's name.",
				Required:    true,
			},
			"name": schema.StringAttribute{
				Description: "The binding's name.",
				Required:    true,
			},
			"agent_pool_id": schema.StringAttribute{
				Description: "The binding's agent pool. Set it to choose among bindings of the same name; conflicts with hosted.",
				Optional:    true,
				Computed:    true,
			},
			"hosted": schema.BoolAttribute{
				Description: "Whether the binding is the hosted capacity's. Set it to choose between a hosted and a customer binding of the same name; conflicts with agent_pool_id.",
				Optional:    true,
				Computed:    true,
			},
			"id":                  schema.StringAttribute{Description: "The binding's id.", Computed: true},
			"mechanism":           schema.StringAttribute{Description: "The workload identity mechanism.", Computed: true},
			"service_account":     schema.StringAttribute{Description: "The Kubernetes ServiceAccount the job pod runs as.", Computed: true},
			"annotations":         schema.MapAttribute{Description: "Annotations on the ServiceAccount.", ElementType: types.StringType, Computed: true},
			"per_job_sa":          schema.BoolAttribute{Description: "Whether each job gets its own clone of the ServiceAccount.", Computed: true},
			"reference":           schema.BoolAttribute{Description: "Whether the ServiceAccount is declared outside Stackweaver.", Computed: true},
			"declared_externally": schema.BoolAttribute{Description: "Whether the binding is declared outside Stackweaver.", Computed: true},
			"external_manager":    schema.StringAttribute{Description: "The tool that declares the binding when it is declared outside Stackweaver.", Computed: true},
			"object_present":      schema.BoolAttribute{Description: "Whether the launcher reports the ServiceAccount present; null until it reports.", Computed: true},
			"deployment_managed":  schema.BoolAttribute{Description: "Whether the binding comes from the deployment's configuration.", Computed: true},

			"azure_subscription_id": schema.StringAttribute{Description: "The Azure subscription that runs, jobs and syncs with the binding get; null when the binding has none.", Computed: true},
		},
	}
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverIdentityBinding) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg modelStackweaverIdentityBindingDataSource
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_identity_binding data sources")
		return
	}
	b, err := findIdentityBinding(ctx, stackweaver.NewIdentityBindingsService(d.config.Stackweaver),
		cfg.Organization.ValueString(), cfg.Name.ValueString(), cfg.AgentPoolID.ValueString(), knownBool(cfg.Hosted))
	if err != nil {
		resp.Diagnostics.AddError("Error reading identity binding", err.Error())
		return
	}
	resp.Diagnostics.Append(cfg.applyServer(b)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, cfg)...)
}
