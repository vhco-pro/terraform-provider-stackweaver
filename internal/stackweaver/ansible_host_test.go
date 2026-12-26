// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"reflect"
	"testing"
)

const hostDoc = `{"data":{"id":"h1","type":"ansible-hosts","attributes":{"name":"web1","description":"d2","hostname":"10.0.0.9","port":22,"enabled":true}}}`

// TestHostUpdateSendsOnlyGivenAttributes pins D9 at the client: an update with only a description
// sends only description.
func TestHostUpdateSendsOnlyGivenAttributes(t *testing.T) {
	c, cs := newCaptureClient(t, hostDoc)
	if _, err := NewAnsibleHostsService(c).Update(context.Background(), "h1", AnsibleHostUpdateOptions{Description: strPtr("d2")}); err != nil {
		t.Fatal(err)
	}
	if got := cs.last(t); !reflect.DeepEqual(got, map[string]any{"description": "d2"}) {
		t.Errorf("attributes = %v, want only description", got)
	}
}

// TestAnsibleHostVariablesRequestBody pins AC-01 at the client for hosts.
func TestAnsibleHostVariablesRequestBody(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"h1","type":"ansible-hosts","attributes":{"name":"web1","variables":`+typedVarsJSON+`}}}`)
	svc := NewAnsibleHostsService(c)
	got, err := svc.Create(context.Background(), AnsibleHostCreateOptions{InventoryID: "inv", Name: "web1", Variables: typedVars})
	if err != nil {
		t.Fatal(err)
	}
	if sent := cs.last(t)["variables"]; !reflect.DeepEqual(sent, typedVars) {
		t.Errorf("create sent variables %#v, want %#v", sent, typedVars)
	}
	checkTypedVarsRead(t, got.Variables)
	if _, err := svc.Update(context.Background(), "h1", AnsibleHostUpdateOptions{Variables: typedVars}); err != nil {
		t.Fatal(err)
	}
	if sent := cs.last(t)["variables"]; !reflect.DeepEqual(sent, typedVars) {
		t.Errorf("update sent variables %#v, want %#v", sent, typedVars)
	}
}

// TestAnsibleHostPort pins the optional port on the wire: a create sends it only when set, 22 included,
// an update sets it, removes it with null or leaves it out, and a null port reads as none.
func TestAnsibleHostPort(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"h1","type":"ansible-hosts","attributes":{"name":"web1","port":null}}}`)
	svc := NewAnsibleHostsService(c)
	port, description := int64(22), "d2"

	got, err := svc.Create(t.Context(), AnsibleHostCreateOptions{InventoryID: "inv", Name: "web1"})
	if err != nil {
		t.Fatal(err)
	}
	wantUnsent(t, cs.last(t), "port")
	if got.Port != nil {
		t.Errorf("a null port reads as %d, want none", *got.Port)
	}
	if _, err := svc.Create(t.Context(), AnsibleHostCreateOptions{InventoryID: "inv", Name: "web1", Port: &port}); err != nil {
		t.Fatal(err)
	}
	if sent := cs.last(t)["port"]; sent != float64(22) {
		t.Errorf("a create with port 22 sent %v", sent)
	}

	for _, tc := range []struct {
		what    string
		options AnsibleHostUpdateOptions
		want    map[string]any
	}{
		{"port 22", AnsibleHostUpdateOptions{Port: &port}, map[string]any{"port": float64(22)}},
		{"no port", AnsibleHostUpdateOptions{ClearPort: true}, map[string]any{"port": nil}},
		{"another description", AnsibleHostUpdateOptions{Description: &description}, map[string]any{"description": "d2"}},
	} {
		if _, err := svc.Update(t.Context(), "h1", tc.options); err != nil {
			t.Fatal(err)
		}
		if sent := cs.last(t); !reflect.DeepEqual(sent, tc.want) {
			t.Errorf("an update to %s sent %v, want %v", tc.what, sent, tc.want)
		}
	}
}
