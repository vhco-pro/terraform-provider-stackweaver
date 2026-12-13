// Copyright IBM Corp. 2018, 2025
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
	"net/http"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func dataSourceTFEAgentPool() *schema.Resource {
	return &schema.Resource{
		// Stackweaver delta: the read is a ReadContext so a refused queue-depth read can be a
		// warning (see the native block below).
		ReadContext: dataSourceTFEAgentPoolReadContext,

		Schema: map[string]*schema.Schema{
			"name": {
				Type:     schema.TypeString,
				Required: true,
			},

			"organization": {
				Type:     schema.TypeString,
				Optional: true,
			},

			"organization_scoped": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			"allowed_workspace_ids": {
				Type:     schema.TypeSet,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
			},

			"allowed_project_ids": {
				Type:     schema.TypeSet,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
			},

			"excluded_workspace_ids": {
				Type:     schema.TypeSet,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
			},

			// Stackweaver delta: the native pool settings and the queue depth (see the native
			// block below).
			"keep_failed_jobs_for": {
				Type:     schema.TypeInt,
				Computed: true,
			},
			"cpu_limit": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"memory_limit": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"limits_required": {
				Type:     schema.TypeBool,
				Computed: true,
			},
			"local_readthrough": {
				Type:     schema.TypeBool,
				Computed: true,
			},
			"pending_by_engine": {
				Type:     schema.TypeMap,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeInt},
			},
			"capacity": {
				Type:     schema.TypeInt,
				Computed: true,
			},
			"in_flight": {
				Type:     schema.TypeInt,
				Computed: true,
			},
			"headroom": {
				Type:     schema.TypeInt,
				Computed: true,
			},
		},
	}
}

func dataSourceTFEAgentPoolRead(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	// Get the name and organization.
	name := d.Get("name").(string)
	organization, err := config.schemaOrDefaultOrganization(d)
	if err != nil {
		return err
	}

	pool, err := fetchAgentPool(organization, name, config.Client)
	if err != nil {
		return err
	}

	d.SetId(pool.ID)
	d.Set("organization_scoped", pool.OrganizationScoped)

	var allowedProjectIDs []string
	for _, allowedProjectID := range pool.AllowedProjects {
		allowedProjectIDs = append(allowedProjectIDs, allowedProjectID.ID)
	}
	d.Set("allowed_project_ids", allowedProjectIDs)

	var allowedWorkspaceIDs []string
	for _, allowedWorkspaceID := range pool.AllowedWorkspaces {
		allowedWorkspaceIDs = append(allowedWorkspaceIDs, allowedWorkspaceID.ID)
	}
	d.Set("allowed_workspace_ids", allowedWorkspaceIDs)

	var excludedWorkspaceIDs []string
	for _, excludedWorkspaceID := range pool.ExcludedWorkspaces {
		excludedWorkspaceIDs = append(excludedWorkspaceIDs, excludedWorkspaceID.ID)
	}
	d.Set("excluded_workspace_ids", excludedWorkspaceIDs)

	return nil
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native agent pool settings and queue depth
// ---------------------------------------------------------------------------
//
// After the upstream read, the data source reads the pool's native settings with a native GET of
// the pool and its queue depth from GET /agent-pools/:id/queue-depth. The queue-depth route
// authorizes differently from the pool read: a user's credential must manage the organization's
// agent pools, a scoped organization API key needs runner:register and an owner who may manage
// them, and an agent token must belong to the pool. When it is refused, the queue-depth attributes stay null and the
// lookup returns a warning, so a lookup that works without the scope keeps working.

func dataSourceTFEAgentPoolReadContext(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	if err := dataSourceTFEAgentPoolRead(d, meta); err != nil {
		return diag.FromErr(err)
	}
	config := meta.(ConfiguredClient)

	attrs, err := config.nativeRead(ctx, "/agent-pools/"+d.Id())
	if err != nil {
		// go-tfe found the pool; a failed settings read, a 404 included, leaves the settings and
		// the queue depth null with a warning, so a configuration that uses only the pool's id
		// still plans (R-16 F-02).
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Agent pool settings not read",
			Detail: fmt.Sprintf("Stackweaver returned agent pool %s, but reading its native settings failed: %s. "+
				"The settings and the queue depth are left null; the next read tries again.", d.Id(), err),
		}}
	}
	if err := setAgentPoolNative(d, attrs); err != nil {
		return diag.FromErr(err)
	}

	depth, err := config.nativeRead(ctx, "/agent-pools/"+d.Id()+"/queue-depth")
	if err != nil {
		var apiErr *stackweaver.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusForbidden {
			return diag.Diagnostics{{
				Severity: diag.Warning,
				Summary:  "Agent pool queue depth not read",
				Detail: fmt.Sprintf("Stackweaver refused the queue depth of agent pool %s: %s. "+
					"Reading it needs a user's credential that may manage the organization's agent pools, "+
					"a scoped organization API key with the runner:register scope whose owner may manage them, "+
					"or an agent token, which must belong to the pool. "+
					"pending_by_engine, capacity, in_flight and headroom are left null.", d.Id(), err),
			}}
		}
		// Any other failure, a 5xx or a lost response included, leaves the queue depth
		// unknown but the pool and its settings read: the lookup keeps them, so a
		// configuration that uses only the pool still plans (R-15 F-03).
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Agent pool queue depth not read",
			Detail: fmt.Sprintf("Stackweaver could not return the queue depth of agent pool %s: %s. "+
				"pending_by_engine, capacity, in_flight and headroom are left null; the next read tries again.", d.Id(), err),
		}}
	}
	return diag.FromErr(setAgentPoolQueueDepth(d, depth))
}

// setAgentPoolQueueDepth sets the queue-depth attributes from a queue-depths document's
// attributes.
func setAgentPoolQueueDepth(d *schema.ResourceData, attrs map[string]any) error {
	if byEngine, ok := attrs["pending-by-engine"].(map[string]any); ok {
		pending := map[string]any{}
		for _, engine := range []string{"tofu", "ansible", "any"} {
			if n, ok := nativeInt(byEngine, engine); ok {
				pending[engine] = int(n)
			}
		}
		if err := d.Set("pending_by_engine", pending); err != nil {
			return err
		}
	}
	for key, wire := range map[string]string{"capacity": "capacity", "in_flight": "in-flight", "headroom": "headroom"} {
		if n, ok := nativeInt(attrs, wire); ok {
			if err := d.Set(key, int(n)); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
