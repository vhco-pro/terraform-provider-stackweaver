// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestRegistryProviderVersionsDataSourceRegistrationAndSchema(t *testing.T) {
	ds := frameworkDataSourceTypeNames(t)
	if !ds["stackweaver_registry_provider_versions"] {
		t.Fatal("stackweaver_registry_provider_versions is not registered")
	}
	if ds["tfe_registry_provider_versions"] {
		t.Fatal("tfe_registry_provider_versions must not be registered")
	}
	s := platformDataSourceSchema(t, NewRegistryProviderVersionsDataSource())
	if a := s.Attributes["name"]; a == nil || !a.IsRequired() {
		t.Error("name must be Required")
	}
	for _, k := range []string{"organization", "registry_name", "namespace"} {
		if a := s.Attributes[k]; a == nil || !a.IsOptional() || !a.IsComputed() {
			t.Errorf("%s must be Optional and Computed", k)
		}
	}
	versions, ok := s.Attributes["versions"].(dsschema.ListNestedAttribute)
	if !ok || !versions.IsComputed() {
		t.Fatal("versions must be a Computed ListNestedAttribute")
	}
	for _, k := range []string{"id", "version", "key_id", "protocols", "shasums_uploaded", "shasums_sig_uploaded", "size_bytes", "created_at", "updated_at"} {
		if _, ok := versions.NestedObject.Attributes[k]; !ok {
			t.Errorf("versions element missing attribute %q", k)
		}
	}
}

func TestRegistryProviderVersionsDataSourceValidateConfig(t *testing.T) {
	ds := NewRegistryProviderVersionsDataSource().(datasource.DataSourceWithValidateConfig)
	s := platformDataSourceSchema(t, NewRegistryProviderVersionsDataSource())
	ty := s.Type().TerraformType(context.Background()).(tftypes.Object)
	validate := func(vals map[string]tftypes.Value) datasource.ValidateConfigResponse {
		attrs := map[string]tftypes.Value{}
		for name, at := range ty.AttributeTypes {
			if v, ok := vals[name]; ok {
				attrs[name] = v
			} else {
				attrs[name] = tftypes.NewValue(at, nil)
			}
		}
		var resp datasource.ValidateConfigResponse
		ds.ValidateConfig(context.Background(), datasource.ValidateConfigRequest{
			Config: tfsdk.Config{Schema: s, Raw: tftypes.NewValue(ty, attrs)},
		}, &resp)
		return resp
	}

	if resp := validate(map[string]tftypes.Value{
		"name":          tftypes.NewValue(tftypes.String, "aws"),
		"registry_name": tftypes.NewValue(tftypes.String, "public"),
	}); !resp.Diagnostics.HasError() {
		t.Error("public without namespace should fail validation")
	}
	if resp := validate(map[string]tftypes.Value{
		"name":      tftypes.NewValue(tftypes.String, "demo"),
		"namespace": tftypes.NewValue(tftypes.String, "acme"),
	}); !resp.Diagnostics.HasError() {
		t.Error("private (omitted) with namespace should fail validation")
	}
	if resp := validate(map[string]tftypes.Value{
		"name":          tftypes.NewValue(tftypes.String, "aws"),
		"registry_name": tftypes.NewValue(tftypes.String, "public"),
		"namespace":     tftypes.NewValue(tftypes.String, "hashicorp"),
	}); resp.Diagnostics.HasError() {
		t.Errorf("valid public config failed validation: %v", resp.Diagnostics)
	}
}

func TestRegistryProviderVersionsDataSourceRead(t *testing.T) {
	c, api := newPlatformDataTestClient(t, func(r *http.Request) (int, string) {
		if r.URL.Query().Get("page[number]") == "2" {
			return 200, `{"data":[{"id":"v-2","type":"registry-provider-versions","attributes":{
  "version":"1.1.0","key-id":"KEY2","protocols":["6.0"],"shasums-uploaded":true,"shasums-sig-uploaded":false,
  "size-bytes":2048,"created-at":"2026-12-21T00:00:00Z","updated-at":"2026-12-21T00:00:00Z"}}],
  "meta":{"pagination":{"current-page":2,"page-size":100,"prev-page":1,"next-page":null,"total-pages":2,"total-count":2}}}`
		}
		return 200, `{"data":[{"id":"v-1","type":"registry-provider-versions","attributes":{
  "version":"1.0.0","key-id":"KEY1","protocols":["5.0","6.0"],"shasums-uploaded":true,"shasums-sig-uploaded":true,
  "size-bytes":1024,"created-at":"2026-12-20T00:00:00Z","updated-at":"2026-12-20T00:00:00Z"}}],
  "meta":{"pagination":{"current-page":1,"page-size":100,"prev-page":null,"next-page":2,"total-pages":2,"total-count":2}}}`
	})
	meta := ConfiguredClient{Stackweaver: c, Organization: "acme"}

	resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
		"name": tftypes.NewValue(tftypes.String, "demo"),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	wantReqs := []string{
		"GET /api/v2/organizations/acme/registry-providers/private/acme/demo/versions?page%5Bnumber%5D=1&page%5Bsize%5D=100",
		"GET /api/v2/organizations/acme/registry-providers/private/acme/demo/versions?page%5Bnumber%5D=2&page%5Bsize%5D=100",
	}
	if got := api.seen(); strings.Join(got, "\n") != strings.Join(wantReqs, "\n") {
		t.Fatalf("requests =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantReqs, "\n"))
	}

	ctx := context.Background()
	var id, org, reg, ns types.String
	var versions types.List
	resp.State.GetAttribute(ctx, path.Root("id"), &id)
	resp.State.GetAttribute(ctx, path.Root("organization"), &org)
	resp.State.GetAttribute(ctx, path.Root("registry_name"), &reg)
	resp.State.GetAttribute(ctx, path.Root("namespace"), &ns)
	resp.State.GetAttribute(ctx, path.Root("versions"), &versions)
	if id.ValueString() != "acme/private/acme/demo" || org.ValueString() != "acme" || reg.ValueString() != "private" || ns.ValueString() != "acme" {
		t.Errorf("identity = %v %v %v %v", id, org, reg, ns)
	}
	if len(versions.Elements()) != 2 {
		t.Fatalf("got %d versions, want 2", len(versions.Elements()))
	}
	var v0Ver types.String
	var v0Size, v1Size types.Int64
	resp.State.GetAttribute(ctx, path.Root("versions").AtListIndex(0).AtName("version"), &v0Ver)
	resp.State.GetAttribute(ctx, path.Root("versions").AtListIndex(0).AtName("size_bytes"), &v0Size)
	resp.State.GetAttribute(ctx, path.Root("versions").AtListIndex(1).AtName("size_bytes"), &v1Size)
	if v0Ver.ValueString() != "1.0.0" || v0Size.ValueInt64() != 1024 || v1Size.ValueInt64() != 2048 {
		t.Errorf("v0=(%v, %v) v1_size=%v", v0Ver, v0Size, v1Size)
	}
}

func TestRegistryProviderVersionsDataSourceSizeBytesMissingNullAndZero(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sizeAttr string
		wantNull bool
	}{
		{"missing", "", true},
		{"null", `,"size-bytes":null`, true},
		{"zero", `,"size-bytes":0`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return 200, `{"data":[{"id":"v-1","type":"registry-provider-versions","attributes":{
  "version":"1.0.0","key-id":"KEY1","protocols":["5.0"],"shasums-uploaded":true,"shasums-sig-uploaded":true` + tc.sizeAttr + `,
  "created-at":"2026-12-20T00:00:00Z","updated-at":"2026-12-20T00:00:00Z"}}],
  "meta":{"pagination":{"current-page":1,"page-size":100,"prev-page":null,"next-page":null,"total-pages":1,"total-count":1}}}`
			})
			meta := ConfiguredClient{Stackweaver: c, Organization: "acme"}
			resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
				"name": tftypes.NewValue(tftypes.String, "demo"),
			})
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}
			var size types.Int64
			resp.State.GetAttribute(context.Background(), path.Root("versions").AtListIndex(0).AtName("size_bytes"), &size)
			if tc.wantNull {
				if !size.IsNull() {
					t.Errorf("size_bytes = %v, want null", size)
				}
			} else {
				if size.IsNull() || size.ValueInt64() != 0 {
					t.Errorf("size_bytes = %v, want known 0", size)
				}
			}
		})
	}
}

func TestRegistryProviderVersionsDataSourceRejectsBlankAndUnknownOrg(t *testing.T) {
	for _, tc := range []struct {
		name string
		val  tftypes.Value
	}{
		{"empty", tftypes.NewValue(tftypes.String, "")},
		{"whitespace", tftypes.NewValue(tftypes.String, "   ")},
		{"unknown", tftypes.NewValue(tftypes.String, tftypes.UnknownValue)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return 200, `{"data":[],"meta":{"pagination":{"current-page":1,"page-size":100,"prev-page":null,"next-page":null,"total-pages":1,"total-count":0}}}`
			})
			meta := ConfiguredClient{Stackweaver: c, Organization: "default-org"}
			resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
				"organization": tc.val,
				"name":         tftypes.NewValue(tftypes.String, "demo"),
			})
			if !resp.Diagnostics.HasError() {
				t.Fatalf("%s organization succeeded with state %v, want attribute error", tc.name, resp.State.Raw)
			}
			foundOrgPath := false
			for _, d := range resp.Diagnostics.Errors() {
				if p, ok := d.(diag.DiagnosticWithPath); ok && p.Path().Equal(path.Root("organization")) {
					foundOrgPath = true
				}
			}
			if !foundOrgPath {
				t.Errorf("%s organization error %v is not an attribute diagnostic on organization", tc.name, resp.Diagnostics)
			}
			if got := api.seen(); len(got) != 0 {
				t.Errorf("%s organization queried API: %v", tc.name, got)
			}
		})
	}
}

func TestRegistryProviderVersionsDataSourceRefusals(t *testing.T) {
	for status, detail := range map[int]string{
		http.StatusForbidden:           "You are not a member of this organization",
		http.StatusNotFound:            "Registry provider not found",
		http.StatusConflict:            "Provider is being deleted",
		http.StatusUnprocessableEntity: "Invalid provider name",
	} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			rec := &seamRecorder{status: status,
				response: fmt.Sprintf(`{"errors":[{"status":"%d","title":"%s","detail":%q}]}`, status, http.StatusText(status), detail)}
			meta := newSeamClient(t, rec)
			resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
				"organization": tftypes.NewValue(tftypes.String, "acme"),
				"name":         tftypes.NewValue(tftypes.String, "demo"),
			})
			if !resp.Diagnostics.HasError() {
				t.Fatalf("status %d returned no error", status)
			}
			if got := errorDetails(resp.Diagnostics); !strings.Contains(got, detail) {
				t.Errorf("status %d error %q does not contain %q", status, got, detail)
			}
		})
	}
}

// --- acceptance tests ---

func TestAccStackweaverRegistryProviderVersionsDataSource_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	providerName := testAccName("prov")
	const addr = "data.stackweaver_registry_provider_versions.test"
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "stackweaver_registry_provider" "test" {
  organization  = %[1]q
  name          = %[2]q
  registry_name = "private"
}

data "stackweaver_registry_provider_versions" "test" {
  organization = stackweaver_registry_provider.test.organization
  name         = stackweaver_registry_provider.test.name
}
`, testAccOrganization(), providerName),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "organization", testAccOrganization()),
					tfresource.TestCheckResourceAttr(addr, "registry_name", "private"),
					tfresource.TestCheckResourceAttr(addr, "namespace", testAccOrganization()),
					tfresource.TestCheckResourceAttr(addr, "name", providerName),
					tfresource.TestCheckResourceAttr(addr, "versions.#", "0"),
				),
			},
		},
	})
}
