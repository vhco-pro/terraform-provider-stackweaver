// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccTFEWorkspaceRun_allowEmptyApply needs a Stackweaver with allow-empty-apply
// (michielvha/stackweaver#1076) and a launcher that runs the workspace's jobs.
func TestAccTFEWorkspaceRun_allowEmptyApply(t *testing.T) {
	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}

	org, orgCleanup := createOrganization(t, tfeClient, tfe.OrganizationCreateOptions{
		Name:  tfe.String("tst-" + randomString(t)),
		Email: tfe.String(fmt.Sprintf("%s@tfe.local", randomString(t))),
	})
	t.Cleanup(orgCleanup)

	const emptyConfig, changesConfig = "test-fixtures/empty-config", "test-fixtures/terraform-data-config"
	cases := map[string]struct {
		config         string
		settings       string
		wantEmptyApply bool
		wantChanges    bool
		wantStatus     tfe.RunStatus
	}{
		"empty plan is applied": {
			config:         emptyConfig,
			settings:       "manual_confirm = false\nallow_empty_apply = true",
			wantEmptyApply: true,
			wantStatus:     tfe.RunApplied,
		},
		"empty plan is applied without the manual confirm": {
			config:         emptyConfig,
			settings:       "manual_confirm = true\nallow_empty_apply = true",
			wantEmptyApply: true,
			wantStatus:     tfe.RunApplied,
		},
		"plan with changes is confirmed and applied": {
			config:         changesConfig,
			settings:       "manual_confirm = false\nallow_empty_apply = true",
			wantEmptyApply: true,
			wantChanges:    true,
			wantStatus:     tfe.RunApplied,
		},
		"empty plan without the setting is not applied": {
			config:     emptyConfig,
			settings:   "manual_confirm = false",
			wantStatus: tfe.RunPlannedAndFinished,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ws := createTempWorkspace(t, tfeClient, org.Name)
			cv := createAndUploadConfigurationVersion(t, ws, tfeClient, tc.config)

			run := &tfe.Run{}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				Steps: []resource.TestStep{
					{
						// The step also fails when the plan after the apply is not empty.
						Config: fmt.Sprintf(`
resource "tfe_workspace_run" "this" {
  workspace_id = %q

  apply {
    %s
    retry = false
  }
}`, ws.ID, tc.settings),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceRunExistWithExpectedStatus("tfe_workspace_run.this", run, tc.wantStatus),
							func(*terraform.State) error {
								if run.ConfigurationVersion == nil || run.ConfigurationVersion.ID != cv.ID {
									return fmt.Errorf("run configuration version = %+v, want %s", run.ConfigurationVersion, cv.ID)
								}
								if run.AllowEmptyApply != tc.wantEmptyApply {
									return fmt.Errorf("allow-empty-apply = %t, want %t", run.AllowEmptyApply, tc.wantEmptyApply)
								}
								if run.HasChanges != tc.wantChanges {
									return fmt.Errorf("has-changes = %t, want %t", run.HasChanges, tc.wantChanges)
								}
								return nil
							},
						),
					},
				},
			})
		})
	}
}
