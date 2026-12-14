// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads the effective settings of a
// workspace, job template, inventory source or inventory: each setting's resolved value and the
// level it came from.
var (
	_ datasource.DataSource              = &dataSourceStackweaverEffectiveSettings{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverEffectiveSettings{}
)

// effectiveSettingsObjects maps each object kind to the path prefix of its objects.
var effectiveSettingsObjects = map[string]string{
	"workspace":        "/workspaces/",
	"job_template":     "/ansible/job-templates/",
	"inventory_source": "/ansible/inventory-sources/",
	"inventory":        "/ansible/inventories/",
}

// NewEffectiveSettingsDataSource is the factory registered in frameworkDataSources.
func NewEffectiveSettingsDataSource() datasource.DataSource {
	return &dataSourceStackweaverEffectiveSettings{}
}

type dataSourceStackweaverEffectiveSettings struct {
	config ConfiguredClient
}

type modelStackweaverEffectiveSettings struct {
	Object   types.String `tfsdk:"object"`
	ID       types.String `tfsdk:"id"`
	Settings types.Map    `tfsdk:"settings"`
}

// effectiveSettingAttrTypes is the object type of one setting.
var effectiveSettingAttrTypes = map[string]attr.Type{"value": types.StringType, "level": types.StringType}

// Metadata implements datasource.DataSource.
func (d *dataSourceStackweaverEffectiveSettings) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_effective_settings"
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverEffectiveSettings) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads the effective settings of a workspace, job template, inventory source or inventory: each setting's resolved value and the level it came from.",
		Attributes: map[string]schema.Attribute{
			"object": schema.StringAttribute{
				Description: "Kind of object: workspace, job_template, inventory_source or inventory.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.OneOf("workspace", "job_template", "inventory_source", "inventory")},
			},
			"id": schema.StringAttribute{
				Description: "ID of the object.",
				Required:    true,
			},
			"settings": schema.MapNestedAttribute{
				Description: "The settings Stackweaver resolves for the object, by setting name in snake case (for example run_timeout or identity_binding_id). An inventory has only identity_binding_id.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"value": schema.StringAttribute{Description: "The resolved value; numbers in decimal, empty when unset.", Computed: true},
						"level": schema.StringAttribute{Description: "The level the value came from, such as workspace, project, organization or deployment.", Computed: true},
					},
				},
			},
		},
	}
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverEffectiveSettings) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected data source configure type",
			fmt.Sprintf("Expected ConfiguredClient, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	d.config = c
}

// effectiveSettingValue renders a setting's raw JSON value as a string: a string as itself, a
// number in decimal, a boolean as true or false, and null as "".
func effectiveSettingValue(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverEffectiveSettings) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m modelStackweaverEffectiveSettings
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_effective_settings")
		return
	}
	prefix, ok := effectiveSettingsObjects[m.Object.ValueString()]
	if !ok {
		resp.Diagnostics.AddError("Unknown object", fmt.Sprintf("object %q is not one of workspace, job_template, inventory_source or inventory", m.Object.ValueString()))
		return
	}
	settings, err := stackweaver.NewRunnerSettingsService(d.config.Stackweaver).ReadEffectiveSettings(ctx, prefix+url.PathEscape(m.ID.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("Error reading effective settings", fmt.Sprintf("%s %s: %s", m.Object.ValueString(), m.ID.ValueString(), err))
		return
	}
	elems := make(map[string]attr.Value, len(settings))
	for name, s := range settings {
		v, diags := types.ObjectValue(effectiveSettingAttrTypes, map[string]attr.Value{
			"value": types.StringValue(effectiveSettingValue(s.Value)),
			"level": stringOrNull(s.Level),
		})
		resp.Diagnostics.Append(diags...)
		elems[strings.ReplaceAll(name, "-", "_")] = v
	}
	settingsMap, diags := types.MapValue(types.ObjectType{AttrTypes: effectiveSettingAttrTypes}, elems)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.Settings = settingsMap
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
