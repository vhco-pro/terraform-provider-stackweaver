// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Registered only under
// its primary "stackweaver_ansible_notification_template" name (no tfe_ alias).
var (
	_ resource.Resource                = &resourceStackweaverAnsibleNotificationTemplate{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverAnsibleNotificationTemplate{}
	_ resource.ResourceWithImportState = &resourceStackweaverAnsibleNotificationTemplate{}
)

// NewAnsibleNotificationTemplateResource is the factory registered in
// frameworkResources.
func NewAnsibleNotificationTemplateResource() resource.Resource {
	return &resourceStackweaverAnsibleNotificationTemplate{}
}

type resourceStackweaverAnsibleNotificationTemplate struct {
	config ConfiguredClient
}

// modelStackweaverAnsibleNotificationTemplate maps the resource schema. config is
// a JSON string (jsonb); secret is kept in state and never returned by reads.
type modelStackweaverAnsibleNotificationTemplate struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Type        types.String `tfsdk:"type"`
	Config      types.String `tfsdk:"config"`
	Secret      types.String `tfsdk:"secret"`
}

func (r *resourceStackweaverAnsibleNotificationTemplate) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *resourceStackweaverAnsibleNotificationTemplate) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_notification_template"
}

func (r *resourceStackweaverAnsibleNotificationTemplate) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "An org-scoped Ansible notification channel (webhook, email, or Teams) that can be attached to job templates and workflows. The organization is taken from the provider configuration.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Service-generated identifier for the notification template.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "Name of the notification template, unique within the organization.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"type": schema.StringAttribute{
				Description: "Delivery channel: \"webhook\", \"email\", or \"teams\". Changing this forces a new template.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the template.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"config": schema.StringAttribute{
				Description: "Channel-specific non-secret settings as a JSON object string (e.g. webhook url/method/headers, SMTP host/port, Teams url). Sensitive: a Teams url or a webhook header can carry a credential.",
				Optional:    true,
				Computed:    true,
				Sensitive:   true,
				Default:     stringdefault.StaticString("{}"),
				Validators:  []validator.String{jsonNumbersValidator{}},
			},
			"secret": schema.StringAttribute{
				Description: "The channel's single sensitive value (webhook basic-auth password / SMTP password). Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; notification template reads never return it.",
				Optional:    true,
				Sensitive:   true,
				Validators:  []validator.String{stringvalidator.NoneOf(notificationSecretUnknown)},
			},
		},
	}
}

func (r *resourceStackweaverAnsibleNotificationTemplate) client() (*stackweaver.Client, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_notification_template resources")
	}
	return r.config.Stackweaver, nil
}

func (r *resourceStackweaverAnsibleNotificationTemplate) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleNotificationTemplate
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(jsonNumbersCheck(path.Root("config"), plan.Config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	if r.config.Organization == "" {
		resp.Diagnostics.AddError("Missing organization", "An organization must be configured on the provider to create a stackweaver_ansible_notification_template.")
		return
	}

	config, err := jsonStringToMap(plan.Config.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid config", fmt.Sprintf("config must be a JSON object: %s", err))
		return
	}

	options := stackweaver.AnsibleNotificationTemplateCreateOptions{
		Organization: r.config.Organization,
		Name:         plan.Name.ValueString(),
		Description:  plan.Description.ValueString(),
		Type:         plan.Type.ValueString(),
		Config:       config,
	}
	if !plan.Secret.IsNull() {
		secret := plan.Secret.ValueString()
		options.Secret = &secret
	}
	if plan.Secret.ValueString() == notificationSecretUnknown {
		resp.Diagnostics.AddAttributeError(path.Root("secret"), "The secret is not known",
			"This plan replaces a channel whose secret was set outside this Terraform state, and ignore_changes keeps it out of the configuration's reach. Remove secret from ignore_changes and set it for the new channel.")
		return
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible notification template %s", options.Name))
	svc := stackweaver.NewAnsibleNotificationTemplatesService(client)
	template, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible notification template", err.Error())
		return
	}

	state := r.modelFromTemplate(template, plan.Config, plan.Secret)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *resourceStackweaverAnsibleNotificationTemplate) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleNotificationTemplate
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Read ansible notification template %s (via org list)", id))
	svc := stackweaver.NewAnsibleNotificationTemplatesService(client)
	template, err := svc.Read(ctx, r.config.Organization, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible notification template %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible notification template", err.Error())
		return
	}

	newState := modelStackweaverAnsibleNotificationTemplate{
		ID:          types.StringValue(template.ID),
		Name:        types.StringValue(template.Name),
		Description: types.StringValue(template.Description),
		Type:        types.StringValue(template.Type),
		Config:      refreshJSONState(state.Config, template.Config),
		Secret:      notificationSecretState(state.Secret, template.HasSecret),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, newState)...)
}

func (r *resourceStackweaverAnsibleNotificationTemplate) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleNotificationTemplate
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(jsonNumbersCheck(path.Root("config"), plan.Config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var state modelStackweaverAnsibleNotificationTemplate
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	// Only a known planned value that differs from state is sent.
	options := stackweaver.AnsibleNotificationTemplateUpdateOptions{
		Name:        changedStringPtr(plan.Name, state.Name),
		Description: changedStringPtr(plan.Description, state.Description),
	}
	if changedStringPtr(plan.Config, state.Config) != nil && !jsonSemanticEqual(plan.Config.ValueString(), state.Config.ValueString()) {
		config, err := jsonStringToMap(plan.Config.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Invalid config", fmt.Sprintf("config must be a JSON object: %s", err))
			return
		}
		if config == nil {
			config = map[string]interface{}{}
		}
		options.Config = config
	}
	// A secret that left the configuration is cleared: null in the plan, "" on the wire.
	if !plan.Secret.IsUnknown() && !plan.Secret.Equal(state.Secret) {
		secret := plan.Secret.ValueString()
		options.Secret = &secret
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Update ansible notification template %s", id))
	svc := stackweaver.NewAnsibleNotificationTemplatesService(client)
	template, err := svc.Update(ctx, id, options)
	// Stackweaver ties the stored secret to the channel's address, username and TLS settings, and refuses
	// (422, nothing written) to change those without it. Only then does the unchanged secret go along, so
	// any other edit keeps a secret that someone set in Stackweaver since the plan.
	var apiErr *stackweaver.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnprocessableEntity && options.Config != nil && options.Secret == nil &&
		plan.Secret.ValueString() != "" && plan.Secret.ValueString() != notificationSecretUnknown {
		options.Secret = plan.Secret.ValueStringPointer()
		template, err = svc.Update(ctx, id, options)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible notification template", err.Error())
		return
	}

	newState := r.modelFromTemplate(template, plan.Config, plan.Secret)
	// Every attribute the plan knew keeps its planned value, so another writer's change to an unsent
	// one does not fail the apply; the next refresh shows it.
	keepKnownPlanned(&newState, plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, newState)...)
}

func (r *resourceStackweaverAnsibleNotificationTemplate) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleNotificationTemplate
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible notification template %s", id))
	svc := stackweaver.NewAnsibleNotificationTemplatesService(client)
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible notification template", err.Error())
		return
	}
}

func (r *resourceStackweaverAnsibleNotificationTemplate) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// modelFromTemplate builds resource state after a write, echoing the configured
// config/secret so the result matches the plan exactly.
// notificationSecretUnknown is the secret in state when Stackweaver holds one that state does not know. It
// differs from every configuration, a missing secret included, so the plan sets or clears the stored one.
const notificationSecretUnknown = "(set outside this Terraform state)"

// notificationSecretState is secret after a read. Reads never return the value, only whether one is set:
// a known value stays while one is, and goes when none is.
func notificationSecretState(prior types.String, set bool) types.String {
	switch {
	case !set && prior.ValueString() != "":
		return types.StringNull()
	case set && prior.ValueString() == "":
		return types.StringValue(notificationSecretUnknown)
	}
	return prior
}

func (r *resourceStackweaverAnsibleNotificationTemplate) modelFromTemplate(t *stackweaver.AnsibleNotificationTemplate, planConfig, planSecret types.String) modelStackweaverAnsibleNotificationTemplate {
	return modelStackweaverAnsibleNotificationTemplate{
		ID:          types.StringValue(t.ID),
		Name:        types.StringValue(t.Name),
		Description: types.StringValue(t.Description),
		Type:        types.StringValue(t.Type),
		Config:      planJSONState(planConfig, t.Config),
		Secret:      planSecret,
	}
}
