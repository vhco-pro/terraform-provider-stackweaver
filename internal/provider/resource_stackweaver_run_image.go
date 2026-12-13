// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. A run image is an image an
// organization's OpenTofu runs or Ansible jobs run in. Registered only as stackweaver_run_image.
var (
	_ resource.Resource                = &resourceStackweaverRunImage{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverRunImage{}
	_ resource.ResourceWithImportState = &resourceStackweaverRunImage{}
)

// runImageKinds are the kinds the API accepts.
var runImageKinds = []string{"tofu", "ansible"}

// NewRunImageResource is the factory registered in frameworkResources.
func NewRunImageResource() resource.Resource {
	return &resourceStackweaverRunImage{}
}

type resourceStackweaverRunImage struct {
	config ConfiguredClient
}

type modelStackweaverRunImage struct {
	ID                   types.String `tfsdk:"id"`
	Organization         types.String `tfsdk:"organization"`
	Name                 types.String `tfsdk:"name"`
	Kind                 types.String `tfsdk:"kind"`
	Image                types.String `tfsdk:"image"`
	Digest               types.String `tfsdk:"digest"`
	RegistryCredentialID types.String `tfsdk:"registry_credential_id"`
	Description          types.String `tfsdk:"description"`
}

// applyServer stores the run image ri; unset values read as null. Organization is never taken
// from the response: its relationship carries the organization's UUID, which the routes do not
// accept, so the configured, prior or imported name is kept.
func (m *modelStackweaverRunImage) applyServer(ri *stackweaver.RunImage) {
	m.ID = types.StringValue(ri.ID)
	m.Name = types.StringValue(ri.Name)
	m.Kind = types.StringValue(ri.Kind)
	m.Image = types.StringValue(ri.Image)
	m.Digest = stringOrNull(ri.Digest)
	m.RegistryCredentialID = stringOrNull(ri.RegistryCredentialID)
	m.Description = stringOrNull(ri.Description)
}

// runImageCreateOptions are the attributes a create sends: every configured value.
func runImageCreateOptions(plan modelStackweaverRunImage) stackweaver.RunImageOptions {
	return stackweaver.RunImageOptions{
		Name:                 plan.Name.ValueStringPointer(),
		Kind:                 plan.Kind.ValueStringPointer(),
		Image:                plan.Image.ValueStringPointer(),
		Digest:               knownString(plan.Digest),
		RegistryCredentialID: knownString(plan.RegistryCredentialID),
		Description:          knownString(plan.Description),
	}
}

// runImageUpdateOptions are the attributes an update sends: only those that changed, a removed
// value sending "".
func runImageUpdateOptions(plan, state modelStackweaverRunImage) stackweaver.RunImageOptions {
	return stackweaver.RunImageOptions{
		Name:                 diffString(plan.Name, state.Name),
		Kind:                 diffString(plan.Kind, state.Kind),
		Image:                diffString(plan.Image, state.Image),
		Digest:               diffString(plan.Digest, state.Digest),
		RegistryCredentialID: diffString(plan.RegistryCredentialID, state.RegistryCredentialID),
		Description:          diffString(plan.Description, state.Description),
	}
}

// parseRunImageImportID splits a run image import ID, <organization>/<run image id>.
func parseRunImageImportID(id string) (org, runImageID string, err error) {
	parts := strings.Split(id, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("the run image import ID must be <organization>/<run image id>, got %q", id)
	}
	return parts[0], parts[1], nil
}

// runImageInOrganization fails, naming both values, when run image id is not among the run images
// of organization org.
func runImageInOrganization(ctx context.Context, svc *stackweaver.RunImagesService, org, id string) error {
	images, err := svc.List(ctx, org)
	if err != nil {
		return fmt.Errorf("listing the run images of organization %q: %w", org, err)
	}
	for _, ri := range images {
		if ri.ID == id {
			return nil
		}
	}
	return fmt.Errorf("organization %q has no run image %q", org, id)
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverRunImage) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverRunImage) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_run_image"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverRunImage) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	nonEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	resp.Schema = schema.Schema{
		Description: "A run image: an image an organization's OpenTofu runs or Ansible jobs run in.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The run image's id.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"organization": schema.StringAttribute{
				Description:   "The name of the organization the run image belongs to. Changing it replaces the run image.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Description: "The run image's name.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"kind": schema.StringAttribute{
				Description:   "The engine the image runs: tofu or ansible. Changing it replaces the run image.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.OneOf(runImageKinds...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"image": schema.StringAttribute{
				Description: "The image reference with an optional tag; pin it with digest.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"digest": schema.StringAttribute{
				Description: "The image digest, sha256:<64 lowercase hex characters>. Remove the argument to clear it.",
				Optional:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"registry_credential_id": schema.StringAttribute{
				Description: "The registry credential the image is pulled with. Remove the argument to clear it.",
				Optional:    true,
				Validators:  []validator.String{canonicalID()},
			},
			"description": schema.StringAttribute{
				Description: "A description of the run image. Remove the argument to clear it.",
				Optional:    true,
				Validators:  nonEmpty,
			},
		},
	}
}

func (r *resourceStackweaverRunImage) service() (*stackweaver.RunImagesService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_run_image resources")
	}
	return stackweaver.NewRunImagesService(r.config.Stackweaver), nil
}

// Create implements resource.Resource.
func (r *resourceStackweaverRunImage) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverRunImage
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	ri, err := svc.Create(ctx, plan.Organization.ValueString(), runImageCreateOptions(plan))
	if err != nil {
		resp.Diagnostics.AddError("Error creating run image", err.Error())
		return
	}
	plan.applyServer(ri)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverRunImage) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverRunImage
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	ri, err := svc.Read(ctx, state.ID.ValueString())
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading run image", err.Error())
		return
	}
	state.applyServer(ri)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverRunImage) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state modelStackweaverRunImage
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
	ri, err := svc.Update(ctx, state.ID.ValueString(), runImageUpdateOptions(plan, state))
	if err != nil {
		resp.Diagnostics.AddError("Error updating run image", err.Error())
		return
	}
	plan.applyServer(ri)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverRunImage) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverRunImage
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
		resp.Diagnostics.AddError("Error deleting run image", err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState: the import ID is
// <organization>/<run image id>, because a read cannot recover the organization's name. The id
// must be among the organization's run images.
func (r *resourceStackweaverRunImage) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	org, id, err := parseRunImageImportID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing run image", err.Error())
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	if err := runImageInOrganization(ctx, svc, org, id); err != nil {
		resp.Diagnostics.AddError("Error importing run image", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), org)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
