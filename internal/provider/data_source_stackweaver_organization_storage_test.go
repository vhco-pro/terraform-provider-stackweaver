// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var organizationStorageNumbers = []string{
	"state_bytes", "configuration_bytes", "logs_bytes", "artifacts_bytes", "cache_bytes", "registry_bytes",
	"total_bytes", "unsized_count", "storage_quota", "cache_size_limit", "registry_storage_limit",
}

func TestOrganizationStorageDataSourceRegistrationAndSchema(t *testing.T) {
	ds := frameworkDataSourceTypeNames(t)
	if !ds["stackweaver_organization_storage"] {
		t.Fatal("stackweaver_organization_storage is not registered")
	}
	if ds["tfe_organization_storage"] {
		t.Fatal("tfe_organization_storage must not be registered")
	}
	s := platformDataSourceSchema(t, NewOrganizationStorageDataSource())
	if a := s.Attributes["organization"]; a == nil || !a.IsOptional() || !a.IsComputed() {
		t.Error("organization must be Optional and Computed")
	}
	for _, k := range append([]string{"id", "measured_at", "complete", "storage_quota_level", "over_quota"}, organizationStorageNumbers...) {
		if a := s.Attributes[k]; a == nil || !a.IsComputed() || a.IsOptional() {
			t.Errorf("%s must be Computed only", k)
		}
	}
}

func TestOrganizationStorageDataSourceRead(t *testing.T) {
	for _, tc := range []struct {
		name, attrs string
		numbers     map[string]int64
		measured    string
		level       string
		complete    bool
		over        bool
	}{
		{
			name: "measured and over quota",
			attrs: `"state-bytes":1,"configuration-bytes":2,"logs-bytes":3,"artifacts-bytes":4,"cache-bytes":5,"registry-bytes":6,
"total-bytes":21,"measured-at":"2027-01-01T04:00:00Z","complete":true,"unsized-count":7,"storage-quota":20,
"storage-quota-level":"organization","over-quota":true,"cache-size-limit":30,"registry-storage-limit":53687091200`,
			numbers: map[string]int64{
				"state_bytes": 1, "configuration_bytes": 2, "logs_bytes": 3, "artifacts_bytes": 4, "cache_bytes": 5, "registry_bytes": 6,
				"total_bytes": 21, "unsized_count": 7, "storage_quota": 20, "cache_size_limit": 30, "registry_storage_limit": 53687091200,
			},
			measured: "2027-01-01T04:00:00Z", level: "organization", complete: true, over: true,
		},
		{
			name: "before the first measurement, without a quota",
			attrs: `"state-bytes":0,"configuration-bytes":0,"logs-bytes":0,"artifacts-bytes":0,"cache-bytes":0,"registry-bytes":0,
"total-bytes":0,"measured-at":null,"complete":false,"unsized-count":0,"storage-quota":null,
"storage-quota-level":"none","over-quota":false,"cache-size-limit":null,"registry-storage-limit":53687091200`,
			numbers: map[string]int64{
				"state_bytes": 0, "configuration_bytes": 0, "logs_bytes": 0, "artifacts_bytes": 0, "cache_bytes": 0, "registry_bytes": 0,
				"total_bytes": 0, "unsized_count": 0, "registry_storage_limit": 53687091200,
			},
			level: "none",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &seamRecorder{response: `{"data":{"id":"0b0e7b0c-1d9b-4b5e-9d52-3f1f5a6c7d8e","type":"storage-usage","attributes":{` + tc.attrs + `}}}`}
			meta := newSeamClient(t, rec)
			meta.Organization = "acme"
			resp := readFrameworkDataSource(t, NewOrganizationStorageDataSource(), meta, nil)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if len(rec.requests) != 1 || rec.requests[0] != "GET /api/v2/organizations/acme/storage" {
				t.Errorf("requests = %v", rec.requests)
			}
			ctx := context.Background()
			for _, k := range organizationStorageNumbers {
				var got types.Int64
				resp.State.GetAttribute(ctx, path.Root(k), &got)
				want, known := tc.numbers[k]
				if got.IsNull() == known || got.ValueInt64() != want {
					t.Errorf("%s = %v, want %d (known: %t)", k, got, want, known)
				}
			}
			for k, want := range map[string]string{"id": "acme", "organization": "acme", "measured_at": tc.measured, "storage_quota_level": tc.level} {
				var got types.String
				resp.State.GetAttribute(ctx, path.Root(k), &got)
				if got.ValueString() != want || got.IsNull() != (want == "") {
					t.Errorf("%s = %v, want %q", k, got, want)
				}
			}
			for k, want := range map[string]bool{"complete": tc.complete, "over_quota": tc.over} {
				var got types.Bool
				resp.State.GetAttribute(ctx, path.Root(k), &got)
				if got.IsNull() || got.ValueBool() != want {
					t.Errorf("%s = %v, want %t", k, got, want)
				}
			}
		})
	}
}

func TestOrganizationStorageDataSourceRefusals(t *testing.T) {
	read := func(t *testing.T, rec *seamRecorder, org tftypes.Value) string {
		t.Helper()
		resp := readFrameworkDataSource(t, NewOrganizationStorageDataSource(), newSeamClient(t, rec), map[string]tftypes.Value{"organization": org})
		if !resp.Diagnostics.HasError() {
			t.Fatal("read returned no error")
		}
		return errorDetails(resp.Diagnostics)
	}
	acme := tftypes.NewValue(tftypes.String, "acme")
	rec := &seamRecorder{status: http.StatusForbidden, response: `{"errors":[{"status":"403","title":"Forbidden","detail":"This credential cannot read organization storage"}]}`}
	if got := read(t, rec, acme); !strings.Contains(got, "This credential cannot read organization storage") {
		t.Errorf("refusal = %q", got)
	}
	rec = &seamRecorder{response: `{"data":{"id":"x","type":"usage-summaries","attributes":{}}}`}
	if got := read(t, rec, acme); !strings.Contains(got, "usage-summaries") {
		t.Errorf("another resource type = %q", got)
	}
	rec = &seamRecorder{}
	read(t, rec, tftypes.NewValue(tftypes.String, " "))
	if len(rec.requests) != 0 {
		t.Errorf("a blank organization sent %v", rec.requests)
	}
}

// --- acceptance tests ---

func TestAccStackweaverOrganizationStorageDataSource_basic(t *testing.T) {
	adminToken := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN")[0]
	org := testAccAdminOrganization(t, "storage")
	deployment := testAccStorageQuotaDefault(t, adminToken)
	const addr = "data.stackweaver_organization_storage.test"
	source := fmt.Sprintf(`
data "stackweaver_organization_storage" "test" {
  organization = %q
}

data "stackweaver_platform_settings" "test" {}
`, org)
	setQuota := func(quota any) {
		t.Helper()
		doc := map[string]any{"data": map[string]any{"type": "organizations", "attributes": map[string]any{"storage-quota": quota}}}
		if out, status, err := testAccAPIRaw(http.MethodPatch, "/admin/organizations/"+org, doc, adminToken); err != nil || status != http.StatusOK {
			t.Fatalf("setting the quota to %v: HTTP %d, error %v: %v", quota, status, err, out)
		}
	}
	matchesAPI := func(s *terraform.State) error {
		got := s.RootModule().Resources[addr].Primary.Attributes
		out, status, err := testAccAPIRaw(http.MethodGet, "/organizations/"+org+"/storage", nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading the storage: HTTP %d, error %w", status, err)
		}
		want := out["data"].(map[string]any)["attributes"].(map[string]any)
		for _, k := range append([]string{"measured_at", "complete", "storage_quota_level", "over_quota"}, organizationStorageNumbers...) {
			raw, reported := want[strings.ReplaceAll(k, "_", "-")]
			if !reported {
				return fmt.Errorf("the API does not report %s", k)
			}
			var text string
			switch v := raw.(type) {
			case nil:
			case float64:
				text = strconv.FormatFloat(v, 'f', -1, 64)
			default:
				text = fmt.Sprint(v)
			}
			if got[k] != text {
				return fmt.Errorf("%s = %q, the API reports %q", k, got[k], text)
			}
		}
		return nil
	}
	withoutQuota := tfresource.TestCheckNoResourceAttr(addr, "storage_quota")
	level := "none"
	if deployment > 0 {
		withoutQuota = tfresource.TestCheckResourceAttr(addr, "storage_quota", strconv.FormatInt(deployment, 10))
		level = "deployment"
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: source,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					matchesAPI,
					withoutQuota,
					tfresource.TestCheckResourceAttr(addr, "storage_quota_level", level),
					tfresource.TestCheckResourceAttr("data.stackweaver_platform_settings.test", "deployment.storage_quota", strconv.FormatInt(deployment, 10)),
				),
			},
			{
				PreConfig: func() { setQuota(1099511627776) },
				Config:    source,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					matchesAPI,
					tfresource.TestCheckResourceAttr(addr, "storage_quota", "1099511627776"),
					tfresource.TestCheckResourceAttr(addr, "storage_quota_level", "organization"),
					tfresource.TestCheckResourceAttr(addr, "over_quota", "false"),
				),
			},
			{
				PreConfig: func() { setQuota(0) },
				Config:    source,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					matchesAPI,
					tfresource.TestCheckNoResourceAttr(addr, "storage_quota"),
					tfresource.TestCheckResourceAttr(addr, "storage_quota_level", "none"),
				),
			},
		},
	})
}

// testAccAdminOrganization creates an organization with the TFE_TOKEN credential and deletes it
// when the test ends.
func testAccAdminOrganization(t *testing.T, prefix string) string {
	t.Helper()
	org := testAccName(prefix)
	testAccAPI(t, http.MethodPost, "/organizations", map[string]any{
		"data": map[string]any{"type": "organizations", "attributes": map[string]any{"name": org, "email": levelAccEmail}},
	})
	token := os.Getenv("TFE_TOKEN")
	t.Cleanup(func() {
		if _, status, err := testAccAPIRaw(http.MethodDelete, "/organizations/"+org, nil, token); err != nil || status < 200 || status >= 300 {
			t.Errorf("deleting test organization %q: HTTP %d, error %v", org, status, err)
		}
	})
	return org
}

// testAccStorageQuotaDefault reads the deployment's default storage quota through the API.
func testAccStorageQuotaDefault(t *testing.T, token string) int64 {
	t.Helper()
	out, status, err := testAccAPIRaw(http.MethodGet, "/platform/settings", nil, token)
	if err != nil || status != http.StatusOK {
		t.Fatalf("reading the platform settings: HTTP %d, error %v", status, err)
	}
	deployment := out["data"].(map[string]any)["attributes"].(map[string]any)["deployment"].(map[string]any)
	quota, ok := deployment["storage-quota"].(float64)
	if !ok {
		t.Fatalf("the deployment settings report no storage-quota: %v", deployment)
	}
	return int64(quota)
}
