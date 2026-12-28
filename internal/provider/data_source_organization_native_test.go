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
	"testing"
	"time"

	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func orgDataSourceRead(t *testing.T, meta ConfiguredClient, config map[string]any) (*sdkterraform.InstanceState, diag.Diagnostics) {
	t.Helper()
	r := dataSourceTFEOrganization()
	raw := ctyConfigOf(t, r.CoreConfigSchema().ImpliedType(), config)
	d, err := r.Diff(context.Background(), &sdkterraform.InstanceState{RawConfig: raw}, sdkterraform.NewResourceConfigRaw(config), meta)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if d == nil {
		d = &sdkterraform.InstanceDiff{}
	}
	d.RawConfig = raw
	return r.ReadDataApply(context.Background(), d, meta)
}

type orgDataSourceAPI struct {
	name             string
	externalID       string
	email            string
	native           map[string]any
	nativeReadStatus int
	nativeReadDetail string
}

func startOrgDataSourceAPI(t *testing.T, api *orgDataSourceAPI) ConfiguredClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/ping" {
			w.Header().Set("TFP-API-Version", "2.5")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		goTFE := r.Header.Get("User-Agent") == "go-tfe"
		if !goTFE && api.nativeReadStatus != 0 {
			w.WriteHeader(api.nativeReadStatus)
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{
				"status": fmt.Sprint(api.nativeReadStatus),
				"title":  http.StatusText(api.nativeReadStatus),
				"detail": api.nativeReadDetail,
			}}})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v2/organizations/"+api.name {
			attrs := map[string]any{
				"name":        api.name,
				"external-id": api.externalID,
				"email":       api.email,
			}
			for k, v := range api.native {
				attrs[k] = v
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"id":         api.name,
					"type":       "organizations",
					"attributes": attrs,
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"status": "404", "title": "Not Found"}}})
	}))
	t.Cleanup(srv.Close)

	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	swClient, err := stackweaver.NewClient(stackweaver.Config{
		BaseURL:    srv.URL,
		Token:      "test-token",
		HTTPClient: srv.Client(),
		Sleep:      func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Stackweaver: swClient}
}

func TestOrganizationDataSourceRegistryStorageLimitSchema(t *testing.T) {
	r := dataSourceTFEOrganization()
	a, ok := r.Schema["registry_storage_limit"]
	if !ok {
		t.Fatal("attribute registry_storage_limit is missing from organization data source")
	}
	if !a.Computed || a.Optional || a.Required {
		t.Error("registry_storage_limit must be Computed only")
	}
	for _, name := range []string{"registry_storage_limit", "deletion_retention_days"} {
		if attr := r.Schema[name]; attr == nil || attr.Description == "" {
			t.Errorf("%s must have a schema description", name)
		}
	}
	if r.ReadContext == nil {
		t.Error("organization data source must use ReadContext")
	}
}

func TestOrganizationDataSourceReadsRegistryStorageLimit(t *testing.T) {
	api := &orgDataSourceAPI{
		name:       "acme",
		externalID: "org-uuid-1",
		email:      "admin@example.com",
		native:     map[string]any{"registry-storage-limit": int64(10737418240)},
	}
	meta := startOrgDataSourceAPI(t, api)

	state, diags := orgDataSourceRead(t, meta, map[string]any{"name": "acme"})
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v, want none", diags)
	}
	if state.Attributes["id"] != "org-uuid-1" || state.Attributes["name"] != "acme" {
		t.Errorf("upstream attrs = %v", state.Attributes)
	}
	if state.Attributes["registry_storage_limit"] != "10737418240" {
		t.Errorf("registry_storage_limit = %q, want 10737418240", state.Attributes["registry_storage_limit"])
	}

	// Explicit 0 reads as 0.
	api.native["registry-storage-limit"] = int64(0)
	state, diags = orgDataSourceRead(t, meta, map[string]any{"name": "acme"})
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v, want none", diags)
	}
	if state.Attributes["registry_storage_limit"] != "0" {
		t.Errorf("registry_storage_limit = %q, want 0", state.Attributes["registry_storage_limit"])
	}

	// Older API without the attribute leaves registry_storage_limit unset.
	delete(api.native, "registry-storage-limit")
	state, diags = orgDataSourceRead(t, meta, map[string]any{"name": "acme"})
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v, want none", diags)
	}
	if v, ok := state.Attributes["registry_storage_limit"]; ok {
		t.Errorf("registry_storage_limit = %q on older API, want null", v)
	}
}

func TestOrganizationDataSourceNativeReadFailureWarns(t *testing.T) {
	api := &orgDataSourceAPI{
		name:             "acme",
		externalID:       "org-uuid-1",
		email:            "admin@example.com",
		nativeReadStatus: http.StatusServiceUnavailable,
		nativeReadDetail: "the API is restarting",
	}
	meta := startOrgDataSourceAPI(t, api)

	state, diags := orgDataSourceRead(t, meta, map[string]any{"name": "acme"})
	if diags.HasError() {
		t.Fatalf("failed native read errored the lookup: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	if msg := diags[0].Summary + " " + diags[0].Detail; !strings.Contains(msg, "the API is restarting") {
		t.Errorf("warning %q lost the API detail", msg)
	}
	if state.Attributes["id"] != "org-uuid-1" || state.Attributes["email"] != "admin@example.com" {
		t.Errorf("upstream attributes were not kept: %v", state.Attributes)
	}
	if v, ok := state.Attributes["registry_storage_limit"]; ok {
		t.Errorf("registry_storage_limit = %q, want null", v)
	}
	if v, ok := state.Attributes["deletion_retention_days"]; ok {
		t.Errorf("deletion_retention_days = %q, want null", v)
	}
}

func TestOrganizationDataSourceDeletionRetentionDays(t *testing.T) {
	r := dataSourceTFEOrganization()
	a, ok := r.Schema["deletion_retention_days"]
	if !ok {
		t.Fatal("attribute deletion_retention_days is missing from organization data source")
	}
	if !a.Computed || a.Optional || a.Required {
		t.Error("deletion_retention_days must be Computed only")
	}

	api := &orgDataSourceAPI{
		name:       "acme",
		externalID: "org-uuid-1",
		email:      "admin@example.com",
		native:     map[string]any{"deletion-retention-days": int64(30)},
	}
	meta := startOrgDataSourceAPI(t, api)

	state, diags := orgDataSourceRead(t, meta, map[string]any{"name": "acme"})
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v, want none", diags)
	}
	if state.Attributes["deletion_retention_days"] != "30" {
		t.Errorf("deletion_retention_days = %q, want 30", state.Attributes["deletion_retention_days"])
	}

	// Older API without deletion-retention-days leaves the attribute unset.
	delete(api.native, "deletion-retention-days")
	state, diags = orgDataSourceRead(t, meta, map[string]any{"name": "acme"})
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %v, want none", diags)
	}
	if v, ok := state.Attributes["deletion_retention_days"]; ok {
		t.Errorf("deletion_retention_days = %q on older API, want null", v)
	}
}

// --- acceptance tests ---

func TestAccStackweaverOrganizationDataSource_registryStorageLimit(t *testing.T) {
	levelAccPreCheck(t)
	org := levelAccOrganization(t)
	const addr = "data.stackweaver_organization.test"

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: orgAccConfig(org, "registry_storage_limit = 1048576") + `
data "stackweaver_organization" "test" {
  name       = stackweaver_organization.test.name
  depends_on = [stackweaver_organization.test]
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "name", org),
					tfresource.TestCheckResourceAttr(addr, "registry_storage_limit", "1048576"),
				),
			},
		},
	})
}

func TestAccStackweaverOrganizationDataSource_deletionRetentionDays(t *testing.T) {
	levelAccPreCheck(t)
	org := levelAccOrganization(t)
	const addr = "data.stackweaver_organization.test"

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: orgAccConfig(org, "deletion_retention_days = 14") + `
data "stackweaver_organization" "test" {
  name       = stackweaver_organization.test.name
  depends_on = [stackweaver_organization.test]
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "name", org),
					tfresource.TestCheckResourceAttr(addr, "deletion_retention_days", "14"),
				),
			},
		},
	})
}
