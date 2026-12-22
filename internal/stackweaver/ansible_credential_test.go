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

// The subscription ID of an Azure credential is sent on create only when set, always on update, so
// removing it from configuration clears it, and read back from the answer.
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
