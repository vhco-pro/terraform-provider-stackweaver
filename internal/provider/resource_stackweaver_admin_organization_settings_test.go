// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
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
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

type adminOrgSettingsTestAPI struct {
	mu       sync.Mutex
	orgs     map[string]*int64
	quotas   map[string]*int64
	keep     bool // answers a quota reset with the quota it still holds, as after a concurrent write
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
			attrs["storage-quota"] = a.quotas[name]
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
		// Whole numbers stay exact, as in the API, which reads and stores them as int64.
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			replyErr(http.StatusBadRequest, "Bad Request", "invalid json")
			return
		}
		for k, v := range in.Data.Attributes {
			if k == "storage-quota" && !a.older {
				n, ok := adminOrgSettingsWhole(v)
				if v != nil && !ok {
					replyErr(http.StatusUnprocessableEntity, "Invalid Attribute", "storage-quota must be a nonnegative integer in bytes or null")
					return
				}
				if a.quotas == nil {
					a.quotas = map[string]*int64{}
				}
				switch {
				case v != nil:
					a.quotas[name] = &n
				case !a.keep:
					a.quotas[name] = nil
				}
				continue
			}
			if k != "registry-storage-limit" {
				replyErr(http.StatusUnprocessableEntity, "Invalid Attribute", "This route accepts only registry-storage-limit, cache-size-limit, hosted-max-concurrent-jobs and hosted-placement-group")
				return
			}
			n, ok := adminOrgSettingsWhole(v)
			if !ok {
				replyErr(http.StatusUnprocessableEntity, "Unprocessable Entity", "registry-storage-limit must be 0 or greater")
				return
			}
			if !a.older {
				a.orgs[name] = &n
				limit = &n
			}
		}
		writeOrg()
	default:
		replyErr(http.StatusMethodNotAllowed, "Method Not Allowed", "")
	}
}

// adminOrgSettingsWhole returns v as an int64 of 0 or more.
func adminOrgSettingsWhole(v any) (int64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := number.Int64()
	return n, err == nil && n >= 0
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

// adminOrgSettingsStep applies one configuration over a prior state, as Terraform would: an omitted
// limit keeps its prior value and an omitted quota plans null.
func adminOrgSettingsStep(t *testing.T, r *resourceStackweaverAdminOrganizationSettings, prior tfsdk.State, limit, quota *int64) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	s := adminOrgSettingsTestSchema(t)
	cfg := map[string]tftypes.Value{"organization": tftypes.NewValue(tftypes.String, "acme")}
	plan := map[string]tftypes.Value{
		"id":                     tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"organization":           tftypes.NewValue(tftypes.String, "acme"),
		"registry_storage_limit": tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
	}
	if !prior.Raw.IsNull() {
		var st modelStackweaverAdminOrganizationSettings
		if diags := prior.Get(ctx, &st); diags.HasError() {
			t.Fatal(diags)
		}
		plan["id"] = tftypes.NewValue(tftypes.String, "acme")
		plan["registry_storage_limit"] = tftypes.NewValue(tftypes.Number, st.RegistryStorageLimit.ValueInt64())
	}
	if limit != nil {
		cfg["registry_storage_limit"] = tftypes.NewValue(tftypes.Number, *limit)
		plan["registry_storage_limit"] = cfg["registry_storage_limit"]
	}
	if quota != nil {
		cfg["storage_quota"] = tftypes.NewValue(tftypes.Number, *quota)
		plan["storage_quota"] = cfg["storage_quota"]
	}
	config := tfsdk.Config{Schema: s, Raw: adminOrgSettingsVal(t, s, cfg)}
	planned := tfsdk.Plan{Schema: s, Raw: adminOrgSettingsVal(t, s, plan)}
	if prior.Raw.IsNull() {
		resp := &resource.CreateResponse{State: prior}
		r.Create(ctx, resource.CreateRequest{Config: config, Plan: planned}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("create: %v", resp.Diagnostics)
		}
		return resp.State
	}
	resp := &resource.UpdateResponse{State: prior}
	r.Update(ctx, resource.UpdateRequest{Config: config, Plan: planned, State: prior}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("update: %v", resp.Diagnostics)
	}
	return resp.State
}

func TestAdminOrganizationSettingsStorageQuota(t *testing.T) {
	ctx := context.Background()
	s := adminOrgSettingsTestSchema(t)
	empty := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	whole := func(n int64) *int64 { return &n }
	quotaOf := func(t *testing.T, st tfsdk.State) types.Int64 {
		t.Helper()
		var m modelStackweaverAdminOrganizationSettings
		if diags := st.Get(ctx, &m); diags.HasError() {
			t.Fatal(diags)
		}
		return m.StorageQuota
	}
	newAPI := func(quota *int64) *adminOrgSettingsTestAPI {
		return &adminOrgSettingsTestAPI{orgs: map[string]*int64{"acme": whole(100)}, quotas: map[string]*int64{"acme": quota}}
	}
	read := func(t *testing.T, r *resourceStackweaverAdminOrganizationSettings, st tfsdk.State) tfsdk.State {
		t.Helper()
		resp := &resource.ReadResponse{State: st}
		r.Read(ctx, resource.ReadRequest{State: st}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("read: %v", resp.Diagnostics)
		}
		return resp.State
	}
	destroy := func(r *resourceStackweaverAdminOrganizationSettings, st tfsdk.State) *resource.DeleteResponse {
		resp := &resource.DeleteResponse{State: st}
		r.Delete(ctx, resource.DeleteRequest{State: st}, resp)
		return resp
	}

	t.Run("schema", func(t *testing.T) {
		a, ok := s.Attributes["storage_quota"].(schema.Int64Attribute)
		if !ok || !a.IsOptional() || a.IsComputed() {
			t.Fatal("storage_quota must be an Optional Int64Attribute that is not Computed")
		}
		if len(a.Validators) == 0 {
			t.Error("storage_quota must validate >= 0")
		}
	})

	t.Run("set, change, zero, remove", func(t *testing.T) {
		api := newAPI(nil)
		r := newAdminOrgSettingsTestResource(t, api)
		st := empty
		for i, tc := range []struct {
			quota *int64
			body  string
		}{
			{whole(500), `"storage-quota":500`},
			{whole(900), `"storage-quota":900`},
			{whole(1<<53 + 1), `"storage-quota":9007199254740993`},
			{whole(0), `"storage-quota":0`},
			{nil, `"storage-quota":null`},
		} {
			st = adminOrgSettingsStep(t, r, st, nil, tc.quota)
			if got := quotaOf(t, st); !got.Equal(types.Int64PointerValue(tc.quota)) {
				t.Fatalf("step %d: storage_quota = %v, want %v", i, got, types.Int64PointerValue(tc.quota))
			}
			body := api.bodies[len(api.bodies)-1]
			if !strings.Contains(body, tc.body) || strings.Contains(body, "registry-storage-limit") {
				t.Errorf("step %d: sent %s, want only %s", i, body, tc.body)
			}
			if got := types.Int64PointerValue(api.quotas["acme"]); !got.Equal(types.Int64PointerValue(tc.quota)) {
				t.Errorf("step %d: server holds %v", i, got)
			}
		}
		if *api.orgs["acme"] != 100 {
			t.Errorf("registry limit changed to %d", *api.orgs["acme"])
		}
	})

	t.Run("one request for both settings", func(t *testing.T) {
		api := newAPI(nil)
		r := newAdminOrgSettingsTestResource(t, api)
		st := adminOrgSettingsStep(t, r, empty, whole(200), whole(500))
		adminOrgSettingsStep(t, r, st, whole(300), whole(600))
		if got := api.seen(); len(got) != 2 || !strings.HasPrefix(got[0], "PATCH ") || !strings.HasPrefix(got[1], "PATCH ") {
			t.Fatalf("requests = %v, want one PATCH per apply", got)
		}
		if *api.orgs["acme"] != 300 || *api.quotas["acme"] != 600 {
			t.Errorf("server holds limit %d and quota %d", *api.orgs["acme"], *api.quotas["acme"])
		}
	})

	t.Run("an omitted quota is not sent, read or reset", func(t *testing.T) {
		api := newAPI(whole(700))
		r := newAdminOrgSettingsTestResource(t, api)
		st := read(t, r, adminOrgSettingsStep(t, r, empty, whole(200), nil))
		if got := quotaOf(t, st); !got.IsNull() {
			t.Errorf("storage_quota = %v, want null", got)
		}
		if resp := destroy(r, st); resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		for _, body := range api.bodies {
			if strings.Contains(body, "storage-quota") {
				t.Errorf("sent %s", body)
			}
		}
		if *api.quotas["acme"] != 700 || *api.orgs["acme"] != 200 {
			t.Errorf("server holds limit %d and quota %d", *api.orgs["acme"], *api.quotas["acme"])
		}
	})

	t.Run("import leaves it null", func(t *testing.T) {
		r := newAdminOrgSettingsTestResource(t, newAPI(whole(700)))
		resp := &resource.ImportStateResponse{State: empty}
		r.ImportState(ctx, resource.ImportStateRequest{ID: "acme"}, resp)
		if got := quotaOf(t, read(t, r, resp.State)); !got.IsNull() {
			t.Errorf("storage_quota after import = %v, want null", got)
		}
	})

	t.Run("read shows a managed quota changed elsewhere", func(t *testing.T) {
		api := newAPI(nil)
		r := newAdminOrgSettingsTestResource(t, api)
		st := adminOrgSettingsStep(t, r, empty, nil, whole(500))
		api.quotas["acme"] = whole(800)
		st = read(t, r, st)
		if got := quotaOf(t, st); got.ValueInt64() != 800 {
			t.Errorf("storage_quota = %v, want 800", got)
		}
		api.quotas["acme"] = nil
		if got := quotaOf(t, read(t, r, st)); !got.IsNull() {
			t.Errorf("storage_quota after a reset elsewhere = %v, want null", got)
		}
	})

	t.Run("destroy resets a managed quota only", func(t *testing.T) {
		api := newAPI(nil)
		r := newAdminOrgSettingsTestResource(t, api)
		st := adminOrgSettingsStep(t, r, empty, whole(200), whole(500))
		if resp := destroy(r, st); resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if api.quotas["acme"] != nil || *api.orgs["acme"] != 200 {
			t.Errorf("server holds limit %d and quota %v", *api.orgs["acme"], api.quotas["acme"])
		}
		delete(api.orgs, "acme")
		if resp := destroy(r, st); resp.Diagnostics.HasError() {
			t.Errorf("destroy of a gone organization: %v", resp.Diagnostics)
		}
		api.nonAdmin = true
		if resp := destroy(r, st); !strings.Contains(errorDetails(resp.Diagnostics), "platform administrator checkbox") {
			t.Errorf("destroy without the role = %v, want the token error", resp.Diagnostics)
		}
	})

	t.Run("a reset that did not take effect", func(t *testing.T) {
		api := newAPI(nil)
		r := newAdminOrgSettingsTestResource(t, api)
		st := adminOrgSettingsStep(t, r, empty, nil, whole(500))
		api.keep = true
		api.quotas["acme"] = whole(800)
		config := adminOrgSettingsVal(t, s, map[string]tftypes.Value{"organization": tftypes.NewValue(tftypes.String, "acme")})
		plan := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
			"id":                     tftypes.NewValue(tftypes.String, "acme"),
			"organization":           tftypes.NewValue(tftypes.String, "acme"),
			"registry_storage_limit": tftypes.NewValue(tftypes.Number, int64(100)),
		})
		resp := &resource.UpdateResponse{State: st}
		r.Update(ctx, resource.UpdateRequest{Config: tfsdk.Config{Schema: s, Raw: config}, Plan: tfsdk.Plan{Schema: s, Raw: plan}, State: st}, resp)
		if !strings.Contains(errorDetails(resp.Diagnostics), "800") {
			t.Errorf("update = %v, want an error naming the quota the server holds", resp.Diagnostics)
		}
		if got := quotaOf(t, resp.State); got.ValueInt64() != 500 {
			t.Errorf("storage_quota = %v, want the state kept at 500 so that the next plan retries", got)
		}
		if dresp := destroy(r, st); !strings.Contains(errorDetails(dresp.Diagnostics), "800") {
			t.Errorf("destroy = %v, want an error naming the quota the server holds", dresp.Diagnostics)
		}
	})

	t.Run("an older API refuses it", func(t *testing.T) {
		api := newAPI(nil)
		api.older = true
		r := newAdminOrgSettingsTestResource(t, api)
		cfg := adminOrgSettingsVal(t, s, map[string]tftypes.Value{
			"organization":  tftypes.NewValue(tftypes.String, "acme"),
			"storage_quota": tftypes.NewValue(tftypes.Number, int64(500)),
		})
		resp := &resource.CreateResponse{State: empty}
		r.Create(ctx, resource.CreateRequest{Config: tfsdk.Config{Schema: s, Raw: cfg}, Plan: tfsdk.Plan{Schema: s, Raw: cfg}}, resp)
		if !strings.Contains(errorDetails(resp.Diagnostics), "This route accepts only registry-storage-limit") {
			t.Fatalf("create = %v, want the API's refusal", resp.Diagnostics)
		}
	})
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

func TestAccStackweaverAdminOrganizationSettings_storageQuota(t *testing.T) {
	adminToken := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN")[0]
	org := testAccAdminOrganization(t, "admin-quota")
	settings := func() map[string]any {
		out, status, err := testAccAPIRaw(http.MethodGet, "/admin/organizations/"+org, nil, adminToken)
		if err != nil || status != http.StatusOK {
			t.Fatalf("reading the organization: HTTP %d, error %v: %v", status, err, out)
		}
		return out["data"].(map[string]any)["attributes"].(map[string]any)
	}
	limits := func() string {
		a := settings()
		return fmt.Sprint(a["registry-storage-limit"], a["cache-size-limit"], a["hosted-max-concurrent-jobs"], a["hosted-placement-group"])
	}
	// Limits of its own, so that a reset of any of them would show.
	doc := map[string]any{"data": map[string]any{"type": "organizations", "attributes": map[string]any{
		"registry-storage-limit": 1073741824, "cache-size-limit": 1048576, "hosted-max-concurrent-jobs": 3, "storage-quota": 7340032,
	}}}
	if out, status, err := testAccAPIRaw(http.MethodPatch, "/admin/organizations/"+org, doc, adminToken); err != nil || status != http.StatusOK {
		t.Fatalf("setting the organization's limits: HTTP %d, error %v: %v", status, err, out)
	}
	before := limits()
	serverHolds := func(quota any) tfresource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := settings()["storage-quota"]; got != quota {
				return fmt.Errorf("the organization's storage-quota = %v, want %v", got, quota)
			}
			if got := limits(); got != before {
				return fmt.Errorf("the organization's other limits = %s, were %s", got, before)
			}
			return nil
		}
	}
	t.Setenv("TFE_TOKEN", adminToken)

	const addr = "stackweaver_admin_organization_settings.test"
	config := func(quota string) string {
		if quota != "" {
			quota = "storage_quota = " + quota
		}
		return fmt.Sprintf(`
resource "stackweaver_admin_organization_settings" "test" {
  organization = %q
  %s
}
`, org, quota)
	}
	updates := tfresource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy:             serverHolds(nil),
		Steps: []tfresource.TestStep{
			{
				// A quota the configuration leaves out stays as it is and is not recorded.
				Config: config(""),
				Check:  tfresource.ComposeAggregateTestCheckFunc(tfresource.TestCheckNoResourceAttr(addr, "storage_quota"), serverHolds(float64(7340032))),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateId:     org,
				ImportStateVerify: true,
			},
			{
				Config:           config("1099511627776"),
				ConfigPlanChecks: updates,
				Check:            tfresource.ComposeAggregateTestCheckFunc(tfresource.TestCheckResourceAttr(addr, "storage_quota", "1099511627776"), serverHolds(float64(1099511627776))),
			},
			{
				Config:           config("0"),
				ConfigPlanChecks: updates,
				Check:            tfresource.ComposeAggregateTestCheckFunc(tfresource.TestCheckResourceAttr(addr, "storage_quota", "0"), serverHolds(float64(0))),
			},
			{
				Config:           config(""),
				ConfigPlanChecks: updates,
				Check:            tfresource.ComposeAggregateTestCheckFunc(tfresource.TestCheckNoResourceAttr(addr, "storage_quota"), serverHolds(nil)),
			},
			{
				// One above the largest whole number a 64-bit float holds exactly.
				Config:           config("9007199254740993"),
				ConfigPlanChecks: updates,
				Check:            tfresource.TestCheckResourceAttr(addr, "storage_quota", "9007199254740993"),
			},
			{
				RefreshState: true,
				Check:        tfresource.TestCheckResourceAttr(addr, "storage_quota", "9007199254740993"),
			},
		},
	})
}

func TestAccStackweaverAdminOrganizationSettings_unmanagedStorageQuotaKept(t *testing.T) {
	adminToken := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN")[0]
	org := testAccAdminOrganization(t, "admin-kept")
	doc := map[string]any{"data": map[string]any{"type": "organizations", "attributes": map[string]any{"storage-quota": 7340032}}}
	if out, status, err := testAccAPIRaw(http.MethodPatch, "/admin/organizations/"+org, doc, adminToken); err != nil || status != http.StatusOK {
		t.Fatalf("setting the quota: HTTP %d, error %v: %v", status, err, out)
	}
	t.Setenv("TFE_TOKEN", adminToken)
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		CheckDestroy: func(*terraform.State) error {
			out, status, err := testAccAPIRaw(http.MethodGet, "/admin/organizations/"+org, nil, adminToken)
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("reading the organization: HTTP %d, error %w", status, err)
			}
			if got := out["data"].(map[string]any)["attributes"].(map[string]any)["storage-quota"]; got != float64(7340032) {
				return fmt.Errorf("destroy changed a quota it did not manage to %v", got)
			}
			return nil
		},
		Steps: []tfresource.TestStep{{Config: fmt.Sprintf(`
resource "stackweaver_admin_organization_settings" "test" {
  organization = %q
}
`, org)}},
	})
}
