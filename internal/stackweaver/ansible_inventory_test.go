// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"testing"
)

const vcsInventoryWithBinding = `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{
  "name":"vcs","inventory-type":"vcs","identity-binding-id":"` + testBindingID + `"}}}`

const vcsInventoryWithoutBinding = `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{
  "name":"vcs","inventory-type":"vcs","identity-binding-id":null}}}`

func TestInventoryCreateSendsIdentityBinding(t *testing.T) {
	c, cs := newCaptureClient(t, vcsInventoryWithBinding)
	svc := NewAnsibleInventoriesService(c)
	got, err := svc.Create(context.Background(), AnsibleInventoryCreateOptions{
		Organization: "org", Name: "vcs", Type: "vcs", IdentityBindingID: testBindingID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["identity-binding-id"] != testBindingID {
		t.Errorf("create attributes = %v, want the binding", attrs)
	}
	if got.IdentityBindingID != testBindingID {
		t.Errorf("decoded binding = %q", got.IdentityBindingID)
	}
}

func TestInventoryCreateOmitsUnsetIdentityBinding(t *testing.T) {
	c, cs := newCaptureClient(t, vcsInventoryWithoutBinding)
	svc := NewAnsibleInventoriesService(c)
	got, err := svc.Create(context.Background(), AnsibleInventoryCreateOptions{Organization: "org", Name: "static"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cs.last(t)["identity-binding-id"]; ok {
		t.Error("a create without a binding sent identity-binding-id")
	}
	if got.IdentityBindingID != "" {
		t.Errorf("null binding decoded as %q", got.IdentityBindingID)
	}
}

func TestInventoryUpdateSetsClearsAndOmitsIdentityBinding(t *testing.T) {
	c, cs := newCaptureClient(t, vcsInventoryWithoutBinding)
	svc := NewAnsibleInventoriesService(c)

	if _, err := svc.Update(context.Background(), "inv1", AnsibleInventoryUpdateOptions{IdentityBindingID: strPtr(testBindingID)}); err != nil {
		t.Fatal(err)
	}
	if v := cs.last(t)["identity-binding-id"]; v != testBindingID {
		t.Errorf("set: identity-binding-id = %v", v)
	}

	if _, err := svc.Update(context.Background(), "inv1", AnsibleInventoryUpdateOptions{ClearIdentityBinding: true}); err != nil {
		t.Fatal(err)
	}
	if v, ok := cs.last(t)["identity-binding-id"]; !ok || v != nil {
		t.Errorf("clear: identity-binding-id = %v (present %v), want JSON null", v, ok)
	}

	if _, err := svc.Update(context.Background(), "inv1", AnsibleInventoryUpdateOptions{Name: strPtr("vcs")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cs.last(t)["identity-binding-id"]; ok {
		t.Error("an update without a binding change sent identity-binding-id")
	}
}
