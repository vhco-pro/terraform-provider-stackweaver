// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"reflect"
	"testing"
)

const groupDoc = `{"data":{"id":"g1","type":"ansible-groups","attributes":{"name":"web","description":"d2"}}}`

// TestGroupUpdateSendsOnlyGivenAttributes pins D9 at the client for groups.
func TestGroupUpdateSendsOnlyGivenAttributes(t *testing.T) {
	c, cs := newCaptureClient(t, groupDoc)
	if _, err := NewAnsibleGroupsService(c).Update(context.Background(), "g1", AnsibleGroupUpdateOptions{Description: strPtr("d2")}); err != nil {
		t.Fatal(err)
	}
	if got := cs.last(t); !reflect.DeepEqual(got, map[string]any{"description": "d2"}) {
		t.Errorf("attributes = %v, want only description", got)
	}
}

// TestAnsibleGroupVariablesRequestBody pins AC-01 at the client for groups.
func TestAnsibleGroupVariablesRequestBody(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"g1","type":"ansible-groups","attributes":{"name":"web","variables":`+typedVarsJSON+`}}}`)
	svc := NewAnsibleGroupsService(c)
	got, err := svc.Create(context.Background(), AnsibleGroupCreateOptions{InventoryID: "inv", Name: "web", Variables: typedVars})
	if err != nil {
		t.Fatal(err)
	}
	if sent := cs.last(t)["variables"]; !reflect.DeepEqual(sent, typedVars) {
		t.Errorf("create sent variables %#v, want %#v", sent, typedVars)
	}
	checkTypedVarsRead(t, got.Variables)
	if _, err := svc.Update(context.Background(), "g1", AnsibleGroupUpdateOptions{Variables: typedVars}); err != nil {
		t.Fatal(err)
	}
	if sent := cs.last(t)["variables"]; !reflect.DeepEqual(sent, typedVars) {
		t.Errorf("update sent variables %#v, want %#v", sent, typedVars)
	}
}
