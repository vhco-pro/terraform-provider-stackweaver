// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func TestPullSecretResourceSchema(t *testing.T) {
	s := resourceSchema(t, NewPullSecretResource())
	checkMarkers(t, s, map[string]marker{
		"id":                     markComputed,
		"agent_pool_id":          markRequired,
		"name":                   markRequired,
		"secret_name":            markRequired,
		"registry":               markRequired,
		"registry_credential_id": markOptional,
		"reference":              markOptionalComputed,
		"declared_externally":    markComputed,
		"external_manager":       markComputed,
		"object_present":         markComputed,
	})
	if !stringRequiresReplace(t, s, "agent_pool_id") {
		t.Error("changing agent_pool_id must plan a replacement")
	}
	for _, name := range []string{"name", "secret_name", "registry", "registry_credential_id"} {
		if stringRequiresReplace(t, s, name) {
			t.Errorf("changing %s must not plan a replacement", name)
		}
	}
	if d := validateString(t, s, "registry_credential_id", types.StringValue("")); !d.HasError() {
		t.Error("an empty registry_credential_id was accepted")
	}
	if d := validateString(t, s, "registry_credential_id", types.StringValue("cred-1")); d.HasError() {
		t.Errorf("registry_credential_id refused: %v", d)
	}
}

const pullSecretResponse = `{"data":{"id":"ps-1","type":"pull-secrets","attributes":{
"name":"ghcr","secret-name":"sw-ghcr","registry":"ghcr.io","registry-credential-id":null,"reference":false,
"declared-externally":false,"external-manager":"","object-present":null},
"relationships":{"agent-pool":{"data":{"id":"apool-1","type":"agent-pools"}}}}}`

func pullSecretModel(credential string) modelStackweaverPullSecret {
	m := modelStackweaverPullSecret{
		ID:                   types.StringValue("ps-1"),
		AgentPoolID:          types.StringValue("apool-1"),
		Name:                 types.StringValue("ghcr"),
		SecretName:           types.StringValue("sw-ghcr"),
		Registry:             types.StringValue("ghcr.io"),
		RegistryCredentialID: types.StringNull(),
		Reference:            types.BoolValue(false),
	}
	if credential != "" {
		m.RegistryCredentialID = types.StringValue(credential)
	}
	return m
}

func TestPullSecretDocuments(t *testing.T) {
	c, cs := newRunnerCaptureClient(t, pullSecretResponse)
	svc := stackweaver.NewPullSecretsService(c)

	if _, err := svc.Create(context.Background(), "apool-1", pullSecretCreateOptions(pullSecretModel("cred-1"))); err != nil {
		t.Fatal(err)
	}
	want := "map[name:ghcr reference:false registry:ghcr.io registry-credential-id:cred-1 secret-name:sw-ghcr]"
	if got := fmt.Sprint(cs.lastAttrs(t)); got != want {
		t.Fatalf("create attributes = %s, want %s", got, want)
	}

	// Removing the credential sends "", and nothing else changed.
	if _, err := svc.Update(context.Background(), "ps-1", pullSecretUpdateOptions(pullSecretModel(""), pullSecretModel("cred-1"))); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cs.lastAttrs(t)); got != "map[registry-credential-id:]" {
		t.Fatalf("removal attributes = %s, want map[registry-credential-id:]", got)
	}

	// A registry change sends only the registry.
	plan := pullSecretModel("cred-1")
	plan.Registry = types.StringValue("registry.example:5000")
	if _, err := svc.Update(context.Background(), "ps-1", pullSecretUpdateOptions(plan, pullSecretModel("cred-1"))); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cs.lastAttrs(t)); got != "map[registry:registry.example:5000]" {
		t.Fatalf("registry attributes = %s, want map[registry:registry.example:5000]", got)
	}
}

func TestPullSecretReadMapping(t *testing.T) {
	var m modelStackweaverPullSecret
	m.applyServer(&stackweaver.PullSecret{ID: "ps-1", AgentPoolID: "apool-1", Name: "ghcr", SecretName: "sw-ghcr", Registry: "ghcr.io", Reference: true})
	if !m.RegistryCredentialID.IsNull() || !m.ExternalManager.IsNull() || !m.ObjectPresent.IsNull() {
		t.Fatalf("unset values must read as null: %+v", m)
	}
	if m.AgentPoolID.ValueString() != "apool-1" || !m.Reference.ValueBool() {
		t.Fatalf("read mapping lost fields: %+v", m)
	}
	present := false
	m.applyServer(&stackweaver.PullSecret{ID: "ps-1", RegistryCredentialID: "cred-1", ExternalManager: "flux", ObjectPresent: &present})
	if m.RegistryCredentialID.ValueString() != "cred-1" || m.ExternalManager.ValueString() != "flux" || m.ObjectPresent.IsNull() || m.ObjectPresent.ValueBool() {
		t.Fatalf("read mapping lost fields: %+v", m)
	}
}

func TestAccStackweaverPullSecret_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	pool := testAccAgentPoolFixture(t)
	credential := testAccRegistryCredentialFixture(t)
	const name = "stackweaver_pull_secret.test"
	config := func(registry, extra string) string {
		return fmt.Sprintf(`
resource "stackweaver_pull_secret" "test" {
  agent_pool_id          = %q
  name                   = "tf-acc-pull"
  secret_name            = "sw-acc-pull"
  registry               = %q
  registry_credential_id = %q
}
%s
`, pool, registry, credential, extra)
	}
	reference := fmt.Sprintf(`
resource "stackweaver_pull_secret" "reference" {
  agent_pool_id = %q
  name          = "tf-acc-pull-reference"
  secret_name   = "sw-acc-pull-reference"
  registry      = "ghcr.io"
  reference     = true
}
`, pool)

	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		CheckDestroy:             ids.gone("/pull-secrets/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config("ghcr.io", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name),
					tfresource.TestCheckResourceAttr(name, "agent_pool_id", pool),
					tfresource.TestCheckResourceAttr(name, "registry", "ghcr.io"),
					tfresource.TestCheckResourceAttr(name, "registry_credential_id", credential),
					tfresource.TestCheckResourceAttr(name, "reference", "false"),
				),
			},
			{
				Config: config("registry.example:5000", ""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name), tfresource.TestCheckResourceAttr(name, "registry", "registry.example:5000")),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: config("registry.example:5000", reference),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name), ids.record("stackweaver_pull_secret.reference"),
					tfresource.TestCheckResourceAttr("stackweaver_pull_secret.reference", "reference", "true"),
					tfresource.TestCheckNoResourceAttr("stackweaver_pull_secret.reference", "registry_credential_id"),
				),
			},
		},
	})
}
