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
	"testing/synctest"
	"time"

	"github.com/hashicorp/go-tfe"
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
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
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
// blocked wait at once with the context's error, and an undisturbed wait runs out. Fake time keeps a wait
// that ignores cancellation from hanging the test (R-14 F-06).
func TestSleepContextStopsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		if err := sleepContext(ctx, time.Hour); err != nil || time.Since(start) != time.Hour {
			t.Errorf("an undisturbed wait returned %v after %s, want nil after an hour", err, time.Since(start))
		}
		done := make(chan error, 1)
		go func() { done <- sleepContext(ctx, time.Hour) }()
		synctest.Wait() // The wait is blocked now.
		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("the cancelled wait returned %v", err)
			}
		default:
			t.Error("the wait went on after the cancellation")
		}
	})
}

// TestClientCancelDuringBusyBackoff pins R-13 F-04, R-14 F-06 and R-15 F-04 through the client: the
// production wait (sleepContext) is wrapped only to signal when the client enters it after the busy
// 409; the test then cancels and requires a prompt context.Canceled and exactly one request.
func TestClientCancelDuringBusyBackoff(t *testing.T) {
	rs := &recordingServer{answers: []answer{{409, busyDetail, busyCode}}}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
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

// retryLog records the requests a retryServer received.
type retryLog struct {
	mu       sync.Mutex
	requests []string
}

func (l *retryLog) add(request string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = append(l.requests, request)
	return len(l.requests)
}

func (l *retryLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.requests)
}

type retryAnswer struct {
	status     int
	retryAfter string
	code       string
}

// retryServer answers each request with the next of answers, the last one again when they run out. The
// client's waits are recorded instead of slept.
func retryServer(t *testing.T, answers []retryAnswer) (*Client, *retryLog, *[]time.Duration) {
	t.Helper()
	log := &retryLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := log.add(r.Method + " " + string(body))
		a := answers[min(n, len(answers))-1]
		if a.retryAfter != "" {
			w.Header().Set("Retry-After", a.retryAfter)
		}
		w.WriteHeader(a.status)
		_, _ = fmt.Fprintf(w, `{"errors":[{"code":%q,"detail":"answer %d"}]}`, a.code, a.status)
	}))
	t.Cleanup(srv.Close)
	c, waits := newRetryTestClient(t, srv)
	return c, log, waits
}

// A rate-limited request and a busy inventory's hand write changed nothing, so they are sent again
// whatever the method. A gateway error says nothing about that, so only a read is.
func TestDoRetriesTemporaryAnswers(t *testing.T) {
	ok, limited, busy := retryAnswer{status: 200}, retryAnswer{status: 429}, retryAnswer{status: 409, code: inventoryBusyCode}
	for name, tc := range map[string]struct {
		method  string
		answers []retryAnswer
		want    int
		waits   []time.Duration
	}{
		"rate limited read":            {http.MethodGet, []retryAnswer{limited, limited, ok}, 200, retryWaits[:2]},
		"rate limited create":          {http.MethodPost, []retryAnswer{limited, ok}, 200, retryWaits[:1]},
		"the API's own wait":           {http.MethodGet, []retryAnswer{{status: 429, retryAfter: "7"}, ok}, 200, []time.Duration{7 * time.Second}},
		"rate limited delete":          {http.MethodDelete, []retryAnswer{limited, ok}, 200, retryWaits[:1]},
		"bad gateway on a read":        {http.MethodGet, []retryAnswer{{status: 502}, {status: 503}, {status: 504}, ok}, 200, retryWaits[:3]},
		"a read that ends in a 404":    {http.MethodGet, []retryAnswer{{status: 503}, {status: 404}}, 404, retryWaits[:1]},
		"bad gateway on a create":      {http.MethodPost, []retryAnswer{{status: 502}, ok}, 502, nil},
		"unavailable on an update":     {http.MethodPatch, []retryAnswer{{status: 503}, ok}, 503, nil},
		"gateway timeout on a delete":  {http.MethodDelete, []retryAnswer{{status: 504}, ok}, 504, nil},
		"an internal error on a read":  {http.MethodGet, []retryAnswer{{status: 500}, ok}, 500, nil},
		"a rate limit that never ends": {http.MethodGet, []retryAnswer{limited}, 429, retryWaits},
		"mixed answers share the attempts": {
			http.MethodPatch, []retryAnswer{limited, busy, limited, busy, limited, busy, ok}, 409, retryWaits,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, log, waits := retryServer(t, tc.answers)
			var body []byte
			if tc.method == http.MethodPost || tc.method == http.MethodPatch {
				body = []byte(`{"data":{}}`)
			}
			_, err := c.do(t.Context(), tc.method, "/x", body)
			status := 200
			var apiErr *APIError
			switch {
			case errors.Is(err, ErrNotFound):
				status = 404
			case errors.As(err, &apiErr):
				status = apiErr.StatusCode
				if want := fmt.Sprintf("answer %d", status); apiErr.Detail != want {
					t.Errorf("detail = %q, want the API's %q", apiErr.Detail, want)
				}
			case err != nil:
				t.Fatal(err)
			}
			if status != tc.want || !slices.Equal(*waits, tc.waits) {
				t.Errorf("status %d after waits %v, want %d after %v", status, *waits, tc.want, tc.waits)
			}
			requests := log.all()
			if len(requests) != len(tc.waits)+1 {
				t.Errorf("%d requests, want %d", len(requests), len(tc.waits)+1)
			}
			for _, r := range requests {
				if r != tc.method+" "+string(body) {
					t.Errorf("request %q, want the same method and body each time", r)
				}
			}
		})
	}
}

// Retry-After lengthens a wait, in either of its forms, and never shortens it.
func TestRetryWait(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"":                        4 * time.Second,
		"0":                       4 * time.Second,
		"2":                       4 * time.Second,
		"-5":                      4 * time.Second,
		"soon":                    4 * time.Second,
		"7":                       7 * time.Second,
		"86400":                   time.Minute,
		"2147483648":              time.Minute,
		"9223372036854775807":     time.Minute,
		"9223372036854775808":     time.Minute,
		"-9223372036854775708":    4 * time.Second,
		"-9223372036854775809":    4 * time.Second,
		"184467440737095516160ms": 4 * time.Second,
		time.Now().Add(time.Hour).UTC().Format(http.TimeFormat):  time.Minute,
		time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat): 4 * time.Second,
	} {
		if got := retryWait(2, header); got != want {
			t.Errorf("Retry-After %q: wait %s, want %s", header, got, want)
		}
	}
	in30 := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if got := retryWait(0, in30); got < 25*time.Second || got > 30*time.Second {
		t.Errorf("Retry-After 30 seconds from now: wait %s", got)
	}
}

// The admin routes keep a 404's detail through a function of their own, which shares the retries.
func TestPlatformAdminDoRetries(t *testing.T) {
	c, log, _ := retryServer(t, []retryAnswer{{status: 429}, {status: 200}})
	if _, err := c.platformAdminDo(t.Context(), http.MethodPost, "/admin/users/u/actions/grant_admin"); err != nil || len(log.all()) != 2 {
		t.Fatalf("err = %v after %d requests, want success on the second", err, len(log.all()))
	}
}

// A cancelled wait ends the retries.
func TestDoRetryStopsWithContext(t *testing.T) {
	c, log, _ := retryServer(t, []retryAnswer{{status: 429}})
	ctx, cancel := context.WithCancel(t.Context())
	c.sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	if _, err := c.do(ctx, http.MethodGet, "/x", nil); !errors.Is(err, context.Canceled) || len(log.all()) != 1 {
		t.Fatalf("err = %v after %d requests, want the cancellation after one", err, len(log.all()))
	}
}

// An answer that is no JSON:API error document can come from a gateway and repeat the request, so its text
// stays out of the error, and so does the request's query, which can hold an email address.
func TestErrorsNameTheRequestOnly(t *testing.T) {
	const path = "/admin/users?q=ops%40example.com"
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{400, "<html>secret-value</html>", "stackweaver: GET /admin/users: API error 400: Bad Request, without a readable explanation"},
		{520, `{"message":"secret-value"}`, "stackweaver: GET /admin/users: API error 520, without a readable explanation"},
		{403, `{"errors":[{"secret":"secret-value"}]}`, "stackweaver: GET /admin/users: API error 403: Forbidden, without a readable explanation"},
		{404, "<html>no route</html>", "stackweaver: GET /admin/users: API error 404: Not Found, without a readable explanation"},
		{422, `{"errors":[{"title":"Invalid","detail":"name is taken"}]}`, "stackweaver: API error 422: name is taken"},
	} {
		svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply { return platformTestReply{tc.status, tc.body} })
		if _, err := svc.client.platformAdminDo(t.Context(), http.MethodGet, path); err == nil || err.Error() != tc.want {
			t.Errorf("%d %s: error = %v, want %q", tc.status, tc.body, err, tc.want)
		}
	}

	c, err := NewClient(Config{BaseURL: "http://127.0.0.1:1", Token: "sw-test-bearer"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.do(t.Context(), http.MethodGet, path, nil)
	if err == nil || strings.Contains(err.Error(), "example.com") || !strings.Contains(err.Error(), "execute GET /admin/users: ") {
		t.Errorf("transport error = %v, want the request without its query", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.do(ctx, http.MethodGet, path, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled request = %v, want context.Canceled kept", err)
	}
}

// Only a 404 with an error document, as Stackweaver sends it, counts as an object that is gone. A gateway's
// page says nothing about it, and a resource that took it for a deletion would leave state and be created again.
func TestNotFoundNeedsAnErrorDocument(t *testing.T) {
	for body, gone := range map[string]bool{
		`{"errors":[{"status":"404","title":"Not Found","detail":"resource not found"}]}`: true,
		`{"errors":[{"status":"404","title":"Not Found"}]}`:                               true,
		"404 page not found":      false,
		"<html>Not Found</html>":  false,
		`{"message":"no route"}`:  false,
		`{"errors":["no route"]}`: false,
		`{"errors":[]}`:           false,
		"":                        false,
	} {
		svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply { return platformTestReply{404, body} })
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			_, err := svc.client.do(t.Context(), method, "/ansible/hosts/h-1", nil)
			if err == nil || errors.Is(err, ErrNotFound) != gone {
				t.Errorf("%s answered 404 %q: %v, want it to mean gone %t", method, body, err, gone)
			}
			if !gone && (err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "/ansible/hosts/h-1")) {
				t.Errorf("%s answered 404 %q: %v, want the status and the request", method, body, err)
			}
		}
	}
}

func TestAPIErrorIncludesDistinctDetails(t *testing.T) {
	const answer = `{"errors":[
		{"code":"launch-value-refused","title":"Conflict","detail":"The template does not prompt for limit."},
		{"code":"inventory-busy","detail":"The template does not prompt for tags.","meta":{"value":"private-value"}},
		{"detail":"The template does not prompt for limit."},
		{"title":"Conflict"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c, waits := newRetryTestClient(t, srv)
	_, err := c.do(t.Context(), http.MethodPatch, "/ansible/schedules/s1", nil)
	want := "stackweaver: API error 409: The template does not prompt for limit.\nThe template does not prompt for tags."
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	if len(*waits) != 0 {
		t.Errorf("retried %d times, want none because only the first code controls retries", len(*waits))
	}
}

func TestWriteNotFoundKeepsDetailAndMatchesErrNotFound(t *testing.T) {
	const detail = "Organization not found"
	const body = `{"errors":[{"status":"404","title":"Not Found","detail":"Organization not found"}]}`
	svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply { return platformTestReply{404, body} })

	// Reads keep returning bare ErrNotFound.
	_, err := svc.client.do(t.Context(), http.MethodGet, "/organizations/acme", nil)
	if err != ErrNotFound { //nolint:errorlint // This assertion requires the exact sentinel.
		t.Fatalf("GET 404 = %#v, want bare ErrNotFound", err)
	}

	// Writes keep the *APIError and its detail while still matching errors.Is(err, ErrNotFound).
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete} {
		var payload []byte
		if method != http.MethodDelete {
			payload = []byte(`{"data":{"type":"organizations","attributes":{}}}`)
		}
		_, err := svc.client.do(t.Context(), method, "/organizations/acme", payload)
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s 404: errors.Is(err, ErrNotFound) = false, err = %v", method, err)
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound || apiErr.Detail != detail {
			t.Errorf("%s 404: err = %#v, want *APIError with status 404 and detail %q", method, err, detail)
		}
		if err == nil || !strings.Contains(err.Error(), detail) {
			t.Errorf("%s 404: err.Error() = %v, want detail %q", method, err, detail)
		}
		if !Refused(err) {
			t.Errorf("%s 404: Refused(err) = false, want true", method)
		}
	}

	// Undocumented 404 on a write still does not match ErrNotFound.
	svcUndoc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply { return platformTestReply{404, "404 page not found"} })
	_, err = svcUndoc.client.do(t.Context(), http.MethodPatch, "/organizations/acme", []byte(`{}`))
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("PATCH undocumented 404 = %v, must not match ErrNotFound", err)
	}
}

func TestAPIErrorRedactsConfiguredToken(t *testing.T) {
	const sentinel = "sw-sentinel-token-9f8e7d6c5b4a"
	cases := []struct {
		name      string
		token     string
		status    int
		body      string
		call      func(ctx context.Context, c *Client) error
		wantParts []string
	}{
		{
			name:   "do detail",
			status: http.StatusForbidden,
			body:   `{"errors":[{"status":"403","title":"Forbidden","detail":"rejected Bearer ` + sentinel + ` for organization acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				return c.PatchAttributes(ctx, "/organizations/acme", "organizations", map[string]any{"registry-storage-limit": 1}, nil)
			},
			wantParts: []string{"rejected Bearer ", "[REDACTED]", " for organization acme"},
		},
		{
			name:   "short token in detail",
			token:  "sw!42",
			status: http.StatusForbidden,
			body:   `{"errors":[{"title":"Forbidden","detail":"rejected Bearer sw!42 for organization acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				return c.PatchAttributes(ctx, "/organizations/acme", "organizations", map[string]any{"registry-storage-limit": 1}, nil)
			},
			wantParts: []string{"rejected Bearer ", "[REDACTED]", " for organization acme"},
		},
		{
			name:   "do title without detail",
			status: http.StatusUnauthorized,
			body:   `{"errors":[{"status":"401","title":"bad credential ` + sentinel + ` on gateway"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := c.ReadAttributes(ctx, "/organizations/acme")
				return err
			},
			wantParts: []string{"bad credential ", "[REDACTED]", " on gateway"},
		},
		{
			name:   "platformAdminDoBody",
			status: http.StatusForbidden,
			body:   `{"errors":[{"status":"403","title":"Forbidden","detail":"admin denied token ` + sentinel + ` on route"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := NewPlatformService(c).ReadAdminOrganization(ctx, "acme")
				return err
			},
			wantParts: []string{"admin denied token ", "[REDACTED]", " on route"},
		},
		{
			name:   "registry ReadStorage",
			status: http.StatusForbidden,
			body:   `{"errors":[{"status":"403","title":"Forbidden","detail":"storage denied ` + sentinel + ` for acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := NewRegistryService(c).ReadStorage(ctx, "acme")
				return err
			},
			wantParts: []string{"storage denied ", "[REDACTED]", " for acme"},
		},
		{
			name:   "registry ListProviderVersions",
			status: http.StatusNotFound,
			body:   `{"errors":[{"status":"404","title":"Not Found","detail":"missing provider for ` + sentinel + ` in acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := NewRegistryService(c).ListProviderVersions(ctx, "acme", "private", "acme", "demo")
				return err
			},
			wantParts: []string{"missing provider for ", "[REDACTED]", " in acme"},
		},
		{
			name:   "organization usage",
			status: http.StatusForbidden,
			body:   `{"errors":[{"status":"403","title":"Forbidden","detail":"usage denied ` + sentinel + ` for acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := NewOrganizationUsageService(c).Read(ctx, "acme", "")
				return err
			},
			wantParts: []string{"usage denied ", "[REDACTED]", " for acme"},
		},
		{
			name:   "VCS connection scope",
			status: http.StatusConflict,
			body:   `{"errors":[{"status":"409","title":"Conflict","detail":"scope denied ` + sentinel + ` for acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := NewVCSConnectionScopeService(c).Read(ctx, "c1")
				return err
			},
			wantParts: []string{"scope denied ", "[REDACTED]", " for acme"},
		},
		{
			name:   "run creation",
			status: http.StatusUnprocessableEntity,
			body:   `{"errors":[{"status":"422","title":"Invalid","detail":"run denied ` + sentinel + ` for acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := c.CreateRun(ctx, tfe.RunCreateOptions{Workspace: &tfe.Workspace{ID: "ws-1"}})
				return err
			},
			wantParts: []string{"run denied ", "[REDACTED]", " for acme"},
		},
		{
			name:   "runner ReadHostedCapacity",
			status: http.StatusForbidden,
			body:   `{"errors":[{"status":"403","title":"Forbidden","detail":"capacity denied ` + sentinel + ` for acme"}]}`,
			call: func(ctx context.Context, c *Client) error {
				_, err := NewRunnerSettingsService(c).ReadHostedCapacity(ctx, "acme")
				return err
			},
			wantParts: []string{"capacity denied ", "[REDACTED]", " for acme"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := tc.token
			if token == "" {
				token = sentinel
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/vnd.api+json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			c, err := NewClient(Config{BaseURL: srv.URL, Token: token, HTTPClient: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			err = tc.call(t.Context(), c)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if strings.Contains(err.Error(), token) {
				t.Error("error leaked configured token")
			}
			for _, part := range tc.wantParts {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error missing %q", part)
				}
			}
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				if strings.Contains(apiErr.Detail, token) || strings.Contains(apiErr.Title, token) {
					t.Error("APIError fields leaked configured token")
				}
			}
		})
	}
}
