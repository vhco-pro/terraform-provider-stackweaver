// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
)

const (
	testRunImageID = "7d0b2a10-1111-4c3e-9a10-0000000000a1"
	testBindingID  = "7d0b2a10-1111-4c3e-9a10-0000000000b1"
)

// captureServer records the attributes object of each request and answers with response.
type captureServer struct {
	mu       sync.Mutex
	attrs    []map[string]any
	response string
}

func (s *captureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var doc struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &doc)
	s.mu.Lock()
	s.attrs = append(s.attrs, doc.Data.Attributes)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	_, _ = io.WriteString(w, s.response)
}

func (s *captureServer) last(t *testing.T) map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.attrs) == 0 {
		t.Fatal("no request was sent")
	}
	return s.attrs[len(s.attrs)-1]
}

func newCaptureClient(t *testing.T, response string) (*Client, *captureServer) {
	t.Helper()
	cs := &captureServer{response: response}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return c, cs
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

const jobTemplateWithRunSettings = `{"data":{"id":"jt1","type":"ansible-job-templates","attributes":{
  "name":"jt","run-image-id":"` + testRunImageID + `","identity-binding-id":"` + testBindingID + `"}}}`

const jobTemplateWithoutRunSettings = `{"data":{"id":"jt1","type":"ansible-job-templates","attributes":{
  "name":"jt","run-image-id":null,"identity-binding-id":null}}}`

func TestJobTemplateCreateSendsRunSettings(t *testing.T) {
	c, cs := newCaptureClient(t, jobTemplateWithRunSettings)
	svc := NewAnsibleJobTemplatesService(c)
	got, err := svc.Create(context.Background(), AnsibleJobTemplateCreateOptions{
		Organization: "org", PlaybookID: "pb", InventoryID: "inv", Name: "jt",
		RunImageID: testRunImageID, IdentityBindingID: testBindingID,
	})
	if err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if attrs["run-image-id"] != testRunImageID || attrs["identity-binding-id"] != testBindingID {
		t.Errorf("create attributes = %v, want both ids", attrs)
	}
	if got.RunImageID != testRunImageID || got.IdentityBindingID != testBindingID {
		t.Errorf("decoded ids = %q, %q", got.RunImageID, got.IdentityBindingID)
	}
}

func TestJobTemplateCreateOmitsUnsetRunSettings(t *testing.T) {
	c, cs := newCaptureClient(t, jobTemplateWithoutRunSettings)
	svc := NewAnsibleJobTemplatesService(c)
	got, err := svc.Create(context.Background(), AnsibleJobTemplateCreateOptions{
		Organization: "org", PlaybookID: "pb", InventoryID: "inv", Name: "jt",
	})
	if err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	for _, k := range []string{"run-image-id", "identity-binding-id"} {
		if _, ok := attrs[k]; ok {
			t.Errorf("create sent %s although it is unset", k)
		}
	}
	if got.RunImageID != "" || got.IdentityBindingID != "" {
		t.Errorf("null ids decoded as %q, %q, want empty", got.RunImageID, got.IdentityBindingID)
	}
}

func TestJobTemplateUpdateSendsChangeAndClear(t *testing.T) {
	c, cs := newCaptureClient(t, jobTemplateWithoutRunSettings)
	svc := NewAnsibleJobTemplatesService(c)
	if _, err := svc.Update(context.Background(), "jt1", AnsibleJobTemplateUpdateOptions{
		RunImageID: strPtr(testRunImageID), IdentityBindingID: strPtr(""),
	}); err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if attrs["run-image-id"] != testRunImageID {
		t.Errorf("run-image-id = %v, want the new id", attrs["run-image-id"])
	}
	if v, ok := attrs["identity-binding-id"]; !ok || v != "" {
		t.Errorf("identity-binding-id = %v (present %v), want \"\" to clear", v, ok)
	}
	if _, err := svc.Update(context.Background(), "jt1", AnsibleJobTemplateUpdateOptions{Name: strPtr("jt")}); err != nil {
		t.Fatal(err)
	}
	attrs = cs.last(t)
	for _, k := range []string{"run-image-id", "identity-binding-id"} {
		if _, ok := attrs[k]; ok {
			t.Errorf("an update that leaves %s nil sent it", k)
		}
	}
}

// TestJobTemplateExtraVarsDecodesTypes pins AC-02 at the client: extra-vars decode with UseNumber, so a
// number keeps its text and a null stays nil.
func TestJobTemplateExtraVarsDecodesTypes(t *testing.T) {
	c, _ := newCaptureClient(t, `{"data":{"id":"jt1","type":"ansible-job-templates","attributes":{"name":"jt","extra-vars":{"obj":{"a":1},"n":null,"big":9007199254740993}}}}`)
	got, err := NewAnsibleJobTemplatesService(c).Read(context.Background(), "jt1")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"obj": map[string]any{"a": json.Number("1")}, "n": nil, "big": json.Number("9007199254740993")}
	if !reflect.DeepEqual(got.ExtraVars, want) {
		t.Errorf("extra vars = %#v, want %#v", got.ExtraVars, want)
	}
}
