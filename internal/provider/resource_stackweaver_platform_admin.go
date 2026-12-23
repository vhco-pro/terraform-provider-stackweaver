// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"reflect"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Grants and revokes the platform
// administrator role by email through the admin users API. Registered only under
// "stackweaver_platform_admin" (no tfe_ alias).
var (
	_ resource.Resource                = &resourceStackweaverPlatformAdmin{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverPlatformAdmin{}
	_ resource.ResourceWithImportState = &resourceStackweaverPlatformAdmin{}
	_ resource.ResourceWithModifyPlan  = &resourceStackweaverPlatformAdmin{}
	_ planmodifier.String              = platformEmailCaseModifier{}
	_ validator.String                 = platformEmailValidator{}
)

// NewPlatformAdminResource is the factory registered in frameworkResources.
func NewPlatformAdminResource() resource.Resource {
	return &resourceStackweaverPlatformAdmin{}
}

type resourceStackweaverPlatformAdmin struct {
	config ConfiguredClient
}

type modelStackweaverPlatformAdmin struct {
	ID       types.String `tfsdk:"id"`
	Email    types.String `tfsdk:"email"`
	UserID   types.String `tfsdk:"user_id"`
	Declared types.Bool   `tfsdk:"declared"`
}

// platformAdminPrivateKey names the private state entry in which the first plan call of a replacement hands
// the managed user's id to the second, which has no prior state.
const platformAdminPrivateKey = "platform_admin"

// platformAdminSetPrivate records the managed user's id. A response that a unit test builds by hand has no
// private state, and is skipped.
func platformAdminSetPrivate(ctx context.Context, private privateSetter, id string) diag.Diagnostics {
	if v := reflect.ValueOf(private); !v.IsValid() || v.IsNil() {
		return nil
	}
	return private.SetKey(ctx, platformAdminPrivateKey, []byte(strconv.Quote(id)))
}

// managedUserID is the id of the user in state, or "" right after an import, which knows only the address.
func (m modelStackweaverPlatformAdmin) managedUserID() string {
	if id := m.UserID.ValueString(); id != "" {
		return id
	}
	return m.ID.ValueString()
}

// platformEmailCaseModifier keeps the prior state value of email when the configured value matches
// it case-insensitively. The API matches email that way, so letter case never plans a replacement,
// which with create_before_destroy would grant (already an administrator) and then revoke.
type platformEmailCaseModifier struct{}

func (platformEmailCaseModifier) Description(context.Context) string {
	return "Keeps the prior email when the configured email differs only in letter case."
}

func (m platformEmailCaseModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (platformEmailCaseModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.StateValue.IsNull() || req.StateValue.IsUnknown() || req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}
	if strings.EqualFold(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// platformEmailValidator accepts one full email address and nothing else, as the admin users
// lookup does.
type platformEmailValidator struct{}

func (platformEmailValidator) Description(context.Context) string {
	return "must be one full email address"
}

func (v platformEmailValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (platformEmailValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !platformIsFullEmail(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid email",
			fmt.Sprintf("%q is not one full email address; the platform administrator lookup accepts only that.", req.ConfigValue.ValueString()))
	}
}

// platformIsFullEmail reports whether s is one complete email address and nothing else.
func platformIsFullEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Name == "" && strings.EqualFold(addr.Address, s)
}

func (r *resourceStackweaverPlatformAdmin) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *resourceStackweaverPlatformAdmin) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_platform_admin"
}

func (r *resourceStackweaverPlatformAdmin) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Grants a user the platform administrator role, and revokes it on destroy. Needs a user token minted with the platform administrator checkbox. An administrator the deployment declares cannot be managed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The user's identifier.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"email": schema.StringAttribute{
				Description: "Email address of the user, who must have signed in once. Compared without regard to letter case. The address of a different user forces replacement.",
				Required:    true,
				Validators:  []validator.String{platformEmailValidator{}},
				// ModifyPlan decides whether a different address replaces the resource.
				PlanModifiers: []planmodifier.String{platformEmailCaseModifier{}},
			},
			"user_id": schema.StringAttribute{
				Description:   "The user's identifier.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"declared": schema.BoolAttribute{
				Description:   "Whether the deployment declares the user a platform administrator. True only when the deployment started declaring a managed user, which then keeps the role when this resource is destroyed.",
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// platformAdminEligible explains why the user a lookup of email answered, u or err, cannot be made an
// administrator by this resource: an unknown user, one the deployment declares, or a failed lookup, the
// missing-token error included. An empty summary means that the user is eligible.
func platformAdminEligible(email string, u *stackweaver.PlatformAdminUser, err error) (summary, detail string) {
	switch {
	case errors.Is(err, stackweaver.ErrPlatformAdminTokenRequired):
		return "Platform administrator token required", err.Error()
	case err != nil:
		return "Error looking up the user", err.Error()
	case u == nil:
		return "User not found", fmt.Sprintf("No user has the email %s. The user must sign in to Stackweaver once before the role can be granted.", email)
	case u.Declared:
		return "Platform administrator declared by the deployment",
			fmt.Sprintf("The deployment declares %s a platform administrator, so this resource cannot manage them. Remove the resource, or remove the user from the deployment's declared administrators.", email)
	}
	return "", ""
}

// ModifyPlan checks a new administrator at plan time when its email is known: an unknown user, a
// declared one and a token without the role fail the plan. A different address on an existing resource
// is checked too, before the managed user's role is revoked: it replaces the resource, unless it is the
// managed user's own new address, which only updates email. An email unknown at plan time is checked by
// Create for a new resource and refused for an existing one: it could be the managed user's own, which
// needs no replacement.
func (r *resourceStackweaverPlatformAdmin) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var email types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("email"), &email)...)
	var managed modelStackweaverPlatformAdmin
	exists := !req.State.Raw.IsNull()
	if exists {
		resp.Diagnostics.Append(req.State.Get(ctx, &managed)...)
		resp.Diagnostics.Append(platformAdminSetPrivate(ctx, resp.Private, managed.managedUserID())...)
	}
	if resp.Diagnostics.HasError() || email.IsNull() {
		return
	}
	if exists {
		if email.Equal(managed.Email) {
			return
		}
		if email.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("email"), "Email not known at plan",
				fmt.Sprintf("This resource manages the user whose address is %s. A changed email must be known at plan, so that Terraform can tell another user from a new address of this one. "+
					"Apply what the email depends on first, for example with -target.", managed.Email.ValueString()))
			return
		}
	}
	if email.IsUnknown() || r.config.Stackweaver == nil {
		return
	}
	u, err := stackweaver.NewPlatformService(r.config.Stackweaver).LookupAdminUser(ctx, email.ValueString())
	if exists {
		if err == nil && u != nil && u.ID == managed.managedUserID() {
			return
		}
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("email"))
	} else if err == nil && u != nil && u.IsAdmin {
		// The entry also survives a refresh that dropped the resource because the user lost the role. That
		// plan is a create, and the user is no administrator then.
		replaced, d := req.Private.GetKey(ctx, platformAdminPrivateKey)
		resp.Diagnostics.Append(d...)
		if string(replaced) == strconv.Quote(u.ID) {
			resp.Diagnostics.AddAttributeError(path.Root("email"), "The replacement would revoke the role it grants",
				fmt.Sprintf("%s is the address of the user this resource already manages, so replacing it could leave that user without the role. "+
					"Plan again; if the plan still replaces the resource, remove what forces the replacement, such as -replace or replace_triggered_by.", email.ValueString()))
			return
		}
	}
	if summary, detail := platformAdminEligible(email.ValueString(), u, err); summary != "" {
		if exists {
			detail += fmt.Sprintf(" This resource manages the user whose address is %s; to keep that user, set email to that address.", managed.Email.ValueString())
		}
		resp.Diagnostics.AddAttributeError(path.Root("email"), summary, detail)
		return
	}
	// The plan names the user, and Create grants the role to no one else.
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("id"), u.ID)...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("user_id"), u.ID)...)
}

func (r *resourceStackweaverPlatformAdmin) service() (*stackweaver.PlatformService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_platform_admin")
	}
	return stackweaver.NewPlatformService(r.config.Stackweaver), nil
}

func (r *resourceStackweaverPlatformAdmin) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	email := plan.Email.ValueString()
	u, err := svc.LookupAdminUser(ctx, email)
	if summary, detail := platformAdminEligible(email, u, err); summary != "" {
		resp.Diagnostics.AddAttributeError(path.Root("email"), summary, detail)
		return
	}
	if planned := plan.UserID.ValueString(); planned != "" && planned != u.ID {
		resp.Diagnostics.AddAttributeError(path.Root("email"), "The address belongs to another user now",
			fmt.Sprintf("The plan was to make user %s an administrator, but %s is the address of user %s now. Nothing was changed; plan again.", planned, email, u.ID))
		return
	}
	tflog.Debug(ctx, fmt.Sprintf("Granting the platform administrator role to user %s", u.ID))
	if err := svc.GrantAdmin(ctx, u.ID); err != nil {
		resp.Diagnostics.AddError("Error granting the platform administrator role", err.Error())
		return
	}

	plan.ID = types.StringValue(u.ID)
	plan.UserID = types.StringValue(u.ID)
	plan.Declared = types.BoolValue(false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read identifies the administrator by the user id in state, because a user's address can change and
// pass to someone else. A changed address is written to email, and the plan then shows the difference
// with the configuration; the spelling in state stays when only the letter case differs. After an
// import, which knows only the address, the user is looked up by it. A user who no longer exists or is
// no longer an administrator is removed; a managed user who has since become declared stays, with
// declared = true and a warning.
func (r *resourceStackweaverPlatformAdmin) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	email := state.Email.ValueString()
	var u *stackweaver.PlatformAdminUser
	if id := state.managedUserID(); id != "" {
		u, err = svc.ReadAdmin(ctx, id, email)
	} else {
		u, err = svc.LookupAdminUser(ctx, email)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading the platform administrator", err.Error())
		return
	}
	if u == nil || !u.IsAdmin {
		tflog.Debug(ctx, fmt.Sprintf("%s is no longer a platform administrator", email))
		resp.State.RemoveResource(ctx)
		// An in-place plan can have left the entry of ModifyPlan in state, and the plan that follows is a
		// create, which must not look like a replacement.
		resp.Diagnostics.Append(platformAdminSetPrivate(ctx, resp.Private, "")...)
		return
	}

	state.ID = types.StringValue(u.ID)
	state.UserID = types.StringValue(u.ID)
	if u.Email != "" && !strings.EqualFold(email, u.Email) {
		email = u.Email
		state.Email = types.StringValue(email)
	}
	state.Declared = types.BoolValue(u.Declared)
	if u.Declared {
		resp.Diagnostics.AddWarning("Platform administrator declared by the deployment",
			fmt.Sprintf("The deployment now declares %s a platform administrator and manages the role. Destroying this resource removes it from state and leaves the role in place.", email))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update records the managed user's new address; the address of a different user replaces the resource.
func (r *resourceStackweaverPlatformAdmin) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state, plan modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Email = plan.Email
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete revokes the role. A user who is not an administrator counts as success; an administrator
// the deployment declares is removed from state with a warning, as the role stays. So is one the same
// apply granted the role: a tainted resource replaced with create_before_destroy looks new at plan, so
// ModifyPlan cannot refuse it, and destroying the old object must not undo the new one's grant.
func (r *resourceStackweaverPlatformAdmin) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverPlatformAdmin
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	err = svc.RevokeAdmin(ctx, state.managedUserID())
	switch {
	case errors.Is(err, stackweaver.ErrPlatformAdminDeclared):
		resp.Diagnostics.AddWarning("Platform administrator role kept",
			fmt.Sprintf("%s stays a platform administrator because the deployment declares the role. The resource was removed from state.", state.Email.ValueString()))
	case errors.Is(err, stackweaver.ErrPlatformAdminGranted):
		resp.Diagnostics.AddWarning("Platform administrator role kept",
			fmt.Sprintf("%s stays a platform administrator because this apply granted them the role through another object, such as this resource's replacement. The old object was removed from state.", state.Email.ValueString()))
	case err != nil:
		resp.Diagnostics.AddError("Error revoking the platform administrator role", err.Error())
	}
}

// ImportState imports by email.
func (r *resourceStackweaverPlatformAdmin) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("email"), req, resp)
}
