// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

type adminOrgSettingsTestAPI struct {
	mu       sync.Mutex
	orgs     map[string]*int64
	older    bool
	nonAdmin bool
	errCode  int
	errText  string
	requests []string
	bodies   []string
}

func (a *adminOrgSettingsTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r.Method+" "+r.URL.RequestURI())
	a.bodies = append(a.bodies, string(b))
	w.Header().Set("Content-Type", "application/vnd.api+json")

	replyErr := func(status int, title, detail string) {
		w.WriteHeader(status)
		e := map[string]any{"status": fmt.Sprint(status), "title": title}
		if detail != "" {
			e["detail"] = detail
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{e}})
	}
	if a.nonAdmin {
		replyErr(http.StatusNotFound, "Not Found", "")
		return
	}
	if a.errCode != 0 {
		replyErr(a.errCode, http.StatusText(a.errCode), a.errText)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/v2/admin/organizations/")
	limit, exists := a.orgs[name]
	if !exists {
		replyErr(http.StatusNotFound, "Not Found", "Organization not found")
		return
	}
	writeOrg := func() {
		attrs := map[string]any{"name": name}
		if !a.older && limit != nil {
			attrs["registry-storage-limit"] = *limit
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"id": name, "type": "organizations", "attributes": attrs},
		})
	}
	switch r.Method {
	case http.MethodGet:
		writeOrg()
	case http.MethodPatch:
		var in struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &in); err != nil {
			replyErr(http.StatusBadRequest, "Bad Request", "invalid json")
			return
		}
		for k, v := range in.Data.Attributes {
			if k != "registry-storage-limit" {
				replyErr(http.StatusUnprocessableEntity, "Unprocessable Entity", fmt.Sprintf("unsupported attribute %q", k))
				return
			}
			f, ok := v.(float64)
			if !ok || int64(f) < 0 {
				replyErr(http.StatusUnprocessableEntity, "Unprocessable Entity", "registry-storage-limit must be 0 or greater")
				return
			}
			if !a.older {
				n := int64(f)
				a.orgs[name] = &n
				limit = &n
			}
		}
		writeOrg()
	default:
		replyErr(http.StatusMethodNotAllowed, "Method Not Allowed", "")
	}
}

func (a *adminOrgSettingsTestAPI) seen() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.requests...)
}

func newAdminOrgSettingsTestResource(t *testing.T, api *adminOrgSettingsTestAPI) *resourceStackweaverAdminOrganizationSettings {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r, ok := NewAdminOrganizationSettingsResource().(*resourceStackweaverAdminOrganizationSettings)
	if !ok {
		t.Fatal("NewAdminOrganizationSettingsResource did not return expected type")
	}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
	return r
}

func adminOrgSettingsTestSchema(t *testing.T) schema.Schema {
	t.Helper()
	var resp resource.SchemaResponse
	NewAdminOrganizationSettingsResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	if diags := resp.Schema.ValidateImplementation(context.Background()); diags.HasError() {
		t.Fatalf("schema ValidateImplementation: %v", diags)
	}
	return resp.Schema
}

func adminOrgSettingsVal(t *testing.T, s schema.Schema, vals map[string]tftypes.Value) tftypes.Value {
	t.Helper()
	typ := s.Type().TerraformType(context.Background()).(tftypes.Object)
	attrs := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := vals[name]; ok {
			attrs[name] = v
		} else {
			attrs[name] = tftypes.NewValue(at, nil)
		}
	}
	return tftypes.NewValue(typ, attrs)
}

func TestAdminOrganizationSettingsRegistrationAndSchema(t *testing.T) {
	resources := frameworkResourceTypeNames(t)
	if !resources["stackweaver_admin_organization_settings"] {
		t.Fatal("stackweaver_admin_organization_settings is not registered")
	}
	if resources["tfe_admin_organization_settings"] {
		t.Fatal("tfe_admin_organization_settings must not be registered as a tfe_ alias")
	}
	s := adminOrgSettingsTestSchema(t)
	if a := s.Attributes["organization"]; a == nil || !a.IsRequired() {
		t.Error("organization must be Required")
	}
	if a := s.Attributes["id"]; a == nil || !a.IsComputed() {
		t.Error("id must be Computed")
	}
	limitAttr, ok := s.Attributes["registry_storage_limit"].(schema.Int64Attribute)
	if !ok || !limitAttr.IsOptional() || !limitAttr.IsComputed() {
		t.Fatal("registry_storage_limit must be an Optional+Computed Int64Attribute")
	}
	if len(limitAttr.Validators) == 0 {
		t.Error("registry_storage_limit must validate >= 0")
	}
}

func TestAdminOrganizationSettingsCRUD(t *testing.T) {
	initial := int64(53687091200)
	api := &adminOrgSettingsTestAPI{orgs: map[string]*int64{"acme": &initial}}
	r := newAdminOrgSettingsTestResource(t, api)
	s := adminOrgSettingsTestSchema(t)
	ctx := context.Background()
	nullObj := tftypes.NewValue(s.Type().TerraformType(ctx), nil)

	// Create with registry_storage_limit set sends PATCH.
	createCfg := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(107374182400)),
	})
	createPlan := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"id":                     tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(107374182400)),
	})
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: nullObj}}
	r.Create(ctx, resource.CreateRequest{
		Config: tfsdk.Config{Schema: s, Raw: createCfg},
		Plan:   tfsdk.Plan{Schema: s, Raw: createPlan},
	}, cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatalf("create: %v", cresp.Diagnostics)
	}
	var st modelStackweaverAdminOrganizationSettings
	cresp.Diagnostics.Append(cresp.State.Get(ctx, &st)...)
	if st.ID.ValueString() != "acme" || st.Organization.ValueString() != "acme" || st.RegistryStorageLimit.ValueInt64() != 107374182400 {
		t.Fatalf("state after create = %+v", st)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "PATCH /api/v2/admin/organizations/acme" {
		t.Fatalf("create requests = %v", got)
	}

	// Update to 0 resets to deployment default.
	api.requests = nil
	updCfg := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(0)),
	})
	updPlan := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"id":                     tftypes.NewValue(tftypes.String, "acme"),
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(0)),
	})
	uresp := &resource.UpdateResponse{State: cresp.State}
	r.Update(ctx, resource.UpdateRequest{
		Config: tfsdk.Config{Schema: s, Raw: updCfg},
		Plan:   tfsdk.Plan{Schema: s, Raw: updPlan},
		State:  cresp.State,
	}, uresp)
	if uresp.Diagnostics.HasError() {
		t.Fatalf("update: %v", uresp.Diagnostics)
	}
	uresp.State.Get(ctx, &st)
	if st.RegistryStorageLimit.ValueInt64() != 0 {
		t.Fatalf("state after reset = %+v, want 0", st)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "PATCH /api/v2/admin/organizations/acme" {
		t.Fatalf("update requests = %v", got)
	}

	// Read reflects server changes.
	outOfBand := int64(214748364800)
	api.orgs["acme"] = &outOfBand
	rresp := &resource.ReadResponse{State: uresp.State}
	r.Read(ctx, resource.ReadRequest{State: uresp.State}, rresp)
	if rresp.Diagnostics.HasError() {
		t.Fatalf("read: %v", rresp.Diagnostics)
	}
	rresp.State.Get(ctx, &st)
	if st.RegistryStorageLimit.ValueInt64() != 214748364800 {
		t.Fatalf("state after read = %+v, want 214748364800", st)
	}

	// Delete removes from state without patching the organization.
	api.requests = nil
	dresp := &resource.DeleteResponse{State: rresp.State}
	r.Delete(ctx, resource.DeleteRequest{State: rresp.State}, dresp)
	if dresp.Diagnostics.HasError() {
		t.Fatalf("delete: %v", dresp.Diagnostics)
	}
	if len(api.seen()) != 0 {
		t.Errorf("delete sent requests %v, want none", api.seen())
	}
	if *api.orgs["acme"] != 214748364800 {
		t.Errorf("delete changed server value to %d", *api.orgs["acme"])
	}
}

func TestAdminOrganizationSettingsLeftOutAndRemoved(t *testing.T) {
	initial := int64(85899345920)
	api := &adminOrgSettingsTestAPI{orgs: map[string]*int64{"acme": &initial}}
	r := newAdminOrgSettingsTestResource(t, api)
	s := adminOrgSettingsTestSchema(t)
	ctx := context.Background()
	nullObj := tftypes.NewValue(s.Type().TerraformType(ctx), nil)

	// Create with registry_storage_limit omitted sends only GET and reads server value.
	createCfg := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"organization": tftypes.NewValue(tftypes.String, "acme"),
	})
	createPlan := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"id":                     tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
	})
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: nullObj}}
	r.Create(ctx, resource.CreateRequest{
		Config: tfsdk.Config{Schema: s, Raw: createCfg},
		Plan:   tfsdk.Plan{Schema: s, Raw: createPlan},
	}, cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatalf("create without limit: %v", cresp.Diagnostics)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/admin/organizations/acme" {
		t.Fatalf("create without limit sent %v, want only GET", got)
	}
	var st modelStackweaverAdminOrganizationSettings
	cresp.State.Get(ctx, &st)
	if st.RegistryStorageLimit.ValueInt64() != 85899345920 {
		t.Fatalf("state limit = %v, want 85899345920", st.RegistryStorageLimit)
	}

	// Removing registry_storage_limit from config keeps state via plan modifier (no diff).
	limitAttr := s.Attributes["registry_storage_limit"].(schema.Int64Attribute)
	pmResp := &planmodifier.Int64Response{PlanValue: types.Int64Unknown()}
	for _, m := range limitAttr.PlanModifiers {
		m.PlanModifyInt64(ctx, planmodifier.Int64Request{
			Path:        path.Root("registry_storage_limit"),
			State:       cresp.State,
			StateValue:  types.Int64Value(85899345920),
			ConfigValue: types.Int64Null(),
			PlanValue:   pmResp.PlanValue,
		}, pmResp)
	}
	if pmResp.PlanValue.ValueInt64() != 85899345920 {
		t.Fatalf("removing limit planned %v, want prior state 85899345920", pmResp.PlanValue)
	}

	// Also verify null prior state (from an older API) stays null when omitted.
	nullState := tfsdk.State{Schema: s, Raw: adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"id":           tftypes.NewValue(tftypes.String, "acme"),
		"organization": tftypes.NewValue(tftypes.String, "acme"),
	})}
	pmResp = &planmodifier.Int64Response{PlanValue: types.Int64Unknown()}
	for _, m := range limitAttr.PlanModifiers {
		m.PlanModifyInt64(ctx, planmodifier.Int64Request{
			Path:        path.Root("registry_storage_limit"),
			State:       nullState,
			StateValue:  types.Int64Null(),
			ConfigValue: types.Int64Null(),
			PlanValue:   pmResp.PlanValue,
		}, pmResp)
	}
	if !pmResp.PlanValue.IsNull() {
		t.Fatalf("omitted limit with null prior state planned %v, want null", pmResp.PlanValue)
	}
}

func TestAdminOrganizationSettingsImportAndReadGone(t *testing.T) {
	initial := int64(64424509440)
	api := &adminOrgSettingsTestAPI{orgs: map[string]*int64{"acme": &initial}}
	r := newAdminOrgSettingsTestResource(t, api)
	s := adminOrgSettingsTestSchema(t)
	ctx := context.Background()

	iresp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "acme"}, iresp)
	if iresp.Diagnostics.HasError() {
		t.Fatalf("import: %v", iresp.Diagnostics)
	}
	rresp := &resource.ReadResponse{State: iresp.State}
	r.Read(ctx, resource.ReadRequest{State: iresp.State}, rresp)
	if rresp.Diagnostics.HasError() {
		t.Fatalf("read after import: %v", rresp.Diagnostics)
	}
	var st modelStackweaverAdminOrganizationSettings
	rresp.State.Get(ctx, &st)
	if st.ID.ValueString() != "acme" || st.Organization.ValueString() != "acme" || st.RegistryStorageLimit.ValueInt64() != 64424509440 {
		t.Fatalf("imported state = %+v", st)
	}

	// Organization removed on server -> Read removes from state.
	delete(api.orgs, "acme")
	rresp2 := &resource.ReadResponse{State: rresp.State}
	r.Read(ctx, resource.ReadRequest{State: rresp.State}, rresp2)
	if rresp2.Diagnostics.HasError() {
		t.Fatalf("read gone: %v", rresp2.Diagnostics)
	}
	if !rresp2.State.Raw.IsNull() {
		t.Errorf("gone organization was not removed from state")
	}
}

func TestAdminOrganizationSettingsRefusalsAndOlderAPI(t *testing.T) {
	initial := int64(0)
	s := adminOrgSettingsTestSchema(t)
	ctx := context.Background()
	nullObj := tftypes.NewValue(s.Type().TerraformType(ctx), nil)

	// Non-admin token gives the missing-token diagnostic and does not remove state on Read.
	nonAdminAPI := &adminOrgSettingsTestAPI{orgs: map[string]*int64{"acme": &initial}, nonAdmin: true}
	r := newAdminOrgSettingsTestResource(t, nonAdminAPI)
	st := tfsdk.State{Schema: s, Raw: adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"id":                     tftypes.NewValue(tftypes.String, "acme"),
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(0)),
	})}
	rresp := &resource.ReadResponse{State: st}
	r.Read(ctx, resource.ReadRequest{State: st}, rresp)
	if !rresp.Diagnostics.HasError() || !strings.Contains(errorDetails(rresp.Diagnostics), "platform administrator checkbox") {
		t.Fatalf("non-admin read = %v, want missing-token error", rresp.Diagnostics)
	}
	if rresp.State.Raw.IsNull() {
		t.Error("non-admin read removed the resource from state")
	}

	// API 403, 404, 409, 422 refusals carry their text.
	for status, detail := range map[int]string{
		http.StatusForbidden:           "Forbidden by policy",
		http.StatusNotFound:            "Organization not found",
		http.StatusConflict:            "Organization is locked",
		http.StatusUnprocessableEntity: "registry-storage-limit must be 0 or greater",
	} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			errAPI := &adminOrgSettingsTestAPI{orgs: map[string]*int64{"acme": &initial}, errCode: status, errText: detail}
			rErr := newAdminOrgSettingsTestResource(t, errAPI)
			cfg := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
				"organization":           tftypes.NewValue(tftypes.String, "acme"),
				"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(1024)),
			})
			cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: nullObj}}
			rErr.Create(ctx, resource.CreateRequest{
				Config: tfsdk.Config{Schema: s, Raw: cfg},
				Plan:   tfsdk.Plan{Schema: s, Raw: cfg},
			}, cresp)
			if !cresp.Diagnostics.HasError() || !strings.Contains(errorDetails(cresp.Diagnostics), detail) {
				t.Fatalf("status %d create = %v, want detail %q", status, cresp.Diagnostics, detail)
			}
		})
	}

	// Older API without registry-storage-limit: omitted leaves null, set returns a clear error.
	olderAPI := &adminOrgSettingsTestAPI{orgs: map[string]*int64{"acme": &initial}, older: true}
	rOld := newAdminOrgSettingsTestResource(t, olderAPI)
	omittedCfg := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"organization": tftypes.NewValue(tftypes.String, "acme"),
	})
	omittedPlan := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"id":                     tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
	})
	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: nullObj}}
	rOld.Create(ctx, resource.CreateRequest{
		Config: tfsdk.Config{Schema: s, Raw: omittedCfg},
		Plan:   tfsdk.Plan{Schema: s, Raw: omittedPlan},
	}, cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatalf("older API create without limit failed: %v", cresp.Diagnostics)
	}
	var oldSt modelStackweaverAdminOrganizationSettings
	cresp.State.Get(ctx, &oldSt)
	if !oldSt.RegistryStorageLimit.IsNull() {
		t.Errorf("older API registry_storage_limit = %v, want null", oldSt.RegistryStorageLimit)
	}

	setCfg := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(107374182400)),
	})
	cresp2 := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: nullObj}}
	rOld.Create(ctx, resource.CreateRequest{
		Config: tfsdk.Config{Schema: s, Raw: setCfg},
		Plan:   tfsdk.Plan{Schema: s, Raw: setCfg},
	}, cresp2)
	if !cresp2.Diagnostics.HasError() || !strings.Contains(errorDetails(cresp2.Diagnostics), "registry_storage_limit") {
		t.Fatalf("older API create with limit = %v, want clear attribute error", cresp2.Diagnostics)
	}
}

// --- acceptance tests ---

func TestAccStackweaverAdminOrganizationSettings_basic(t *testing.T) {
	adminToken := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN")[0]
	deploymentLimit := testAccRegistryDeploymentLimit(t, adminToken)
	if deploymentLimit == math.MaxInt64 {
		t.Fatal("deployment registry storage limit leaves no greater value to test")
	}
	aboveDeployment := fmt.Sprint(deploymentLimit + 1)

	org := testAccName("admin-org")
	testAccAPI(t, http.MethodPost, "/organizations", map[string]any{
		"data": map[string]any{"type": "organizations", "attributes": map[string]any{
			"name": org, "email": levelAccEmail,
		}},
	})
	orgToken := os.Getenv("TFE_TOKEN")
	t.Cleanup(func() {
		_, status, err := testAccAPIRaw(http.MethodDelete, "/organizations/"+org, nil, orgToken)
		if err != nil || status < 200 || status >= 300 {
			t.Errorf("deleting test organization %q: HTTP %d, error %v", org, status, err)
		}
	})
	t.Setenv("TFE_TOKEN", adminToken)

	const addr = "stackweaver_admin_organization_settings.test"
	config := func(limit string) string {
		if limit != "" {
			limit = "registry_storage_limit = " + limit
		}
		return fmt.Sprintf(`
resource "stackweaver_admin_organization_settings" "test" {
  organization = %q
  %s
}
`, org, limit)
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(aboveDeployment),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "organization", org),
					tfresource.TestCheckResourceAttr(addr, "registry_storage_limit", aboveDeployment),
				),
			},
			{
				Config:           config(""),
				ConfigPlanChecks: expectEmptyPlan(),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateId:     org,
				ImportStateVerify: true,
			},
			{
				Config: config("0"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.TestCheckResourceAttr(addr, "registry_storage_limit", "0"),
			},
		},
	})
}
