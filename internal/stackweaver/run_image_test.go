// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"testing"
)

const runImageDoc = `{"data":{"id":"ri1","type":"run-images","attributes":{
  "name":"ee","kind":"ansible","image":"ghcr.io/acme/ee:1","digest":"","registry-credential-id":null,"description":""},
  "relationships":{"organization":{"data":{"id":"org-uuid","type":"organizations"}}}}}`

func TestRunImageDocuments(t *testing.T) {
	c, cs := newDocCaptureClient(t, runImageDoc)
	svc := NewRunImagesService(c)
	ri, err := svc.Create(context.Background(), "acme", RunImageOptions{
		Name: sp("ee"), Kind: sp("ansible"), Image: sp("ghcr.io/acme/ee:1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["kind"] != "ansible" || attrs["image"] != "ghcr.io/acme/ee:1" {
		t.Errorf("create attributes = %v", attrs)
	}
	if ri.Digest != "" || ri.RegistryCredentialID != "" || ri.Kind != "ansible" {
		t.Errorf("decoded = %+v", ri)
	}
	if _, err := svc.Update(context.Background(), "ri1", RunImageOptions{Digest: sp("")}); err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["digest"] != "" || len(attrs) != 1 {
		t.Errorf("clearing update attributes = %v, want only digest \"\"", attrs)
	}
}
