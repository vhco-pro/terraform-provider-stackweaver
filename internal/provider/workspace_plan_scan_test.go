// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Plan security scanning settings on stackweaver_workspace (Stackweaver plan security scanning,
// AC-12): five Optional and Computed attributes, validated at plan time, sent in the native PATCH
// and read back, so a configuration that names none keeps the API's defaults without drift.

var workspacePlanScanTestKeys = []string{
	"plan_scan_mode", "plan_scan_scanners", "plan_scan_severity_threshold", "plan_scan_checkov_severity", "plan_scan_ignored_rules",
}

func TestWorkspacePlanScanSchema(t *testing.T) {
	r := resourceTFEWorkspace()
	for _, k := range workspacePlanScanTestKeys {
		a, ok := r.Schema[k]
		if !ok {
			t.Errorf("attribute %s is missing", k)
			continue
		}
		if !a.Optional || !a.Computed || a.Required || a.Default != nil || a.ForceNew {
			t.Errorf("attribute %s must be Optional and Computed with no default and not ForceNew", k)
		}
	}
	for k, cases := range map[string]map[string]bool{
		"plan_scan_mode":               {"off": true, "advisory": true, "mandatory": true, "blocking": false, "": false},
		"plan_scan_severity_threshold": {"low": true, "critical": true, "severe": false},
		"plan_scan_checkov_severity":   {"medium": true, "unknown": false},
	} {
		a := r.Schema[k]
		for v, valid := range cases {
			if _, errs := a.ValidateFunc(v, k); (len(errs) == 0) != valid {
				t.Errorf("%s = %q: valid %v, errors %v", k, v, valid, errs)
			}
		}
	}
	scanners := r.Schema["plan_scan_scanners"]
	if scanners.Type != schema.TypeSet || scanners.MinItems != 1 {
		t.Errorf("plan_scan_scanners must be a set of at least one scanner: %+v", scanners)
	}
	for v, valid := range map[string]bool{"trivy": true, "checkov": true, "tfsec": false} {
		if _, errs := scanners.Elem.(*schema.Schema).ValidateFunc(v, "plan_scan_scanners"); (len(errs) == 0) != valid {
			t.Errorf("scanner %q: valid %v, errors %v", v, valid, errs)
		}
	}
	rules := r.Schema["plan_scan_ignored_rules"]
	if rules.Type != schema.TypeSet || rules.MaxItems != 200 {
		t.Errorf("plan_scan_ignored_rules must be a set of up to 200 rule IDs: %+v", rules)
	}
	for v, valid := range map[string]bool{"AWS-0080": true, "CKV2_AWS_6": true, "AWS 0080": false} {
		if _, errs := rules.Elem.(*schema.Schema).ValidateFunc(v, "plan_scan_ignored_rules"); (len(errs) == 0) != valid {
			t.Errorf("rule %q: valid %v, errors %v", v, valid, errs)
		}
	}

	ds := dataSourceTFEWorkspace()
	for _, k := range workspacePlanScanTestKeys {
		if a, ok := ds.Schema[k]; !ok || !a.Computed || a.Optional {
			t.Errorf("data source attribute %s must be read-only", k)
		}
	}
}

func TestWorkspacePlanScanCreateSendsAndReads(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, nil, workspaceNativeTestConfig(map[string]any{
		"plan_scan_mode":               "mandatory",
		"plan_scan_scanners":           []any{"trivy", "checkov"},
		"plan_scan_severity_threshold": "critical",
		"plan_scan_checkov_severity":   "medium",
		"plan_scan_ignored_rules":      []any{"AWS-0080"},
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	native := levelWrites(api.take(), false)
	want := `{"data":{"attributes":{"plan-scan-checkov-severity":"medium","plan-scan-ignored-rules":["AWS-0080"],` +
		`"plan-scan-mode":"mandatory","plan-scan-scanners":["checkov","trivy"],"plan-scan-severity-threshold":"critical"},"type":"workspaces"}}`
	if len(native) != 1 || native[0].method != http.MethodPatch || native[0].body != want {
		t.Fatalf("native writes = %+v\nwant one PATCH %s", native, want)
	}
	for k, v := range map[string]string{
		"plan_scan_mode": "mandatory", "plan_scan_severity_threshold": "critical", "plan_scan_checkov_severity": "medium",
		"plan_scan_scanners.#": "2", "plan_scan_ignored_rules.#": "1",
	} {
		if state.Attributes[k] != v {
			t.Errorf("state %s = %q, want %q", k, state.Attributes[k], v)
		}
	}
}

// A configuration that names no scan setting sends no native PATCH for them and reads the API's
// defaults for a new workspace, so it plans no change.
func TestWorkspacePlanScanUnsetSendsNothing(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, nil, workspaceNativeTestConfig(nil))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api.take(), false); len(native) != 0 {
		t.Fatalf("a create without scan settings sent %+v", native)
	}
	if state.Attributes["plan_scan_mode"] != "advisory" || state.Attributes["plan_scan_scanners.#"] != "1" {
		t.Errorf("state did not read the API's defaults: %v", state.Attributes)
	}
}

// TestAccStackweaverWorkspace_planScanSettings: the scan settings are created, updated, imported
// and read back without drift, the data source reads them, and removing them from the configuration
// keeps the API's values.
func TestAccStackweaverWorkspace_planScanSettings(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_workspace.test"
	org := testAccOrganization()
	workspaceName := testAccName("scan-ws")
	config := func(settings string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace" "test" {
  name         = %q
  organization = %q
  %s
}
`, workspaceName, org, settings)
	}
	first := `
  plan_scan_mode               = "mandatory"
  plan_scan_scanners           = ["trivy", "checkov"]
  plan_scan_severity_threshold = "critical"
  plan_scan_checkov_severity   = "medium"
  plan_scan_ignored_rules      = ["AWS-0080", "CKV_AWS_16"]
`
	second := `
  plan_scan_mode               = "advisory"
  plan_scan_scanners           = ["trivy"]
  plan_scan_severity_threshold = "high"
  plan_scan_checkov_severity   = "high"
  plan_scan_ignored_rules      = []
`
	const data = "data.stackweaver_workspace.test"
	withData := func(settings string) string {
		return config(settings) + `
data "stackweaver_workspace" "test" {
  name         = stackweaver_workspace.test.name
  organization = stackweaver_workspace.test.organization
}
`
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: withData(first),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "plan_scan_mode", "mandatory"),
					resource.TestCheckResourceAttr(data, "plan_scan_mode", "mandatory"),
					resource.TestCheckResourceAttr(data, "plan_scan_severity_threshold", "critical"),
					resource.TestCheckResourceAttr(data, "plan_scan_checkov_severity", "medium"),
					resource.TestCheckTypeSetElemAttr(data, "plan_scan_scanners.*", "checkov"),
					resource.TestCheckTypeSetElemAttr(data, "plan_scan_ignored_rules.*", "CKV_AWS_16"),
					resource.TestCheckResourceAttr(name, "plan_scan_scanners.#", "2"),
					resource.TestCheckResourceAttr(name, "plan_scan_ignored_rules.#", "2"),
					levelAccCheckAPI(t, name, workspaceAccPath, map[string]any{
						"plan-scan-mode": "mandatory", "plan-scan-severity-threshold": "critical", "plan-scan-checkov-severity": "medium",
					}),
				),
			},
			{
				Config: withData(first),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: config(second),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "plan_scan_mode", "advisory"),
					resource.TestCheckResourceAttr(name, "plan_scan_scanners.#", "1"),
					resource.TestCheckResourceAttr(name, "plan_scan_ignored_rules.#", "0"),
				),
			},
			{
				Config: config(strings.Replace(second, "[]", `["AWS-0080"]`, 1)),
				Check:  resource.TestCheckResourceAttr(name, "plan_scan_ignored_rules.#", "1"),
			},
			{
				// Clearing the ignored rules alone is an in-place update.
				Config: config(second),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "plan_scan_ignored_rules.#", "0"),
					levelAccCheckAPI(t, name, workspaceAccPath, map[string]any{"plan-scan-ignored-rules": []any{}}),
				),
			},
			{
				ResourceName:            name,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_delete"},
			},
			{
				Config: config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: levelAccCheckAPI(t, name, workspaceAccPath, map[string]any{"plan-scan-mode": "advisory"}),
			},
		},
	})
}
