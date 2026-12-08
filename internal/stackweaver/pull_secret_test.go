// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"testing"
)

const pullSecretDoc = `{"data":{"id":"ps1","type":"pull-secrets","attributes":{
  "name":"ghcr","secret-name":"ghcr-pull","registry":"ghcr.io","registry-credential-id":null,"reference":true,
  "declared-externally":true,"external-manager":"argocd","object-present":true},
  "relationships":{"agent-pool":{"data":{"id":"pool1","type":"agent-pools"}}}}}`

func TestPullSecretDocuments(t *testing.T) {
	c, cs := newDocCaptureClient(t, pullSecretDoc)
	svc := NewPullSecretsService(c)
	ps, err := svc.Create(context.Background(), "pool1", PullSecretOptions{
		Name: sp("ghcr"), SecretName: sp("ghcr-pull"), Registry: sp("ghcr.io"), Reference: boolPtrT(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["reference"] != true || attrs["registry"] != "ghcr.io" {
		t.Errorf("create attributes = %v", attrs)
	}
	if ps.RegistryCredentialID != "" || !ps.DeclaredExternally || ps.ExternalManager != "argocd" || ps.ObjectPresent == nil || !*ps.ObjectPresent {
		t.Errorf("decoded = %+v", ps)
	}
	if _, err := svc.Update(context.Background(), "ps1", PullSecretOptions{RegistryCredentialID: sp("")}); err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["registry-credential-id"] != "" || len(attrs) != 1 {
		t.Errorf("clearing update attributes = %v, want only registry-credential-id \"\"", attrs)
	}
}

func boolPtrT(b bool) *bool { return &b }
