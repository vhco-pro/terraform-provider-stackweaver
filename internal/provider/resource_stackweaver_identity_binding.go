// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. An identity binding names the pod
// identity a customer agent pool offers its jobs. Registered only as
// stackweaver_identity_binding (no tfe_ alias).
var (
	_ resource.Resource                = &resourceStackweaverIdentityBinding{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverIdentityBinding{}
	_ resource.ResourceWithImportState = &resourceStackweaverIdentityBinding{}

	_ resource.ResourceWithValidateConfig = &resourceStackweaverIdentityBinding{}
)

// identityMechanisms are the mechanisms the API accepts.
var identityMechanisms = []string{"aws-irsa", "aws-pod-identity", azureWorkloadIdentity, "gcp-workload-identity"}

// azureWorkloadIdentity is the one mechanism whose bindings take a subscription.
const azureWorkloadIdentity = "azure-workload-identity"

// azureSubscriptionRegexp is a subscription ID as Stackweaver accepts it, in either case.
var azureSubscriptionRegexp = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// NewIdentityBindingResource is the factory registered in frameworkResources.
func NewIdentityBindingResource() resource.Resource {
	return &resourceStackweaverIdentityBinding{}
}

type resourceStackweaverIdentityBinding struct {
	config ConfiguredClient
}

type modelStackweaverIdentityBinding struct {
	ID                 types.String `tfsdk:"id"`
	AgentPoolID        types.String `tfsdk:"agent_pool_id"`
	Name               types.String `tfsdk:"name"`
	Mechanism          types.String `tfsdk:"mechanism"`
	ServiceAccount     types.String `tfsdk:"service_account"`
	Annotations        types.Map    `tfsdk:"annotations"`
	PerJobSA           types.Bool   `tfsdk:"per_job_sa"`
	Reference          types.Bool   `tfsdk:"reference"`
	DeclaredExternally types.Bool   `tfsdk:"declared_externally"`
	ExternalManager    types.String `tfsdk:"external_manager"`
	ObjectPresent      types.Bool   `tfsdk:"object_present"`

	AzureSubscriptionID types.String `tfsdk:"azure_subscription_id"`
}

// applyServer stores the binding b; an empty annotations map, external manager or subscription and an
// unreported object read as null.
func (m *modelStackweaverIdentityBinding) applyServer(b *stackweaver.IdentityBinding) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(b.ID)
	if b.AgentPoolID != "" {
		m.AgentPoolID = types.StringValue(b.AgentPoolID)
	}
	m.Name = types.StringValue(b.Name)
	m.Mechanism = types.StringValue(b.Mechanism)
	m.ServiceAccount = types.StringValue(b.ServiceAccount)
	m.Annotations, diags = stringMapOrNull(b.Annotations)
	m.PerJobSA = types.BoolValue(b.PerJobSA)
	m.Reference = types.BoolValue(b.Reference)
	m.DeclaredExternally = types.BoolValue(b.DeclaredExternally)
	m.ExternalManager = stringOrNull(b.ExternalManager)
	m.ObjectPresent = types.BoolPointerValue(b.ObjectPresent)
	m.AzureSubscriptionID = stringOrNull(b.AzureSubscriptionID)
	return diags
}

// identityBindingCreateOptions are the attributes a create sends: every configured value.
func identityBindingCreateOptions(ctx context.Context, plan modelStackweaverIdentityBinding) (stackweaver.IdentityBindingOptions, diag.Diagnostics) {
	o := stackweaver.IdentityBindingOptions{
		Name:           plan.Name.ValueStringPointer(),
		Mechanism:      plan.Mechanism.ValueStringPointer(),
		ServiceAccount: plan.ServiceAccount.ValueStringPointer(),
		PerJobSA:       knownBool(plan.PerJobSA),
		Reference:      knownBool(plan.Reference),

		AzureSubscriptionID: knownString(plan.AzureSubscriptionID),
	}
	var diags diag.Diagnostics
	if !plan.Annotations.IsNull() && !plan.Annotations.IsUnknown() {
		a := map[string]string{}
		diags = plan.Annotations.ElementsAs(ctx, &a, false)
		o.Annotations = &a
	}
	return o, diags
}

// identityBindingUpdateOptions are the attributes an update sends: only those that changed, a
// removal counting as a change and sending the empty value.
func identityBindingUpdateOptions(ctx context.Context, plan, state modelStackweaverIdentityBinding) (stackweaver.IdentityBindingOptions, diag.Diagnostics) {
	o := stackweaver.IdentityBindingOptions{
		Name:           diffString(plan.Name, state.Name),
		Mechanism:      diffString(plan.Mechanism, state.Mechanism),
		ServiceAccount: diffString(plan.ServiceAccount, state.ServiceAccount),
		PerJobSA:       changedBool(plan.PerJobSA, state.PerJobSA),
		Reference:      changedBool(plan.Reference, state.Reference),

		AzureSubscriptionID: diffString(plan.AzureSubscriptionID, state.AzureSubscriptionID),
	}
	var diags diag.Diagnostics
	if !plan.Annotations.Equal(state.Annotations) && !plan.Annotations.IsUnknown() {
		a := map[string]string{}
		if !plan.Annotations.IsNull() {
			diags = plan.Annotations.ElementsAs(ctx, &a, false)
		}
		o.Annotations = &a
	}
	return o, diags
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverIdentityBinding) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected resource Configure type",
			fmt.Sprintf("Expected provider.ConfiguredClient, got %T. This is a bug in the provider, so please report it on GitHub.", req.ProviderData),
		)
		return
	}
	r.config = client
}

// Metadata implements resource.Resource.
func (r *resourceStackweaverIdentityBinding) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_identity_binding"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverIdentityBinding) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "An identity binding: the Kubernetes ServiceAccount and cloud workload identity a customer agent pool offers its jobs.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The identity binding's id.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"agent_pool_id": schema.StringAttribute{
				Description:   "The agent pool the binding belongs to. Changing it replaces the binding.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{canonicalID()},
			},
			"name": schema.StringAttribute{
				Description: "The binding's name, unique within the pool.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"mechanism": schema.StringAttribute{
				Description: "The workload identity mechanism: aws-irsa, aws-pod-identity, azure-workload-identity or gcp-workload-identity.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.OneOf(identityMechanisms...)},
			},
			"service_account": schema.StringAttribute{
				Description: "The Kubernetes ServiceAccount the job pod runs as.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"annotations": schema.MapAttribute{
				Description: "Annotations on the ServiceAccount, such as the Azure client id or the AWS role ARN. Remove the argument to clear them.",
				ElementType: types.StringType,
				Optional:    true,
				Validators:  []validator.Map{mapvalidator.SizeAtLeast(1)},
			},
			"per_job_sa": schema.BoolAttribute{
				Description: "Whether each job gets its own clone of the ServiceAccount. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"reference": schema.BoolAttribute{
				Description: "Whether the ServiceAccount is declared outside Stackweaver, which then only refers to it. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"azure_subscription_id": schema.StringAttribute{
				Description: "The Azure subscription that runs, jobs and syncs with this binding get unless they bring an Azure identity or a subscription of their own. Only for the mechanism azure-workload-identity. Remove the argument to clear it.",
				Optional:    true,
				Validators:  []validator.String{stringvalidator.RegexMatches(azureSubscriptionRegexp, "must be a subscription ID (a UUID)")},
			},
			"declared_externally": schema.BoolAttribute{
				Description:   "Whether the binding is declared outside Stackweaver.",
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"external_manager": schema.StringAttribute{
				Description:   "The tool that declares the binding when it is declared outside Stackweaver.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"object_present": schema.BoolAttribute{
				Description: "Whether the pool's launcher reports the ServiceAccount present; null until it reports.",
				Computed:    true,
			},
		},
	}
}

// ValidateConfig refuses, before a plan, a subscription on a binding of another cloud.
func (r *resourceStackweaverIdentityBinding) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config modelStackweaverIdentityBinding
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Mechanism.IsUnknown() || config.AzureSubscriptionID.ValueString() == "" {
		return
	}
	if config.Mechanism.ValueString() != azureWorkloadIdentity {
		resp.Diagnostics.AddAttributeError(path.Root("azure_subscription_id"), "Setting of an Azure binding",
			"azure_subscription_id applies only to a binding whose mechanism is "+azureWorkloadIdentity+".")
	}
}

func (r *resourceStackweaverIdentityBinding) service() (*stackweaver.IdentityBindingsService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_identity_binding resources")
	}
	return stackweaver.NewIdentityBindingsService(r.config.Stackweaver), nil
}

// Create implements resource.Resource.
func (r *resourceStackweaverIdentityBinding) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverIdentityBinding
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	o, diags := identityBindingCreateOptions(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	b, err := svc.Create(ctx, plan.AgentPoolID.ValueString(), o)
	if err != nil {
		resp.Diagnostics.AddError("Error creating identity binding", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.applyServer(b)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverIdentityBinding) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverIdentityBinding
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	b, err := svc.Read(ctx, state.ID.ValueString())
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading identity binding", err.Error())
		return
	}
	resp.Diagnostics.Append(state.applyServer(b)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverIdentityBinding) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state modelStackweaverIdentityBinding
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	o, diags := identityBindingUpdateOptions(ctx, plan, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	b, err := svc.Update(ctx, state.ID.ValueString(), o)
	if err != nil {
		resp.Diagnostics.AddError("Error updating identity binding", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.applyServer(b)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverIdentityBinding) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverIdentityBinding
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	if err := svc.Delete(ctx, state.ID.ValueString()); err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting identity binding", err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState: the import ID is the binding's id.
func (r *resourceStackweaverIdentityBinding) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// --- helpers shared by the runner resources and data sources ---

// stringMapOrNull is m as a map of strings, or null when m is empty.
func stringMapOrNull(m map[string]string) (types.Map, diag.Diagnostics) {
	if len(m) == 0 {
		return types.MapNull(types.StringType), nil
	}
	return types.MapValueFrom(context.Background(), types.StringType, m)
}

// knownBool is a pointer to v's value, or nil when v is null or unknown.
func knownBool(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueBoolPointer()
}

// knownString is a pointer to v's value, or nil when v is null or unknown.
func knownString(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueStringPointer()
}

// changedString is the value to send for a string that may have changed: nil when it did not,
// "" when it was removed, the new value otherwise.
func diffString(plan, state types.String) *string {
	if plan.Equal(state) || plan.IsUnknown() {
		return nil
	}
	s := plan.ValueString()
	return &s
}

// changedBool is the value to send for a bool that may have changed: nil when it did not, false
// when it was removed, the new value otherwise.
func changedBool(plan, state types.Bool) *bool {
	if plan.Equal(state) || plan.IsUnknown() {
		return nil
	}
	b := plan.ValueBool()
	return &b
}
