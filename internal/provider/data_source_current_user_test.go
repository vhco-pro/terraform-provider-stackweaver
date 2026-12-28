// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func TestAccCurrentUserDataSource_basic(t *testing.T) {
	resourceAddress := "data.tfe_current_user.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		Steps: []resource.TestStep{
			{
				Config: testAccCurrentUserDataSourceConfig_basic(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(resourceAddress, "id"),
					resource.TestCheckResourceAttrSet(resourceAddress, "username"),
					resource.TestCheckResourceAttrSet(resourceAddress, "email"),
					resource.TestCheckResourceAttrSet(resourceAddress, "is_service_account"),
				),
			},
		},
	})
}

func testAccCurrentUserDataSourceConfig_basic() string {
	return `data "tfe_current_user" "test" {}`
}

// platformCurrentUserTestAPI answers the go-tfe ping and GET /api/v2/account/details with account,
// and counts the account details requests.
func platformCurrentUserTestAPI(t *testing.T, account string) (ConfiguredClient, *int) {
	t.Helper()
	reads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.api+json")
		w.Header().Set("TFP-API-Version", "2.6")
		switch r.URL.Path {
		case "/api/v2/ping":
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/account/details":
			reads++
			_, _ = io.WriteString(w, account)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	native, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Stackweaver: native, Organization: "acme"}, &reads
}

// platformCurrentUserTestAccount is an account details document.
func platformCurrentUserTestAccount(siteAdmin, declared, canCreate string) string {
	return fmt.Sprintf(`{"data":{"id":"user-1","type":"users","attributes":{"username":"ops","email":"ops@example.com","is-service-account":false,"is-site-admin":%s,"platform-admin-declared":%s,"permissions":{"can-create-organizations":%s}}}}`,
		siteAdmin, declared, canCreate)
}

func platformCurrentUserTestRead(t *testing.T, config ConfiguredClient) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	ds := NewCurrentUserDataSource()
	cfg, ok := ds.(datasource.DataSourceWithConfigure)
	if !ok {
		t.Fatal("the current user data source has no Configure")
	}
	cfg.Configure(context.Background(), datasource.ConfigureRequest{ProviderData: config}, &datasource.ConfigureResponse{})
	s := platformDataSourceSchema(t, ds)
	typ := s.Type().TerraformType(context.Background())
	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(typ, nil)}}
	ds.Read(context.Background(), datasource.ReadRequest{Config: tfsdk.Config{Schema: s, Raw: tftypes.NewValue(typ, nil)}}, resp)
	return resp.State, resp.Diagnostics
}

func TestPlatformCurrentUserRole(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		siteAdmin, declared, canCreate string
		wantSiteAdmin                  types.Bool
		wantDeclared, wantCanCreate    bool
	}{
		{name: "granted administrator", siteAdmin: "true", declared: "false", canCreate: "true", wantSiteAdmin: types.BoolValue(true), wantCanCreate: true},
		{name: "declared administrator", siteAdmin: "true", declared: "true", canCreate: "true", wantSiteAdmin: types.BoolValue(true), wantDeclared: true, wantCanCreate: true},
		{name: "ordinary user", siteAdmin: "false", declared: "false", canCreate: "false", wantSiteAdmin: types.BoolValue(false)},
		{name: "site admin null on the wire", siteAdmin: "null", declared: "false", canCreate: "true", wantSiteAdmin: types.BoolNull(), wantCanCreate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, reads := platformCurrentUserTestAPI(t, platformCurrentUserTestAccount(tc.siteAdmin, tc.declared, tc.canCreate))
			st, diags := platformCurrentUserTestRead(t, config)
			if diags.HasError() {
				t.Fatalf("read: %v", diags)
			}
			if got := platformStateValue[types.Bool](t, st, path.Root("is_site_admin")); !got.Equal(tc.wantSiteAdmin) {
				t.Errorf("is_site_admin = %s, want %s", got, tc.wantSiteAdmin)
			}
			if got := platformStateValue[types.Bool](t, st, path.Root("platform_admin_declared")); got.IsNull() || got.ValueBool() != tc.wantDeclared {
				t.Errorf("platform_admin_declared = %s, want %t", got, tc.wantDeclared)
			}
			if got := platformStateValue[types.Bool](t, st, path.Root("can_create_organizations")); got.IsNull() || got.ValueBool() != tc.wantCanCreate {
				t.Errorf("can_create_organizations = %s, want %t", got, tc.wantCanCreate)
			}
			if got := platformStateValue[types.String](t, st, path.Root("email")); got.ValueString() != "ops@example.com" {
				t.Errorf("email = %s", got)
			}
			// go-tfe reads is_site_admin and can_create_organizations; the native seam reads only
			// platform_admin_declared, so the account is read twice and no more.
			if *reads != 2 {
				t.Errorf("account details read %d times, want 2 (go-tfe and the native seam)", *reads)
			}
		})
	}
}

// TestAccStackweaverCurrentUser_platformRole proves AC-03: the platform administrator token reads
// is_site_admin = true, platform_admin_declared = false and can_create_organizations = true; the
// ordinary token reads is_site_admin = false, platform_admin_declared = false and
// can_create_organizations as the slot's organization creation setting gives it, read through the
// API in the same step.
func TestAccStackweaverCurrentUser_platformRole(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ADMIN_TOKEN", "STACKWEAVER_ACC_ORDINARY_TOKEN")
	admin, ordinary := v[0], v[1]

	// One test case per token: the in-process provider factories share one provider server, so two
	// aliases with different tokens in one configuration would both talk with the last configured token.
	t.Run("admin", func(t *testing.T) {
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Steps: []resource.TestStep{
				{
					Config: testAccCurrentUserTokenConfig(admin),
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr("data.stackweaver_current_user.me", "is_site_admin", "true"),
						resource.TestCheckResourceAttr("data.stackweaver_current_user.me", "platform_admin_declared", "false"),
						resource.TestCheckResourceAttr("data.stackweaver_current_user.me", "can_create_organizations", "true"),
					),
				},
			},
		})
	})
	t.Run("ordinary", func(t *testing.T) {
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Steps: []resource.TestStep{
				{
					Config: testAccCurrentUserTokenConfig(ordinary),
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr("data.stackweaver_current_user.me", "is_site_admin", "false"),
						resource.TestCheckResourceAttr("data.stackweaver_current_user.me", "platform_admin_declared", "false"),
						func(s *terraform.State) error {
							account, status, err := testAccAPIRaw(http.MethodGet, "/account/details", nil, ordinary)
							if err != nil {
								return fmt.Errorf("reading the ordinary token's account: %w", err)
							}
							if status != http.StatusOK {
								return fmt.Errorf("reading the ordinary token's account: status %d: %v", status, account)
							}
							permissions, _ := testAccAttribute(account, "permissions").(map[string]any)
							canCreate, _ := permissions["can-create-organizations"].(bool)
							return resource.TestCheckResourceAttr("data.stackweaver_current_user.me", "can_create_organizations", strconv.FormatBool(canCreate))(s)
						},
					),
				},
			},
		})
	})
}

func testAccCurrentUserTokenConfig(token string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  token = %q
}

data "stackweaver_current_user" "me" {}
`, token)
}
