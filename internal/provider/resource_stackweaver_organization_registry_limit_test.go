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

func TestOrganizationRegistryStorageLimitSchema(t *testing.T) {
	r := resourceTFEOrganization()
	a, ok := r.Schema["registry_storage_limit"]
	if !ok {
		t.Fatal("attribute registry_storage_limit is missing")
	}
	if !a.Optional || !a.Computed || a.Required || a.Default != nil || a.DefaultFunc != nil || a.ForceNew {
		t.Error("registry_storage_limit must be Optional and Computed with no default and not ForceNew")
	}
	if a.Description == "" {
		t.Error("registry_storage_limit must have a schema description")
	}
	if a.ValidateFunc == nil {
		t.Fatal("registry_storage_limit has no range validator")
	}
	for _, v := range []int{0, 1048576, 1 << 40} {
		if _, errs := a.ValidateFunc(v, "registry_storage_limit"); len(errs) > 0 {
			t.Errorf("registry_storage_limit = %d refused: %v", v, errs)
		}
	}
	if _, errs := a.ValidateFunc(-1, "registry_storage_limit"); len(errs) == 0 {
		t.Error("registry_storage_limit = -1 accepted")
	}
}

func TestOrganizationRegistryStorageLimitCRUD(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)

	// Create with registry_storage_limit set sends one native PATCH carrying only that attribute.
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(map[string]any{"registry_storage_limit": 1048576}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	want := `{"data":{"attributes":{"registry-storage-limit":1048576},"type":"organizations"}}`
	if native := levelWrites(api.take(), false); len(native) != 1 || native[0].body != want {
		t.Fatalf("native writes = %+v, want %s", native, want)
	}
	if state.Attributes["registry_storage_limit"] != "1048576" {
		t.Fatalf("state registry_storage_limit = %q, want 1048576", state.Attributes["registry_storage_limit"])
	}

	// Unchanged config plans nothing.
	if d, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"registry_storage_limit": 1048576})); d != nil {
		t.Fatalf("unchanged config planned %v", d.Attributes)
	}

	// Removing it from configuration plans nothing and keeps the server's value.
	if d, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(nil)); d != nil {
		t.Fatalf("removing registry_storage_limit planned %v", d.Attributes)
	}
	if api.orgNative["registry-storage-limit"] != int64(1048576) {
		t.Errorf("server value = %v, want 1048576", api.orgNative["registry-storage-limit"])
	}

	// Updating sends only the native PATCH, no go-tfe PATCH.
	state, diags = levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"registry_storage_limit": 2097152}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	if p := levelPatches(reqs, true); len(p) != 0 {
		t.Errorf("go-tfe PATCHes = %+v, want none", p)
	}
	wantUpdate := `{"data":{"attributes":{"registry-storage-limit":2097152},"type":"organizations"}}`
	if p := levelPatches(reqs, false); len(p) != 1 || p[0].body != wantUpdate {
		t.Fatalf("native PATCHes = %+v, want %s", p, wantUpdate)
	}
	if state.Attributes["registry_storage_limit"] != "2097152" {
		t.Errorf("state registry_storage_limit = %q, want 2097152", state.Attributes["registry_storage_limit"])
	}

	// Resetting to 0 sends 0 (the deployment default).
	state, diags = levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"registry_storage_limit": 0}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	wantReset := `{"data":{"attributes":{"registry-storage-limit":0},"type":"organizations"}}`
	if p := levelPatches(api.take(), false); len(p) != 1 || p[0].body != wantReset {
		t.Fatalf("reset PATCHes = %+v, want %s", p, wantReset)
	}
	if state.Attributes["registry_storage_limit"] != "0" {
		t.Errorf("state registry_storage_limit = %q, want 0", state.Attributes["registry_storage_limit"])
	}

	// Import reads registry_storage_limit from the server.
	api.orgNative["registry-storage-limit"] = int64(4194304)
	r := resourceTFEOrganization()
	d := r.Data(&sdkterraform.InstanceState{ID: "acme"})
	if err := resourceTFEOrganizationRead(d, meta); err != nil {
		t.Fatalf("read after import: %v", err)
	}
	if got := d.Get("registry_storage_limit").(int); got != 4194304 {
		t.Errorf("imported registry_storage_limit = %d, want 4194304", got)
	}
}

func TestOrganizationRegistryStorageLimitLeftOutAndOlderAPI(t *testing.T) {
	// Left out on create sends no native PATCH and reads 0 (absent on an older API).
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(nil))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api.take(), false); len(native) != 0 {
		t.Fatalf("create without registry_storage_limit sent %+v", native)
	}
	if state.Attributes["registry_storage_limit"] != "0" {
		t.Errorf("state registry_storage_limit = %q, want 0", state.Attributes["registry_storage_limit"])
	}
	if d, _, _ := levelSDKPlan(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(nil)); d != nil {
		t.Fatalf("plan with attribute left out on older API = %v, want empty", d.Attributes)
	}
}

func TestOrganizationRegistryStorageLimitRefusals(t *testing.T) {
	const ceiling = "registry-storage-limit above the deployment's 53687091200 bytes is set by a platform administrator only"
	api := &levelAPI{refuseStatus: http.StatusForbidden, refuseDetail: ceiling}
	meta := startLevelAPI(t, api)

	// On create a refusal is a warning so the organization is not tainted.
	state, diags := levelSDKApply(t, resourceTFEOrganization(), meta, nil, orgNativeTestConfig(map[string]any{"registry_storage_limit": 1 << 40}))
	if diags.HasError() {
		t.Fatalf("create refusal returned an error: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, want := range []string{"registry_storage_limit", ceiling} {
		if !strings.Contains(msg, want) {
			t.Errorf("warning %q does not contain %q", msg, want)
		}
	}

	// On update 403, 404, 409, and 422 refusals are errors carrying the API text.
	for status, detail := range map[int]string{
		http.StatusForbidden:           ceiling,
		http.StatusNotFound:            "Organization not found",
		http.StatusConflict:            "Organization is pending deletion",
		http.StatusUnprocessableEntity: "registry-storage-limit must be 0 or greater",
	} {
		api.refuseStatus = status
		api.refuseDetail = detail
		_, diags = levelSDKApply(t, resourceTFEOrganization(), meta, state, orgNativeTestConfig(map[string]any{"registry_storage_limit": 1 << 41}))
		if !diags.HasError() {
			t.Fatalf("status %d update returned no error", status)
		}
		if !strings.Contains(fmt.Sprint(diags), detail) {
			t.Errorf("status %d error %v lost %q", status, diags, detail)
		}
	}
}

// --- acceptance tests ---

func TestAccStackweaverOrganization_registryStorageLimit(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_organization.test"
	org := levelAccOrganization(t)
	limitConfig := func(v string) string {
		if v == "" {
			return orgAccConfig(org, "")
		}
		return orgAccConfig(org, "registry_storage_limit = "+v)
	}
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: limitConfig("1048576"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "registry_storage_limit", "1048576"),
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{"registry-storage-limit": 1048576}),
				),
			},
			{
				Config:           limitConfig("2097152"),
				ConfigPlanChecks: update,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "registry_storage_limit", "2097152"),
					levelAccCheckAPI(t, name, orgAccPath, map[string]any{"registry-storage-limit": 2097152}),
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
				Config:           limitConfig(""),
				ConfigPlanChecks: expectEmptyPlan(),
				Check:            levelAccCheckAPI(t, name, orgAccPath, map[string]any{"registry-storage-limit": 2097152}),
			},
			{
				// 0 resets to the installation default.
				Config:           limitConfig("0"),
				ConfigPlanChecks: update,
				Check:            levelAccCheckAPI(t, name, orgAccPath, map[string]any{"registry-storage-limit": 0}),
			},
			{
				// Above the installation default is refused for an organization owner.
				Config:      limitConfig(fmt.Sprintf("%d", int64(1)<<62)),
				ExpectError: regexp.MustCompile(`registry-storage-limit`),
			},
		},
	})
}
