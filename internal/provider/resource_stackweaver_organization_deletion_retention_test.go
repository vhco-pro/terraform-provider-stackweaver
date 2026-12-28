// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestOrganizationDeletionRetentionDaysSchema(t *testing.T) {
	r := resourceTFEOrganization()
	a, ok := r.Schema["deletion_retention_days"]
	if !ok {
		t.Fatal("attribute deletion_retention_days is missing")
	}
	if !a.Optional || !a.Computed || a.Required || a.Default != nil || a.DefaultFunc != nil || a.ForceNew {
		t.Error("deletion_retention_days must be Optional and Computed with no default and not ForceNew")
	}
	if a.Description == "" {
		t.Error("deletion_retention_days must have a schema description")
	}
	if a.ValidateFunc == nil {
		t.Fatal("deletion_retention_days has no range validator")
	}
	for _, v := range []int{1, 30, 365} {
		if _, errs := a.ValidateFunc(v, "deletion_retention_days"); len(errs) > 0 {
			t.Errorf("deletion_retention_days = %d refused: %v", v, errs)
		}
	}
	for _, v := range []int{-1, 0, 366} {
		if _, errs := a.ValidateFunc(v, "deletion_retention_days"); len(errs) == 0 {
			t.Errorf("deletion_retention_days = %d accepted", v)
		}
	}
}

func TestOrganizationDeletionRetentionDaysCRUD(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)

	// Create with deletion_retention_days sends one native PATCH carrying only that attribute.
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(map[string]any{"deletion_retention_days": 14}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	want := `{"data":{"attributes":{"deletion-retention-days":14},"type":"organizations"}}`
	if native := levelWrites(api.take(), false); len(native) != 1 || native[0].body != want {
		t.Fatalf("native writes = %+v, want %s", native, want)
	}
	if state.Attributes["deletion_retention_days"] != "14" {
		t.Fatalf("state deletion_retention_days = %q, want 14", state.Attributes["deletion_retention_days"])
	}

	// Unchanged configuration plans nothing.
	if d, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"deletion_retention_days": 14})); d != nil {
		t.Fatalf("unchanged config planned %v", d.Attributes)
	}

	// Removing it from configuration plans nothing and keeps the server's value.
	if d, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(nil)); d != nil {
		t.Fatalf("removing deletion_retention_days planned %v", d.Attributes)
	}
	if api.orgNative["deletion-retention-days"] != int64(14) {
		t.Errorf("server value = %v, want 14", api.orgNative["deletion-retention-days"])
	}

	// Updating sends only the native PATCH, no go-tfe PATCH.
	state, diags = levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"deletion_retention_days": 90}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	if p := levelPatches(reqs, true); len(p) != 0 {
		t.Errorf("go-tfe PATCHes = %+v, want none", p)
	}
	wantUpdate := `{"data":{"attributes":{"deletion-retention-days":90},"type":"organizations"}}`
	if p := levelPatches(reqs, false); len(p) != 1 || p[0].body != wantUpdate {
		t.Fatalf("native PATCHes = %+v, want %s", p, wantUpdate)
	}
	if state.Attributes["deletion_retention_days"] != "90" {
		t.Errorf("state deletion_retention_days = %q, want 90", state.Attributes["deletion_retention_days"])
	}

	// Import reads deletion_retention_days from the server.
	api.orgNative["deletion-retention-days"] = int64(45)
	r := resourceTFEOrganization()
	d := r.Data(&sdkterraform.InstanceState{ID: "acme"})
	if err := resourceTFEOrganizationRead(d, meta); err != nil {
		t.Fatalf("read after import: %v", err)
	}
	if got := d.Get("deletion_retention_days").(int); got != 45 {
		t.Errorf("imported deletion_retention_days = %d, want 45", got)
	}
}

func TestOrganizationDeletionRetentionDaysLeftOutAndOlderAPI(t *testing.T) {
	// Left out on create sends no native PATCH and plans empty on an older API without the attribute.
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(nil))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api.take(), false); len(native) != 0 {
		t.Fatalf("create without deletion_retention_days sent %+v", native)
	}
	if state.Attributes["deletion_retention_days"] != "0" {
		t.Errorf("state deletion_retention_days = %q, want 0 on an older API", state.Attributes["deletion_retention_days"])
	}
	if d, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(nil)); d != nil {
		t.Fatalf("plan with attribute left out on older API = %v, want empty", d.Attributes)
	}
}

func TestOrganizationDeletionRetentionDaysRefusals(t *testing.T) {
	const perm = "You do not have permission to update this organization"
	api := &levelAPI{refuseStatus: http.StatusForbidden, refuseDetail: perm}
	meta := startLevelAPI(t, api)

	// On create a refusal is a warning so the organization is not tainted.
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(map[string]any{"deletion_retention_days": 60}))
	if diags.HasError() {
		t.Fatalf("create refusal returned an error: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, want := range []string{"deletion_retention_days", perm} {
		if !strings.Contains(msg, want) {
			t.Errorf("warning %q does not contain %q", msg, want)
		}
	}

	// On update 403, 404, 409, and 422 refusals are errors carrying the API text.
	for _, tc := range []struct {
		status int
		detail string
		want   string
	}{
		{http.StatusForbidden, perm, perm},
		{http.StatusNotFound, "Organization not found", "Organization not found"},
		{http.StatusConflict, "Organization is pending deletion", "Organization is pending deletion"},
		{http.StatusUnprocessableEntity, "deletion-retention-days must be between 1 and 365", "deletion-retention-days must be between 1 and 365"},
	} {
		api.refuseStatus = tc.status
		api.refuseDetail = tc.detail
		_, diags = levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"deletion_retention_days": 120}))
		if !diags.HasError() {
			t.Fatalf("status %d update returned no error", tc.status)
		}
		if !strings.Contains(fmt.Sprint(diags), tc.want) {
			t.Errorf("status %d error %v lost %q", tc.status, diags, tc.want)
		}
	}
}

// --- acceptance tests ---

func TestAccStackweaverOrganization_deletionRetentionDays(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_organization.test"
	org := levelAccOrganization(t)
	retentionConfig := func(v string) string {
		if v == "" {
			return orgAccConfig(org, "")
		}
		return orgAccConfig(org, "deletion_retention_days = "+v)
	}
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// A new organization defaults to 30 days.
				Config: retentionConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "deletion_retention_days", "30"),
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{"deletion-retention-days": 30}),
				),
			},
			{
				Config:           retentionConfig("14"),
				ConfigPlanChecks: update,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "deletion_retention_days", "14"),
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{"deletion-retention-days": 14}),
				),
			},
			{
				Config:           retentionConfig("365"),
				ConfigPlanChecks: update,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "deletion_retention_days", "365"),
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{"deletion-retention-days": 365}),
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     org,
				ImportStateVerify: true,
			},
			{
				// Leaving it out keeps the server value and plans nothing.
				Config:           retentionConfig(""),
				ConfigPlanChecks: expectEmptyPlan(),
				Check:            levelAccCheckAPI(t, name, orgAccPath, map[string]any{"deletion-retention-days": 365}),
			},
			{
				// Values outside 1..365 are refused at plan time.
				Config:      retentionConfig("0"),
				ExpectError: regexp.MustCompile(`deletion_retention_days`),
			},
			{
				// The destroy after the test uses the last configuration, which must be valid.
				Config:           retentionConfig(""),
				ConfigPlanChecks: expectEmptyPlan(),
			},
		},
	})
}
