// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type usageCaptureServer struct {
	mu       sync.Mutex
	requests []string
	status   int
	response string
}

func (s *usageCaptureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	status := s.status
	resp := s.response
	s.mu.Unlock()
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/vnd.api+json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, resp)
}

func (s *usageCaptureServer) last(t *testing.T) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) == 0 {
		t.Fatal("no request was sent")
	}
	return s.requests[len(s.requests)-1]
}

func (s *usageCaptureServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func TestOrganizationUsageRead(t *testing.T) {
	const populatedDoc = `{"data":{"id":"11111111-2222-3333-4444-555555555555","type":"usage-summaries","attributes":{
		"month":"2026-12","organization-name":"acme","member-count":5,
		"hosted":{"runs":2,"jobs":3,"syncs":4,"seconds":170.5,"minutes":3},
		"own":{"runs":1,"jobs":0,"syncs":2,"seconds":150,"minutes":3}}}}`

	cs := &usageCaptureServer{response: populatedDoc}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewOrganizationUsageService(c)
	ctx := context.Background()

	// Current month (month omitted).
	u, err := svc.Read(ctx, "acme", "")
	if err != nil {
		t.Fatalf("read current month: %v", err)
	}
	if got := cs.last(t); got != "GET /api/v2/organizations/acme/usage" {
		t.Errorf("request = %q, want GET /api/v2/organizations/acme/usage", got)
	}
	if u.ID != "11111111-2222-3333-4444-555555555555" || u.OrganizationName != "acme" || u.Month != "2026-12" || u.MemberCount != 5 {
		t.Errorf("summary header = %+v", u)
	}
	if u.Hosted == nil || u.Hosted.Runs != 2 || u.Hosted.Jobs != 3 || u.Hosted.Syncs != 4 || u.Hosted.Seconds != 170.5 || u.Hosted.Minutes != 3 {
		t.Errorf("hosted = %+v", u.Hosted)
	}
	if u.Own == nil || u.Own.Runs != 1 || u.Own.Jobs != 0 || u.Own.Syncs != 2 || u.Own.Seconds != 150 || u.Own.Minutes != 3 {
		t.Errorf("own = %+v", u.Own)
	}

	// Explicit month and escaped organization name.
	if _, err := svc.Read(ctx, "my org", "2026-11"); err != nil {
		t.Fatalf("read explicit month: %v", err)
	}
	if got := cs.last(t); got != "GET /api/v2/organizations/my%20org/usage?month=2026-11" {
		t.Errorf("request = %q", got)
	}

	// Empty month returning zeros.
	cs.mu.Lock()
	cs.response = `{"data":{"id":"11111111-2222-3333-4444-555555555555","type":"usage-summaries","attributes":{
		"month":"2026-01","organization-name":"acme","member-count":0,
		"hosted":{"runs":0,"jobs":0,"syncs":0,"seconds":0,"minutes":0},
		"own":{"runs":0,"jobs":0,"syncs":0,"seconds":0,"minutes":0}}}}`
	cs.mu.Unlock()
	u, err = svc.Read(ctx, "acme", "2026-01")
	if err != nil {
		t.Fatalf("read empty month: %v", err)
	}
	if u.Hosted == nil || *u.Hosted != (OrganizationUsageCapacity{}) || u.Own == nil || *u.Own != (OrganizationUsageCapacity{}) || u.MemberCount != 0 {
		t.Errorf("empty month = %+v (hosted=%+v own=%+v)", u, u.Hosted, u.Own)
	}

	// Capacity blocks explicitly null.
	cs.mu.Lock()
	cs.response = `{"data":{"id":"11111111-2222-3333-4444-555555555555","type":"usage-summaries","attributes":{
		"month":"2026-02","organization-name":"acme","member-count":2,"hosted":null,"own":null}}}`
	cs.mu.Unlock()
	u, err = svc.Read(ctx, "acme", "2026-02")
	if err != nil {
		t.Fatalf("read null capacities: %v", err)
	}
	if u.Hosted != nil || u.Own != nil {
		t.Errorf("null capacities decoded as hosted=%+v own=%+v", u.Hosted, u.Own)
	}

	// Empty organization fails before sending a request.
	before := cs.count()
	if _, err := svc.Read(ctx, "", ""); err == nil {
		t.Error("empty organization succeeded, want error")
	}
	if cs.count() != before {
		t.Errorf("empty organization sent a request")
	}
}

func TestOrganizationUsageReadRefusals(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantSubstr string
	}{
		{
			name:       "forbidden",
			status:     http.StatusForbidden,
			body:       `{"errors":[{"status":"403","title":"Forbidden","detail":"You do not have permission to read organization usage."}]}`,
			wantSubstr: "You do not have permission to read organization usage.",
		},
		{
			name:       "not found documented",
			status:     http.StatusNotFound,
			body:       `{"errors":[{"status":"404","title":"Not Found","detail":"Organization not found."}]}`,
			wantSubstr: "Organization not found.",
		},
		{
			name:       "not found older api",
			status:     http.StatusNotFound,
			body:       `404 page not found`,
			wantSubstr: "404",
		},
		{
			name:       "conflict",
			status:     http.StatusConflict,
			body:       `{"errors":[{"status":"409","title":"Conflict","detail":"Usage summary unavailable."}]}`,
			wantSubstr: "Usage summary unavailable.",
		},
		{
			name:       "invalid month",
			status:     http.StatusUnprocessableEntity,
			body:       `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"month must be in YYYY-MM format"}]}`,
			wantSubstr: "month must be in YYYY-MM format",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cs := &usageCaptureServer{status: tc.status, response: tc.body}
			srv := httptest.NewServer(cs)
			t.Cleanup(srv.Close)
			c, err := NewClient(Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			_, err = NewOrganizationUsageService(c).Read(context.Background(), "acme", "2026-13")
			if err == nil {
				t.Fatalf("status %d succeeded, want error", tc.status)
			}
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error %T is not *APIError: %v", err, err)
			}
			if apiErr.StatusCode != tc.status {
				t.Errorf("status = %d, want %d", apiErr.StatusCode, tc.status)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}
