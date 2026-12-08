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

// Native data source - no terraform-provider-tfe equivalent. Finds a run image by id or name
// within an organization's run images, so its organization equals the resource's.
var (
	_ datasource.DataSource                     = &dataSourceStackweaverRunImage{}
	_ datasource.DataSourceWithConfigure        = &dataSourceStackweaverRunImage{}
	_ datasource.DataSourceWithConfigValidators = &dataSourceStackweaverRunImage{}
)

// NewRunImageDataSource is the factory registered in frameworkDataSources.
func NewRunImageDataSource() datasource.DataSource {
	return &dataSourceStackweaverRunImage{}
}

type dataSourceStackweaverRunImage struct {
	config ConfiguredClient
}

type modelStackweaverRunImageDataSource struct {
	Organization         types.String `tfsdk:"organization"`
	ID                   types.String `tfsdk:"id"`
	Name                 types.String `tfsdk:"name"`
	Kind                 types.String `tfsdk:"kind"`
	Image                types.String `tfsdk:"image"`
	Digest               types.String `tfsdk:"digest"`
	RegistryCredentialID types.String `tfsdk:"registry_credential_id"`
	Description          types.String `tfsdk:"description"`
}

// applyServer stores run image ri with the resource's read mappings; organization stays the
// configured name.
func (m *modelStackweaverRunImageDataSource) applyServer(ri *stackweaver.RunImage) {
	m.ID = types.StringValue(ri.ID)
	m.Name = types.StringValue(ri.Name)
	m.Kind = types.StringValue(ri.Kind)
	m.Image = types.StringValue(ri.Image)
	m.Digest = stringOrNull(ri.Digest)
	m.RegistryCredentialID = stringOrNull(ri.RegistryCredentialID)
	m.Description = stringOrNull(ri.Description)
}

// findRunImage finds the run image with id, or named name when id is empty, among every page of
// organization org's run images.
func findRunImage(ctx context.Context, svc *stackweaver.RunImagesService, org, id, name string) (*stackweaver.RunImage, error) {
	all, err := svc.List(ctx, org)
	if err != nil {
		return nil, fmt.Errorf("listing the run images of organization %q: %w", org, err)
	}
	var matches []*stackweaver.RunImage
	for _, ri := range all {
		if (id != "" && ri.ID == id) || (id == "" && ri.Name == name) {
			matches = append(matches, ri)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) == 0 && id != "":
		return nil, fmt.Errorf("organization %q has no run image %q", org, id)
	case len(matches) == 0:
		return nil, fmt.Errorf("organization %q has no run image named %q", org, name)
	}
	return nil, fmt.Errorf("organization %q has %d run images named %q; look it up by id", org, len(matches), name)
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverRunImage) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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
func (d *dataSourceStackweaverRunImage) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_run_image"
}

// ConfigValidators implements datasource.DataSourceWithConfigValidators: an id or a name.
func (d *dataSourceStackweaverRunImage) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverRunImage) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Finds a run image by id or name within an organization.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Description: "The organization's name, for both lookup forms.",
				Required:    true,
			},
			"id": schema.StringAttribute{
				Description: "The run image's id. Set it or name.",
				Optional:    true,
				Computed:    true,
			},
			"name": schema.StringAttribute{
				Description: "The run image's name. Set it or id.",
				Optional:    true,
				Computed:    true,
			},
			"kind":                   schema.StringAttribute{Description: "The engine the image runs: tofu or ansible.", Computed: true},
			"image":                  schema.StringAttribute{Description: "The image reference.", Computed: true},
			"digest":                 schema.StringAttribute{Description: "The image digest.", Computed: true},
			"registry_credential_id": schema.StringAttribute{Description: "The registry credential the image is pulled with.", Computed: true},
			"description":            schema.StringAttribute{Description: "The run image's description.", Computed: true},
		},
	}
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverRunImage) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg modelStackweaverRunImageDataSource
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_run_image data sources")
		return
	}
	ri, err := findRunImage(ctx, stackweaver.NewRunImagesService(d.config.Stackweaver),
		cfg.Organization.ValueString(), cfg.ID.ValueString(), cfg.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading run image", err.Error())
		return
	}
	cfg.applyServer(ri)
	resp.Diagnostics.Append(resp.State.Set(ctx, cfg)...)
}
