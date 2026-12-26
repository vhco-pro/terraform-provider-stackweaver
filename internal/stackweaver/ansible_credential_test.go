// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The subscription ID of an Azure credential is sent on create only when set, sent on every update
// (an empty value clears it), and read back from the answer.
func TestAnsibleCredentialAzureSubscriptionID(t *testing.T) {
	const subscription = "33333333-3333-3333-3333-333333333333"
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding the request: %v", err)
		}
		sent = body.Data.Attributes
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"id": "cred-1", "type": "ansible-credentials", "attributes": sent,
		}})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL, Token: "token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAnsibleCredentialsService(client)

	created, err := svc.Create(context.Background(), AnsibleCredentialCreateOptions{Organization: "acme", Name: "az", Type: "azure", AzureSubscriptionID: subscription})
	if err != nil {
		t.Fatal(err)
	}
	if sent["azure-subscription-id"] != subscription || created.AzureSubscriptionID != subscription {
		t.Errorf("create sent %v and read %q, want %q", sent["azure-subscription-id"], created.AzureSubscriptionID, subscription)
	}
	if _, err := svc.Create(context.Background(), AnsibleCredentialCreateOptions{Organization: "acme", Name: "az", Type: "azure"}); err != nil {
		t.Fatal(err)
	}
	if v, ok := sent["azure-subscription-id"]; ok {
		t.Errorf("create without a subscription sent %v, want the attribute left out", v)
	}
	if _, err := svc.Update(context.Background(), "cred-1", AnsibleCredentialUpdateOptions{Name: "az"}); err != nil {
		t.Fatal(err)
	}
	if v, ok := sent["azure-subscription-id"]; !ok || v != "" {
		t.Errorf("update without a subscription sent %v (present %v), want an empty value that clears it", v, ok)
	}
}

// A credential without a port, a become user and a become method is created and read without them, and an
// update clears one with an empty value or null's zero, and leaves out what it does not name.
func TestAnsibleCredentialConnectionSettings(t *testing.T) {
	var sent map[string]any
	answer := map[string]any{"ssh-port": nil, "ssh-become-user": "", "become-method": "", "has-ssh-passphrase": true}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding the request: %v", err)
		}
		sent = body.Data.Attributes
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "cred-1", "type": "ansible-credentials", "attributes": answer}})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL, Token: "token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAnsibleCredentialsService(client)
	settings := []string{"ssh-port", "ssh-become-user", "become-method", "ssh-private-key", "ssh-passphrase", "become-password"}

	created, err := svc.Create(context.Background(), AnsibleCredentialCreateOptions{Organization: "acme", Name: "c", Type: "ssh"})
	if err != nil {
		t.Fatal(err)
	}
	if created.SSHPort != 0 || created.SSHBecomeUser != "" || created.BecomeMethod != "" || !created.HasSSHPassphrase {
		t.Errorf("read %+v, want no setting and a passphrase", created)
	}
	for _, attribute := range settings {
		if v, ok := sent[attribute]; ok {
			t.Errorf("a create without %s sent %v", attribute, v)
		}
	}
	if _, err := svc.Update(context.Background(), "cred-1", AnsibleCredentialUpdateOptions{Name: "c"}); err != nil {
		t.Fatal(err)
	}
	for _, attribute := range settings {
		if v, ok := sent[attribute]; ok {
			t.Errorf("an update that does not name %s sent %v", attribute, v)
		}
	}
	none, zero := "", int64(0)
	if _, err := svc.Update(context.Background(), "cred-1", AnsibleCredentialUpdateOptions{Name: "c", SSHPort: &zero, SSHBecomeUser: &none, BecomeMethod: &none, SSHPassphrase: &none, BecomePassword: &none}); err != nil {
		t.Fatal(err)
	}
	if sent["ssh-port"] != float64(0) || sent["ssh-become-user"] != "" || sent["become-method"] != "" || sent["ssh-passphrase"] != "" || sent["become-password"] != "" {
		t.Errorf("clearing sent %v", sent)
	}
}

// A vault ID is sent when a credential is created with one, read back, and never part of an update, which
// the API refuses to change it with.
func TestAnsibleCredentialVaultID(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding the request: %v", err)
		}
		sent = body.Data.Attributes
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = w.Write([]byte(`{"data":{"id":"cred-1","type":"ansible-credentials","attributes":{"credential-type":"vault","vault-id":"prod"}}}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL, Token: "token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAnsibleCredentialsService(client)

	created, err := svc.Create(context.Background(), AnsibleCredentialCreateOptions{Organization: "acme", Name: "c", Type: "vault", VaultID: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	if sent["vault-id"] != "prod" || created.VaultID != "prod" {
		t.Errorf("sent %v and read %q, want prod for both", sent["vault-id"], created.VaultID)
	}
	if _, err := svc.Create(context.Background(), AnsibleCredentialCreateOptions{Organization: "acme", Name: "c", Type: "vault"}); err != nil {
		t.Fatal(err)
	}
	if v, ok := sent["vault-id"]; ok {
		t.Errorf("a create without a vault ID sent %v", v)
	}
	if _, err := svc.Update(context.Background(), "cred-1", AnsibleCredentialUpdateOptions{Name: "c"}); err != nil {
		t.Fatal(err)
	}
	if v, ok := sent["vault-id"]; ok {
		t.Errorf("an update sent the vault ID %v", v)
	}
}

// The values of a custom credential go with the type and the version they were checked with, and a write
// without any names neither.
func TestAnsibleCredentialCustomInputs(t *testing.T) {
	cs := &captureServer{response: `{"data":{"id":"c1","type":"ansible-credentials","attributes":{"name":"n","credential-type":"custom","inputs":{"url":"u","verify":true}},
  "relationships":{"credential-type":{"data":{"type":"ansible-credential-types","id":"ct1"}}}}}`}
	server := httptest.NewServer(cs)
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL, Token: "token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAnsibleCredentialsService(client)
	created, err := svc.Create(t.Context(), AnsibleCredentialCreateOptions{
		Organization: "acme", Name: "n", Type: "custom", CredentialTypeID: "ct1", Inputs: map[string]any{"token": "x"}, InputsVersion: "v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["inputs-version"] != "v1" || attrs["inputs"].(map[string]any)["token"] != "x" || cs.relationships["credential-type"] == nil {
		t.Errorf("the create sends %v with %v", attrs, cs.relationships)
	}
	if created.CredentialTypeID != "ct1" || created.Inputs["verify"] != true {
		t.Errorf("read %+v", created)
	}
	if _, err := svc.Update(t.Context(), "c1", AnsibleCredentialUpdateOptions{Name: "n", InputsVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if _, named := attrs["inputs"]; named || attrs["inputs-version"] != nil {
		t.Errorf("an update without values sends %v", attrs)
	}
}
