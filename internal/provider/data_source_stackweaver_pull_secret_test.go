// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func pullSecretJSON(id, name string) map[string]any {
	return map[string]any{
		"id":   id,
		"type": "pull-secrets",
		"attributes": map[string]any{
			"name": name, "secret-name": "sw-" + name, "registry": "ghcr.io", "registry-credential-id": "cred-1",
			"reference": false, "declared-externally": false, "external-manager": "", "object-present": nil,
		},
		"relationships": map[string]any{"agent-pool": map[string]any{"data": map[string]any{"id": "apool-1", "type": "agent-pools"}}},
	}
}

func TestPullSecretDataSourceConfig(t *testing.T) {
	d := NewPullSecretDataSource().(datasource.DataSourceWithConfigValidators)
	for _, tc := range []struct {
		name   string
		values map[string]tftypes.Value
		refuse bool
	}{
		{"id", map[string]tftypes.Value{"id": tfString("ps-1")}, false},
		{"name with agent_pool_id", map[string]tftypes.Value{"name": tfString("ghcr"), "agent_pool_id": tfString("apool-1")}, false},
		{"name without agent_pool_id", map[string]tftypes.Value{"name": tfString("ghcr")}, true},
		{"id and name", map[string]tftypes.Value{"id": tfString("ps-1"), "name": tfString("ghcr"), "agent_pool_id": tfString("apool-1")}, true},
		{"neither", map[string]tftypes.Value{}, true},
	} {
		if got := configErrors(t, d, tc.values); got != tc.refuse {
			t.Errorf("%s: refused = %v, want %v", tc.name, got, tc.refuse)
		}
	}
}

func TestPullSecretLookup(t *testing.T) {
	// The id lookup reads the pull Secret; the name lookup lists the pool's pull Secrets.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/pull-secrets/ps-2", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = fmt.Fprint(w, `{"data":{"id":"ps-2","type":"pull-secrets","attributes":{"name":"quay","secret-name":"sw-quay","registry":"quay.io","registry-credential-id":null,"reference":true},"relationships":{"agent-pool":{"data":{"id":"apool-1","type":"agent-pools"}}}}}`)
	})
	ps := &pagedServer{prefix: "/agent-pools/apool-1/pull-secrets", pages: [][]map[string]any{{pullSecretJSON("ps-1", "ghcr"), pullSecretJSON("ps-3", "other")}}}
	mux.Handle("/api/v2/agent-pools/apool-1/pull-secrets", ps)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := stackweaver.NewPullSecretsService(c)

	p, err := findPullSecret(context.Background(), svc, "ps-2", "", "")
	if err != nil || p.Name != "quay" || p.AgentPoolID != "apool-1" {
		t.Fatalf("id lookup = %+v, %v", p, err)
	}
	p, err = findPullSecret(context.Background(), svc, "", "ghcr", "apool-1")
	if err != nil || p.ID != "ps-1" {
		t.Fatalf("name lookup = %+v, %v", p, err)
	}
	_, err = findPullSecret(context.Background(), svc, "", "missing", "apool-1")
	if err == nil || !strings.Contains(err.Error(), "missing") || !strings.Contains(err.Error(), "apool-1") {
		t.Fatalf("no match = %v", err)
	}
	_, err = findPullSecret(context.Background(), svc, "ps-9", "", "")
	if err == nil {
		t.Fatal("a missing id did not fail")
	}
}

func TestPullSecretDataSourceMapping(t *testing.T) {
	var m modelStackweaverPullSecretDataSource
	m.applyServer(&stackweaver.PullSecret{ID: "ps-1", AgentPoolID: "apool-1", Name: "ghcr", SecretName: "sw", Registry: "ghcr.io"})
	if !m.RegistryCredentialID.IsNull() || !m.ExternalManager.IsNull() || !m.ObjectPresent.IsNull() {
		t.Fatalf("unset values must read as null: %+v", m)
	}
	if m.ID.ValueString() != "ps-1" || m.AgentPoolID.ValueString() != "apool-1" || m.Name.ValueString() != "ghcr" {
		t.Fatalf("mapping lost fields: %+v", m)
	}
}

func TestAccStackweaverPullSecretDataSource_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	pool := testAccAgentPoolFixture(t)
	credential := testAccRegistryCredentialFixture(t)
	config := fmt.Sprintf(`
resource "stackweaver_pull_secret" "test" {
  agent_pool_id          = %q
  name                   = "tf-acc-pull-ds"
  secret_name            = "sw-acc-pull-ds"
  registry               = "ghcr.io"
  registry_credential_id = %q
}

data "stackweaver_pull_secret" "by_id" {
  id = stackweaver_pull_secret.test.id
}

data "stackweaver_pull_secret" "by_name" {
  name          = stackweaver_pull_secret.test.name
  agent_pool_id = stackweaver_pull_secret.test.agent_pool_id
}
`, pool, credential)
	const res = "stackweaver_pull_secret.test"
	var checks []tfresource.TestCheckFunc
	for _, ds := range []string{"data.stackweaver_pull_secret.by_id", "data.stackweaver_pull_secret.by_name"} {
		for _, a := range []string{"id", "agent_pool_id", "name", "secret_name", "registry", "registry_credential_id",
			"reference", "declared_externally", "external_manager", "object_present"} {
			checks = append(checks, tfresource.TestCheckResourceAttrPair(ds, a, res, a))
		}
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{{
			Config: config,
			Check:  tfresource.ComposeAggregateTestCheckFunc(checks...),
		}},
	})
}
