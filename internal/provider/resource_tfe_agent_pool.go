// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

// NOTE: This is a legacy resource and should be migrated to the Plugin
// Framework if substantial modifications are planned. See
// docs/new-resources.md if planning to use this code as boilerplate for
// a new resource.

package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/customdiff"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-provider-tfe/internal/provider/helpers"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func resourceTFEAgentPool() *schema.Resource {
	return &schema.Resource{
		// Stackweaver delta: create is a CreateContext so a refused native PATCH can be a
		// warning (see the native settings block below).
		CreateContext: resourceTFEAgentPoolCreate,
		ReadContext:   resourceTFEAgentPoolReadContext,
		Update:        resourceTFEAgentPoolUpdate,
		Delete:        resourceTFEAgentPoolDelete,
		Importer: &schema.ResourceImporter{
			StateContext: resourceTFEAgentPoolImporter,
		},

		// Stackweaver delta: agentPoolNativeCustomizeDiff plans a configured reset value.
		CustomizeDiff: customdiff.All(customizeDiffIfProviderDefaultOrganizationChanged, agentPoolNativeCustomizeDiff),

		Identity: &schema.ResourceIdentity{
			SchemaFunc: func() map[string]*schema.Schema {
				return map[string]*schema.Schema{
					"id": {
						Type:              schema.TypeString,
						RequiredForImport: true,
					},
					"hostname": {
						Type:              schema.TypeString,
						OptionalForImport: true,
					},
				}
			},
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:     schema.TypeString,
				Required: true,
			},

			"organization": {
				Type:     schema.TypeString,
				Optional: true,
				Computed: true,
				ForceNew: true,
			},

			"organization_scoped": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},

			// Stackweaver delta: the native pool settings (see the native settings block below).
			"keep_failed_jobs_for": {
				Type:     schema.TypeInt,
				Optional: true,
				Computed: true,
			},
			"cpu_limit": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ValidateFunc: validateAgentPoolLimit,
			},
			"memory_limit": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ValidateFunc: validateAgentPoolLimit,
			},
			"limits_required": {
				Type:     schema.TypeBool,
				Optional: true,
				Computed: true,
			},
			"local_readthrough": {
				Type:     schema.TypeBool,
				Optional: true,
				Computed: true,
			},
		},
	}
}

// validateAgentPoolLimit refuses a limit the API would trim: a whitespace-only value would clear a
// stored limit, and a padded one would never match the stored, trimmed value. "" stays the reset
// value (Stackweaver delta).
func validateAgentPoolLimit(v any, k string) ([]string, []error) {
	if s, _ := v.(string); !trimmedLimit(s) {
		return nil, []error{fmt.Errorf("%s must not start or end with whitespace, because Stackweaver trims it; set \"\" to reset it", k)}
	}
	return nil, nil
}

func resourceTFEAgentPoolCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	config := meta.(ConfiguredClient)

	// Get the name and organization.
	name := d.Get("name").(string)
	organization, err := config.schemaOrDefaultOrganization(d)
	if err != nil {
		return diag.FromErr(err)
	}

	// Create a new options struct.
	options := tfe.AgentPoolCreateOptions{
		Name:               tfe.String(name),
		OrganizationScoped: tfe.Bool(d.Get("organization_scoped").(bool)),
	}

	log.Printf("[DEBUG] Create new agent pool for organization: %s", organization)
	agentPool, err := config.Client.AgentPools.Create(ctx, organization, options)
	if err != nil {
		return diag.Errorf(
			"Error creating agent pool %s for organization %s: %s", name, organization, err)
	}

	d.SetId(agentPool.ID)

	err = helpers.WriteTFEIdentity(d, agentPool.ID, config.Client.BaseURL().Host)
	if err != nil {
		return diag.FromErr(err)
	}

	// Stackweaver delta: apply the configured native settings, then read the pool back. Neither a
	// failed PATCH nor a failed read-back is an error, which would taint a pool Stackweaver has
	// created and replace it on the next apply; one warning says what happened and agrees with the
	// state that is saved.
	keys, patchErr := agentPoolNativeCreate(ctx, d, config)
	id := d.Id()
	readErr := resourceTFEAgentPoolRead(d, meta)
	if readErr == nil && d.Id() == "" {
		// A 404 right after a confirmed create is an unconfirmed read, not a deleted pool: the id
		// stays, and the next refresh, which removes a pool it does not find, decides (R-16 F-03).
		d.SetId(id)
		readErr = fmt.Errorf("agent pool %s was not found when read back right after its creation", id)
	}
	return agentPoolCreateDiagnostics(id, keys, patchErr, readErr)
}

// agentPoolStockRead is go-tfe's read of the pool; a 404 clears the id.
func agentPoolStockRead(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	log.Printf("[DEBUG] Read configuration of agent pool: %s", d.Id())
	agentPool, err := config.Client.AgentPools.Read(ctx, d.Id())
	if err != nil {
		if err == tfe.ErrResourceNotFound {
			log.Printf("[DEBUG] agent pool %s no longer exists", d.Id())
			d.SetId("")
			return nil
		}
		return fmt.Errorf("Error reading configuration of agent pool %s: %w", d.Id(), err)
	}

	// Update the config.
	d.Set("name", agentPool.Name)
	d.Set("organization", agentPool.Organization.Name)
	d.Set("organization_scoped", agentPool.OrganizationScoped)

	err = helpers.WriteTFEIdentity(d, agentPool.ID, config.Client.BaseURL().Host)
	if err != nil {
		return err
	}
	return nil
}

func resourceTFEAgentPoolRead(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)
	if err := agentPoolStockRead(d, meta); err != nil {
		return err
	}

	// Stackweaver delta: read the native pool settings.
	if d.Id() == "" {
		return nil
	}
	return agentPoolNativeRead(ctx, d, config)
}

// resourceTFEAgentPoolReadContext is the refresh: go-tfe's read, then the native settings. When
// go-tfe reads the pool but the settings read fails (a 5xx, a transport error, or a 404 for a pool
// go-tfe found), the pool stays in state with its prior settings and a warning says they are not
// confirmed; the next refresh reads them again (R-16 F-02). go-tfe's AgentPool carries none of the
// settings, so the second read cannot be avoided without forking go-tfe.
func resourceTFEAgentPoolReadContext(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	config := meta.(ConfiguredClient)
	if err := agentPoolStockRead(d, meta); err != nil {
		return diag.FromErr(err)
	}
	if d.Id() == "" {
		return nil
	}
	if err := agentPoolNativeRead(ctx, d, config); err != nil {
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Agent pool settings not confirmed",
			Detail: fmt.Sprintf("Stackweaver returned agent pool %s, but %s. Its native settings keep their last known values, "+
				"which are not confirmed; the next refresh reads them again.", d.Id(), err),
		}}
	}
	return nil
}

func resourceTFEAgentPoolUpdate(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	// Create a new options struct.
	options := tfe.AgentPoolUpdateOptions{
		Name:               tfe.String(d.Get("name").(string)),
		OrganizationScoped: tfe.Bool(d.Get("organization_scoped").(bool)),
	}

	// Stackweaver delta: go-tfe is called only when a TFE attribute changed, so an update of the
	// native settings alone sends only the native PATCH. When it is called its request is
	// unchanged.
	if d.HasChanges("name", "organization_scoped") {
		log.Printf("[DEBUG] Update agent pool: %s", d.Id())
		_, err := config.Client.AgentPools.Update(ctx, d.Id(), options)
		if err != nil {
			// Nothing was applied: go-tfe refused, and the native PATCH is never sent. Partial mode
			// saves the prior state whole, so no planned value, a native setting included, is
			// saved as applied (R-19 F-03).
			d.Partial(true)
			return fmt.Errorf("Error updating agent pool %s: %w", d.Id(), err)
		}
	}

	// Stackweaver delta: apply the changed native settings; on update a refusal is an error,
	// returned after the pool is read back so state holds what the server has.
	if err := agentPoolNativeUpdate(ctx, d, config); err != nil {
		// The native settings go back to their prior values before the read-back, which then
		// overlays what Stackweaver confirms; when it fails, a refused value is never saved as
		// the last known one (R-18 F-03).
		for _, setting := range agentPoolNativeSettings {
			old, _ := d.GetChange(setting.key)
			if setErr := d.Set(setting.key, old); setErr != nil {
				return fmt.Errorf("%w; restoring %s: %w", err, setting.key, setErr)
			}
		}
		if readErr := resourceTFEAgentPoolRead(d, meta); readErr != nil {
			return fmt.Errorf("%w; reading the agent pool back: %w", err, readErr)
		}
		return err
	}

	return resourceTFEAgentPoolRead(d, meta)
}

func resourceTFEAgentPoolDelete(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	log.Printf("[DEBUG] Delete agent pool: %s", d.Id())
	err := config.Client.AgentPools.Delete(ctx, d.Id())
	if err != nil {
		if err == tfe.ErrResourceNotFound {
			return nil
		}
		return fmt.Errorf("Error deleting agent pool %s: %w", d.Id(), err)
	}

	return nil
}

func resourceTFEAgentPoolImporter(ctx context.Context, d *schema.ResourceData, meta interface{}) ([]*schema.ResourceData, error) {
	config := meta.(ConfiguredClient)

	if d.Id() != "" {
		// Import using the import prefix instead of identity
		return resourceTFEAgentPoolImporterLegacy(d, config)
	}

	// We are using an identity
	identity, err := d.Identity()
	if err != nil {
		return nil, fmt.Errorf("error reading workspace identity: %w", err)
	}

	d.SetId(identity.Get("id").(string))

	return []*schema.ResourceData{d}, nil
}

func resourceTFEAgentPoolImporterLegacy(d *schema.ResourceData, cfg ConfiguredClient) ([]*schema.ResourceData, error) {
	s := strings.Split(d.Id(), "/")
	if len(s) >= 3 {
		return nil, fmt.Errorf(
			"invalid agent pool input format: %s (expected <ORGANIZATION>/<AGENT POOL NAME> or <AGENT POOL ID>)",
			d.Id(),
		)
	} else if len(s) == 2 {
		org := s[0]
		poolName := s[1]
		pool, err := fetchAgentPool(org, poolName, cfg.Client)
		if err != nil {
			return nil, fmt.Errorf(
				"error retrieving agent pool with name %s from organization %s %w", poolName, org, err)
		}

		d.SetId(pool.ID)
	}

	return []*schema.ResourceData{d}, nil
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native agent pool settings
// ---------------------------------------------------------------------------
//
// The five settings below are not part of the TFE API. They travel in one native
// PATCH /agent-pools/:id after the go-tfe create or update (nativePatch, native_seam.go) and are
// read with a native GET after every read (nativeRead). They are Optional and Computed with no
// default, so a configuration that does not name them, a TFE configuration included, plans no
// change; removing one from the configuration keeps the server value, and a configuration clears
// one by setting its reset value ("" for the limits, 0 for keep_failed_jobs_for, false for
// limits_required, true for local_readthrough).

// agentPoolNativeSettings maps each native setting to its wire key.
var agentPoolNativeSettings = []struct{ key, wire string }{
	{"keep_failed_jobs_for", "keep-failed-jobs-for"},
	{"cpu_limit", "cpu-limit"},
	{"memory_limit", "memory-limit"},
	{"limits_required", "limits-required"},
	{"local_readthrough", "local-readthrough"},
}

// agentPoolNativeConfigValue returns the configured value of a native setting, or false when the
// configuration does not set it.
func agentPoolNativeConfigValue(raw cty.Value, key string) (any, bool) {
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

// agentPoolNativeChanges returns the native attributes to PATCH, by wire key, and the setting
// names they come from: on create every setting the configuration sets, on update those whose
// configured value differs from state.
func agentPoolNativeChanges(d *schema.ResourceData, create bool) (map[string]any, []string) {
	raw := d.GetRawConfig()
	changed := map[string]any{}
	var keys []string
	for _, s := range agentPoolNativeSettings {
		v, ok := agentPoolNativeConfigValue(raw, s.key)
		if !ok {
			continue
		}
		if !create {
			old, _ := d.GetChange(s.key)
			if fmt.Sprint(old) == fmt.Sprint(v) {
				continue
			}
		}
		changed[s.wire] = v
		keys = append(keys, s.key)
	}
	return changed, keys
}

// agentPoolNativeCreate applies the configured native settings of a new pool. A refusal is
// returned as a warning naming the settings, so the create succeeds and the next plan shows
// them as an in-place update.
func agentPoolNativeCreate(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) ([]string, error) {
	changed, keys := agentPoolNativeChanges(d, true)
	return keys, config.nativePatch(ctx, "/agent-pools/"+d.Id(), "agent-pools", changed)
}

// agentPoolCreateDiagnostics is the one warning of a create whose native PATCH (patchErr) or
// read-back (readErr) failed, or none. A PATCH the API refused (4xx) is reported apart from one
// whose outcome is unknown (a 5xx or a transport error). With the read-back, the state holds the
// values Stackweaver has; without it, the state holds the configured values, which the warning
// names as not confirmed, and it asks for a refresh.
func agentPoolCreateDiagnostics(id string, keys []string, patchErr, readErr error) diag.Diagnostics {
	settings := strings.Join(keys, ", ")
	var outcome string
	if patchErr != nil {
		var apiErr *stackweaver.APIError
		if errors.As(patchErr, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 {
			outcome = fmt.Sprintf("Stackweaver refused its native settings %s: %s", settings, patchErr)
		} else {
			outcome = fmt.Sprintf("applying its native settings %s had an unknown outcome: %s", settings, patchErr)
		}
	}
	switch {
	case patchErr == nil && readErr == nil:
		return nil
	case readErr == nil:
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Agent pool created without confirmed native settings",
			Detail: fmt.Sprintf("Stackweaver created agent pool %s, but %s. The pool is saved with the values Stackweaver holds, "+
				"and the next plan shows any setting that did not apply as an in-place update.", id, outcome),
		}}
	case patchErr == nil:
		// Describe only the writes that ran: a stock create sends no native PATCH (R-21 F-04).
		wrote := fmt.Sprintf("Stackweaver created agent pool %s", id)
		if len(keys) > 0 {
			wrote += " and applied its native settings " + settings
		}
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Agent pool created but not read back",
			Detail: fmt.Sprintf("%s, but reading it back failed: %s. "+
				"The pool is saved with the configured values; refresh it (terraform apply -refresh-only) to read what Stackweaver holds.", wrote, readErr),
		}}
	default:
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Agent pool created with unconfirmed native settings",
			Detail: fmt.Sprintf("Stackweaver created agent pool %s, but %s, and reading it back failed: %s. "+
				"The pool is saved with the configured values of %s, which Stackweaver has not confirmed; "+
				"refresh it (terraform apply -refresh-only) before the next apply.", id, outcome, readErr, settings),
		}}
	}
}

// agentPoolNativeUpdate applies the native settings whose configured value changed.
func agentPoolNativeUpdate(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) error {
	changed, keys := agentPoolNativeChanges(d, false)
	if err := config.nativePatch(ctx, "/agent-pools/"+d.Id(), "agent-pools", changed); err != nil {
		return fmt.Errorf("updating the native settings %s of agent pool %s: %w", strings.Join(keys, ", "), d.Id(), err)
	}
	return nil
}

// agentPoolNativeRead reads the native settings of the pool into state.
func agentPoolNativeRead(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) error {
	attrs, err := config.nativeRead(ctx, "/agent-pools/"+d.Id())
	if err != nil {
		return fmt.Errorf("reading the native settings of agent pool %s: %w", d.Id(), err)
	}
	return setAgentPoolNative(d, attrs)
}

// setAgentPoolNative sets each native setting attrs carries.
func setAgentPoolNative(d *schema.ResourceData, attrs map[string]any) error {
	for _, s := range agentPoolNativeSettings {
		var v any
		var ok bool
		switch s.key {
		case "keep_failed_jobs_for":
			var n int64
			n, ok = nativeInt(attrs, s.wire)
			v = int(n)
		case "cpu_limit", "memory_limit":
			v, ok = nativeString(attrs, s.wire)
		default:
			v, ok = nativeBool(attrs, s.wire)
		}
		if !ok {
			continue
		}
		if err := d.Set(s.key, v); err != nil {
			return err
		}
	}
	return nil
}

// agentPoolNativeCustomizeDiff plans every native setting whose configured value differs from
// state. The legacy SDK otherwise reads a configured "" over a set Computed string as unset and
// plans nothing, so a configured reset value would never reach the API.
func agentPoolNativeCustomizeDiff(_ context.Context, diff *schema.ResourceDiff, _ interface{}) error {
	if diff.Id() == "" {
		return nil
	}
	raw := diff.GetRawConfig()
	for _, s := range agentPoolNativeSettings {
		v, ok := agentPoolNativeConfigValue(raw, s.key)
		if !ok {
			continue
		}
		old, _ := diff.GetChange(s.key)
		if fmt.Sprint(old) == fmt.Sprint(v) {
			continue
		}
		if err := diff.SetNew(s.key, v); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
