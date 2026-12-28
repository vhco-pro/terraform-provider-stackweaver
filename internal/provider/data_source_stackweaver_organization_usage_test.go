// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"testing"

	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func organizationUsageDocument(id, attributes string) string {
	return `{"data":{"id":"` + id + `","type":"usage-summaries","attributes":{` + attributes + `}}}`
}

func TestOrganizationUsageDataSourceRegistered(t *testing.T) {
	dataSources := frameworkDataSourceTypeNames(t)
	if !dataSources["stackweaver_organization_usage"] {
		t.Error("stackweaver_organization_usage is not registered")
	}
	if dataSources["tfe_organization_usage"] {
		t.Error("tfe_organization_usage must not be registered for a native data source")
	}
}

func TestOrganizationUsageDataSourceSchema(t *testing.T) {
	s := platformDataSourceSchema(t, NewOrganizationUsageDataSource())

	if a := s.Attributes["organization"]; a == nil || !a.IsRequired() {
		t.Error("organization must be Required")
	}
	if a := s.Attributes["month"]; a == nil || !a.IsOptional() || !a.IsComputed() {
		t.Error("month must be Optional and Computed")
	}
	for _, k := range []string{"id", "organization_name", "member_count"} {
		if a := s.Attributes[k]; a == nil || !a.IsComputed() {
			t.Errorf("%s must be Computed", k)
		}
	}
	for _, block := range []string{"hosted", "own"} {
		nested, ok := s.Attributes[block].(dsschema.SingleNestedAttribute)
		if !ok || !nested.IsComputed() {
			t.Fatalf("%s must be a Computed SingleNestedAttribute", block)
		}
		for _, k := range []string{"runs", "jobs", "syncs", "seconds", "minutes"} {
			a, ok := nested.Attributes[k]
			if !ok || !a.IsComputed() {
				t.Errorf("%s.%s must be Computed", block, k)
			}
		}
		if desc := strings.ToLower(nested.Attributes["seconds"].GetDescription()); !strings.Contains(desc, "seconds") {
			t.Errorf("%s.seconds description does not state units: %q", block, desc)
		}
		if desc := strings.ToLower(nested.Attributes["minutes"].GetDescription()); !strings.Contains(desc, "minutes") {
			t.Errorf("%s.minutes description does not state units: %q", block, desc)
		}
	}
}

func TestOrganizationUsageDataSourceRead(t *testing.T) {
	const orgUUID = "11111111-2222-3333-4444-555555555555"

	t.Run("current month omitted", func(t *testing.T) {
		c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, organizationUsageDocument(orgUUID,
				`"month":"2026-12","organization-name":"acme","member-count":4,`+
					`"hosted":{"runs":1,"jobs":2,"syncs":3,"seconds":170.5,"minutes":3},`+
					`"own":{"runs":1,"jobs":0,"syncs":1,"seconds":150,"minutes":3}`)
		})
		st, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
		})
		if diags.HasError() {
			t.Fatalf("read: %v", diags)
		}
		if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/organizations/acme/usage" {
			t.Fatalf("requests = %v, want GET /api/v2/organizations/acme/usage", got)
		}
		if v := platformStateValue[types.String](t, st, path.Root("id")); v.ValueString() != orgUUID {
			t.Errorf("id = %s, want %s", v, orgUUID)
		}
		if v := platformStateValue[types.String](t, st, path.Root("organization")); v.ValueString() != "acme" {
			t.Errorf("organization = %s, want acme", v)
		}
		if v := platformStateValue[types.String](t, st, path.Root("organization_name")); v.ValueString() != "acme" {
			t.Errorf("organization_name = %s, want acme", v)
		}
		if v := platformStateValue[types.String](t, st, path.Root("month")); v.ValueString() != "2026-12" {
			t.Errorf("month = %s, want 2026-12", v)
		}
		if v := platformStateValue[types.Int64](t, st, path.Root("member_count")); v.ValueInt64() != 4 {
			t.Errorf("member_count = %s, want 4", v)
		}

		hosted := path.Root("hosted")
		if v := platformStateValue[types.Int64](t, st, hosted.AtName("runs")); v.ValueInt64() != 1 {
			t.Errorf("hosted.runs = %s", v)
		}
		if v := platformStateValue[types.Int64](t, st, hosted.AtName("jobs")); v.ValueInt64() != 2 {
			t.Errorf("hosted.jobs = %s", v)
		}
		if v := platformStateValue[types.Int64](t, st, hosted.AtName("syncs")); v.ValueInt64() != 3 {
			t.Errorf("hosted.syncs = %s", v)
		}
		if v := platformStateValue[types.Number](t, st, hosted.AtName("seconds")); v.IsNull() || v.ValueBigFloat().Text('f', -1) != "170.5" {
			t.Errorf("hosted.seconds = %s, want 170.5", v)
		}
		if v := platformStateValue[types.Int64](t, st, hosted.AtName("minutes")); v.ValueInt64() != 3 {
			t.Errorf("hosted.minutes = %s", v)
		}

		own := path.Root("own")
		if v := platformStateValue[types.Int64](t, st, own.AtName("runs")); v.ValueInt64() != 1 {
			t.Errorf("own.runs = %s", v)
		}
		if v := platformStateValue[types.Int64](t, st, own.AtName("jobs")); v.ValueInt64() != 0 {
			t.Errorf("own.jobs = %s", v)
		}
		if v := platformStateValue[types.Int64](t, st, own.AtName("syncs")); v.ValueInt64() != 1 {
			t.Errorf("own.syncs = %s", v)
		}
		if v := platformStateValue[types.Number](t, st, own.AtName("seconds")); v.IsNull() || v.ValueBigFloat().Text('f', -1) != "150" {
			t.Errorf("own.seconds = %s, want 150", v)
		}
		if v := platformStateValue[types.Int64](t, st, own.AtName("minutes")); v.ValueInt64() != 3 {
			t.Errorf("own.minutes = %s", v)
		}
	})

	t.Run("explicit month with no usage returns zeros", func(t *testing.T) {
		c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, organizationUsageDocument(orgUUID,
				`"month":"2026-01","organization-name":"acme","member-count":2,`+
					`"hosted":{"runs":0,"jobs":0,"syncs":0,"seconds":0,"minutes":0},`+
					`"own":{"runs":0,"jobs":0,"syncs":0,"seconds":0,"minutes":0}`)
		})
		st, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"month":        tftypes.NewValue(tftypes.String, "2026-01"),
		})
		if diags.HasError() {
			t.Fatalf("read empty month: %v", diags)
		}
		if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/organizations/acme/usage?month=2026-01" {
			t.Fatalf("requests = %v", got)
		}
		if v := platformStateValue[types.String](t, st, path.Root("month")); v.ValueString() != "2026-01" {
			t.Errorf("month = %s, want 2026-01", v)
		}
		for _, capName := range []string{"hosted", "own"} {
			capPath := path.Root(capName)
			for _, field := range []string{"runs", "jobs", "syncs", "minutes"} {
				if v := platformStateValue[types.Int64](t, st, capPath.AtName(field)); v.IsNull() || v.ValueInt64() != 0 {
					t.Errorf("%s.%s = %s, want 0", capName, field, v)
				}
			}
			if v := platformStateValue[types.Number](t, st, capPath.AtName("seconds")); v.IsNull() || v.ValueBigFloat().Cmp(big.NewFloat(0)) != 0 {
				t.Errorf("%s.seconds = %s, want 0", capName, v)
			}
		}
	})

	t.Run("null capacity blocks read as null", func(t *testing.T) {
		c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, organizationUsageDocument(orgUUID,
				`"month":"2026-02","organization-name":"acme","member-count":0,"hosted":null,"own":null`)
		})
		st, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"month":        tftypes.NewValue(tftypes.String, "2026-02"),
		})
		if diags.HasError() {
			t.Fatalf("read null capacities: %v", diags)
		}
		if v := platformStateValue[types.Object](t, st, path.Root("hosted")); !v.IsNull() {
			t.Errorf("hosted = %s, want null", v)
		}
		if v := platformStateValue[types.Object](t, st, path.Root("own")); !v.IsNull() {
			t.Errorf("own = %s, want null", v)
		}
	})

	t.Run("missing or null counters stay null instead of zero", func(t *testing.T) {
		c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, organizationUsageDocument(orgUUID,
				`"month":"2026-03","organization-name":"acme","member-count":null,`+
					`"hosted":{"runs":2,"jobs":null,"seconds":null},`+
					`"own":{}`)
		})
		st, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"month":        tftypes.NewValue(tftypes.String, "2026-03"),
		})
		if diags.HasError() {
			t.Fatalf("read partial counters: %v", diags)
		}
		if v := platformStateValue[types.Int64](t, st, path.Root("member_count")); !v.IsNull() {
			t.Errorf("member_count = %s, want null", v)
		}
		hosted := path.Root("hosted")
		if v := platformStateValue[types.Int64](t, st, hosted.AtName("runs")); v.IsNull() || v.ValueInt64() != 2 {
			t.Errorf("hosted.runs = %s, want 2", v)
		}
		for _, field := range []string{"jobs", "syncs", "minutes"} {
			if v := platformStateValue[types.Int64](t, st, hosted.AtName(field)); !v.IsNull() {
				t.Errorf("hosted.%s = %s, want null", field, v)
			}
		}
		if v := platformStateValue[types.Number](t, st, hosted.AtName("seconds")); !v.IsNull() {
			t.Errorf("hosted.seconds = %s, want null", v)
		}
		own := path.Root("own")
		if v := platformStateValue[types.Object](t, st, own); v.IsNull() {
			t.Fatalf("own = null, want object with null counters")
		}
		for _, field := range []string{"runs", "jobs", "syncs", "minutes"} {
			if v := platformStateValue[types.Int64](t, st, own.AtName(field)); !v.IsNull() {
				t.Errorf("own.%s = %s, want null", field, v)
			}
		}
		if v := platformStateValue[types.Number](t, st, own.AtName("seconds")); !v.IsNull() {
			t.Errorf("own.seconds = %s, want null", v)
		}
	})

	t.Run("large integer own seconds preserved without rounding", func(t *testing.T) {
		const largeOwnSeconds = int64(9007199254740993)
		c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, organizationUsageDocument(orgUUID,
				`"month":"2026-04","organization-name":"acme","member-count":1,`+
					`"hosted":{"runs":0,"jobs":0,"syncs":0,"seconds":0.25,"minutes":1},`+
					`"own":{"runs":1,"jobs":0,"syncs":0,"seconds":9007199254740993,"minutes":150119987579017}`)
		})
		st, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"month":        tftypes.NewValue(tftypes.String, "2026-04"),
		})
		if diags.HasError() {
			t.Fatalf("read large seconds: %v", diags)
		}
		v := platformStateValue[types.Number](t, st, path.Root("own").AtName("seconds"))
		if v.IsNull() {
			t.Fatal("own.seconds = null, want 9007199254740993")
		}
		got, acc := v.ValueBigFloat().Int64()
		if acc != big.Exact || got != largeOwnSeconds {
			t.Errorf("own.seconds = %s (acc=%v), want exact %d", v, acc, largeOwnSeconds)
		}
	})

	t.Run("missing summary attributes return error", func(t *testing.T) {
		c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, `{"data":{"id":"` + orgUUID + `","type":"usage-summaries"}}`
		})
		_, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
		})
		if !diags.HasError() {
			t.Fatal("missing attributes succeeded, want error")
		}
	})

	t.Run("response month mismatch returns error", func(t *testing.T) {
		c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, organizationUsageDocument(orgUUID,
				`"month":"2026-02","organization-name":"acme","member-count":4,`+
					`"hosted":{"runs":7,"jobs":0,"syncs":0,"seconds":420,"minutes":7},`+
					`"own":{"runs":0,"jobs":0,"syncs":0,"seconds":0,"minutes":0}`)
		})
		_, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"month":        tftypes.NewValue(tftypes.String, "2026-01"),
		})
		if !diags.HasError() {
			t.Fatal("mismatched response month succeeded, want error")
		}
		if got := errorDetails(diags); !strings.Contains(got, "2026-02") || !strings.Contains(got, "2026-01") {
			t.Errorf("error %q should name both returned and requested months", got)
		}
	})

	t.Run("empty month string refused without request", func(t *testing.T) {
		c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
			return 200, organizationUsageDocument(orgUUID, `"month":"2026-12"`)
		})
		_, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"month":        tftypes.NewValue(tftypes.String, ""),
		})
		if !diags.HasError() {
			t.Fatal("empty month succeeded, want error")
		}
		if got := api.seen(); len(got) != 0 {
			t.Errorf("requests = %v, want none", got)
		}
	})
}

func TestOrganizationUsageDataSourceRefusals(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		month      string
		wantSubstr string
	}{
		{
			name:       "403 forbidden",
			status:     http.StatusForbidden,
			body:       `{"errors":[{"status":"403","title":"Forbidden","detail":"You are not a member of this organization."}]}`,
			wantSubstr: "You are not a member of this organization.",
		},
		{
			name:       "404 not found",
			status:     http.StatusNotFound,
			body:       `{"errors":[{"status":"404","title":"Not Found","detail":"Organization not found."}]}`,
			wantSubstr: "Organization not found.",
		},
		{
			name:       "404 older api without route",
			status:     http.StatusNotFound,
			body:       `404 page not found`,
			wantSubstr: "404",
		},
		{
			name:       "409 conflict",
			status:     http.StatusConflict,
			body:       `{"errors":[{"status":"409","title":"Conflict","detail":"Organization is being deleted."}]}`,
			wantSubstr: "Organization is being deleted.",
		},
		{
			name:       "422 invalid month",
			status:     http.StatusUnprocessableEntity,
			body:       `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"month must be in YYYY-MM format"}]}`,
			month:      "2026-13",
			wantSubstr: "month must be in YYYY-MM format",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return tc.status, tc.body
			})
			cfg := map[string]tftypes.Value{
				"organization": tftypes.NewValue(tftypes.String, "acme"),
			}
			if tc.month != "" {
				cfg["month"] = tftypes.NewValue(tftypes.String, tc.month)
			}
			_, diags := platformDataSourceRead(t, NewOrganizationUsageDataSource(), c, cfg)
			if !diags.HasError() {
				t.Fatalf("status %d returned no error", tc.status)
			}
			if got := errorDetails(diags); !strings.Contains(got, tc.wantSubstr) {
				t.Errorf("status %d error %q does not contain %q", tc.status, got, tc.wantSubstr)
			}
		})
	}
}

// --- acceptance tests ---

// TestAccStackweaverOrganizationUsageDataSource_basic reads the current month, a past month with
// no records, and verifies that an invalid month returns the API's refusal.
func TestAccStackweaverOrganizationUsageDataSource_basic(t *testing.T) {
	org := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0]
	current := testAccAPI(t, http.MethodGet, "/organizations/"+org+"/usage", nil)
	wantMonth, _ := testAccAttribute(current, "month").(string)
	wantOrgName, _ := testAccAttribute(current, "organization-name").(string)
	if wantMonth == "" {
		t.Fatal("the API reports no month")
	}
	const currentAddr = "data.stackweaver_organization_usage.current"
	const emptyAddr = "data.stackweaver_organization_usage.empty"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
data "stackweaver_organization_usage" "current" {
  organization = %q
}

data "stackweaver_organization_usage" "empty" {
  organization = %q
  month        = "2020-01"
}
`, org, org),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrSet(currentAddr, "id"),
					tfresource.TestCheckResourceAttr(currentAddr, "organization", org),
					tfresource.TestCheckResourceAttr(currentAddr, "organization_name", wantOrgName),
					tfresource.TestCheckResourceAttr(currentAddr, "month", wantMonth),
					tfresource.TestCheckResourceAttrSet(currentAddr, "member_count"),
					tfresource.TestCheckResourceAttrSet(currentAddr, "hosted.runs"),
					tfresource.TestCheckResourceAttrSet(currentAddr, "hosted.minutes"),
					tfresource.TestCheckResourceAttrSet(currentAddr, "own.runs"),
					tfresource.TestCheckResourceAttrSet(currentAddr, "own.minutes"),
					tfresource.TestCheckResourceAttr(emptyAddr, "month", "2020-01"),
					tfresource.TestCheckResourceAttr(emptyAddr, "hosted.runs", "0"),
					tfresource.TestCheckResourceAttr(emptyAddr, "hosted.jobs", "0"),
					tfresource.TestCheckResourceAttr(emptyAddr, "hosted.syncs", "0"),
					tfresource.TestCheckResourceAttr(emptyAddr, "hosted.minutes", "0"),
					tfresource.TestCheckResourceAttr(emptyAddr, "own.runs", "0"),
					tfresource.TestCheckResourceAttr(emptyAddr, "own.jobs", "0"),
					tfresource.TestCheckResourceAttr(emptyAddr, "own.syncs", "0"),
					tfresource.TestCheckResourceAttr(emptyAddr, "own.minutes", "0"),
				),
			},
			{
				Config: fmt.Sprintf(`
data "stackweaver_organization_usage" "invalid" {
  organization = %q
  month        = "2026-13"
}
`, org),
				ExpectError: regexp.MustCompile(`422`),
			},
		},
	})
}
