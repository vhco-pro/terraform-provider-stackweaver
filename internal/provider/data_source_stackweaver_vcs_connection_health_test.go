// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// vcsConnectionHealthDocument is a health document as the API sends it, with the given attributes.
func vcsConnectionHealthDocument(attributes string) string {
	return `{"data":{"id":"c-gh","type":"vcs-connection-health","attributes":{` + attributes + `}}}`
}

func TestVCSConnectionHealthDataSourceRead(t *testing.T) {
	str, num, boolean := types.StringValue, types.Int64Value, types.BoolValue
	for name, tc := range map[string]struct {
		attributes string
		strings    map[string]types.String
		numbers    map[string]types.Int64
		polling    types.Bool
	}{
		"a connection the provider refused": {
			attributes: `"status":"failing","rate-limit":5000,"rate-remaining":0,"rate-reset-at":"2026-12-22T08:00:00Z","rate-observed-at":"2026-12-22T07:00:00Z","last-success-at":"2026-12-22T06:59:00Z","last-error-class":"auth","last-error-status":401,"last-error-at":"2026-12-22T07:00:00Z","last-webhook-at":"2026-12-21T07:00:00Z","last-poll-at":"2026-12-22T07:00:01Z","polling-enabled":true,"poll-target-count":3`,
			strings: map[string]types.String{
				"status": str("failing"), "rate_reset_at": str("2026-12-22T08:00:00Z"), "rate_observed_at": str("2026-12-22T07:00:00Z"),
				"last_success_at": str("2026-12-22T06:59:00Z"), "last_error_class": str("auth"), "last_error_at": str("2026-12-22T07:00:00Z"),
				"last_webhook_at": str("2026-12-21T07:00:00Z"), "last_poll_at": str("2026-12-22T07:00:01Z"),
			},
			numbers: map[string]types.Int64{"rate_limit": num(5000), "rate_remaining": num(0), "last_error_status": num(401), "poll_target_count": num(3)},
			polling: boolean(true),
		},
		"a connection never called": {
			attributes: `"status":"unknown","rate-limit":null,"rate-remaining":null,"rate-reset-at":null,"rate-observed-at":null,"last-success-at":null,"last-error-class":null,"last-error-status":null,"last-error-at":null,"last-webhook-at":null,"last-poll-at":null,"polling-enabled":false,"poll-target-count":0`,
			strings: map[string]types.String{
				"status": str("unknown"), "rate_reset_at": types.StringNull(), "rate_observed_at": types.StringNull(),
				"last_success_at": types.StringNull(), "last_error_class": types.StringNull(), "last_error_at": types.StringNull(),
				"last_webhook_at": types.StringNull(), "last_poll_at": types.StringNull(),
			},
			numbers: map[string]types.Int64{"rate_limit": types.Int64Null(), "rate_remaining": types.Int64Null(), "last_error_status": types.Int64Null(), "poll_target_count": num(0)},
			polling: boolean(false),
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return 200, vcsConnectionHealthDocument(tc.attributes)
			})
			st, diags := platformDataSourceRead(t, NewVCSConnectionHealthDataSource(), c, map[string]tftypes.Value{
				"vcs_connection_id": tftypes.NewValue(tftypes.String, "c-gh"),
			})
			if diags.HasError() {
				t.Fatalf("read: %v", diags)
			}
			if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/vcs-connections/c-gh/health" {
				t.Fatalf("requests = %v, want the connection's health", got)
			}
			tc.strings["vcs_connection_id"], tc.strings["id"] = str("c-gh"), str("c-gh")
			for attribute, want := range tc.strings {
				if got := platformStateValue[types.String](t, st, path.Root(attribute)); !got.Equal(want) {
					t.Errorf("%s = %s, want %s", attribute, got, want)
				}
			}
			for attribute, want := range tc.numbers {
				if got := platformStateValue[types.Int64](t, st, path.Root(attribute)); !got.Equal(want) {
					t.Errorf("%s = %s, want %s", attribute, got, want)
				}
			}
			if got := platformStateValue[types.Bool](t, st, path.Root("polling_enabled")); !got.Equal(tc.polling) {
				t.Errorf("polling_enabled = %s, want %s", got, tc.polling)
			}
		})
	}
}

func TestVCSConnectionHealthDataSourceNotFound(t *testing.T) {
	c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 404, `{"errors":[{"status":"404","title":"Not Found","detail":"VCS connection not found"}]}`
	})
	_, diags := platformDataSourceRead(t, NewVCSConnectionHealthDataSource(), c, map[string]tftypes.Value{
		"vcs_connection_id": tftypes.NewValue(tftypes.String, "c-gone"),
	})
	if !diags.HasError() {
		t.Fatal("reading the health of a missing connection succeeded")
	}
}

// TestVCSConnectionDataSourceHealthStatus covers an API that reports the status and one from before
// it did, for which the attribute is null.
func TestVCSConnectionDataSourceHealthStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		attribute string
		want      types.String
	}{
		"reported":     {attribute: `,"health-status":"unknown"`, want: types.StringValue("unknown")},
		"not reported": {want: types.StringNull()},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return 200, `{"data":[{"id":"c-gh","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"4242"` + tc.attribute + `}}]}`
			})
			st, diags := platformDataSourceRead(t, NewVCSConnectionDataSource(), c, map[string]tftypes.Value{
				"installation_id": tftypes.NewValue(tftypes.String, "4242"),
			})
			if diags.HasError() {
				t.Fatalf("read: %v", diags)
			}
			if got := platformStateValue[types.String](t, st, path.Root("health_status")); !got.Equal(tc.want) {
				t.Errorf("health_status = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestAccStackweaverVCSConnectionHealthDataSource_basic reads the health of the connection named by
// STACKWEAVER_ACC_VCS_CONNECTION_ID and compares both data sources with the API.
func TestAccStackweaverVCSConnectionHealthDataSource_basic(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION", "STACKWEAVER_ACC_VCS_CONNECTION_ID")
	org, id := v[0], v[1]
	conn := testAccAPI(t, http.MethodGet, "/vcs-connections/"+id, nil)
	health := testAccAPI(t, http.MethodGet, "/vcs-connections/"+id+"/health", nil)
	status, _ := testAccAttribute(health, "status").(string)
	if status == "" {
		t.Fatal("the API reports no health status")
	}
	vcsProvider, _ := testAccAttribute(conn, "provider").(string)
	account, _ := testAccAttribute(conn, "account_name").(string)
	const name = "data.stackweaver_vcs_connection_health.test"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf(`
data "stackweaver_vcs_connection" "test" {
  organization = %q
  vcs_provider = %q
  account_name = %q
}

data "stackweaver_vcs_connection_health" "test" {
  vcs_connection_id = data.stackweaver_vcs_connection.test.id
}
`, org, vcsProvider, account),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("data.stackweaver_vcs_connection.test", "health_status", status),
				tfresource.TestCheckResourceAttr(name, "vcs_connection_id", id),
				tfresource.TestCheckResourceAttr(name, "status", status),
				tfresource.TestCheckResourceAttr(name, "polling_enabled", fmt.Sprint(testAccAttribute(health, "polling-enabled"))),
				tfresource.TestCheckResourceAttr(name, "poll_target_count", fmt.Sprint(testAccAttribute(health, "poll-target-count"))),
			),
		}},
	})
}
