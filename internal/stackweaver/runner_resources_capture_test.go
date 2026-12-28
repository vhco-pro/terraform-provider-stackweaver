// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// docCaptureServer records the attributes object of each request and answers with response.
type docCaptureServer struct {
	mu       sync.Mutex
	attrs    []map[string]any
	response string
}

func (s *docCaptureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

func (s *docCaptureServer) last(t *testing.T) map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.attrs) == 0 {
		t.Fatal("no request was sent")
	}
	return s.attrs[len(s.attrs)-1]
}

func newDocCaptureClient(t *testing.T, response string) (*Client, *docCaptureServer) {
	t.Helper()
	cs := &docCaptureServer{response: response}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return c, cs
}

func sp(s string) *string { return &s }
