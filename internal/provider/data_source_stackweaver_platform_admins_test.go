// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// --- shared helpers for the platform discovery data source tests ---

// platformDataTestAPI answers each request with the status and body route returns and records
// the method and request URI of every request.
type platformDataTestAPI struct {
	mu       sync.Mutex
	requests []string
	route    func(r *http.Request) (int, string)
}

func (a *platformDataTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sent, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(sent))
	a.mu.Lock()
	a.requests = append(a.requests, r.Method+" "+r.URL.RequestURI())
	a.mu.Unlock()
	status, body := a.route(r)
	w.Header().Set("Content-Type", "application/vnd.api+json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (a *platformDataTestAPI) seen() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.requests...)
}

// newPlatformDataTestClient returns a native client whose requests reach route.
func newPlatformDataTestClient(t *testing.T, route func(r *http.Request) (int, string)) (*stackweaver.Client, *platformDataTestAPI) {
	t.Helper()
	api := &platformDataTestAPI{route: route}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "fixture-api-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return c, api
}

// platformDataSourceSchema returns the schema of ds, failing the test when the framework's
// ValidateImplementation refuses it (a reserved root name such as provider, an invalid name).
func platformDataSourceSchema(t *testing.T, ds datasource.DataSource) dsschema.Schema {
	t.Helper()
	var resp datasource.SchemaResponse
	ds.Schema(context.Background(), datasource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	if diags := resp.Schema.ValidateImplementation(context.Background()); diags.HasError() {
		t.Fatalf("schema fails ValidateImplementation: %v", diags)
	}
	return resp.Schema
}

// TestPlatformDataSourcesValidateImplementation builds the schema of every data source of the
// platform discovery feature and checks it the way the framework does at GetProviderSchema, so a
// reserved root attribute name such as provider fails here and not in a user's terraform plan.
func TestPlatformDataSourcesValidateImplementation(t *testing.T) {
	for name, factory := range map[string]func() datasource.DataSource{
		"stackweaver_platform_admins":   NewPlatformAdminsDataSource,
		"stackweaver_platform_settings": NewPlatformSettingsDataSource,
		"stackweaver_vcs_connection":    NewVCSConnectionDataSource,
		"stackweaver_work_item":         NewWorkItemDataSource,
		"stackweaver_work_items":        NewWorkItemsDataSource,
		"stackweaver_run_placement":     NewRunPlacementDataSource,
	} {
		t.Run(name, func(t *testing.T) {
			ds := factory()
			var meta datasource.MetadataResponse
			ds.Metadata(context.Background(), datasource.MetadataRequest{ProviderTypeName: "stackweaver"}, &meta)
			if meta.TypeName != name {
				t.Errorf("type name = %q, want %q", meta.TypeName, name)
			}
			platformDataSourceSchema(t, ds)
		})
	}
}

// TestPlatformDataSourcesRegistered checks that the provider serves every new data source.
func TestPlatformDataSourcesRegistered(t *testing.T) {
	registered := map[string]bool{}
	for _, factory := range (&frameworkProvider{}).frameworkDataSources() {
		var meta datasource.MetadataResponse
		factory().Metadata(context.Background(), datasource.MetadataRequest{ProviderTypeName: "stackweaver"}, &meta)
		registered[meta.TypeName] = true
	}
	for _, name := range []string{"stackweaver_platform_admins", "stackweaver_platform_settings", "stackweaver_vcs_connection", "stackweaver_work_item", "stackweaver_work_items", "stackweaver_run_placement"} {
		if !registered[name] {
			t.Errorf("%s is not registered", name)
		}
	}
}

// platformDataSourceRead configures ds with c and the default organization "acme" and reads it
// with config, whose unnamed attributes are null.
func platformDataSourceRead(t *testing.T, ds datasource.DataSource, c *stackweaver.Client, config map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	if cfg, ok := ds.(datasource.DataSourceWithConfigure); ok {
		var resp datasource.ConfigureResponse
		cfg.Configure(ctx, datasource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("configure: %v", resp.Diagnostics)
		}
	}
	s := platformDataSourceSchema(t, ds)
	typ, ok := s.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema type is not an object")
	}
	attrs := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := config[name]; ok {
			attrs[name] = v
		} else {
			attrs[name] = tftypes.NewValue(at, nil)
		}
	}
	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(typ, nil)}}
	ds.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: s, Raw: tftypes.NewValue(typ, attrs)}}, resp)
	return resp.State, resp.Diagnostics
}

// platformStateValue reads the attribute at p of st into a value of type T.
func platformStateValue[T any](t *testing.T, st tfsdk.State, p path.Path) T {
	t.Helper()
	var v T
	if diags := st.GetAttribute(context.Background(), p, &v); diags.HasError() {
		t.Fatalf("reading %s: %v", p, diags)
	}
	return v
}

// platformListNestedKeys returns the nested attribute names of the list nested attribute name of s.
func platformListNestedKeys(t *testing.T, s dsschema.Schema, name string) map[string]bool {
	t.Helper()
	a, ok := s.Attributes[name].(dsschema.ListNestedAttribute)
	if !ok {
		t.Fatalf("attribute %q is not a list nested attribute", name)
	}
	keys := map[string]bool{}
	for k := range a.NestedObject.Attributes {
		keys[k] = true
	}
	return keys
}

// --- stackweaver_platform_admins ---

func TestPlatformAdminsDataSource(t *testing.T) {
	ds := NewPlatformAdminsDataSource()
	keys := platformListNestedKeys(t, platformDataSourceSchema(t, ds), "admins")
	for _, k := range []string{"email", "username", "declared"} {
		if !keys[k] {
			t.Errorf("admins has no %q attribute", k)
		}
	}

	c, api := newPlatformDataTestClient(t, func(r *http.Request) (int, string) {
		next := "null"
		data := `{"id":"u-3","type":"users","attributes":{"username":"c","email":"c@example.com","is-admin":true,"platform-admin-declared":false}}`
		if r.URL.Query().Get("page[number]") == "1" {
			next = "2"
			data = `{"id":"u-1","type":"users","attributes":{"username":"boot","email":"boot@example.com","is-admin":true,"platform-admin-declared":true}}`
		}
		return 200, `{"data":[` + data + `],"meta":{"pagination":{"current-page":1,"page-size":100,"prev-page":null,"next-page":` + next + `,"total-pages":2,"total-count":2}}}`
	})
	st, diags := platformDataSourceRead(t, ds, c, nil)
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := len(api.seen()); got != 2 {
		t.Fatalf("requests = %v, want both pages", api.seen())
	}
	if v := platformStateValue[types.String](t, st, path.Root("admins").AtListIndex(0).AtName("email")); v.ValueString() != "boot@example.com" {
		t.Errorf("admins[0].email = %s", v)
	}
	if v := platformStateValue[types.Bool](t, st, path.Root("admins").AtListIndex(0).AtName("declared")); !v.ValueBool() {
		t.Error("admins[0].declared = false, want true")
	}
	if v := platformStateValue[types.Bool](t, st, path.Root("admins").AtListIndex(1).AtName("declared")); v.ValueBool() {
		t.Error("admins[1].declared = true, want false")
	}
	if v := platformStateValue[types.String](t, st, path.Root("admins").AtListIndex(1).AtName("username")); v.ValueString() != "c" {
		t.Errorf("admins[1].username = %s", v)
	}
}

func TestPlatformAdminsDataSourceMissingToken(t *testing.T) {
	c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 404, `{"errors":[{"status":"404","title":"Not Found"}]}`
	})
	_, diags := platformDataSourceRead(t, NewPlatformAdminsDataSource(), c, nil)
	if !diags.HasError() || !strings.Contains(fmt.Sprint(diags), "platform administrator checkbox") {
		t.Fatalf("read with a token without the role = %v, want the missing-token error", diags)
	}
}

// TestAccStackweaverPlatformAdminsDataSource_basic proves AC-02 with the admin token: the list holds
// the declared administrator with declared = true and the token's own granted user with false.
func TestAccStackweaverPlatformAdminsDataSource_basic(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN", "STACKWEAVER_ACC_DECLARED_ADMIN_EMAIL")
	token, declared := v[0], v[1]
	addr := "data.stackweaver_platform_admins.test"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "stackweaver" {
  token = %q
}

data "stackweaver_platform_admins" "test" {}
`, token),
				Check: func(s *terraform.State) error {
					account, status, err := testAccAPIRaw(http.MethodGet, "/account/details", nil, token)
					if err != nil {
						return fmt.Errorf("reading the admin token's account: %w", err)
					}
					if status != http.StatusOK {
						return fmt.Errorf("reading the admin token's account: status %d: %v", status, account)
					}
					granted, _ := testAccAttribute(account, "email").(string)
					if err := testAccPlatformAdminListed(s, addr, declared, true); err != nil {
						return err
					}
					return testAccPlatformAdminListed(s, addr, granted, false)
				},
			},
		},
	})
}

// testAccPlatformAdminListed checks that the admins list of addr holds email with declared.
func testAccPlatformAdminListed(s *terraform.State, addr, email string, declared bool) error {
	rs, ok := s.RootModule().Resources[addr]
	if !ok {
		return fmt.Errorf("%s not in state", addr)
	}
	attrs := rs.Primary.Attributes
	for i := 0; i < len(attrs); i++ {
		got, ok := attrs[fmt.Sprintf("admins.%d.email", i)]
		if !ok {
			break
		}
		if strings.EqualFold(got, email) {
			if want := fmt.Sprint(declared); attrs[fmt.Sprintf("admins.%d.declared", i)] != want {
				return fmt.Errorf("%s has declared = %s, want %s", email, attrs[fmt.Sprintf("admins.%d.declared", i)], want)
			}
			return nil
		}
	}
	return fmt.Errorf("%s is not in the platform administrators list (%s admins)", email, attrs["admins.#"])
}
