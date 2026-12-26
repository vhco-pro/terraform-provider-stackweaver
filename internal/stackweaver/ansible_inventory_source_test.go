// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"testing"
)

const inventorySourceWithRunSettings = `{"data":{"id":"src1","type":"inventory-sources","attributes":{
  "name":"aws","source-type":"aws","sync-timeout":600,
  "run-image-id":"` + testRunImageID + `","identity-binding-id":"` + testBindingID + `"}}}`

func TestInventorySourceSendsRunSettings(t *testing.T) {
	c, cs := newCaptureClient(t, inventorySourceWithRunSettings)
	svc := NewAnsibleInventorySourcesService(c)
	got, err := svc.Create(context.Background(), AnsibleInventorySourceCreateOptions{
		InventoryID: "inv", Name: "aws", Type: "aws",
		SyncTimeout: intPtr(600), RunImageID: testRunImageID, IdentityBindingID: testBindingID,
	})
	if err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if attrs["sync-timeout"] != float64(600) || attrs["run-image-id"] != testRunImageID || attrs["identity-binding-id"] != testBindingID {
		t.Errorf("create attributes = %v", attrs)
	}
	if got.SyncTimeout != 600 || got.RunImageID != testRunImageID || got.IdentityBindingID != testBindingID {
		t.Errorf("decoded = %d, %q, %q", got.SyncTimeout, got.RunImageID, got.IdentityBindingID)
	}

	if _, err := svc.Update(context.Background(), "src1", AnsibleInventorySourceUpdateOptions{
		SyncTimeout: intPtr(0), RunImageID: strPtr(""), IdentityBindingID: strPtr(""),
	}); err != nil {
		t.Fatal(err)
	}
	attrs = cs.last(t)
	if attrs["sync-timeout"] != float64(0) || attrs["run-image-id"] != "" || attrs["identity-binding-id"] != "" {
		t.Errorf("clearing update attributes = %v, want sync-timeout 0 and both ids \"\"", attrs)
	}
}

// TestInventorySourceSendsNoSyncSchedule pins AC-07: Stackweaver refuses a non-empty sync-schedule and
// never used one, so no create or update document carries the attribute.
func TestInventorySourceSendsNoSyncSchedule(t *testing.T) {
	c, cs := newCaptureClient(t, inventorySourceWithRunSettings)
	svc := NewAnsibleInventorySourcesService(c)
	if _, err := svc.Create(context.Background(), AnsibleInventorySourceCreateOptions{InventoryID: "inv", Name: "aws", Type: "aws"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cs.last(t)["sync-schedule"]; ok {
		t.Error("create sent sync-schedule, want none")
	}
	if _, err := svc.Update(context.Background(), "src1", AnsibleInventorySourceUpdateOptions{Name: strPtr("aws")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cs.last(t)["sync-schedule"]; ok {
		t.Error("update sent sync-schedule, want none")
	}
}

// TestInventorySourceSendsEnabledVariable pins the two attributes of a source's enabled state: a
// create sends what is set, an update clears with an explicit empty string and leaves out what it
// does not change, and both are read back.
func TestInventorySourceSendsEnabledVariable(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"src1","type":"inventory-sources","attributes":{
  "name":"aws","source-type":"aws","enabled-var":"state.name","enabled-value":"running"}}}`)
	svc := NewAnsibleInventorySourcesService(c)
	got, err := svc.Create(context.Background(), AnsibleInventorySourceCreateOptions{
		InventoryID: "inv", Name: "aws", Type: "aws", EnabledVar: "state.name", EnabledValue: "running",
	})
	if err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["enabled-var"] != "state.name" || attrs["enabled-value"] != "running" {
		t.Errorf("create attributes = %v", attrs)
	}
	if got.EnabledVar != "state.name" || got.EnabledValue != "running" {
		t.Errorf("decoded = %q, %q", got.EnabledVar, got.EnabledValue)
	}

	if _, err := svc.Update(context.Background(), "src1", AnsibleInventorySourceUpdateOptions{EnabledValue: strPtr("")}); err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if v, sent := attrs["enabled-value"]; !sent || v != "" {
		t.Errorf("clearing update sent enabled-value %v (sent %v), want an empty string", v, sent)
	}
	if v, sent := attrs["enabled-var"]; sent {
		t.Errorf("clearing the value sent enabled-var %v, want it left out", v)
	}
}
