// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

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

// Native resource - no terraform-provider-tfe equivalent. A credential type an organization defines: the
// fields of its credentials and how their values reach a job, in the format of AWX.
var (
	_ resource.Resource                = &resourceStackweaverAnsibleCredentialType{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverAnsibleCredentialType{}
	_ resource.ResourceWithImportState = &resourceStackweaverAnsibleCredentialType{}
)

// NewAnsibleCredentialTypeResource is the factory registered in frameworkResources.
func NewAnsibleCredentialTypeResource() resource.Resource {
	return &resourceStackweaverAnsibleCredentialType{}
}

type resourceStackweaverAnsibleCredentialType struct {
	config ConfiguredClient
}

type modelStackweaverAnsibleCredentialType struct {
	ID           types.String `tfsdk:"id"`
	Organization types.String `tfsdk:"organization"`
	Name         types.String `tfsdk:"name"`
	Description  types.String `tfsdk:"description"`
	Inputs       types.String `tfsdk:"inputs"`
	Injectors    types.String `tfsdk:"injectors"`
}

// applyServer stores what the API holds. A document that says the same keeps the spelling of the state.
func (m *modelStackweaverAnsibleCredentialType) applyServer(t *stackweaver.AnsibleCredentialType) {
	m.ID = types.StringValue(t.ID)
	m.Name = types.StringValue(t.Name)
	m.Description = types.StringValue(t.Description)
	m.Inputs = keepJSONSpelling(m.Inputs, t.Inputs)
	m.Injectors = keepJSONSpelling(m.Injectors, t.Injectors)
}

// keepJSONSpelling is held when it is the same JSON as stored, and otherwise stored as jsonencode writes it.
func keepJSONSpelling(held types.String, stored json.RawMessage) types.String {
	var a, b any
	if json.Unmarshal(stored, &b) != nil {
		return types.StringValue(string(stored))
	}
	if json.Unmarshal([]byte(held.ValueString()), &a) == nil && reflect.DeepEqual(a, b) {
		return held
	}
	encoded, err := json.Marshal(b)
	if err != nil {
		return types.StringValue(string(stored))
	}
	return types.StringValue(string(encoded))
}

// jsonObjectValidator accepts a text that is a JSON object. The error does not repeat the text.
type jsonObjectValidator struct{}

func (jsonObjectValidator) Description(context.Context) string { return "must be a JSON object" }

func (v jsonObjectValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v jsonObjectValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	var object map[string]any
	if err := json.Unmarshal([]byte(req.ConfigValue.ValueString()), &object); err != nil || object == nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid JSON object", req.Path.String()+" "+v.Description(ctx)+": use jsonencode({ ... }).")
	}
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverAnsibleCredentialType) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverAnsibleCredentialType) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_credential_type"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverAnsibleCredentialType) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	document := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			Description: description,
			Optional:    true,
			Computed:    true,
			Default:     stringdefault.StaticString("{}"),
			Validators:  []validator.String{jsonObjectValidator{}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages an Ansible credential type of an organization: the fields its credentials have, and how their values reach a job. The two documents have the format of AWX.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Service-generated identifier for the credential type.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"organization": schema.StringAttribute{
				Description:   "Name of the owning organization. Changing this forces a new credential type.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Description: "Name of the credential type, unique within the organization.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the credential type.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"inputs": document("The fields of a credential as a JSON object with AWX's members: `fields` and `required`. It holds no secret: everyone who may read the type can read it. It cannot change while a credential uses the type."),
			"injectors": document("How the values reach a job as a JSON object with AWX's members: `env`, `extra_vars` and `file`. The values are Jinja templates, which only the job renders. " +
				"A change counts for the jobs that start after it."),
		},
	}
}

func (r *resourceStackweaverAnsibleCredentialType) service() (*stackweaver.AnsibleCredentialTypesService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_credential_type resources")
	}
	return stackweaver.NewAnsibleCredentialTypesService(r.config.Stackweaver), nil
}

// changedDocument is the document an update sends: the planned one when it is not the same JSON as the stored one.
func changedDocument(planned, stored types.String) json.RawMessage {
	next := json.RawMessage(planned.ValueString())
	if keepJSONSpelling(stored, next).Equal(stored) {
		return nil
	}
	return next
}

// Create implements resource.Resource.
func (r *resourceStackweaverAnsibleCredentialType) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleCredentialType
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	created, err := svc.Create(ctx, plan.Organization.ValueString(), stackweaver.AnsibleCredentialTypeOptions{
		Name: plan.Name.ValueStringPointer(), Description: plan.Description.ValueStringPointer(),
		Inputs: json.RawMessage(plan.Inputs.ValueString()), Injectors: json.RawMessage(plan.Injectors.ValueString()),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible credential type", err.Error())
		return
	}
	plan.applyServer(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverAnsibleCredentialType) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleCredentialType
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	read, err := svc.Read(ctx, state.ID.ValueString())
	if errors.Is(err, stackweaver.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading ansible credential type", err.Error())
		return
	}
	state.applyServer(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource. It sends the documents that changed, so that another spelling of the
// inputs of a type in use is no change.
func (r *resourceStackweaverAnsibleCredentialType) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state modelStackweaverAnsibleCredentialType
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
	updated, err := svc.Update(ctx, state.ID.ValueString(), stackweaver.AnsibleCredentialTypeOptions{
		Name: plan.Name.ValueStringPointer(), Description: plan.Description.ValueStringPointer(),
		Inputs: changedDocument(plan.Inputs, state.Inputs), Injectors: changedDocument(plan.Injectors, state.Injectors),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible credential type", err.Error())
		return
	}
	plan.applyServer(updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverAnsibleCredentialType) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	if err := svc.Delete(ctx, id.ValueString()); err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible credential type", err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState.
func (r *resourceStackweaverAnsibleCredentialType) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAnsibleOrganization(ctx, req, resp, r.config.Organization)
}
