// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

// NOTE: This is a legacy resource and should be migrated to the Plugin
// Framework if substantial modifications are planned. See
// docs/new-resources.md if planning to use this code as boilerplate for
// a new resource.

package provider

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

func resourceTFEOrganization() *schema.Resource {
	r := &schema.Resource{
		// Stackweaver delta: create is a CreateContext so a refused native PATCH can be a
		// warning (see the native settings block below).
		CreateContext: resourceTFEOrganizationCreate,
		Read:          resourceTFEOrganizationRead,
		Update:        resourceTFEOrganizationUpdate,
		Delete:        resourceTFEOrganizationDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		// Stackweaver delta: plans a configured "" reset of a native string setting.
		CustomizeDiff: organizationNativeCustomizeDiff,

		Schema: map[string]*schema.Schema{
			"name": {
				Type:     schema.TypeString,
				Required: true,
				DiffSuppressFunc: func(k, old, current string, d *schema.ResourceData) bool {
					return strings.EqualFold(old, current)
				},
			},

			"email": {
				Type:     schema.TypeString,
				Required: true,
			},

			"session_timeout_minutes": {
				Type:     schema.TypeInt,
				Optional: true,
			},

			"session_remember_minutes": {
				Type:     schema.TypeInt,
				Optional: true,
			},

			"collaborator_auth_policy": {
				Type:     schema.TypeString,
				Optional: true,
				Default:  string(tfe.AuthPolicyPassword),
				ValidateFunc: validation.StringInSlice(
					[]string{
						string(tfe.AuthPolicyPassword),
						string(tfe.AuthPolicyTwoFactor),
					},
					false,
				),
			},

			"owners_team_saml_role_id": {
				Type:     schema.TypeString,
				Optional: true,
			},

			"cost_estimation_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Computed: true,
			},

			"send_passing_statuses_for_untriggered_speculative_plans": {
				Type:     schema.TypeBool,
				Optional: true,
				Computed: true,
			},

			"aggregated_commit_status_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Computed: true,
			},

			"assessments_enforced": {
				Type:     schema.TypeBool,
				Optional: true,
			},
			"allow_force_delete_workspaces": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
			},

			"default_project_id": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"speculative_plan_management_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},
			"user_tokens_enabled": {
				Type:     schema.TypeBool,
				Default:  true,
				Optional: true,
			},

			"enforce_hyok": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
			},
			"stacks_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
			},
			"max_ttl_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
			},
		},
	}

	// Stackweaver delta: the native organization settings (see the native settings block below).
	for k, s := range organizationNativeSchema() {
		r.Schema[k] = s
	}
	return r
}

func resourceTFEOrganizationCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	config := meta.(ConfiguredClient)

	// Get the organization name.
	name := d.Get("name").(string)

	// Create a new options struct.
	options := tfe.OrganizationCreateOptions{
		Name:  tfe.String(name),
		Email: tfe.String(d.Get("email").(string)),
	}

	log.Printf("[DEBUG] Create new organization: %s", name)
	org, err := config.Client.Organizations.Create(ctx, options)
	if err != nil {
		return diag.Errorf("Error creating the new organization %s: %s", name, err)
	}

	d.SetId(org.Name)

	// Stackweaver delta: the create always sends go-tfe's update, as before; then it applies the
	// configured native settings, where a refusal is a warning, so the new organization is saved
	// untainted with the values read back.
	if err := resourceTFEOrganizationUpdateTFE(d, config); err != nil {
		return diag.FromErr(err)
	}
	diags := organizationNativeCreate(ctx, d, config)

	return append(diags, diag.FromErr(resourceTFEOrganizationRead(d, meta))...)
}

func resourceTFEOrganizationRead(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	log.Printf("[DEBUG] Read configuration of organization: %s", d.Id())
	org, err := config.Client.Organizations.Read(ctx, d.Id())
	if err != nil {
		if err == tfe.ErrResourceNotFound {
			log.Printf("[DEBUG] Organization %s no longer exists", d.Id())
			d.SetId("")
			return nil
		}
		return err
	}

	// Update the config.
	d.Set("name", org.Name)
	d.Set("email", org.Email)
	d.Set("session_timeout_minutes", org.SessionTimeout)
	d.Set("session_remember_minutes", org.SessionRemember)
	d.Set("collaborator_auth_policy", org.CollaboratorAuthPolicy)
	d.Set("owners_team_saml_role_id", org.OwnersTeamSAMLRoleID)
	d.Set("cost_estimation_enabled", org.CostEstimationEnabled)
	d.Set("send_passing_statuses_for_untriggered_speculative_plans", org.SendPassingStatusesForUntriggeredSpeculativePlans)
	d.Set("aggregated_commit_status_enabled", org.AggregatedCommitStatusEnabled)
	// TFE (onprem) does not currently have this feature and this value won't be returned in those cases.
	// org.AssessmentsEnforced will default to false
	d.Set("assessments_enforced", org.AssessmentsEnforced)
	d.Set("allow_force_delete_workspaces", org.AllowForceDeleteWorkspaces)
	d.Set("speculative_plan_management_enabled", org.SpeculativePlanManagementEnabled)
	d.Set("enforce_hyok", org.EnforceHYOK)
	d.Set("stacks_enabled", org.StacksEnabled)
	d.Set("max_ttl_enabled", org.MaxTTLEnabled)

	if org.UserTokensEnabled != nil {
		d.Set("user_tokens_enabled", org.UserTokensEnabled)
	}

	if org.DefaultProject != nil {
		d.Set("default_project_id", org.DefaultProject.ID)
	}

	// Stackweaver delta: read the native organization settings.
	return organizationNativeRead(ctx, d, config)
}

func resourceTFEOrganizationUpdate(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	// Stackweaver delta: go-tfe is called only when a TFE attribute changed, so an update of the
	// native settings alone sends only the native PATCH. When it is called its request is
	// unchanged.
	if d.HasChanges(organizationTFEAttributes...) {
		if err := resourceTFEOrganizationUpdateTFE(d, config); err != nil {
			return err
		}
	}

	// Stackweaver delta: apply the changed native settings to the name go-tfe returned; on update
	// a refusal is an error, returned after the organization is read back so state holds what the
	// server has.
	if err := organizationNativeUpdate(ctx, d, config); err != nil {
		if readErr := resourceTFEOrganizationRead(d, meta); readErr != nil {
			return fmt.Errorf("%w; reading the organization back: %w", err, readErr)
		}
		return err
	}

	return resourceTFEOrganizationRead(d, meta)
}

// resourceTFEOrganizationUpdateTFE sends go-tfe's organization update (Stackweaver delta: the
// body of the upstream update, unchanged, so create and update share it).
func resourceTFEOrganizationUpdateTFE(d *schema.ResourceData, config ConfiguredClient) error {
	// Create a new options struct.
	options := tfe.OrganizationUpdateOptions{
		Name:  tfe.String(d.Get("name").(string)),
		Email: tfe.String(d.Get("email").(string)),
	}

	// If session_timeout is supplied, set it using the options struct.
	if sessionTimeout, ok := d.GetOk("session_timeout_minutes"); ok {
		options.SessionTimeout = tfe.Int(sessionTimeout.(int))
	}

	// If session_remember is supplied, set it using the options struct.
	if sessionRemember, ok := d.GetOk("session_remember_minutes"); ok {
		options.SessionRemember = tfe.Int(sessionRemember.(int))
	}

	// If collaborator_auth_policy is supplied, set it using the options struct.
	if authPolicy, ok := d.GetOk("collaborator_auth_policy"); ok {
		options.CollaboratorAuthPolicy = tfe.AuthPolicy(tfe.AuthPolicyType(authPolicy.(string)))
	}

	// If owners_team_saml_role_id is supplied, set it using the options struct.
	if ownersTeamSAMLRoleID, ok := d.GetOk("owners_team_saml_role_id"); ok {
		options.OwnersTeamSAMLRoleID = tfe.String(ownersTeamSAMLRoleID.(string))
	}

	// If cost_estimation_enabled is supplied, set it using the options struct.
	if costEstimationEnabled, ok := d.GetOkExists("cost_estimation_enabled"); ok {
		options.CostEstimationEnabled = tfe.Bool(costEstimationEnabled.(bool))
	}

	// If send_passing_statuses_for_untriggered_speculative_plans is supplied, set it using the options struct.
	if d.HasChange("send_passing_statuses_for_untriggered_speculative_plans") {
		_, newVal := d.GetChange("send_passing_statuses_for_untriggered_speculative_plans")
		options.SendPassingStatusesForUntriggeredSpeculativePlans = tfe.Bool(newVal.(bool))
	}

	// If aggregated_commit_status_enabled is supplied, set it using the options struct.
	if d.HasChange("aggregated_commit_status_enabled") {
		_, newVal := d.GetChange("aggregated_commit_status_enabled")
		options.AggregatedCommitStatusEnabled = tfe.Bool(newVal.(bool))
	}

	// If assessments_enforced is supplied, set it using the options struct.
	if assessmentsEnforced, ok := d.GetOkExists("assessments_enforced"); ok {
		options.AssessmentsEnforced = tfe.Bool(assessmentsEnforced.(bool))
	}

	// If allow_force_delete_workspaces is supplied, set it using the options struct.
	if allowForceDeleteWorkspaces, ok := d.GetOkExists("allow_force_delete_workspaces"); ok {
		options.AllowForceDeleteWorkspaces = tfe.Bool(allowForceDeleteWorkspaces.(bool))
	}

	// If speculative_plan_management_enabled is supplied, set it using the options struct.
	if speculativePlanManagementEnabled, ok := d.GetOkExists("speculative_plan_management_enabled"); ok {
		options.SpeculativePlanManagementEnabled = tfe.Bool(speculativePlanManagementEnabled.(bool))
	}

	// If user_tokens_enabled is supplied, set it using the options struct.
	if userTokensEnabled, ok := d.GetOkExists("user_tokens_enabled"); ok {
		options.UserTokensEnabled = tfe.Bool(userTokensEnabled.(bool))
	}

	// If enforce_hyok is supplied, set it using the options struct.
	if enforceHYOK, ok := d.GetOkExists("enforce_hyok"); ok {
		options.EnforceHYOK = tfe.Bool(enforceHYOK.(bool))
	}

	// If speculative_plan_management_enabled is supplied, set it using the options struct.
	if stacksEnabled, ok := d.GetOkExists("stacks_enabled"); ok {
		options.StacksEnabled = tfe.Bool(stacksEnabled.(bool))
	}

	// If max_ttl_enabled is supplied, set it using the options struct.
	if maxTTLEnabled, ok := d.GetOkExists("max_ttl_enabled"); ok {
		options.MaxTTLEnabled = tfe.Bool(maxTTLEnabled.(bool))
	}

	log.Printf("[DEBUG] Update configuration of organization: %s", d.Id())
	org, err := config.Client.Organizations.Update(ctx, d.Id(), options)
	if err != nil {
		return fmt.Errorf("Error updating organization %s: %w", d.Id(), err)
	}

	d.SetId(org.Name)

	return nil
}

func resourceTFEOrganizationDelete(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	log.Printf("[DEBUG] Delete organization: %s", d.Id())
	err := config.Client.Organizations.Delete(ctx, d.Id())
	if err != nil {
		if err == tfe.ErrResourceNotFound {
			return nil
		}
		return fmt.Errorf("Error deleting organization %s: %w", d.Id(), err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native organization settings
// ---------------------------------------------------------------------------
//
// The ten settings below are not part of the TFE API. They travel in one native
// PATCH /organizations/:name after the go-tfe create or update (nativePatch, native_seam.go), to the
// name go-tfe returned, and are read with a native GET after every read (nativeRead). They are
// Optional and Computed with no default, so a configuration that does not name them, a TFE
// configuration included, plans no change; removing one from the configuration keeps the server
// value. A configuration resets one by setting its reset value: 0 for run_timeout and
// cache_size_limit, "" for the run images, the identity binding, the default OpenTofu version
// (sent as null, the API's clear) and the ad hoc module list, and "inherit" for the provider lock mode.

// organizationTFEAttributes are the attributes go-tfe's update sends.
var organizationTFEAttributes = []string{
	"name", "email", "session_timeout_minutes", "session_remember_minutes", "collaborator_auth_policy",
	"owners_team_saml_role_id", "cost_estimation_enabled",
	"send_passing_statuses_for_untriggered_speculative_plans", "aggregated_commit_status_enabled",
	"assessments_enforced", "allow_force_delete_workspaces", "speculative_plan_management_enabled",
	"user_tokens_enabled", "enforce_hyok", "stacks_enabled", "max_ttl_enabled",
}

// organizationNativeSettings maps each native setting to its wire key and type.
var organizationNativeSettings = []struct {
	key, wire string
	typ       schema.ValueType
}{
	{"default_terraform_version", "default-terraform-version", schema.TypeString},
	{"allow_stored_vcs_credentials_on_agent_pools", "allow-stored-vcs-credentials-on-agent-pools", schema.TypeBool},
	{"run_timeout", "run-timeout", schema.TypeInt},
	{"tofu_run_image_id", "tofu-run-image-id", schema.TypeString},
	{"ansible_run_image_id", "ansible-run-image-id", schema.TypeString},
	{"identity_binding_id", "identity-binding-id", schema.TypeString},
	{"cache_size_limit", "cache-size-limit", schema.TypeInt},
	{"registry_storage_limit", "registry-storage-limit", schema.TypeInt},
	{"deletion_retention_days", "deletion-retention-days", schema.TypeInt},
	{"ansible_job_retention_days", "ansible-job-retention-days", schema.TypeInt},
	{"ansible_adhoc_modules", "ansible-adhoc-modules", schema.TypeString},
	{"provider_lock_mode", "provider-lock-mode", schema.TypeString},
}

// organizationNativeSchema returns the schema of the native settings.
func organizationNativeSchema() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		"default_terraform_version": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
		},
		"allow_stored_vcs_credentials_on_agent_pools": {
			Type:     schema.TypeBool,
			Optional: true,
			Computed: true,
		},
		"run_timeout": {
			Type:         schema.TypeInt,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.IntBetween(0, 86400),
		},
		"tofu_run_image_id": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
		},
		"ansible_run_image_id": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
		},
		"identity_binding_id": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
		},
		"cache_size_limit": {
			Type:         schema.TypeInt,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.IntAtLeast(0),
		},
		"registry_storage_limit": {
			Description:  "Private registry storage limit in bytes. Zero uses the installation default. If omitted, the organization keeps its current value.",
			Type:         schema.TypeInt,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.IntAtLeast(0),
		},
		"deletion_retention_days": {
			Description:  "Number of days a deleted workspace, project or organization can be restored, from 1 to 365. If omitted, the organization keeps its current value.",
			Type:         schema.TypeInt,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.IntBetween(1, 365),
		},
		"ansible_job_retention_days": {
			Type:         schema.TypeInt,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.IntAtLeast(0),
		},
		"ansible_adhoc_modules": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
		},
		"provider_lock_mode": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.StringInSlice([]string{"inherit", "update", "readonly"}, false),
		},
	}
}

// levelConfigured returns the configured value of attribute key in the raw configuration, or
// false when the configuration does not set it.
func levelConfigured(raw cty.Value, key string) (any, bool) {
	if raw.IsNull() || !raw.IsKnown() || !raw.Type().IsObjectType() || !raw.Type().HasAttribute(key) {
		return nil, false
	}
	v := raw.GetAttr(key)
	if v.IsNull() || !v.IsKnown() {
		return nil, false
	}
	switch v.Type() {
	case cty.String:
		return v.AsString(), true
	case cty.Bool:
		return v.True(), true
	case cty.Number:
		n, _ := v.AsBigFloat().Int64()
		return int(n), true
	default:
		return nil, false
	}
}

// organizationNativeChanges returns the native attributes to PATCH, by wire key, and the setting
// names they come from: on create every setting the configuration sets, on update those whose
// configured value differs from state. The values come from the raw configuration, so a
// configured reset to "", which the plan holds as known after apply, is sent as "".
func organizationNativeChanges(d *schema.ResourceData, create bool) (map[string]any, []string) {
	raw := d.GetRawConfig()
	changed := map[string]any{}
	var keys []string
	for _, s := range organizationNativeSettings {
		v, ok := levelConfigured(raw, s.key)
		if !ok {
			continue
		}
		if !create {
			old, _ := d.GetChange(s.key)
			if fmt.Sprint(old) == fmt.Sprint(v) {
				continue
			}
		}
		// The API keeps the default version on "" and clears it on null.
		if s.key == "default_terraform_version" && v == "" {
			v = nil
		}
		changed[s.wire] = v
		keys = append(keys, s.key)
	}
	return changed, keys
}

// organizationNativeCreate applies the configured native settings of a new organization. A
// refusal is returned as a warning naming the settings, so the create succeeds and the next plan
// shows them as an in-place update.
func organizationNativeCreate(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) diag.Diagnostics {
	changed, keys := organizationNativeChanges(d, true)
	if err := config.nativePatch(ctx, "/organizations/"+d.Id(), "organizations", changed); err != nil {
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Organization created without its native settings",
			Detail: fmt.Sprintf("Stackweaver created organization %s but did not apply %s: %s. "+
				"The organization is saved with the values Stackweaver holds, and the next plan shows the settings as an in-place update.",
				d.Id(), strings.Join(keys, ", "), err),
		}}
	}
	return nil
}

// organizationNativeUpdate applies the native settings whose configured value changed.
func organizationNativeUpdate(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) error {
	changed, keys := organizationNativeChanges(d, false)
	if err := config.nativePatch(ctx, "/organizations/"+d.Id(), "organizations", changed); err != nil {
		return fmt.Errorf("updating the native settings %s of organization %s: %w", strings.Join(keys, ", "), d.Id(), err)
	}
	return nil
}

// organizationNativeRead reads the native settings of the organization into state. A null run
// image or binding id reads as "", an absent number as 0.
func organizationNativeRead(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) error {
	if d.Id() == "" {
		return nil
	}
	attrs, err := config.nativeRead(ctx, "/organizations/"+d.Id())
	if err != nil {
		return fmt.Errorf("reading the native settings of organization %s: %w", d.Id(), err)
	}
	for _, s := range organizationNativeSettings {
		var v any
		switch s.typ {
		case schema.TypeString:
			v, _ = nativeString(attrs, s.wire)
		case schema.TypeBool:
			v, _ = nativeBool(attrs, s.wire)
		default:
			n, _ := nativeInt(attrs, s.wire)
			v = int(n)
		}
		if err := d.Set(s.key, v); err != nil {
			return err
		}
	}
	return nil
}

// organizationNativeCustomizeDiff plans a configured "" for a native string setting whose state
// is not empty. The legacy SDK otherwise reads a configured "" over a set Computed string as unset
// and plans nothing; with SetNew the plan shows an in-place update known after apply.
func organizationNativeCustomizeDiff(_ context.Context, diff *schema.ResourceDiff, _ interface{}) error {
	if diff.Id() == "" {
		return nil
	}
	raw := diff.GetRawConfig()
	for _, s := range organizationNativeSettings {
		if s.typ != schema.TypeString {
			continue
		}
		v, ok := levelConfigured(raw, s.key)
		if !ok || v != "" {
			continue
		}
		if old, _ := diff.GetChange(s.key); old == "" {
			continue
		}
		if err := diff.SetNew(s.key, ""); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
