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
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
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
	if u.ID != "11111111-2222-3333-4444-555555555555" || u.OrganizationName != "acme" || u.Month != "2026-12" || u.MemberCount == nil || *u.MemberCount != 5 {
		t.Errorf("summary header = %+v", u)
	}
	if u.Hosted == nil || u.Hosted.Runs == nil || *u.Hosted.Runs != 2 || u.Hosted.Jobs == nil || *u.Hosted.Jobs != 3 ||
		u.Hosted.Syncs == nil || *u.Hosted.Syncs != 4 || u.Hosted.Seconds == nil || u.Hosted.Seconds.String() != "170.5" ||
		u.Hosted.Minutes == nil || *u.Hosted.Minutes != 3 {
		t.Errorf("hosted = %+v", u.Hosted)
	}
	if u.Own == nil || u.Own.Runs == nil || *u.Own.Runs != 1 || u.Own.Jobs == nil || *u.Own.Jobs != 0 ||
		u.Own.Syncs == nil || *u.Own.Syncs != 2 || u.Own.Seconds == nil || u.Own.Seconds.String() != "150" ||
		u.Own.Minutes == nil || *u.Own.Minutes != 3 {
		t.Errorf("own = %+v", u.Own)
	}

	// Explicit month and escaped organization name.
	cs.mu.Lock()
	cs.response = `{"data":{"id":"11111111-2222-3333-4444-555555555555","type":"usage-summaries","attributes":{
		"month":"2026-11","organization-name":"my org","member-count":5,
		"hosted":{"runs":2,"jobs":3,"syncs":4,"seconds":170.5,"minutes":3},
		"own":{"runs":1,"jobs":0,"syncs":2,"seconds":150,"minutes":3}}}}`
	cs.mu.Unlock()
	u, err = svc.Read(ctx, "my org", "2026-11")
	if err != nil {
		t.Fatalf("read explicit month: %v", err)
	}
	if got := cs.last(t); got != "GET /api/v2/organizations/my%20org/usage?month=2026-11" {
		t.Errorf("request = %q", got)
	}
	if u.Month != "2026-11" || u.OrganizationName != "my org" {
		t.Errorf("explicit month summary = %+v", u)
	}

	// Empty month returning explicit zeros keeps non-nil zero pointers.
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
	if u.MemberCount == nil || *u.MemberCount != 0 {
		t.Errorf("member_count = %v, want explicit 0", u.MemberCount)
	}
	for name, capVal := range map[string]*OrganizationUsageCapacity{"hosted": u.Hosted, "own": u.Own} {
		if capVal == nil || capVal.Runs == nil || *capVal.Runs != 0 || capVal.Jobs == nil || *capVal.Jobs != 0 ||
			capVal.Syncs == nil || *capVal.Syncs != 0 || capVal.Seconds == nil || capVal.Seconds.String() != "0" ||
			capVal.Minutes == nil || *capVal.Minutes != 0 {
			t.Errorf("%s = %+v, want explicit zeros", name, capVal)
		}
	}

	// Missing or null counters inside a capacity object stay nil instead of decoding as zero.
	cs.mu.Lock()
	cs.response = `{"data":{"id":"11111111-2222-3333-4444-555555555555","type":"usage-summaries","attributes":{
		"month":"2026-03","organization-name":"acme","member-count":null,
		"hosted":{"runs":2,"jobs":null,"seconds":null},"own":{}}}}`
	cs.mu.Unlock()
	u, err = svc.Read(ctx, "acme", "2026-03")
	if err != nil {
		t.Fatalf("read partial counters: %v", err)
	}
	if u.MemberCount != nil {
		t.Errorf("member_count = %d, want nil", *u.MemberCount)
	}
	if u.Hosted == nil || u.Hosted.Runs == nil || *u.Hosted.Runs != 2 ||
		u.Hosted.Jobs != nil || u.Hosted.Syncs != nil || u.Hosted.Seconds != nil || u.Hosted.Minutes != nil {
		t.Errorf("hosted = %+v, want runs=2 and nil for missing/null metrics", u.Hosted)
	}
	if u.Own == nil || u.Own.Runs != nil || u.Own.Jobs != nil || u.Own.Syncs != nil || u.Own.Seconds != nil || u.Own.Minutes != nil {
		t.Errorf("own = %+v, want non-nil capacity with nil metrics", u.Own)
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

func TestOrganizationUsageReadValidation(t *testing.T) {
	const orgUUID = "11111111-2222-3333-4444-555555555555"
	cases := []struct {
		name string
		body string
	}{
		{
			name: "missing attributes",
			body: `{"data":{"id":"` + orgUUID + `","type":"usage-summaries"}}`,
		},
		{
			name: "empty attributes",
			body: `{"data":{"id":"` + orgUUID + `","type":"usage-summaries","attributes":{}}}`,
		},
		{
			name: "missing id",
			body: `{"data":{"type":"usage-summaries","attributes":{"month":"2026-12","organization-name":"acme"}}}`,
		},
		{
			name: "unexpected type",
			body: `{"data":{"id":"` + orgUUID + `","type":"organizations","attributes":{"month":"2026-12","organization-name":"acme"}}}`,
		},
		{
			name: "missing organization name",
			body: `{"data":{"id":"` + orgUUID + `","type":"usage-summaries","attributes":{"month":"2026-12"}}}`,
		},
		{
			name: "missing month",
			body: `{"data":{"id":"` + orgUUID + `","type":"usage-summaries","attributes":{"organization-name":"acme"}}}`,
		},
		{
			name: "invalid month",
			body: `{"data":{"id":"` + orgUUID + `","type":"usage-summaries","attributes":{"month":"2026-13","organization-name":"acme"}}}`,
		},
		{
			name: "non-numeric seconds string",
			body: `{"data":{"id":"` + orgUUID + `","type":"usage-summaries","attributes":{"month":"2026-12","organization-name":"acme","hosted":{"seconds":"170.5"}}}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cs := &usageCaptureServer{response: tc.body}
			srv := httptest.NewServer(cs)
			t.Cleanup(srv.Close)
			c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			u, err := NewOrganizationUsageService(c).Read(context.Background(), "acme", "")
			if err == nil {
				t.Fatalf("read succeeded with %+v, want validation error", u)
			}
		})
	}
}

func TestOrganizationUsageReadLargeOwnSeconds(t *testing.T) {
	const largeOwnSeconds = int64(9007199254740993) // 2^53 + 1; float64 rounds this to 9007199254740992.
	cs := &usageCaptureServer{
		response: `{"data":{"id":"11111111-2222-3333-4444-555555555555","type":"usage-summaries","attributes":{` +
			`"month":"2026-12","organization-name":"acme","member-count":1,` +
			`"hosted":{"runs":0,"jobs":0,"syncs":0,"seconds":0.25,"minutes":1},` +
			`"own":{"runs":1,"jobs":0,"syncs":0,"seconds":9007199254740993,"minutes":150119987579017}}}}`,
	}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	u, err := NewOrganizationUsageService(c).Read(context.Background(), "acme", "2026-12")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if u.Own == nil || u.Own.Seconds == nil {
		t.Fatalf("own.seconds = nil, want %d", largeOwnSeconds)
	}
	got, err := u.Own.Seconds.Int64()
	if err != nil {
		t.Fatalf("own.seconds Int64(): %v", err)
	}
	if got != largeOwnSeconds {
		t.Fatalf("own.seconds = %d, want exact %d", got, largeOwnSeconds)
	}
}

func TestOrganizationUsageReadMonthMismatch(t *testing.T) {
	cs := &usageCaptureServer{
		response: `{"data":{"id":"11111111-2222-3333-4444-555555555555","type":"usage-summaries","attributes":{` +
			`"month":"2026-02","organization-name":"acme","member-count":5,` +
			`"hosted":{"runs":2,"jobs":3,"syncs":4,"seconds":170.5,"minutes":3},` +
			`"own":{"runs":1,"jobs":0,"syncs":2,"seconds":150,"minutes":3}}}}`,
	}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	u, err := NewOrganizationUsageService(c).Read(context.Background(), "acme", "2026-01")
	if err == nil {
		t.Fatalf("mismatched month read succeeded with %+v, want error", u)
	}
	if !strings.Contains(err.Error(), "2026-02") || !strings.Contains(err.Error(), "2026-01") {
		t.Errorf("error %q should name both returned and requested months", err.Error())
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
			c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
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
