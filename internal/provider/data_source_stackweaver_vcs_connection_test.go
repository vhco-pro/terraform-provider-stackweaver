// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

var platformVCSTestConnections = []*stackweaver.PlatformVCSConnection{
	{ID: "c-gh", Provider: "github", AccountName: "Acme", AccountType: "Organization", InstallationID: "4242"},
	{ID: "c-ado", Provider: "azure_devops", AccountName: "acme", AccountType: "organization"},
	{ID: "c-gh-1", Provider: "github", AccountName: "twin", AccountType: "User", InstallationID: "1"},
	{ID: "c-gh-2", Provider: "github", AccountName: "Twin", AccountType: "Organization", InstallationID: "2"},
}

func TestPlatformFindVCSConnection(t *testing.T) {
	for _, tc := range []struct {
		name, provider, account, installation, want, wantErr string
	}{
		{name: "account name in another case", provider: "github", account: "ACME", want: "c-gh"},
		{name: "same account name resolved by vcs_provider", provider: "azure_devops", account: "Acme", want: "c-ado"},
		{name: "installation id", installation: "4242", want: "c-gh"},
		{name: "no match", provider: "github", account: "nobody", wantErr: "no VCS connection"},
		{name: "no match on another provider", provider: "azure_devops", account: "twin", wantErr: "no VCS connection"},
		{name: "no installation match", installation: "9", wantErr: "no VCS connection"},
		{name: "ambiguous", provider: "github", account: "TWIN", wantErr: "c-gh-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := platformFindVCSConnection(platformVCSTestConnections, "acme", tc.provider, tc.account, tc.installation)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
				}
				if tc.name == "ambiguous" && !strings.Contains(err.Error(), "c-gh-2") {
					t.Fatalf("ambiguous error %q does not list both matches", err)
				}
				return
			}
			if err != nil || got.ID != tc.want {
				t.Fatalf("got %+v, %v, want %s", got, err, tc.want)
			}
		})
	}
}

func TestPlatformVCSConnectionDataSourceRead(t *testing.T) {
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 200, `{"data":[{"id":"c-gh","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"4242","token_expires_at":null,"created_at":"","updated_at":""}}],"meta":{"pagination":{"current-page":1,"page-size":1,"prev-page":null,"next-page":null,"total-pages":1,"total-count":1}}}`
	})
	st, diags := platformDataSourceRead(t, NewVCSConnectionDataSource(), c, map[string]tftypes.Value{
		"vcs_provider": tftypes.NewValue(tftypes.String, "github"),
		"account_name": tftypes.NewValue(tftypes.String, "acme"),
	})
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/organizations/acme/vcs-connections" {
		t.Fatalf("requests = %v, want the default organization's list", got)
	}
	for name, want := range map[string]string{"id": "c-gh", "organization": "acme", "vcs_provider": "github", "account_name": "acme", "account_type": "Organization", "installation_id": "4242"} {
		if v := platformStateValue[types.String](t, st, path.Root(name)); v.ValueString() != want {
			t.Errorf("%s = %s, want %s", name, v, want)
		}
	}
}

func TestPlatformVCSConnectionDataSourceSchema(t *testing.T) {
	s := platformDataSourceSchema(t, NewVCSConnectionDataSource())
	if _, ok := s.Attributes["provider"]; ok {
		t.Error("the schema has a provider attribute, which Terraform reserves")
	}
	for _, k := range []string{"id", "organization", "vcs_provider", "account_name", "account_type", "installation_id", "health_status", "organization_scoped", "project_ids"} {
		if _, ok := s.Attributes[k]; !ok {
			t.Errorf("the schema has no %q attribute", k)
		}
	}
	if description := s.Attributes["vcs_provider"].GetDescription(); !strings.Contains(description, "`git`") {
		t.Errorf("vcs_provider description omits git: %s", description)
	}
	if description := s.Attributes["project_ids"].GetDescription(); !strings.Contains(description, "can read") {
		t.Errorf("project_ids description omits caller visibility limit: %s", description)
	}
}

// TestPlatformVCSConnectionDataSourceArguments checks that a lookup names either vcs_provider with
// account_name or installation_id, and refuses anything else before any request.
func TestPlatformVCSConnectionDataSourceArguments(t *testing.T) {
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	for name, config := range map[string]map[string]tftypes.Value{
		"nothing":                    {},
		"account name alone":         {"account_name": str("acme")},
		"vcs_provider alone":         {"vcs_provider": str("github")},
		"both forms":                 {"vcs_provider": str("github"), "account_name": str("acme"), "installation_id": str("4242")},
		"installation with provider": {"vcs_provider": str("github"), "installation_id": str("4242")},
	} {
		t.Run(name, func(t *testing.T) {
			c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) { return 200, `{"data":[]}` })
			_, diags := platformDataSourceRead(t, NewVCSConnectionDataSource(), c, config)
			if !diags.HasError() {
				t.Fatal("read succeeded, want an argument error")
			}
			if got := api.seen(); len(got) != 0 {
				t.Errorf("requests = %v, want none", got)
			}
		})
	}
}

// TestAccStackweaverVCSConnectionDataSource_basic proves AC-05 on a slot: the connection named by
// STACKWEAVER_ACC_VCS_CONNECTION_ID is found by provider and upper-cased account name, and by
// installation id when it has one.
func TestAccStackweaverVCSConnectionDataSource_basic(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION", "STACKWEAVER_ACC_VCS_CONNECTION_ID")
	org, id := v[0], v[1]
	conn := testAccAPI(t, http.MethodGet, "/vcs-connections/"+id, nil)
	vcsProvider, _ := testAccAttribute(conn, "provider").(string)
	account, _ := testAccAttribute(conn, "account_name").(string)
	installation, _ := testAccAttribute(conn, "installation_id").(string)

	config := fmt.Sprintf(`
data "stackweaver_vcs_connection" "by_name" {
  organization = %q
  vcs_provider = %q
  account_name = %q
}
`, org, vcsProvider, strings.ToUpper(account))
	checks := []tfresource.TestCheckFunc{
		tfresource.TestCheckResourceAttr("data.stackweaver_vcs_connection.by_name", "id", id),
		// The lookup keeps the configured spelling; Terraform refuses a data source that changes it.
		tfresource.TestCheckResourceAttr("data.stackweaver_vcs_connection.by_name", "account_name", strings.ToUpper(account)),
	}
	if installation != "" {
		config += fmt.Sprintf(`
data "stackweaver_vcs_connection" "by_installation" {
  organization    = %q
  installation_id = %q
}
`, org, installation)
		checks = append(checks, tfresource.TestCheckResourceAttr("data.stackweaver_vcs_connection.by_installation", "id", id))
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{Config: config, Check: tfresource.ComposeAggregateTestCheckFunc(checks...)},
		},
	})
}

// TestPlatformVCSConnectionStateKeepsConfiguredName pins that a lookup by account name in another
// letter case keeps the configured spelling: Terraform refuses a data source that changes a value
// the configuration set.
func TestPlatformVCSConnectionStateKeepsConfiguredName(t *testing.T) {
	cfg := modelStackweaverVCSConnection{
		VCSProvider: types.StringValue("github"), AccountName: types.StringValue("acme-corp"),
		InstallationID: types.StringNull(),
	}
	got := platformVCSConnectionState(cfg, "org", &stackweaver.PlatformVCSConnection{
		ID: "vc1", Provider: "github", AccountName: "Acme-Corp", AccountType: "organization", InstallationID: "42",
	})
	if got.AccountName.ValueString() != "acme-corp" {
		t.Errorf("account_name = %v, want the configured acme-corp", got.AccountName)
	}
	if got.InstallationID.ValueString() != "42" || got.ID.ValueString() != "vc1" {
		t.Errorf("computed values = %+v", got)
	}
	byID := platformVCSConnectionState(modelStackweaverVCSConnection{
		VCSProvider: types.StringNull(), AccountName: types.StringNull(), InstallationID: types.StringValue("42"),
	}, "org", &stackweaver.PlatformVCSConnection{ID: "vc1", Provider: "github", AccountName: "Acme-Corp", InstallationID: "42"})
	if byID.AccountName.ValueString() != "Acme-Corp" {
		t.Errorf("lookup by installation id: account_name = %v, want the API's Acme-Corp", byID.AccountName)
	}
}
