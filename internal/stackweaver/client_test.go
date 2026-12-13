// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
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

// busyThenSignalServer answers every request with the busy 409 and signals after the first answer
// is written, so the test can cancel once the client has entered its backoff.
type busyThenSignalServer struct {
	mu       sync.Mutex
	requests int
	answered chan struct{}
}

func (s *busyThenSignalServer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.requests++
	first := s.requests == 1
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	w.WriteHeader(http.StatusConflict)
	_, _ = io.WriteString(w, `{"errors":[{"status":"409","code":"inventory-busy","title":"Conflict","detail":"`+busyDetail+`"}]}`)
	if first {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(s.answered)
	}
}

// TestClientCancelDuringBusyBackoff pins R-13 F-04 and R-14 F-06 through the client with its
// production wait: the server answers the busy 409 and signals; the test then waits briefly, so the
// client is inside its one-second backoff, and cancels. The client must return the context's error
// promptly, within the test's own deadline, after exactly one request.
func TestClientCancelDuringBusyBackoff(t *testing.T) {
	rs := &busyThenSignalServer{answered: make(chan struct{})}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.do(ctx, http.MethodPatch, "/ansible/hosts/h1", []byte(`{}`))
		done <- err
	}()
	select {
	case <-rs.answered:
	case <-time.After(5 * time.Second):
		t.Fatal("the server never answered")
	}
	time.Sleep(100 * time.Millisecond) // the client is now waiting out its first backoff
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
	time.Sleep(1200 * time.Millisecond)
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.requests != 1 {
		t.Errorf("requests = %d, want exactly 1", rs.requests)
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
