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

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

var (
	backoffMin = 1000.0
	backoffMax = 3000.0
)

var applyPendingStatuses = map[tfe.RunStatus]bool{
	tfe.RunConfirmed:          true,
	tfe.RunApplyQueued:        true,
	tfe.RunApplying:           true,
	tfe.RunQueuing:            true,
	tfe.RunFetching:           true,
	tfe.RunQueuingApply:       true,
	tfe.RunPreApplyRunning:    true,
	tfe.RunPreApplyCompleted:  true,
	tfe.RunPostApplyRunning:   true,
	tfe.RunPostApplyCompleted: true,
}

var applyDoneStatuses = map[tfe.RunStatus]bool{
	tfe.RunApplied: true,
	tfe.RunErrored: true,
}

var confirmationPendingStatuses = map[tfe.RunStatus]bool{
	tfe.RunPostPlanCompleted: true,
	tfe.RunPlanned:           true,
	tfe.RunCostEstimated:     true,
	tfe.RunPolicyChecked:     true,
}

var confirmationDoneStatuses = map[tfe.RunStatus]bool{
	tfe.RunConfirmed:         true,
	tfe.RunApplyQueued:       true,
	tfe.RunApplying:          true,
	tfe.RunPrePlanCompleted:  true,
	tfe.RunPrePlanRunning:    true,
	tfe.RunQueuingApply:      true,
	tfe.RunPreApplyCompleted: true,
}

var policyOverriddenStatuses = map[tfe.RunStatus]bool{
	tfe.RunPolicyChecked:    true,
	tfe.RunConfirmed:        true,
	tfe.RunApplyQueued:      true,
	tfe.RunApplying:         true,
	tfe.RunPrePlanCompleted: true,
	tfe.RunPrePlanRunning:   true,
}

var policyOverridePendingStatuses = map[tfe.RunStatus]bool{
	tfe.RunPolicyOverride: true,
}

func resourceTFEWorkspaceRun() *schema.Resource {
	return &schema.Resource{
		Create: resourceTFEWorkspaceRunCreate,
		Delete: resourceTFEWorkspaceRunDelete,
		Read:   resourceTFEWorkspaceRunRead,
		Update: resourceTFEWorkspaceRunUpdate,
		// Stackweaver delta: refuse run-option combinations the API refuses at plan time.
		CustomizeDiff: workspaceRunCustomizeDiff,
		SchemaVersion: 1,
		Schema: map[string]*schema.Schema{
			"workspace_id": {
				Type:     schema.TypeString,
				Required: true,
				ForceNew: true,
			},
			"apply": {
				Type:         schema.TypeList,
				Elem:         workspaceRunBlockSchema(true),
				Optional:     true,
				AtLeastOneOf: []string{"apply", "destroy"},
				MaxItems:     1,
			},
			"destroy": {
				Type:     schema.TypeList,
				Elem:     workspaceRunBlockSchema(false),
				Optional: true,
				MaxItems: 1,
			},
		},
	}
}

func resourceTFEWorkspaceRunCreate(d *schema.ResourceData, meta interface{}) error {
	// var isDestroyRun & currentRetryAttempts is declared for the sole purpose of code readability
	isDestroyRun := false
	currentRetryAttempts := 0
	return createWorkspaceRun(d, meta, isDestroyRun, currentRetryAttempts)
}

func resourceTFEWorkspaceRunDelete(d *schema.ResourceData, meta interface{}) error {
	// var isDestroyRun & currentRetryAttempts is declared for the sole purpose of code readability
	isDestroyRun := true
	currentRetryAttempts := 0
	return createWorkspaceRun(d, meta, isDestroyRun, currentRetryAttempts)
}

func resourceTFEWorkspaceRunUpdate(d *schema.ResourceData, meta interface{}) error {
	// Stackweaver delta: refuse late-resolved invalid run-option combinations before saving state.
	if err := validateWorkspaceRunOptionData(d); err != nil {
		return err
	}
	if err := validateWorkspaceRunApplyOptions(d); err != nil {
		return err
	}
	// update is a noop since this resource only creates a run during a destroy or an initial apply phase
	return nil
}

func resourceTFEWorkspaceRunRead(d *schema.ResourceData, meta interface{}) error {
	// First check whether this is a destroy-only run
	_, ok := d.GetOk("apply")
	if !ok {
		// If there's no apply, then there won't be anything to "read" until we
		// do a destroy run. Return now and leave the ID alone, so that we keep
		// the resource in the state and get a destroy run when the time comes.
		log.Printf("[DEBUG] Run %s (random ID) has no apply; nothing to read for refresh", d.Id())
		return nil
	}

	config := meta.(ConfiguredClient)

	log.Printf("[DEBUG] Read run for: %s", d.Id())
	runID := d.Id()
	_, err := config.Client.Runs.Read(ctx, runID)
	if err != nil {
		if errors.Is(err, tfe.ErrResourceNotFound) {
			// It would be very strange for this to happen, since runs can't
			// normally be deleted independently. But this *probably* means we
			// never performed the initial apply, so we'll remove the missing
			// run from the state to force an apply to happen.
			log.Printf("[DEBUG] Run %s does not exist", d.Id())
			d.SetId("")
			return nil
		}
		return fmt.Errorf("error reading run %s: %w", d.Id(), err)
	}

	return nil
}

func resourceTFEWorkspaceRunSchema() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			"manual_confirm": {
				Type:     schema.TypeBool,
				Required: true,
			},
			"message": {
				Type:     schema.TypeString,
				Optional: true,
			},
			"retry": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},
			"retry_attempts": {
				Type:     schema.TypeInt,
				Optional: true,
				Default:  3,
			},
			"retry_backoff_min": {
				Type:     schema.TypeInt,
				Optional: true,
				Default:  1,
			},
			"retry_backoff_max": {
				Type:     schema.TypeInt,
				Optional: true,
				Default:  30,
			},
			"wait_for_run": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Stackweaver delta: run options
// ---------------------------------------------------------------------------

func workspaceRunBlockSchema(isApply bool) *schema.Resource {
	r := resourceTFEWorkspaceRunSchema()
	r.Schema["target_addrs"] = &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		Elem:        &schema.Schema{Type: schema.TypeString},
		Description: "Resource or module addresses to target in the run. Only those objects and their dependencies are planned and applied. An empty list means the run is untargeted. Needs the Stackweaver release after 5.192.0.",
	}
	r.Schema["refresh"] = &schema.Schema{
		Type:        schema.TypeBool,
		Optional:    true,
		Default:     true,
		Description: "Whether to refresh state before planning. Set to false to skip refresh. Needs the Stackweaver release after 5.192.0.",
	}
	r.Schema["variables"] = &schema.Schema{
		Type:        schema.TypeMap,
		Optional:    true,
		Sensitive:   true,
		Elem:        &schema.Schema{Type: schema.TypeString},
		Description: "Run-specific Terraform input variables as HCL expressions, taking precedence over workspace variables and non-priority variable sets. Values are never read back from the API and are stored in the Terraform state. Setting variables requires permission to write the workspace's variables. Needs the Stackweaver release after 5.192.0.",
	}
	if isApply {
		r.Schema["replace_addrs"] = &schema.Schema{
			Type:        schema.TypeList,
			Optional:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "Resource instance addresses to force-replace in the apply run. Automatic retries after an apply error are disabled when set (plan retries still apply). Needs the Stackweaver release after 5.192.0.",
		}
		r.Schema["refresh_only"] = &schema.Schema{
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     false,
			Description: "Whether to run in refresh-only mode, updating state without modifying infrastructure. Cannot be used with refresh = false. Needs the Stackweaver release after 5.192.0.",
		}
	}
	return r
}

func workspaceRunCustomizeDiff(_ context.Context, diff *schema.ResourceDiff, _ interface{}) error {
	raw := diff.GetRawConfig()
	if raw != cty.NilVal && !raw.IsNull() {
		for _, block := range []string{"apply", "destroy"} {
			if err := validateRunOptionCollections(raw, block, true); err != nil {
				return err
			}
		}
		return validateWorkspaceRunRawConfig(raw)
	}
	applyArgs, ok := diff.GetOk("apply")
	if !ok {
		return nil
	}
	list, ok := applyArgs.([]interface{})
	if !ok || len(list) == 0 {
		return nil
	}
	if !diff.NewValueKnown("apply.0.refresh_only") || !diff.NewValueKnown("apply.0.refresh") {
		return nil
	}
	block, ok := list[0].(map[string]interface{})
	if !ok {
		return nil
	}
	refreshOnly, _ := block["refresh_only"].(bool)
	refresh := true
	if v, ok := block["refresh"].(bool); ok {
		refresh = v
	}
	if refreshOnly && !refresh {
		return fmt.Errorf("apply.0.refresh_only cannot be true when apply.0.refresh is false")
	}
	return nil
}

func validateWorkspaceRunOptionData(d *schema.ResourceData) error {
	for _, raw := range []cty.Value{d.GetRawConfig(), d.GetRawPlan()} {
		for _, block := range []string{"apply", "destroy"} {
			if err := validateRunOptionCollections(raw, block, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRunOptionCollections(raw cty.Value, block string, allowUnknown bool) error {
	if raw == cty.NilVal || raw.IsNull() || !raw.IsKnown() {
		return nil
	}
	blocks := raw.GetAttr(block)
	if blocks.IsNull() || (blocks.IsKnown() && blocks.LengthInt() == 0) {
		return nil
	}
	if !blocks.IsKnown() {
		if allowUnknown {
			return nil
		}
		return fmt.Errorf("%s must be known before starting or saving a run", block)
	}
	options := blocks.Index(cty.NumberIntVal(0))
	if options.IsNull() {
		return nil
	}
	for _, name := range []string{"target_addrs", "replace_addrs", "variables"} {
		if !options.Type().HasAttribute(name) {
			continue
		}
		value := options.GetAttr(name)
		if value.IsNull() {
			continue
		}
		path := block + ".0." + name
		if !value.IsKnown() {
			if allowUnknown {
				continue
			}
			return fmt.Errorf("%s must be known before starting or saving a run", path)
		}
		for it := value.ElementIterator(); it.Next(); {
			_, member := it.Element()
			if !member.IsKnown() && allowUnknown {
				continue
			}
			if member.IsNull() || !member.IsKnown() || !member.Type().Equals(cty.String) {
				return fmt.Errorf("%s must contain non-null strings known before starting or saving a run", path)
			}
			if name != "variables" && member.AsString() == "" {
				return fmt.Errorf("%s must contain non-empty strings", path)
			}
		}
	}
	return nil
}

func validateWorkspaceRunRawConfig(raw cty.Value) error {
	if raw == cty.NilVal || raw.IsNull() || !raw.IsKnown() || !raw.Type().IsObjectType() || !raw.Type().HasAttribute("apply") {
		return nil
	}
	applyVal := raw.GetAttr("apply")
	if applyVal.IsNull() || !applyVal.IsKnown() {
		return nil
	}
	if !applyVal.Type().IsListType() && !applyVal.Type().IsTupleType() {
		return nil
	}
	if applyVal.LengthInt() == 0 {
		return nil
	}
	block := applyVal.Index(cty.NumberIntVal(0))
	if block.IsNull() || !block.IsKnown() || !block.Type().IsObjectType() {
		return nil
	}
	if !block.Type().HasAttribute("refresh_only") || !block.Type().HasAttribute("refresh") {
		return nil
	}
	refreshOnlyVal := block.GetAttr("refresh_only")
	refreshVal := block.GetAttr("refresh")
	if !refreshOnlyVal.IsKnown() || !refreshVal.IsKnown() {
		return nil
	}
	refreshOnly := !refreshOnlyVal.IsNull() && refreshOnlyVal.True()
	refresh := refreshVal.IsNull() || refreshVal.True()
	if refreshOnly && !refresh {
		return fmt.Errorf("apply.0.refresh_only cannot be true when apply.0.refresh is false")
	}
	return nil
}

func validateWorkspaceRunApplyOptions(d *schema.ResourceData) error {
	applyArgs, ok := d.GetOk("apply")
	if !ok {
		return nil
	}
	list, ok := applyArgs.([]interface{})
	if !ok || len(list) == 0 {
		return nil
	}
	block, ok := list[0].(map[string]interface{})
	if !ok {
		return nil
	}
	_, err := extractWorkspaceRunOptions(block, "apply")
	return err
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
