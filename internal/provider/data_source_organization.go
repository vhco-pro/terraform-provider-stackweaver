// Copyright IBM Corp. 2018, 2025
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
	"net/url"

	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func dataSourceTFEOrganization() *schema.Resource {
	return &schema.Resource{
		// Stackweaver delta: ReadContext allows a failed native settings read to return a warning
		// while keeping the upstream attributes (see the native block below).
		ReadContext: dataSourceTFEOrganizationReadContext,

		Schema: map[string]*schema.Schema{
			"name": {
				Type:     schema.TypeString,
				Optional: true,
			},

			"external_id": {
				Type:     schema.TypeString,
				Computed: true,
			},

			"collaborator_auth_policy": {
				Type:     schema.TypeString,
				Computed: true,
			},

			"cost_estimation_enabled": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			"default_project_id": {
				Type:     schema.TypeString,
				Computed: true,
			},

			"email": {
				Type:     schema.TypeString,
				Computed: true,
			},

			"owners_team_saml_role_id": {
				Type:     schema.TypeString,
				Computed: true,
			},

			"two_factor_conformant": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			"send_passing_statuses_for_untriggered_speculative_plans": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			"aggregated_commit_status_enabled": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			"assessments_enforced": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			"speculative_plan_management_enabled": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			"enforce_hyok": {
				Type:     schema.TypeBool,
				Computed: true,
			},
			"max_ttl_enabled": {
				Type:     schema.TypeBool,
				Computed: true,
			},

			// Stackweaver delta: native organization settings (see the native block below).
			"registry_storage_limit": {
				Description: "Private registry storage limit in bytes. Zero uses the installation default. Null if the server does not report a value.",
				Type:        schema.TypeInt,
				Computed:    true,
			},
			"deletion_retention_days": {
				Description: "Number of days a deleted workspace, project or organization can be restored. Null if the server does not report a value.",
				Type:        schema.TypeInt,
				Computed:    true,
			},
		},
	}
}

func dataSourceTFEOrganizationRead(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	name, err := config.schemaOrDefaultOrganizationKey(d, "name")
	if err != nil {
		return err
	}

	log.Printf("[DEBUG] Read configuration for Organization: %s", name)
	org, err := config.Client.Organizations.Read(ctx, name)
	if err != nil {
		if err == tfe.ErrResourceNotFound {
			return fmt.Errorf("could not read organization '%s'", name)
		}
		return fmt.Errorf("Error retrieving organization: %w", err)
	}

	log.Printf("[DEBUG] Setting Organization Attributes")
	d.SetId(org.ExternalID)
	d.Set("name", org.Name)
	d.Set("external_id", org.ExternalID)
	d.Set("collaborator_auth_policy", org.CollaboratorAuthPolicy)
	d.Set("cost_estimation_enabled", org.CostEstimationEnabled)

	if org.DefaultProject != nil {
		d.Set("default_project_id", org.DefaultProject.ID)
	}

	d.Set("email", org.Email)
	d.Set("owners_team_saml_role_id", org.OwnersTeamSAMLRoleID)
	d.Set("two_factor_conformant", org.TwoFactorConformant)
	d.Set("send_passing_statuses_for_untriggered_speculative_plans", org.SendPassingStatusesForUntriggeredSpeculativePlans)
	d.Set("aggregated_commit_status_enabled", org.AggregatedCommitStatusEnabled)
	d.Set("assessments_enforced", org.AssessmentsEnforced)
	d.Set("speculative_plan_management_enabled", org.SpeculativePlanManagementEnabled)
	d.Set("enforce_hyok", org.EnforceHYOK)
	d.Set("max_ttl_enabled", org.MaxTTLEnabled)

	return nil
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native organization settings on the data source
// ---------------------------------------------------------------------------

// organizationDataSourceNativeIntSettings maps each computed native integer attribute of the
// organization data source to its JSON:API wire key.
var organizationDataSourceNativeIntSettings = []struct{ key, wire string }{
	{"registry_storage_limit", "registry-storage-limit"},
	{"deletion_retention_days", "deletion-retention-days"},
}

func dataSourceTFEOrganizationReadContext(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	if err := dataSourceTFEOrganizationRead(d, meta); err != nil {
		return diag.FromErr(err)
	}
	config := meta.(ConfiguredClient)
	name := d.Get("name").(string)
	attrs, err := config.nativeRead(ctx, "/organizations/"+url.PathEscape(name))
	if err != nil {
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Organization native settings not read",
			Detail: fmt.Sprintf("Stackweaver returned organization %s, but reading its native settings failed: %s. "+
				"The Stackweaver-only settings are left null; the next read tries again.", name, err),
		}}
	}
	for _, s := range organizationDataSourceNativeIntSettings {
		if n, ok := nativeInt(attrs, s.wire); ok {
			if err := d.Set(s.key, int(n)); err != nil {
				return diag.FromErr(err)
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
