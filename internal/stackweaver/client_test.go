// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	busyDetail      = "this inventory is busy with a sync or another change; nothing was saved, try again"
	busyCode        = "inventory-busy"
	duplicateDetail = `a host named "web1" already exists in this inventory`
)

// recordingServer answers each request with the next status and detail from answers (the last
// one repeats) and records every request body.
type recordingServer struct {
	mu      sync.Mutex
	answers []answer
	bodies  []string
}

type answer struct {
	status int
	detail string
	code   string // the JSON:API error code, such as inventory-busy
}

func (s *recordingServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	n := len(s.bodies)
	s.bodies = append(s.bodies, string(b))
	a := s.answers[min(n, len(s.answers)-1)]
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	w.WriteHeader(a.status)
	if a.status >= 300 {
		code := ""
		if a.code != "" {
			code = `"code":"` + a.code + `",`
		}
		_, _ = io.WriteString(w, `{"errors":[{"status":"409",`+code+`"title":"Conflict","detail":"`+strings.ReplaceAll(a.detail, `"`, `\"`)+`"}]}`)
		return
	}
	_, _ = io.WriteString(w, `{"data":{"id":"h1","type":"ansible-hosts","attributes":{}}}`)
}

func (s *recordingServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bodies...)
}

// newRetryTestClient returns a client of srv whose waits are recorded instead of slept.
func newRetryTestClient(t *testing.T, srv *httptest.Server) (*Client, *[]time.Duration) {
	t.Helper()
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		return ctx.Err()
	}
	return c, &waits
}

func TestClientRetriesBusyInventory(t *testing.T) {
	rs := &recordingServer{answers: []answer{{409, busyDetail, busyCode}, {409, busyDetail, busyCode}, {200, "", ""}}}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, waits := newRetryTestClient(t, srv)

	body := []byte(`{"data":{"type":"ansible-hosts","attributes":{"description":"d"}}}`)
	if _, err := c.do(context.Background(), http.MethodPatch, "/ansible/hosts/h1", body); err != nil {
		t.Fatalf("do: %v", err)
	}
	got := rs.requests()
	if len(got) != 3 {
		t.Fatalf("requests = %d, want 3", len(got))
	}
	for i, b := range got {
		if b != string(body) {
			t.Errorf("request %d body = %q, want %q", i, b, body)
		}
	}
	if want := []time.Duration{time.Second, 2 * time.Second}; !reflect.DeepEqual(*waits, want) {
		t.Errorf("waits = %v, want %v", *waits, want)
	}
}

func TestClientDoesNotRetryOtherConflicts(t *testing.T) {
	rs := &recordingServer{answers: []answer{{409, duplicateDetail, ""}, {200, "", ""}}}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, waits := newRetryTestClient(t, srv)

	_, err := c.do(context.Background(), http.MethodPost, "/ansible/inventories/i1/hosts", []byte(`{}`))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict || apiErr.Detail != duplicateDetail {
		t.Fatalf("err = %v, want the duplicate-name 409", err)
	}
	if n := len(rs.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	if len(*waits) != 0 {
		t.Errorf("waits = %v, want none", *waits)
	}
}

func TestClientGivesUpAfterSixBusyAttempts(t *testing.T) {
	rs := &recordingServer{answers: []answer{{409, busyDetail, busyCode}}}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, waits := newRetryTestClient(t, srv)

	_, err := c.do(context.Background(), http.MethodDelete, "/ansible/groups/g1", nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Detail != busyDetail {
		t.Fatalf("err = %v, want the busy 409 with its detail", err)
	}
	if n := len(rs.requests()); n != 6 {
		t.Errorf("requests = %d, want 6", n)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}
	if !reflect.DeepEqual(*waits, want) {
		t.Errorf("waits = %v, want %v", *waits, want)
	}
}

func TestClientStopsRetryingWhenContextEnds(t *testing.T) {
	rs := &recordingServer{answers: []answer{{409, busyDetail, busyCode}}}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, _ := newRetryTestClient(t, srv)

	ctx, cancel := context.WithCancel(context.Background())
	c.sleep = func(context.Context, time.Duration) error {
		cancel()
		return context.Canceled
	}
	_, err := c.do(ctx, http.MethodPatch, "/ansible/hosts/h1", []byte(`{}`))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := len(rs.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

// TestSleepContextStopsOnCancel pins R-13 F-04 on the production wait: a cancelled context ends a
// long wait at once with the context's error. The test has its own short deadline, so a wait that
// ignores cancellation fails it instead of hanging (R-14 F-06).
func TestSleepContextStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() { done <- sleepContext(ctx, time.Hour) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sleepContext did not return within two seconds of the cancel")
	}
	if err := sleepContext(context.Background(), time.Millisecond); err != nil {
		t.Errorf("a finished wait returned %v, want nil", err)
	}
}

// TestClientCancelDuringBusyBackoff pins R-13 F-04, R-14 F-06 and R-15 F-04 through the client: the
// production wait (sleepContext) is wrapped only to signal when the client enters it after the busy
// 409; the test then cancels and requires a prompt context.Canceled and exactly one request.
func TestClientCancelDuringBusyBackoff(t *testing.T) {
	rs := &recordingServer{answers: []answer{{409, busyDetail, busyCode}}}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan time.Duration, 1)
	c.sleep = func(ctx context.Context, d time.Duration) error {
		entered <- d
		return sleepContext(ctx, d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.do(ctx, http.MethodPatch, "/ansible/hosts/h1", []byte(`{}`))
		done <- err
	}()
	select {
	case d := <-entered:
		if d != time.Second {
			t.Errorf("first backoff = %v, want 1s", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the client never entered its backoff")
	}
	cancelled := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if took := time.Since(cancelled); took > 500*time.Millisecond {
			t.Errorf("the client returned %v after the cancel, want promptly", took)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the client did not return within three seconds of the cancel")
	}
	if n := len(rs.requests()); n != 1 {
		t.Errorf("requests = %d, want exactly 1", n)
	}
}

// TestClientRetriesOnBusyCode pins R-14 F-01: the retry keys on the JSON:API error code
// inventory-busy, the API's client contract, not on the detail's wording, and the final error keeps
// the detail.
func TestClientRetriesOnBusyCode(t *testing.T) {
	const reworded = "the inventory is locked by a sync; retry"
	rs := &recordingServer{answers: []answer{{409, reworded, busyCode}, {200, "", ""}}}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, waits := newRetryTestClient(t, srv)
	if _, err := c.do(context.Background(), http.MethodPatch, "/ansible/hosts/h1", []byte(`{}`)); err != nil {
		t.Fatalf("err = %v, want success after the retry", err)
	}
	if n := len(rs.requests()); n != 2 || len(*waits) != 1 {
		t.Errorf("requests = %d, waits = %v; want 2 requests and one wait", n, *waits)
	}

	// The old wording without the code is not the busy answer: it fails at once, detail kept.
	rs = &recordingServer{answers: []answer{{409, busyDetail, ""}}}
	srv2 := httptest.NewServer(rs)
	defer srv2.Close()
	c, waits = newRetryTestClient(t, srv2)
	_, err := c.do(context.Background(), http.MethodPatch, "/ansible/hosts/h1", []byte(`{}`))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Detail != busyDetail {
		t.Fatalf("err = %v, want the 409 with its detail", err)
	}
	if n := len(rs.requests()); n != 1 || len(*waits) != 0 {
		t.Errorf("requests = %d, waits = %v; want 1 request and no wait", n, *waits)
	}

	// Exhausted retries keep the coded answer's detail in the error.
	rs = &recordingServer{answers: []answer{{409, reworded, busyCode}}}
	srv3 := httptest.NewServer(rs)
	defer srv3.Close()
	c, _ = newRetryTestClient(t, srv3)
	if _, err := c.do(context.Background(), http.MethodPatch, "/ansible/hosts/h1", []byte(`{}`)); !errors.As(err, &apiErr) || apiErr.Detail != reworded || apiErr.Code != busyCode {
		t.Errorf("err = %v, want the busy 409 with its detail and code", err)
	}
}

// retryServer answers each request with the next of answers and records what it received.
func retryServer(t *testing.T, answers []retryAnswer) (*Client, *[]string, *[]time.Duration) {
	t.Helper()
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, r.Method+" "+string(body))
		a := answers[min(len(requests), len(answers))-1]
		if a.retryAfter != "" {
			w.Header().Set("Retry-After", a.retryAfter)
		}
		w.WriteHeader(a.status)
		_, _ = fmt.Fprintf(w, `{"errors":[{"detail":"answer %d"}]}`, a.status)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	return c, &requests, &waits
}

type retryAnswer struct {
	status     int
	retryAfter string
}

// A rate-limited request was not processed, so it is sent again whatever its method. A gateway error
// says nothing about that, so only a read or a delete is.
func TestDoRetriesTemporaryAnswers(t *testing.T) {
	ok := retryAnswer{status: 200}
	for name, tc := range map[string]struct {
		method  string
		answers []retryAnswer
		want    int
		waits   []time.Duration
	}{
		"rate limited read":            {http.MethodGet, []retryAnswer{{status: 429}, {status: 429}, ok}, 200, []time.Duration{time.Second, 2 * time.Second}},
		"rate limited create":          {http.MethodPost, []retryAnswer{{status: 429}, ok}, 200, []time.Duration{time.Second}},
		"the API's wait":               {http.MethodGet, []retryAnswer{{429, "7"}, ok}, 200, []time.Duration{7 * time.Second}},
		"an excessive wait":            {http.MethodGet, []retryAnswer{{429, "86400"}, ok}, 200, []time.Duration{time.Minute}},
		"an unreadable wait":           {http.MethodGet, []retryAnswer{{429, "soon"}, ok}, 200, []time.Duration{time.Second}},
		"bad gateway on a read":        {http.MethodGet, []retryAnswer{{status: 502}, {status: 503}, {status: 504}, ok}, 200, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}},
		"unavailable on a delete":      {http.MethodDelete, []retryAnswer{{status: 503}, ok}, 200, []time.Duration{time.Second}},
		"bad gateway on a create":      {http.MethodPost, []retryAnswer{{status: 502}, ok}, 502, nil},
		"unavailable on an update":     {http.MethodPatch, []retryAnswer{{status: 503}, ok}, 503, nil},
		"an internal error on a read":  {http.MethodGet, []retryAnswer{{status: 500}, ok}, 500, nil},
		"a rate limit that never ends": {http.MethodGet, []retryAnswer{{status: 429}}, 429, busyRetryWaits},
	} {
		t.Run(name, func(t *testing.T) {
			c, requests, waits := retryServer(t, tc.answers)
			var body []byte
			if tc.method == http.MethodPost || tc.method == http.MethodPatch {
				body = []byte(`{"data":{}}`)
			}
			_, err := c.do(t.Context(), tc.method, "/x", body)
			status := 200
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				status = apiErr.StatusCode
			} else if err != nil {
				t.Fatal(err)
			}
			if status != tc.want || !slices.Equal(*waits, tc.waits) {
				t.Errorf("status %d after waits %v, want %d after %v", status, *waits, tc.want, tc.waits)
			}
			for _, r := range *requests {
				if r != tc.method+" "+string(body) {
					t.Errorf("request %q, want the same method and body each time", r)
				}
			}
			if status == 429 && apiErr.Detail != "answer 429" {
				t.Errorf("detail = %q, want the API's", apiErr.Detail)
			}
		})
	}
}

// The admin routes keep a 404's detail through a request of their own, which retries too.
func TestPlatformAdminDoRetries(t *testing.T) {
	c, requests, _ := retryServer(t, []retryAnswer{{status: 429}, {status: 200}})
	if _, err := c.platformAdminDo(t.Context(), http.MethodPost, "/admin/users/u/actions/grant_admin"); err != nil || len(*requests) != 2 {
		t.Fatalf("err = %v after %d requests, want success on the second", err, len(*requests))
	}
}

// A context that ends during a wait ends the retries.
func TestDoRetryStopsWithContext(t *testing.T) {
	c, requests, _ := retryServer(t, []retryAnswer{{status: 429}})
	c.sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if _, err := c.do(t.Context(), http.MethodGet, "/x", nil); !errors.Is(err, context.Canceled) || len(*requests) != 1 {
		t.Fatalf("err = %v after %d requests, want the cancellation after one", err, len(*requests))
	}
}
