// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads one UTC month of usage for an
// organization (GET /organizations/:name/usage, JSON:API type usage-summaries).
var (
	_ datasource.DataSource              = &dataSourceStackweaverOrganizationUsage{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverOrganizationUsage{}
)

// NewOrganizationUsageDataSource is the factory registered in frameworkDataSources.
func NewOrganizationUsageDataSource() datasource.DataSource {
	return &dataSourceStackweaverOrganizationUsage{}
}

type dataSourceStackweaverOrganizationUsage struct {
	config ConfiguredClient
}

type modelStackweaverOrganizationUsage struct {
	ID               types.String `tfsdk:"id"`
	Organization     types.String `tfsdk:"organization"`
	OrganizationName types.String `tfsdk:"organization_name"`
	Month            types.String `tfsdk:"month"`
	MemberCount      types.Int64  `tfsdk:"member_count"`
	Hosted           types.Object `tfsdk:"hosted"`
	Own              types.Object `tfsdk:"own"`
}

// organizationUsageNumberPrecision matches Terraform's number literal precision so large integer
// and decimal second totals are preserved without 64-bit floating-point rounding.
const organizationUsageNumberPrecision = 512

func organizationUsageCapacityAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"runs":    types.Int64Type,
		"jobs":    types.Int64Type,
		"syncs":   types.Int64Type,
		"seconds": types.NumberType,
		"minutes": types.Int64Type,
	}
}

func organizationUsageCapacitySchema(description, capacityLabel string) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Computed:    true,
		Description: description,
		Attributes: map[string]schema.Attribute{
			"runs": schema.Int64Attribute{
				Computed:    true,
				Description: fmt.Sprintf("Number of distinct Terraform or OpenTofu runs with at least one execution ending in the month on %s.", capacityLabel),
			},
			"jobs": schema.Int64Attribute{
				Computed:    true,
				Description: fmt.Sprintf("Number of distinct Ansible jobs with at least one execution ending in the month on %s.", capacityLabel),
			},
			"syncs": schema.Int64Attribute{
				Computed:    true,
				Description: fmt.Sprintf("Number of distinct sync work items with at least one execution ending in the month on %s.", capacityLabel),
			},
			"seconds": schema.NumberAttribute{
				Computed:    true,
				Description: fmt.Sprintf("Total launcher execution time in seconds for executions ending in the month on %s.", capacityLabel),
			},
			"minutes": schema.Int64Attribute{
				Computed:    true,
				Description: fmt.Sprintf("Total launcher execution time in minutes on %s, calculated by summing the month's seconds and rounding up once.", capacityLabel),
			},
		},
	}
}

func organizationUsageSecondsValue(n *json.Number) (types.Number, diag.Diagnostics) {
	if n == nil {
		return types.NumberNull(), nil
	}
	f, _, err := big.ParseFloat(n.String(), 10, organizationUsageNumberPrecision, big.ToNearestEven)
	if err != nil || f.IsInf() {
		var diags diag.Diagnostics
		diags.AddError("Invalid organization usage seconds", fmt.Sprintf("cannot represent %q as a Terraform number", n.String()))
		return types.NumberNull(), diags
	}
	return types.NumberValue(f), nil
}

func organizationUsageCapacityObject(c *stackweaver.OrganizationUsageCapacity) (types.Object, diag.Diagnostics) {
	if c == nil {
		return types.ObjectNull(organizationUsageCapacityAttrTypes()), nil
	}
	seconds, diags := organizationUsageSecondsValue(c.Seconds)
	if diags.HasError() {
		return types.ObjectNull(organizationUsageCapacityAttrTypes()), diags
	}
	obj, objDiags := types.ObjectValue(organizationUsageCapacityAttrTypes(), map[string]attr.Value{
		"runs":    types.Int64PointerValue(c.Runs),
		"jobs":    types.Int64PointerValue(c.Jobs),
		"syncs":   types.Int64PointerValue(c.Syncs),
		"seconds": seconds,
		"minutes": types.Int64PointerValue(c.Minutes),
	})
	diags.Append(objDiags...)
	return obj, diags
}

// Metadata implements datasource.DataSource.
func (d *dataSourceStackweaverOrganizationUsage) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_usage"
}

// Schema implements datasource.DataSource.
func (d *dataSourceStackweaverOrganizationUsage) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads one UTC month of usage for an organization: runs, Ansible jobs, syncs, execution seconds and rounded-up minutes on hosted and own launchers, and the present member count.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:    true,
				Description: "Name of the organization.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"month": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "UTC calendar month in YYYY-MM format. Defaults to the current UTC month when omitted.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The organization's UUID.",
			},
			"organization_name": schema.StringAttribute{
				Computed:    true,
				Description: "Name of the organization as reported in the usage summary.",
			},
			"member_count": schema.Int64Attribute{
				Computed:    true,
				Description: "Present number of members in the organization.",
			},
			"hosted": organizationUsageCapacitySchema(
				"Usage on hosted launchers for the month. Null when the API returns null.",
				"hosted launchers",
			),
			"own": organizationUsageCapacitySchema(
				"Usage on the organization's own launchers for the month. Null when the API returns null.",
				"the organization's own launchers",
			),
		},
	}
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *dataSourceStackweaverOrganizationUsage) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

// Read implements datasource.DataSource.
func (d *dataSourceStackweaverOrganizationUsage) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m modelStackweaverOrganizationUsage
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "the provider must be configured with a hostname and token to read stackweaver_organization_usage")
		return
	}
	org := m.Organization.ValueString()
	if org == "" {
		resp.Diagnostics.AddAttributeError(path.Root("organization"), "Invalid organization", "organization must not be empty.")
		return
	}
	var month string
	if !m.Month.IsNull() && !m.Month.IsUnknown() {
		month = m.Month.ValueString()
		if month == "" {
			resp.Diagnostics.AddAttributeError(path.Root("month"), "Invalid month", "month must be in YYYY-MM format, or omitted for the current UTC month.")
			return
		}
	}

	usage, err := stackweaver.NewOrganizationUsageService(d.config.Stackweaver).Read(ctx, org, month)
	if err != nil {
		resp.Diagnostics.AddError("Error reading organization usage", fmt.Sprintf("organization %q: %s", org, err))
		return
	}

	if month != "" && usage.Month != month {
		resp.Diagnostics.AddError("Unexpected organization usage month", fmt.Sprintf("requested month %q, but the API returned %q", month, usage.Month))
		return
	}

	hosted, diags := organizationUsageCapacityObject(usage.Hosted)
	resp.Diagnostics.Append(diags...)
	own, diags := organizationUsageCapacityObject(usage.Own)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	state := modelStackweaverOrganizationUsage{
		ID:               types.StringValue(usage.ID),
		Organization:     m.Organization,
		OrganizationName: types.StringValue(usage.OrganizationName),
		Month:            types.StringValue(usage.Month),
		MemberCount:      types.Int64PointerValue(usage.MemberCount),
		Hosted:           hosted,
		Own:              own,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
