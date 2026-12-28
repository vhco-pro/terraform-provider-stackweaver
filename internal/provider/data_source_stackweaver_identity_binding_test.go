// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// --- shared helpers for the runner data source tests ---

// pagedServer answers GET requests under prefix with pages[page-1] as a JSON:API collection and
// records the pages it served.
type pagedServer struct {
	mu     sync.Mutex
	prefix string
	pages  [][]map[string]any
	served []string
}

func (s *pagedServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/vnd.api+json")
	if !strings.HasPrefix(r.URL.Path, "/api/v2"+s.prefix) {
		http.NotFound(w, r)
		return
	}
	page := 1
	_, _ = fmt.Sscan(r.URL.Query().Get("page[number]"), &page)
	s.mu.Lock()
	s.served = append(s.served, r.URL.Query().Get("page[number]")+"/"+r.URL.Query().Get("page[size]"))
	s.mu.Unlock()
	var data []map[string]any
	if page >= 1 && page <= len(s.pages) {
		data = s.pages[page-1]
	}
	pagination := map[string]any{"current-page": page, "total-pages": len(s.pages)}
	if page < len(s.pages) {
		pagination["next-page"] = page + 1
	} else {
		pagination["next-page"] = nil
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "meta": map[string]any{"pagination": pagination}})
}

func newPagedClient(t *testing.T, prefix string, pages ...[]map[string]any) (*stackweaver.Client, *pagedServer) {
	t.Helper()
	ps := &pagedServer{prefix: prefix, pages: pages}
	srv := httptest.NewServer(ps)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return c, ps
}

// dataSourceSchema returns the schema of d.
func dataSourceSchema(t *testing.T, d datasource.DataSource) dsschema.Schema {
	t.Helper()
	var resp datasource.SchemaResponse
	d.Schema(context.Background(), datasource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp.Schema
}

// configErrors runs the config validators of d on a configuration that sets only values, every
// other attribute being null, and reports whether any refused it.
func configErrors(t *testing.T, d datasource.DataSourceWithConfigValidators, values map[string]tftypes.Value) bool {
	t.Helper()
	ctx := context.Background()
	s := dataSourceSchema(t, d)
	objType, ok := s.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	attrs := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		if v, ok := values[name]; ok {
			attrs[name] = v
		} else {
			attrs[name] = tftypes.NewValue(typ, nil)
		}
	}
	config := tfsdk.Config{Schema: s, Raw: tftypes.NewValue(objType, attrs)}
	failed := false
	for _, v := range d.ConfigValidators(ctx) {
		resp := &datasource.ValidateConfigResponse{}
		v.ValidateDataSource(ctx, datasource.ValidateConfigRequest{Config: config}, resp)
		failed = failed || resp.Diagnostics.HasError()
	}
	return failed
}

func tfString(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
func tfBool(b bool) tftypes.Value     { return tftypes.NewValue(tftypes.Bool, b) }

// bindingJSON is an organization-list identity binding.
func bindingJSON(id, name, poolID, poolName string, hosted bool) map[string]any {
	return map[string]any{
		"id":   id,
		"type": "identity-bindings",
		"attributes": map[string]any{
			"name": name, "mechanism": "azure-workload-identity", "service-account": "sw-" + name,
			"annotations": map[string]any{}, "per-job-sa": false, "reference": hosted,
			"declared-externally": false, "external-manager": "", "object-present": nil,
			"agent-pool-name": poolName, "hosted": hosted, "deployment-managed": hosted,
		},
		"relationships": map[string]any{"agent-pool": map[string]any{"data": map[string]any{"id": poolID, "type": "agent-pools"}}},
	}
}

// --- unit tests ---

func TestIdentityBindingDataSourceConfig(t *testing.T) {
	d := NewIdentityBindingDataSource().(datasource.DataSourceWithConfigValidators)
	base := map[string]tftypes.Value{"organization": tfString("acme"), "name": tfString("deploy")}
	if configErrors(t, d, base) {
		t.Error("organization and name alone were refused")
	}
	both := map[string]tftypes.Value{"organization": tfString("acme"), "name": tfString("deploy"), "agent_pool_id": tfString("apool-1"), "hosted": tfBool(true)}
	if !configErrors(t, d, both) {
		t.Error("agent_pool_id together with hosted was accepted")
	}
	s := dataSourceSchema(t, d)
	for _, name := range []string{"organization", "name"} {
		if !s.Attributes[name].IsRequired() {
			t.Errorf("%s must be required", name)
		}
	}
	for _, name := range []string{"agent_pool_id", "hosted"} {
		a := s.Attributes[name]
		if !a.IsOptional() || !a.IsComputed() {
			t.Errorf("%s must be optional and computed", name)
		}
	}
	for _, name := range []string{"id", "mechanism", "service_account", "annotations", "per_job_sa", "reference",
		"declared_externally", "external_manager", "object_present", "deployment_managed"} {
		if a, ok := s.Attributes[name]; !ok || !a.IsComputed() || a.IsOptional() {
			t.Errorf("%s must be computed", name)
		}
	}
}

func TestIdentityBindingLookupTwoPools(t *testing.T) {
	c, _ := newPagedClient(t, "/organizations/acme/identity-bindings", []map[string]any{
		bindingJSON("ib-1", "deploy", "apool-1", "pool-east", false),
		bindingJSON("ib-2", "deploy", "apool-2", "pool-west", false),
		bindingJSON("ib-3", "other", "apool-1", "pool-east", false),
	})
	svc := stackweaver.NewIdentityBindingsService(c)
	_, err := findIdentityBinding(context.Background(), svc, "acme", "deploy", "", nil)
	if err == nil {
		t.Fatal("two matches did not fail")
	}
	for _, want := range []string{"pool-east", "pool-west", "agent_pool_id", "hosted"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the ambiguity error %q does not name %q", err, want)
		}
	}
	b, err := findIdentityBinding(context.Background(), svc, "acme", "deploy", "apool-2", nil)
	if err != nil || b.ID != "ib-2" {
		t.Fatalf("agent_pool_id lookup = %v, %v", b, err)
	}
	b, err = findIdentityBinding(context.Background(), svc, "acme", "other", "", nil)
	if err != nil || b.ID != "ib-3" {
		t.Fatalf("unique lookup = %v, %v", b, err)
	}
}

func TestIdentityBindingLookupHostedVersusCustomer(t *testing.T) {
	c, _ := newPagedClient(t, "/organizations/acme/identity-bindings", []map[string]any{
		bindingJSON("ib-hosted", "default", "apool-hosted", "", true),
		bindingJSON("ib-customer", "default", "apool-1", "pool-east", false),
	})
	svc := stackweaver.NewIdentityBindingsService(c)
	_, err := findIdentityBinding(context.Background(), svc, "acme", "default", "", nil)
	if err == nil || !strings.Contains(err.Error(), "hosted") || !strings.Contains(err.Error(), "pool-east") {
		t.Fatalf("the ambiguity error = %v", err)
	}
	yes, no := true, false
	b, err := findIdentityBinding(context.Background(), svc, "acme", "default", "", &yes)
	if err != nil || b.ID != "ib-hosted" {
		t.Fatalf("hosted = true lookup = %v, %v", b, err)
	}
	b, err = findIdentityBinding(context.Background(), svc, "acme", "default", "", &no)
	if err != nil || b.ID != "ib-customer" {
		t.Fatalf("hosted = false lookup = %v, %v", b, err)
	}
	b, err = findIdentityBinding(context.Background(), svc, "acme", "default", "apool-1", nil)
	if err != nil || b.ID != "ib-customer" {
		t.Fatalf("agent_pool_id lookup = %v, %v", b, err)
	}
}

// TestIdentityBindingLookupHostedFalseStillAmbiguous pins R-15 F-05: hosted = false leaves only the
// customer bindings; when several of those still match, the error asks for agent_pool_id in place of
// hosted, since the two conflict; agent_pool_id alone then chooses one.
func TestIdentityBindingLookupHostedFalseStillAmbiguous(t *testing.T) {
	c, _ := newPagedClient(t, "/organizations/acme/identity-bindings", []map[string]any{
		bindingJSON("ib-hosted", "deploy", "apool-hosted", "", true),
		bindingJSON("ib-east", "deploy", "apool-1", "pool-east", false),
		bindingJSON("ib-west", "deploy", "apool-2", "pool-west", false),
	})
	svc := stackweaver.NewIdentityBindingsService(c)
	no := false
	_, err := findIdentityBinding(context.Background(), svc, "acme", "deploy", "", &no)
	if err == nil {
		t.Fatal("two customer matches with hosted = false did not fail")
	}
	for _, want := range []string{"pool-east", "pool-west", "set agent_pool_id instead of hosted to choose one"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the ambiguity error %q does not contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "or hosted") || strings.Contains(err.Error(), ", hosted") {
		t.Errorf("the ambiguity error %q offers hosted, which is already set, or lists the hosted binding", err)
	}
	b, err := findIdentityBinding(context.Background(), svc, "acme", "deploy", "apool-2", nil)
	if err != nil || b.ID != "ib-west" {
		t.Fatalf("agent_pool_id lookup = %v, %v", b, err)
	}
}

func TestIdentityBindingLookupAcrossPages(t *testing.T) {
	page1 := make([]map[string]any, 0, 100)
	page1 = append(page1, bindingJSON("ib-a", "deploy", "apool-1", "pool-east", false))
	for i := 1; i < 100; i++ {
		page1 = append(page1, bindingJSON(fmt.Sprintf("ib-%d", i), fmt.Sprintf("filler-%d", i), "apool-1", "pool-east", false))
	}
	page2 := []map[string]any{bindingJSON("ib-b", "deploy", "apool-2", "pool-west", false)}
	c, ps := newPagedClient(t, "/organizations/acme/identity-bindings", page1, page2)
	_, err := findIdentityBinding(context.Background(), stackweaver.NewIdentityBindingsService(c), "acme", "deploy", "", nil)
	if err == nil || !strings.Contains(err.Error(), "pool-east") || !strings.Contains(err.Error(), "pool-west") {
		t.Fatalf("a collision across pages = %v", err)
	}
	if got := strings.Join(ps.served, ","); got != "1/100,2/100" {
		t.Fatalf("pages served = %s, want 1/100,2/100", got)
	}
}

func TestIdentityBindingLookupNoMatch(t *testing.T) {
	c, _ := newPagedClient(t, "/organizations/acme/identity-bindings", []map[string]any{
		bindingJSON("ib-1", "deploy", "apool-1", "pool-east", false),
	})
	svc := stackweaver.NewIdentityBindingsService(c)
	_, err := findIdentityBinding(context.Background(), svc, "acme", "missing", "", nil)
	if err == nil || !strings.Contains(err.Error(), "acme") || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("no match = %v", err)
	}
	// A narrowing that excludes the only match is no match either.
	_, err = findIdentityBinding(context.Background(), svc, "acme", "deploy", "apool-9", nil)
	if err == nil || !strings.Contains(err.Error(), "deploy") {
		t.Fatalf("narrowed no match = %v", err)
	}
}

func TestIdentityBindingDataSourceMapping(t *testing.T) {
	var m modelStackweaverIdentityBindingDataSource
	diags := m.applyServer(&stackweaver.IdentityBinding{
		ID: "ib-1", AgentPoolID: "apool-1", Name: "deploy", Mechanism: "gcp-workload-identity",
		ServiceAccount: "sw", Annotations: map[string]string{}, Hosted: true, DeploymentManaged: true,
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !m.Annotations.IsNull() || !m.ExternalManager.IsNull() || !m.ObjectPresent.IsNull() {
		t.Fatalf("unset values must read as null: %+v", m)
	}
	if !m.Hosted.ValueBool() || !m.DeploymentManaged.ValueBool() || m.AgentPoolID.ValueString() != "apool-1" || m.ID.ValueString() != "ib-1" {
		t.Fatalf("mapping lost fields: %+v", m)
	}
}

// --- acceptance test ---

func TestAccStackweaverIdentityBindingDataSource_lookup(t *testing.T) {
	testAccRunnerPreCheck(t)
	pool := testAccAgentPoolFixture(t)
	bindingName := testAccName("binding")
	config := fmt.Sprintf(`
resource "stackweaver_identity_binding" "test" {
  agent_pool_id   = %q
  name            = %q
  mechanism       = "azure-workload-identity"
  service_account = "sw-acc-lookup"
  annotations     = { "azure.workload.identity/client-id" = "33333333-3333-3333-3333-333333333333" }
}

data "stackweaver_identity_binding" "test" {
  organization = %q
  name         = stackweaver_identity_binding.test.name
}
`, pool, bindingName, testAccOrganization())
	const res = "stackweaver_identity_binding.test"
	const ds = "data.stackweaver_identity_binding.test"

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{{
			Config: config,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttrPair(ds, "id", res, "id"),
				tfresource.TestCheckResourceAttrPair(ds, "agent_pool_id", res, "agent_pool_id"),
				tfresource.TestCheckResourceAttrPair(ds, "mechanism", res, "mechanism"),
				tfresource.TestCheckResourceAttrPair(ds, "service_account", res, "service_account"),
				tfresource.TestCheckResourceAttrPair(ds, "annotations.%", res, "annotations.%"),
				tfresource.TestCheckResourceAttrPair(ds, "per_job_sa", res, "per_job_sa"),
				tfresource.TestCheckResourceAttrPair(ds, "reference", res, "reference"),
				tfresource.TestCheckResourceAttr(ds, "hosted", "false"),
				tfresource.TestCheckResourceAttr(ds, "deployment_managed", "false"),
			),
		}},
	})
}
