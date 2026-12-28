// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// seamRecorder records each request's method, path and body and answers with status and body.
type seamRecorder struct {
	mu       sync.Mutex
	requests []string
	bodies   []string
	status   int
	response string
}

func (s *seamRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	s.bodies = append(s.bodies, string(b))
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	if s.status != 0 {
		w.WriteHeader(s.status)
	}
	_, _ = io.WriteString(w, s.response)
}

func newSeamClient(t *testing.T, rec *seamRecorder) ConfiguredClient {
	t.Helper()
	srv := httptest.NewServer(rec)
	t.Cleanup(srv.Close)
	sw, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Stackweaver: sw}
}

func TestNativePatchSendsOnlyChanged(t *testing.T) {
	rec := &seamRecorder{response: `{"data":{"id":"apool-1","type":"agent-pools","attributes":{}}}`}
	c := newSeamClient(t, rec)

	if err := c.nativePatch(context.Background(), "/agent-pools/apool-1", "agent-pools", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := c.nativePatch(context.Background(), "/agent-pools/apool-1", "agent-pools", nil); err != nil {
		t.Fatal(err)
	}
	if len(rec.requests) != 0 {
		t.Fatalf("an empty change sent %v", rec.requests)
	}

	if err := c.nativePatch(context.Background(), "/agent-pools/apool-1", "agent-pools",
		map[string]any{"cpu-limit": "500m", "keep-failed-jobs-for": 0}); err != nil {
		t.Fatal(err)
	}
	if len(rec.requests) != 1 || rec.requests[0] != "PATCH /api/v2/agent-pools/apool-1" {
		t.Fatalf("requests = %v, want one PATCH /api/v2/agent-pools/apool-1", rec.requests)
	}
	want := `{"data":{"attributes":{"cpu-limit":"500m","keep-failed-jobs-for":0},"type":"agent-pools"}}`
	if rec.bodies[0] != want {
		t.Fatalf("body = %s, want %s", rec.bodies[0], want)
	}
}

func TestNativePatchReturnsTheAPISentence(t *testing.T) {
	rec := &seamRecorder{status: http.StatusUnprocessableEntity,
		response: `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"cpu-limit \"1m\" is below the minimum"}]}`}
	c := newSeamClient(t, rec)
	err := c.nativePatch(context.Background(), "/agent-pools/apool-1", "agent-pools", map[string]any{"cpu-limit": "1m"})
	var apiErr *stackweaver.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("error = %v, want a 422 APIError", err)
	}
	if !strings.Contains(err.Error(), `cpu-limit "1m" is below the minimum`) {
		t.Fatalf("error %q lost the API sentence", err)
	}
}

func TestNativeReadDecodesAttributes(t *testing.T) {
	rec := &seamRecorder{response: `{"data":{"id":"apool-1","type":"agent-pools","attributes":{
"name":"pool","keep-failed-jobs-for":3600,"cpu-limit":"500m","limits-required":true,"local-readthrough":false}}}`}
	c := newSeamClient(t, rec)
	attrs, err := c.nativeRead(context.Background(), "/agent-pools/apool-1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.requests[0] != "GET /api/v2/agent-pools/apool-1" {
		t.Fatalf("request = %s", rec.requests[0])
	}
	if n, ok := nativeInt(attrs, "keep-failed-jobs-for"); !ok || n != 3600 {
		t.Errorf("keep-failed-jobs-for = %v, %v", n, ok)
	}
	if s, ok := nativeString(attrs, "cpu-limit"); !ok || s != "500m" {
		t.Errorf("cpu-limit = %q, %v", s, ok)
	}
	if b, ok := nativeBool(attrs, "limits-required"); !ok || !b {
		t.Errorf("limits-required = %v, %v", b, ok)
	}
	if b, ok := nativeBool(attrs, "local-readthrough"); !ok || b {
		t.Errorf("local-readthrough = %v, %v", b, ok)
	}
	if _, ok := nativeString(attrs, "memory-limit"); ok {
		t.Error("an absent attribute was reported present")
	}
}

func TestNativeSeamWithoutClient(t *testing.T) {
	var c ConfiguredClient
	if _, err := c.nativeRead(context.Background(), "/agent-pools/apool-1"); err == nil {
		t.Error("nativeRead without a native client returned no error")
	}
	if err := c.nativePatch(context.Background(), "/agent-pools/apool-1", "agent-pools", map[string]any{"cpu-limit": "1"}); err == nil {
		t.Error("nativePatch without a native client returned no error")
	}
	if err := c.nativePatch(context.Background(), "/agent-pools/apool-1", "agent-pools", nil); err != nil {
		t.Errorf("an empty nativePatch without a native client failed: %v", err)
	}
}
