// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	pathpkg "path"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Manages the generator tool of one
// workspace (CDK Terrain or a command of your own) through GET and PATCH
// /api/v2/workspaces/:id/preparation. Destroying it removes the tool and every setting that
// belongs to it and leaves the workspace in place.
var (
	_ resource.Resource                   = &resourceStackweaverWorkspacePreparation{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverWorkspacePreparation{}
	_ resource.ResourceWithImportState    = &resourceStackweaverWorkspacePreparation{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverWorkspacePreparation{}
)

// preparationToolCustom is the tool that runs a command of the workspace's own. The API lists the
// tools at GET /api/v2/preparation-tools; this one needs a command and a run image.
const preparationToolCustom = "custom"

// NewWorkspacePreparationResource is the factory registered in frameworkResources.
func NewWorkspacePreparationResource() resource.Resource {
	return &resourceStackweaverWorkspacePreparation{}
}

type resourceStackweaverWorkspacePreparation struct {
	config ConfiguredClient
}

type modelStackweaverWorkspacePreparation struct {
	ID              types.String `tfsdk:"id"`
	WorkspaceID     types.String `tfsdk:"workspace_id"`
	Tool            types.String `tfsdk:"tool"`
	Directory       types.String `tfsdk:"directory"`
	Command         types.String `tfsdk:"command"`
	RunImageID      types.String `tfsdk:"run_image_id"`
	ResolvedCommand types.String `tfsdk:"resolved_command"`
	ResolvedImage   types.String `tfsdk:"resolved_image"`
	Language        types.String `tfsdk:"language"`
}

func (m *modelStackweaverWorkspacePreparation) applyServer(p *stackweaver.WorkspacePreparation) {
	m.ID = types.StringValue(p.ID)
	m.WorkspaceID = types.StringValue(p.ID)
	m.Tool = types.StringValue(p.Tool)
	m.Directory = types.StringValue(p.Directory)
	m.Command = types.StringValue(p.Command)
	m.RunImageID = types.StringNull()
	if p.RunImageID != "" {
		m.RunImageID = types.StringValue(p.RunImageID)
	}
	m.ResolvedCommand = types.StringValue(p.ResolvedCommand)
	m.ResolvedImage = types.StringValue(p.ResolvedImage)
	m.Language = types.StringValue(p.Language)
}

func (m modelStackweaverWorkspacePreparation) options() stackweaver.WorkspacePreparationOptions {
	o := stackweaver.WorkspacePreparationOptions{
		Tool:      m.Tool.ValueString(),
		Directory: m.Directory.ValueString(),
		Command:   m.Command.ValueString(),
	}
	if !m.RunImageID.IsNull() && !m.RunImageID.IsUnknown() {
		id := m.RunImageID.ValueString()
		o.RunImageID = &id
	}
	return o
}

// preparationDirectoryProblem explains why dir is not the clean, relative form the API stores, or
// returns "". The API cleans the path, so any other spelling would read back different from the
// configuration and plan a change forever. "" is the repository root.
func preparationDirectoryProblem(dir string) string {
	switch {
	case dir == "":
		return ""
	case strings.TrimSpace(dir) != dir:
		return "must not start or end with whitespace, because Stackweaver trims it"
	case strings.HasPrefix(dir, "/"):
		return "must be relative to the repository root, so it must not start with \"/\""
	case dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, "/../") || strings.HasSuffix(dir, "/.."):
		return "must stay inside the repository, so it must not contain \"..\""
	case pathpkg.Clean(dir) != dir || dir == ".":
		return "must be a clean path without a leading \"./\", a trailing \"/\", a \".\" segment or a doubled \"/\", such as \"infra/app\", or empty for the repository root"
	}
	return ""
}

type preparationDirectoryValidator struct{}

func (preparationDirectoryValidator) Description(context.Context) string {
	return "a clean path relative to the repository root, or empty for the root"
}

func (v preparationDirectoryValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (preparationDirectoryValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if problem := preparationDirectoryProblem(req.ConfigValue.ValueString()); problem != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid directory", req.Path.String()+" "+problem+".")
	}
}

// preparationCommandValidator refuses a command the API would trim: the stored value would read
// back different from the configuration.
type preparationCommandValidator struct{}

func (preparationCommandValidator) Description(context.Context) string {
	return "a command without leading or trailing whitespace, because Stackweaver trims it"
}

func (v preparationCommandValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (preparationCommandValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if v := req.ConfigValue.ValueString(); strings.TrimSpace(v) != v {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid command", req.Path.String()+" must not start or end with whitespace, because Stackweaver trims it.")
	}
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverWorkspacePreparation) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *resourceStackweaverWorkspacePreparation) service(diags interface {
	AddError(summary, detail string)
},
) *stackweaver.WorkspacePreparationService {
	if r.config.Stackweaver == nil {
		diags.AddError("Provider not configured", "The Stackweaver API client is not configured. Set the provider hostname and token.")
		return nil
	}
	return stackweaver.NewWorkspacePreparationService(r.config.Stackweaver)
}

// Metadata implements resource.Resource.
func (r *resourceStackweaverWorkspacePreparation) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workspace_preparation"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverWorkspacePreparation) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the generator tool of a workspace, such as CDK Terrain or a command of your own, which runs before the plan and produces the configuration the run applies. Destroying this resource removes the tool and its settings and leaves the workspace in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The workspace's ID.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"workspace_id": schema.StringAttribute{
				Description:   "ID of the workspace whose tool this resource manages. Changing it replaces the resource.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"tool": schema.StringAttribute{
				Description: "The generator tool: `cdk-terrain` or `custom`. Stackweaver lists the tools it knows at `GET /api/v2/preparation-tools`.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"directory": schema.StringAttribute{
				Description: "Where the command starts, relative to the repository root. The default, an empty string, is the root. Write a clean path such as `infra/app`: no leading `/` or `./`, no trailing `/` and no `..`.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
				Validators:  []validator.String{preparationDirectoryValidator{}},
			},
			"command": schema.StringAttribute{
				Description: "The command that generates the configuration. The default, an empty string, uses the command of the project's language. Required for the `custom` tool. Surrounding whitespace is not allowed, because Stackweaver trims it.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
				Validators:  []validator.String{preparationCommandValidator{}},
			},
			"run_image_id": schema.StringAttribute{
				Description: "ID of an OpenTofu run image of the organization that runs the command. Required for the `custom` tool. Removing it from the configuration removes the image from the workspace.",
				Optional:    true,
				Validators:  []validator.String{canonicalID()},
			},
			"resolved_command": schema.StringAttribute{
				Description: "The command the last preparation ran. Empty until a preparation has run.",
				Computed:    true,
			},
			"resolved_image": schema.StringAttribute{
				Description: "The image the last preparation ran in. Empty until a preparation has run.",
				Computed:    true,
			},
			"language": schema.StringAttribute{
				Description: "The language the last preparation detected. Empty until a preparation has run.",
				Computed:    true,
			},
		},
	}
}

// ValidateConfig refuses at plan what the API would refuse and the configuration alone shows: the
// custom tool without a command or a run image.
func (r *resourceStackweaverWorkspacePreparation) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var tool, command, image types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tool"), &tool)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("command"), &command)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("run_image_id"), &image)...)
	if resp.Diagnostics.HasError() || tool.IsUnknown() || tool.IsNull() || tool.ValueString() != preparationToolCustom {
		return
	}
	if !command.IsUnknown() && (command.IsNull() || strings.TrimSpace(command.ValueString()) == "") {
		resp.Diagnostics.AddAttributeError(path.Root("command"), "Missing command",
			"The custom tool needs a command: set command to what generates the configuration.")
	}
	if image.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("run_image_id"), "Missing run image",
			"The custom tool needs an image of your own: set run_image_id to an OpenTofu run image of the organization.")
	}
}

// Create implements resource.Resource.
func (r *resourceStackweaverWorkspacePreparation) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverWorkspacePreparation
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	if plan.WorkspaceID.IsUnknown() || plan.WorkspaceID.IsNull() || plan.Tool.IsUnknown() || plan.RunImageID.IsUnknown() {
		resp.Diagnostics.AddError("Unknown value", "workspace_id, tool and run_image_id must be known before setting the workspace preparation.")
		return
	}
	prep, err := svc.Update(ctx, plan.WorkspaceID.ValueString(), plan.options())
	if err != nil {
		resp.Diagnostics.AddError("Error setting the workspace preparation", err.Error())
		return
	}
	plan.applyServer(prep)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource. A workspace without a tool has nothing to manage, so the
// resource leaves the state.
func (r *resourceStackweaverWorkspacePreparation) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverWorkspacePreparation
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	id := state.WorkspaceID.ValueString()
	if id == "" {
		id = state.ID.ValueString()
	}
	prep, err := svc.Read(ctx, id)
	if errors.Is(err, stackweaver.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading the workspace preparation", err.Error())
		return
	}
	if prep.Tool == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	state.applyServer(prep)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverWorkspacePreparation) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverWorkspacePreparation
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	if plan.Tool.IsUnknown() || plan.RunImageID.IsUnknown() {
		resp.Diagnostics.AddError("Unknown value", "tool and run_image_id must be known before updating the workspace preparation.")
		return
	}
	prep, err := svc.Update(ctx, plan.WorkspaceID.ValueString(), plan.options())
	if err != nil {
		resp.Diagnostics.AddError("Error updating the workspace preparation", err.Error())
		return
	}
	plan.applyServer(prep)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource. It sends an empty tool, which removes every setting, and
// leaves the workspace in place.
func (r *resourceStackweaverWorkspacePreparation) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverWorkspacePreparation
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	id := state.WorkspaceID.ValueString()
	if id == "" {
		id = state.ID.ValueString()
	}
	if err := svc.Clear(ctx, id); err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error removing the workspace preparation", err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState. The import ID is the workspace ID.
func (r *resourceStackweaverWorkspacePreparation) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID == "" {
		resp.Diagnostics.AddError("Invalid import ID", "Expected a workspace ID, got an empty string.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace_id"), req.ID)...)
}
