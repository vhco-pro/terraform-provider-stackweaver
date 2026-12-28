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
	// relationships are those of the last request.
	relationships map[string]any
}

func (s *captureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var doc struct {
		Data struct {
			Attributes    map[string]any `json:"attributes"`
			Relationships map[string]any `json:"relationships"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &doc)
	s.mu.Lock()
	s.attrs = append(s.attrs, doc.Data.Attributes)
	s.relationships = doc.Data.Relationships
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
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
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

const jobTemplateCheck = `{"data":{"id":"jt1","type":"ansible-job-templates","attributes":{
  "name":"jt","job-type":"check","ask-job-type-on-launch":true,"ask-diff-mode-on-launch":false}}}`

func boolPtr(b bool) *bool { return &b }

// A template's job type and its two ask-on-launch flags travel as job-type, ask-job-type-on-launch
// and ask-diff-mode-on-launch, are sent only when set, and decode from every read.
func TestJobTemplateJobTypeAndPrompts(t *testing.T) {
	c, cs := newCaptureClient(t, jobTemplateCheck)
	svc := NewAnsibleJobTemplatesService(c)
	got, err := svc.Create(context.Background(), AnsibleJobTemplateCreateOptions{
		Organization: "org", PlaybookID: "pb", InventoryID: "inv", Name: "jt",
		JobType: "check", AskJobTypeOnLaunch: boolPtr(true), AskDiffModeOnLaunch: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if attrs["job-type"] != "check" || attrs["ask-job-type-on-launch"] != true || attrs["ask-diff-mode-on-launch"] != false {
		t.Errorf("create attributes = %v, want job-type check and both flags", attrs)
	}
	if got.JobType != "check" || !got.AskJobTypeOnLaunch || got.AskDiffModeOnLaunch {
		t.Errorf("decoded %q, %v, %v; want check, true, false", got.JobType, got.AskJobTypeOnLaunch, got.AskDiffModeOnLaunch)
	}

	if _, err := svc.Create(context.Background(), AnsibleJobTemplateCreateOptions{Organization: "org", PlaybookID: "pb", InventoryID: "inv", Name: "jt"}); err != nil {
		t.Fatal(err)
	}
	attrs = cs.last(t)
	for _, k := range []string{"job-type", "ask-job-type-on-launch", "ask-diff-mode-on-launch"} {
		if _, ok := attrs[k]; ok {
			t.Errorf("create sent %s although it is unset", k)
		}
	}

	if _, err := svc.Update(context.Background(), "jt1", AnsibleJobTemplateUpdateOptions{JobType: strPtr("run"), AskDiffModeOnLaunch: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	attrs = cs.last(t)
	if attrs["job-type"] != "run" || attrs["ask-diff-mode-on-launch"] != true {
		t.Errorf("update attributes = %v, want job-type run and ask-diff-mode-on-launch true", attrs)
	}
	if _, ok := attrs["ask-job-type-on-launch"]; ok {
		t.Error("update sent ask-job-type-on-launch although it is nil")
	}
}

const jobTemplatePrompts = `{"data":{"id":"jt1","type":"ansible-job-templates","attributes":{
  "name":"jt","ask-variables-on-launch":true,"ask-limit-on-launch":false,"ask-tags-on-launch":true,"ask-skip-tags-on-launch":true,"ask-source-mode-on-launch":true}}}`

// The prompt-on-launch flags for launch values and the playbook source are sent only when set, false included, and
// decode from every read.
func TestJobTemplateLaunchValuePrompts(t *testing.T) {
	keys := []string{"ask-variables-on-launch", "ask-limit-on-launch", "ask-tags-on-launch", "ask-skip-tags-on-launch", "ask-source-mode-on-launch"}
	c, cs := newCaptureClient(t, jobTemplatePrompts)
	svc := NewAnsibleJobTemplatesService(c)
	got, err := svc.Create(context.Background(), AnsibleJobTemplateCreateOptions{
		Organization: "org", PlaybookID: "pb", InventoryID: "inv", Name: "jt",
		AskVariablesOnLaunch: boolPtr(true), AskLimitOnLaunch: boolPtr(false),
		AskTagsOnLaunch: boolPtr(true), AskSkipTagsOnLaunch: boolPtr(true), AskSourceModeOnLaunch: boolPtr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	for i, want := range []bool{true, false, true, true, true} {
		if attrs[keys[i]] != want {
			t.Errorf("create sent %s = %v, want %v", keys[i], attrs[keys[i]], want)
		}
	}
	if !got.AskVariablesOnLaunch || got.AskLimitOnLaunch || !got.AskTagsOnLaunch || !got.AskSkipTagsOnLaunch || got.AskSourceModeOnLaunch == nil || !*got.AskSourceModeOnLaunch {
		t.Errorf("decoded %v, %v, %v, %v and source mode %v; want true, false, true, true and true",
			got.AskVariablesOnLaunch, got.AskLimitOnLaunch, got.AskTagsOnLaunch, got.AskSkipTagsOnLaunch, got.AskSourceModeOnLaunch)
	}

	if _, err := svc.Create(context.Background(), AnsibleJobTemplateCreateOptions{Organization: "org", PlaybookID: "pb", InventoryID: "inv", Name: "jt"}); err != nil {
		t.Fatal(err)
	}
	attrs = cs.last(t)
	for _, k := range keys {
		if _, ok := attrs[k]; ok {
			t.Errorf("create sent %s although it is unset", k)
		}
	}

	if _, err := svc.Update(context.Background(), "jt1", AnsibleJobTemplateUpdateOptions{
		AskVariablesOnLaunch: boolPtr(false), AskLimitOnLaunch: boolPtr(true), AskSkipTagsOnLaunch: boolPtr(false), AskSourceModeOnLaunch: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	attrs = cs.last(t)
	if attrs[keys[0]] != false || attrs[keys[1]] != true || attrs[keys[3]] != false || attrs[keys[4]] != false {
		t.Errorf("update attributes = %v, want variables false, limit true, skip tags false and source mode false", attrs)
	}
	if _, ok := attrs[keys[2]]; ok {
		t.Errorf("update sent %s although it is nil", keys[2])
	}
}
