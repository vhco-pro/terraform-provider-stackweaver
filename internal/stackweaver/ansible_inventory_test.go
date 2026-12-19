// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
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

// typedVars is the Test Plan's fixture as a request map. The capture server decodes a request body with
// plain encoding/json, so a correctly typed request decodes back to this same map.
var typedVars = map[string]any{
	"retries": float64(3), "ratio": 0.1, "delta": -0.0025, "enabled": true, "nothing": nil,
	"list": []any{"a", float64(1)}, "obj": map[string]any{"a": map[string]any{"b": 1.5}},
}

// typedVarsJSON is the same fixture as a response's variables member.
const typedVarsJSON = `{"retries":3,"ratio":0.1,"delta":-0.0025,"enabled":true,"nothing":null,"list":["a",1],"obj":{"a":{"b":1.5}}}`

// checkTypedVarsRead asserts that a decoded response kept each JSON type, numbers as json.Number.
func checkTypedVarsRead(t *testing.T, got map[string]any) {
	t.Helper()
	want := map[string]any{
		"retries": json.Number("3"), "ratio": json.Number("0.1"), "delta": json.Number("-0.0025"), "enabled": true, "nothing": nil,
		"list": []any{"a", json.Number("1")}, "obj": map[string]any{"a": map[string]any{"b": json.Number("1.5")}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decoded variables = %#v, want %#v", got, want)
	}
}

// TestAnsibleInventoryVariablesRequestBody pins AC-01 at the client: create and update send the
// variables with their JSON types, and a read keeps them.
func TestAnsibleInventoryVariablesRequestBody(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i","variables":`+typedVarsJSON+`}}}`)
	svc := NewAnsibleInventoriesService(c)
	got, err := svc.Create(context.Background(), AnsibleInventoryCreateOptions{Organization: "org", Name: "i", Variables: typedVars})
	if err != nil {
		t.Fatal(err)
	}
	if sent := cs.last(t)["variables"]; !reflect.DeepEqual(sent, typedVars) {
		t.Errorf("create sent variables %#v, want %#v", sent, typedVars)
	}
	checkTypedVarsRead(t, got.Variables)
	if _, err := svc.Update(context.Background(), "inv1", AnsibleInventoryUpdateOptions{Variables: typedVars}); err != nil {
		t.Fatal(err)
	}
	if sent := cs.last(t)["variables"]; !reflect.DeepEqual(sent, typedVars) {
		t.Errorf("update sent variables %#v, want %#v", sent, typedVars)
	}
}

// TestInventoryReadsSyncSchedulable pins #82 at the client: sync-schedulable is read, nil when an older
// API leaves it out.
func TestInventoryReadsSyncSchedulable(t *testing.T) {
	for doc, want := range map[string]string{
		`{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i","sync-schedulable":true}}}`:  "true",
		`{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i","sync-schedulable":false}}}`: "false",
		`{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i"}}}`:                          "absent",
	} {
		c, _ := newCaptureClient(t, doc)
		got, err := NewAnsibleInventoriesService(c).Read(context.Background(), "inv1")
		if err != nil {
			t.Fatal(err)
		}
		read := "absent"
		if got.SyncSchedulable != nil {
			read = fmt.Sprint(*got.SyncSchedulable)
		}
		if read != want {
			t.Errorf("%s: sync schedulable = %s, want %s", doc, read, want)
		}
	}
}

// TestInventoryReadsProject pins #84 at the client: a project relationship naming a project is read, a
// null one is reported as no project, and a response without the member is reported as unknown.
func TestInventoryReadsProject(t *testing.T) {
	for name, tc := range map[string]struct {
		doc      string
		reported bool
		id       string
	}{
		"project":    {`{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i"},"relationships":{"project":{"data":{"id":"prj-1","type":"projects"}}}}}`, true, "prj-1"},
		"no project": {`{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i"},"relationships":{"project":{"data":null}}}}`, true, ""},
		"older API":  {`{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i"},"relationships":{}}}`, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newCaptureClient(t, tc.doc)
			got, err := NewAnsibleInventoriesService(c).Read(context.Background(), "inv1")
			if err != nil {
				t.Fatal(err)
			}
			if got.ProjectReported != tc.reported || got.ProjectID != tc.id {
				t.Errorf("project reported %v, id %q; want %v, %q", got.ProjectReported, got.ProjectID, tc.reported, tc.id)
			}
		})
	}
}
