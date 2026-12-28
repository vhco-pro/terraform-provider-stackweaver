// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestRegistryStorageDataSourceRegistrationAndSchema(t *testing.T) {
	ds := frameworkDataSourceTypeNames(t)
	if !ds["stackweaver_registry_storage"] {
		t.Fatal("stackweaver_registry_storage is not registered")
	}
	if ds["tfe_registry_storage"] {
		t.Fatal("tfe_registry_storage must not be registered")
	}
	s := platformDataSourceSchema(t, NewRegistryStorageDataSource())
	if a := s.Attributes["organization"]; a == nil || !a.IsOptional() || !a.IsComputed() {
		t.Error("organization must be Optional and Computed")
	}
	for _, k := range []string{"id", "used_bytes", "removing_bytes", "limit_bytes", "limit_level"} {
		if a := s.Attributes[k]; a == nil || !a.IsComputed() {
			t.Errorf("%s must be Computed", k)
		}
	}
}

func TestRegistryStorageDataSourceRead(t *testing.T) {
	rec := &seamRecorder{response: `{"data":{"id":"org-uuid-1","type":"registry-storage","attributes":{
"used-bytes":1048576,"removing-bytes":4096,"limit-bytes":53687091200,"limit-level":"deployment"}}}`}
	meta := newSeamClient(t, rec)
	resp := readFrameworkDataSource(t, NewRegistryStorageDataSource(), meta, map[string]tftypes.Value{
		"organization": tftypes.NewValue(tftypes.String, "acme"),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if rec.requests[0] != "GET /api/v2/organizations/acme/registry/storage" {
		t.Errorf("request = %s", rec.requests[0])
	}
	var id, org, level types.String
	var used, removing, limit types.Int64
	ctx := context.Background()
	resp.State.GetAttribute(ctx, path.Root("id"), &id)
	resp.State.GetAttribute(ctx, path.Root("organization"), &org)
	resp.State.GetAttribute(ctx, path.Root("used_bytes"), &used)
	resp.State.GetAttribute(ctx, path.Root("removing_bytes"), &removing)
	resp.State.GetAttribute(ctx, path.Root("limit_bytes"), &limit)
	resp.State.GetAttribute(ctx, path.Root("limit_level"), &level)

	if id.ValueString() != "acme" || org.ValueString() != "acme" || level.ValueString() != "deployment" {
		t.Errorf("id=%v org=%v limit_level=%v", id, org, level)
	}
	if used.ValueInt64() != 1048576 || removing.ValueInt64() != 4096 || limit.ValueInt64() != 53687091200 {
		t.Errorf("used=%v removing=%v limit=%v", used, removing, limit)
	}
}

func TestRegistryStorageDataSourceDefaultOrgAndMissingOrg(t *testing.T) {
	rec := &seamRecorder{response: `{"data":{"id":"org-uuid-1","type":"registry-storage","attributes":{
"used-bytes":0,"removing-bytes":0,"limit-bytes":100,"limit-level":"organization"}}}`}
	meta := newSeamClient(t, rec)
	meta.Organization = "default-org"
	resp := readFrameworkDataSource(t, NewRegistryStorageDataSource(), meta, nil)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if rec.requests[0] != "GET /api/v2/organizations/default-org/registry/storage" {
		t.Errorf("request = %s", rec.requests[0])
	}

	meta.Organization = ""
	resp = readFrameworkDataSource(t, NewRegistryStorageDataSource(), meta, nil)
	if !resp.Diagnostics.HasError() {
		t.Fatal("missing organization returned no error")
	}
}

func TestRegistryStorageDataSourceMissingNullAndZero(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attrs    string
		wantNull bool
	}{
		{"missing", `"limit-level":"deployment"`, true},
		{"null", `"used-bytes":null,"removing-bytes":null,"limit-bytes":null,"limit-level":"deployment"`, true},
		{"zero", `"used-bytes":0,"removing-bytes":0,"limit-bytes":0,"limit-level":"deployment"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &seamRecorder{response: `{"data":{"id":"org-uuid-1","type":"registry-storage","attributes":{` + tc.attrs + `}}}`}
			meta := newSeamClient(t, rec)
			resp := readFrameworkDataSource(t, NewRegistryStorageDataSource(), meta, map[string]tftypes.Value{
				"organization": tftypes.NewValue(tftypes.String, "acme"),
			})
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}
			ctx := context.Background()
			for _, attr := range []string{"used_bytes", "removing_bytes", "limit_bytes"} {
				var v types.Int64
				resp.State.GetAttribute(ctx, path.Root(attr), &v)
				if tc.wantNull {
					if !v.IsNull() {
						t.Errorf("%s = %v, want null", attr, v)
					}
				} else {
					if v.IsNull() || v.ValueInt64() != 0 {
						t.Errorf("%s = %v, want known 0", attr, v)
					}
				}
			}
		})
	}
}

func TestRegistryStorageDataSourceRejectsBlankAndUnknownOrg(t *testing.T) {
	for _, tc := range []struct {
		name string
		val  tftypes.Value
	}{
		{"empty", tftypes.NewValue(tftypes.String, "")},
		{"whitespace", tftypes.NewValue(tftypes.String, "   ")},
		{"unknown", tftypes.NewValue(tftypes.String, tftypes.UnknownValue)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &seamRecorder{response: `{"data":{"id":"org-uuid-1","type":"registry-storage","attributes":{"used-bytes":1,"removing-bytes":0,"limit-bytes":100,"limit-level":"deployment"}}}`}
			meta := newSeamClient(t, rec)
			meta.Organization = "default-org"
			resp := readFrameworkDataSource(t, NewRegistryStorageDataSource(), meta, map[string]tftypes.Value{
				"organization": tc.val,
			})
			if !resp.Diagnostics.HasError() {
				t.Fatalf("%s organization succeeded with state %v, want attribute error", tc.name, resp.State.Raw)
			}
			var attrDiag diag.DiagnosticWithPath
			foundOrgPath := false
			for _, d := range resp.Diagnostics.Errors() {
				if p, ok := d.(diag.DiagnosticWithPath); ok && p.Path().Equal(path.Root("organization")) {
					foundOrgPath = true
					attrDiag = p
				}
			}
			if !foundOrgPath || attrDiag == nil {
				t.Errorf("%s organization error %v is not an attribute diagnostic on organization", tc.name, resp.Diagnostics)
			}
			if len(rec.requests) != 0 {
				t.Errorf("%s organization queried API: %v", tc.name, rec.requests)
			}
		})
	}
}

func TestRegistryStorageDataSourceRefusals(t *testing.T) {
	for status, detail := range map[int]string{
		http.StatusForbidden:           "You are not a member of this organization",
		http.StatusNotFound:            "Organization not found",
		http.StatusConflict:            "Organization is pending deletion",
		http.StatusUnprocessableEntity: "Invalid organization",
	} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			rec := &seamRecorder{status: status,
				response: fmt.Sprintf(`{"errors":[{"status":"%d","title":"%s","detail":%q}]}`, status, http.StatusText(status), detail)}
			meta := newSeamClient(t, rec)
			resp := readFrameworkDataSource(t, NewRegistryStorageDataSource(), meta, map[string]tftypes.Value{
				"organization": tftypes.NewValue(tftypes.String, "acme"),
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

func TestAccStackweaverRegistryStorageDataSource_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	const addr = "data.stackweaver_registry_storage.test"
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
data "stackweaver_registry_storage" "test" {
  organization = %q
}
`, testAccOrganization()),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "organization", testAccOrganization()),
					tfresource.TestCheckResourceAttrSet(addr, "used_bytes"),
					tfresource.TestCheckResourceAttrSet(addr, "removing_bytes"),
					tfresource.TestCheckResourceAttrSet(addr, "limit_bytes"),
					tfresource.TestCheckResourceAttrSet(addr, "limit_level"),
				),
			},
		},
	})
}
