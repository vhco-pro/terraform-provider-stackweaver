// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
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

// TestInventoryUpdateOnLaunch pins update-on-launch and update-cache-timeout on the wire: each is sent
// only when set, false and 0 included, and a response without them reads as not reported.
func TestInventoryUpdateOnLaunch(t *testing.T) {
	const reported = `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{
	  "name":"vcs","inventory-type":"vcs","update-on-launch":true,"update-cache-timeout":300}}}`
	c, cs := newCaptureClient(t, reported)
	svc := NewAnsibleInventoriesService(c)
	on, off, timeout, zero := true, false, int64(300), int64(0)

	got, err := svc.Create(t.Context(), AnsibleInventoryCreateOptions{Organization: "org", Name: "vcs", Type: "vcs", UpdateOnLaunch: &on, UpdateCacheTimeout: &timeout})
	if err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["update-on-launch"] != true || attrs["update-cache-timeout"] != float64(300) {
		t.Errorf("create attributes = %v, want both", attrs)
	}
	if got.UpdateOnLaunch == nil || !*got.UpdateOnLaunch || got.UpdateCacheTimeout == nil || *got.UpdateCacheTimeout != 300 {
		t.Errorf("decoded update on launch %v with timeout %v, want true and 300", got.UpdateOnLaunch, got.UpdateCacheTimeout)
	}
	if _, err := svc.Create(t.Context(), AnsibleInventoryCreateOptions{Organization: "org", Name: "static"}); err != nil {
		t.Fatal(err)
	}
	wantUnsent(t, cs.last(t), "update-on-launch", "update-cache-timeout")

	if _, err := svc.Update(t.Context(), "inv1", AnsibleInventoryUpdateOptions{UpdateCacheTimeout: &zero}); err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if attrs["update-cache-timeout"] != float64(0) {
		t.Errorf("update attributes = %v, want the timeout 0", attrs)
	}
	wantUnsent(t, attrs, "update-on-launch")
	if _, err := svc.Update(t.Context(), "inv1", AnsibleInventoryUpdateOptions{UpdateOnLaunch: &off}); err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["update-on-launch"] != false {
		t.Errorf("update attributes = %v, want update-on-launch false", attrs)
	}

	older, _ := newCaptureClient(t, vcsInventoryWithoutBinding)
	inv, err := NewAnsibleInventoriesService(older).Read(t.Context(), "inv1")
	if err != nil {
		t.Fatal(err)
	}
	if inv.UpdateOnLaunch != nil || inv.UpdateCacheTimeout != nil {
		t.Errorf("an API without the attributes reads as %v and %v, want neither", inv.UpdateOnLaunch, inv.UpdateCacheTimeout)
	}
}

func wantUnsent(t *testing.T, attrs map[string]any, names ...string) {
	t.Helper()
	for _, name := range names {
		if v, ok := attrs[name]; ok {
			t.Errorf("the request sent %s = %v, want it left out", name, v)
		}
	}
}

// TestInventoryRequireRefresh pins require-refresh on the wire: sent only when set, false included, and a
// response without it reads as not reported.
func TestInventoryRequireRefresh(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"static","inventory-type":"static","require-refresh":true}}}`)
	svc := NewAnsibleInventoriesService(c)
	on, off := true, false
	got, err := svc.Create(t.Context(), AnsibleInventoryCreateOptions{Organization: "org", Name: "static", RequireRefresh: &on})
	if err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["require-refresh"] != true {
		t.Errorf("create attributes = %v, want require-refresh true", attrs)
	}
	if got.RequireRefresh == nil || !*got.RequireRefresh {
		t.Errorf("decoded require-refresh %v, want true", got.RequireRefresh)
	}
	if _, err := svc.Update(t.Context(), "inv1", AnsibleInventoryUpdateOptions{RequireRefresh: &off}); err != nil {
		t.Fatal(err)
	}
	if attrs := cs.last(t); attrs["require-refresh"] != false {
		t.Errorf("update attributes = %v, want require-refresh false", attrs)
	}
	name := "renamed"
	if _, err := svc.Update(t.Context(), "inv1", AnsibleInventoryUpdateOptions{Name: &name}); err != nil {
		t.Fatal(err)
	}
	wantUnsent(t, cs.last(t), "require-refresh")

	older, _ := newCaptureClient(t, vcsInventoryWithoutBinding)
	inv, err := NewAnsibleInventoriesService(older).Read(t.Context(), "inv1")
	if err != nil {
		t.Fatal(err)
	}
	if inv.RequireRefresh != nil {
		t.Errorf("an API without the attribute reads as %v, want not reported", *inv.RequireRefresh)
	}
}

// TestInventoryCredential pins the credential relationship on the wire: a create names it only when set,
// an update names another, removes it with null data or leaves the member out, and a response reports a
// credential, none, or nothing on an API without the relationship.
func TestInventoryCredential(t *testing.T) {
	response := func(credential string) string {
		return `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"vcs","inventory-type":"vcs"},"relationships":{"credential":{"data":` + credential + `}}}}`
	}
	credential := func(t *testing.T, cs *captureServer) (any, bool) {
		t.Helper()
		cs.last(t)
		sent, ok := cs.relationships["credential"].(map[string]any)
		return sent["data"], ok
	}
	named := map[string]any{"type": "ansible-credentials", "id": "cred1"}
	c, cs := newCaptureClient(t, response(`{"type":"ansible-credentials","id":"cred1"}`))
	svc := NewAnsibleInventoriesService(c)

	got, err := svc.Create(t.Context(), AnsibleInventoryCreateOptions{Organization: "org", Name: "vcs", Type: "vcs", CredentialID: "cred1"})
	if err != nil {
		t.Fatal(err)
	}
	if sent, ok := credential(t, cs); !ok || !reflect.DeepEqual(sent, any(named)) {
		t.Errorf("a create with a credential sent %v", sent)
	}
	if !got.CredentialReported || got.CredentialID != "cred1" {
		t.Errorf("decoded the credential %q, reported %t", got.CredentialID, got.CredentialReported)
	}
	if _, err := svc.Create(t.Context(), AnsibleInventoryCreateOptions{Organization: "org", Name: "vcs", Type: "vcs"}); err != nil {
		t.Fatal(err)
	}
	if sent, ok := credential(t, cs); ok {
		t.Errorf("a create without a credential sent %v", sent)
	}

	name, id, none := "renamed", "cred1", ""
	for _, tc := range []struct {
		what    string
		options AnsibleInventoryUpdateOptions
		want    any
		sent    bool
	}{
		{"another credential", AnsibleInventoryUpdateOptions{CredentialID: &id}, named, true},
		{"no credential", AnsibleInventoryUpdateOptions{CredentialID: &none}, nil, true},
		{"another name", AnsibleInventoryUpdateOptions{Name: &name}, nil, false},
	} {
		if _, err := svc.Update(t.Context(), "inv1", tc.options); err != nil {
			t.Fatal(err)
		}
		if sent, ok := credential(t, cs); ok != tc.sent || !reflect.DeepEqual(sent, tc.want) {
			t.Errorf("an update to %s sent %v (present %t), want %v (present %t)", tc.what, sent, ok, tc.want, tc.sent)
		}
	}

	for body, reported := range map[string]bool{response("null"): true, vcsInventoryWithoutBinding: false} {
		c, _ := newCaptureClient(t, body)
		inv, err := NewAnsibleInventoriesService(c).Read(t.Context(), "inv1")
		if err != nil {
			t.Fatal(err)
		}
		if inv.CredentialReported != reported || inv.CredentialID != "" {
			t.Errorf("%s reads as %q, reported %t", body, inv.CredentialID, inv.CredentialReported)
		}
	}
}

// TestInventoryVCSMembersAreKebabCase pins the names of an inventory's VCS members in requests and
// responses. The API refuses the snake_case ones.
func TestInventoryVCSMembersAreKebabCase(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"vcs","inventory-type":"vcs",
	  "vcs-connection-id":"conn-1","vcs-repository":"acme/inventory","vcs-branch":"main","inventory-path":"hosts.yml"}}}`)
	svc := NewAnsibleInventoriesService(c)
	check := func(what string, got *AnsibleInventory) {
		t.Helper()
		want := map[string]any{"vcs-repository": "acme/inventory", "vcs-branch": "main", "inventory-path": "hosts.yml"}
		attrs := cs.last(t)
		for name, value := range want {
			if attrs[name] != value {
				t.Errorf("%s sent %s = %v, want %v", what, name, attrs[name], value)
			}
		}
		for name := range attrs {
			if strings.Contains(name, "_") {
				t.Errorf("%s sent the attribute %s", what, name)
			}
		}
		connection := map[string]any{"data": map[string]any{"type": "vcs-connections", "id": "conn-1"}}
		if !reflect.DeepEqual(cs.relationships, map[string]any{"vcs-connection": connection}) {
			t.Errorf("%s sent relationships %v, want vcs-connection alone", what, cs.relationships)
		}
		if got.VCSConnectionID != "conn-1" || got.VCSRepository != "acme/inventory" || got.VCSBranch != "main" || got.InventoryPath != "hosts.yml" {
			t.Errorf("%s decoded %+v", what, got)
		}
	}
	created, err := svc.Create(t.Context(), AnsibleInventoryCreateOptions{
		Organization: "org", Name: "vcs", Type: "vcs", VCSConnectionID: "conn-1", VCSRepository: "acme/inventory", VCSBranch: "main", InventoryPath: "hosts.yml",
	})
	if err != nil {
		t.Fatal(err)
	}
	check("create", created)
	updated, err := svc.Update(t.Context(), "inv1", AnsibleInventoryUpdateOptions{
		VCSConnectionID: strPtr("conn-1"), VCSRepository: strPtr("acme/inventory"), VCSBranch: strPtr("main"), InventoryPath: strPtr("hosts.yml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	check("update", updated)
}

// TestInventoryReadRefusesOlderNames reads a VCS inventory as an API answers it that names the members in
// snake_case, and a static one, which has only the branch there.
func TestInventoryReadRefusesOlderNames(t *testing.T) {
	for name, tc := range map[string]struct {
		attributes string
		want       error
	}{
		"vcs":                {`"inventory-type":"vcs","vcs_connection_id":"conn-1","vcs_repository":"acme/inventory","vcs_branch":"main","inventory_path":"hosts.yml"`, ErrInventoryNames},
		"vcs, no repository": {`"inventory-type":"vcs","vcs_connection_id":"conn-1","vcs_branch":"main"`, ErrInventoryNames},
		// The older API leaves an empty member out, and answers the branch of every inventory.
		"vcs, no source at all": {`"inventory-type":"vcs","vcs_branch":"main"`, ErrInventoryNames},
		"static":                {`"inventory-type":"static","vcs_branch":"main"`, nil},
		"static, connected":     {`"inventory-type":"static","vcs_branch":"main","vcs_connection_id":"conn-1"`, ErrInventoryNames},
		// The current API leaves empty members out too, so their absence says nothing.
		"current vcs, no source":    {`"inventory-type":"vcs","vcs-branch":"main"`, nil},
		"current vcs, all left out": {`"inventory-type":"vcs"`, nil},
	} {
		c, _ := newCaptureClient(t, `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i",`+tc.attributes+`}}}`)
		if _, err := NewAnsibleInventoriesService(c).Read(t.Context(), "inv1"); !errors.Is(err, tc.want) {
			t.Errorf("%s: read = %v, want %v", name, err, tc.want)
		}
	}
}

// TestInventoryUpdateDetachesConnection pins that an empty connection is sent as null data, which removes
// it, and that one left out is not sent.
func TestInventoryUpdateDetachesConnection(t *testing.T) {
	c, cs := newCaptureClient(t, `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i","inventory-type":"static","vcs-branch":"main"}}}`)
	svc := NewAnsibleInventoriesService(c)
	if _, err := svc.Update(t.Context(), "inv1", AnsibleInventoryUpdateOptions{VCSConnectionID: strPtr("")}); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"vcs-connection": map[string]any{"data": nil}}; !reflect.DeepEqual(cs.relationships, want) {
		t.Errorf("detaching sent relationships %v, want %v", cs.relationships, want)
	}
	if _, err := svc.Update(t.Context(), "inv1", AnsibleInventoryUpdateOptions{Name: strPtr("n")}); err != nil {
		t.Fatal(err)
	}
	if len(cs.relationships) != 0 {
		t.Errorf("a change of the name sent relationships %v, want none", cs.relationships)
	}
}
