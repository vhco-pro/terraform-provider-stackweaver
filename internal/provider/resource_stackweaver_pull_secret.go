// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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

// Native resource - no terraform-provider-tfe equivalent. A pull Secret is the registry Secret a
// customer agent pool pulls run images with. Registered only as stackweaver_pull_secret.
var (
	_ resource.Resource                = &resourceStackweaverPullSecret{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverPullSecret{}
	_ resource.ResourceWithImportState = &resourceStackweaverPullSecret{}
)

// NewPullSecretResource is the factory registered in frameworkResources.
func NewPullSecretResource() resource.Resource {
	return &resourceStackweaverPullSecret{}
}

type resourceStackweaverPullSecret struct {
	config ConfiguredClient
}

type modelStackweaverPullSecret struct {
	ID                   types.String `tfsdk:"id"`
	AgentPoolID          types.String `tfsdk:"agent_pool_id"`
	Name                 types.String `tfsdk:"name"`
	SecretName           types.String `tfsdk:"secret_name"`
	Registry             types.String `tfsdk:"registry"`
	RegistryCredentialID types.String `tfsdk:"registry_credential_id"`
	Reference            types.Bool   `tfsdk:"reference"`
	DeclaredExternally   types.Bool   `tfsdk:"declared_externally"`
	ExternalManager      types.String `tfsdk:"external_manager"`
	ObjectPresent        types.Bool   `tfsdk:"object_present"`
}

// applyServer stores the pull Secret p; an unset credential, an empty external manager and an
// unreported object read as null.
func (m *modelStackweaverPullSecret) applyServer(p *stackweaver.PullSecret) {
	m.ID = types.StringValue(p.ID)
	if p.AgentPoolID != "" {
		m.AgentPoolID = types.StringValue(p.AgentPoolID)
	}
	m.Name = types.StringValue(p.Name)
	m.SecretName = types.StringValue(p.SecretName)
	m.Registry = types.StringValue(p.Registry)
	m.RegistryCredentialID = stringOrNull(p.RegistryCredentialID)
	m.Reference = types.BoolValue(p.Reference)
	m.DeclaredExternally = types.BoolValue(p.DeclaredExternally)
	m.ExternalManager = stringOrNull(p.ExternalManager)
	m.ObjectPresent = types.BoolPointerValue(p.ObjectPresent)
}

// pullSecretCreateOptions are the attributes a create sends: every configured value.
func pullSecretCreateOptions(plan modelStackweaverPullSecret) stackweaver.PullSecretOptions {
	return stackweaver.PullSecretOptions{
		Name:                 plan.Name.ValueStringPointer(),
		SecretName:           plan.SecretName.ValueStringPointer(),
		Registry:             plan.Registry.ValueStringPointer(),
		RegistryCredentialID: knownString(plan.RegistryCredentialID),
		Reference:            knownBool(plan.Reference),
	}
}

// pullSecretUpdateOptions are the attributes an update sends: only those that changed, a removed
// credential sending "".
func pullSecretUpdateOptions(plan, state modelStackweaverPullSecret) stackweaver.PullSecretOptions {
	return stackweaver.PullSecretOptions{
		Name:                 diffString(plan.Name, state.Name),
		SecretName:           diffString(plan.SecretName, state.SecretName),
		Registry:             diffString(plan.Registry, state.Registry),
		RegistryCredentialID: diffString(plan.RegistryCredentialID, state.RegistryCredentialID),
		Reference:            changedBool(plan.Reference, state.Reference),
	}
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverPullSecret) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverPullSecret) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_pull_secret"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverPullSecret) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A pull Secret: the Kubernetes registry Secret a customer agent pool pulls run images with.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The pull Secret's id.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"agent_pool_id": schema.StringAttribute{
				Description:   "The agent pool the pull Secret belongs to. Changing it replaces the pull Secret.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{canonicalID()},
			},
			"name": schema.StringAttribute{
				Description: "The pull Secret's name in Stackweaver.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"secret_name": schema.StringAttribute{
				Description: "The Kubernetes Secret's name.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"registry": schema.StringAttribute{
				Description: "The registry host, such as ghcr.io or registry.example:5000.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"registry_credential_id": schema.StringAttribute{
				Description: "The registry credential Stackweaver builds the Secret from; required unless reference is true. Remove the argument to clear it.",
				Optional:    true,
				Validators:  []validator.String{canonicalID(), stringvalidator.LengthAtLeast(1)},
			},
			"reference": schema.BoolAttribute{
				Description: "Whether the Secret is declared outside Stackweaver, which then only refers to it. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"declared_externally": schema.BoolAttribute{
				Description:   "Whether the pull Secret is declared outside Stackweaver.",
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"external_manager": schema.StringAttribute{
				Description:   "The tool that declares the pull Secret when it is declared outside Stackweaver.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"object_present": schema.BoolAttribute{
				Description: "Whether the pool's launcher reports the Secret present; null until it reports.",
				Computed:    true,
			},
		},
	}
}

var _ resource.ResourceWithValidateConfig = &resourceStackweaverPullSecret{}

// createdWithoutRegistryRefusal is the API's refusal of a created pull Secret without a registry credential.
const createdWithoutRegistryRefusal = "a pull Secret Stackweaver creates needs registry-credential-id, a registry credential; set reference to use a Secret declared elsewhere"

// pullSecretCredentialError states the API's rule that a pull Secret Stackweaver creates (reference
// false or unset) needs registry_credential_id, or returns "". Unknown values are not judged.
func pullSecretCredentialError(reference types.Bool, credential types.String) string {
	if reference.IsUnknown() || credential.IsUnknown() || reference.ValueBool() || !credential.IsNull() {
		return ""
	}
	return createdWithoutRegistryRefusal + ". Set registry_credential_id, or set reference = true to remove it."
}

// ValidateConfig refuses at plan a created pull Secret without a registry credential, which the API
// would refuse on create, and on an update that removes the credential (R-9 F-08).
func (r *resourceStackweaverPullSecret) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var reference types.Bool
	var credential types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("reference"), &reference)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("registry_credential_id"), &credential)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if msg := pullSecretCredentialError(reference, credential); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("registry_credential_id"), "Missing registry credential", msg)
	}
}

func (r *resourceStackweaverPullSecret) service() (*stackweaver.PullSecretsService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_pull_secret resources")
	}
	return stackweaver.NewPullSecretsService(r.config.Stackweaver), nil
}

// Create implements resource.Resource.
func (r *resourceStackweaverPullSecret) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverPullSecret
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	p, err := svc.Create(ctx, plan.AgentPoolID.ValueString(), pullSecretCreateOptions(plan))
	if err != nil {
		resp.Diagnostics.AddError("Error creating pull Secret", err.Error())
		return
	}
	plan.applyServer(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverPullSecret) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverPullSecret
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	p, err := svc.Read(ctx, state.ID.ValueString())
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading pull Secret", err.Error())
		return
	}
	state.applyServer(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverPullSecret) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state modelStackweaverPullSecret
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
	p, err := svc.Update(ctx, state.ID.ValueString(), pullSecretUpdateOptions(plan, state))
	if err != nil {
		resp.Diagnostics.AddError("Error updating pull Secret", err.Error())
		return
	}
	plan.applyServer(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverPullSecret) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverPullSecret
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
		resp.Diagnostics.AddError("Error deleting pull Secret", err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState: the import ID is the pull Secret's id.
func (r *resourceStackweaverPullSecret) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
