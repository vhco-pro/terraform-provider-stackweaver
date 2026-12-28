// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

// Package stackweaver is the native API client for Stackweaver-only resources
// that have no terraform-provider-tfe equivalent (the Ansible surface, runners,
// VCS connections, ...). It mirrors go-tfe's house style: a Client holding an
// *http.Client + base URL + token, with one file per resource family exposing
// typed List/Create/Read/Update/Delete methods.
//
// The native API speaks JSON:API. The client carries a JSON:API codec, which
// unwraps a document's data, and a plain-JSON codec, which decodes a whole
// document when a caller needs its meta (the paged listings); each service
// method declares which it uses.
package stackweaver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// apiPrefix is the versioned API root every native endpoint hangs off. Service
// method paths are expressed relative to it (e.g. "/ansible/playbooks/:id").
const apiPrefix = "/api/v2"

// ErrNotImplemented is returned by scaffold service methods that have not been
// wired up yet. Native waves replace these with real implementations.
var ErrNotImplemented = errors.New("stackweaver: not implemented")

// ErrNotFound is the sentinel matched (via errors.Is) by a 404 with an error document
// (APIError.documented). Reads return ErrNotFound directly; writes return an *APIError that keeps
// the API's explanation and wraps ErrNotFound so callers checking errors.Is(err, ErrNotFound) keep
// working.
var ErrNotFound = errors.New("stackweaver: resource not found")

// APIError is the typed error returned for non-2xx responses (except documented 404 reads, which
// return ErrNotFound). It carries the HTTP status plus the decoded JSON:API error envelope when
// present.
type APIError struct {
	StatusCode int
	// Code is the JSON:API error code, such as inventory-busy, when the API sends one.
	Code   string
	Title  string
	Detail string
	// Request is the method and path of the refused request, without the query.
	Request string
	// notFound marks a documented 404 answer to a write so errors.Is matches ErrNotFound.
	notFound bool
}

// Unwrap lets errors.Is match ErrNotFound on a documented 404 returned by a write.
func (e *APIError) Unwrap() error {
	if e.notFound {
		return ErrNotFound
	}
	return nil
}

// Error implements the error interface.
func (e *APIError) Error() string {
	switch {
	case e.Detail != "":
		return fmt.Sprintf("stackweaver: API error %d: %s", e.StatusCode, e.Detail)
	case e.Title != "":
		return fmt.Sprintf("stackweaver: API error %d: %s", e.StatusCode, e.Title)
	default:
		// The body can repeat the request, sensitive values included, so it is not shown.
		status := strconv.Itoa(e.StatusCode)
		if text := http.StatusText(e.StatusCode); text != "" {
			status += ": " + text
		}
		return fmt.Sprintf("stackweaver: %s: API error %s, without a readable explanation", e.Request, status)
	}
}

// Config configures a native Stackweaver Client.
type Config struct {
	// BaseURL is the Stackweaver API base, e.g. "https://app.stackweaver.sh".
	BaseURL string
	// Token is the bearer/API token used to authenticate requests.
	Token string
	// HTTPClient is optional; a default client is used when nil.
	HTTPClient *http.Client
	// Sleep waits between the attempts of a retried request; it waits for real when nil. Tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Client is the native Stackweaver API client.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client

	// codecs. Each service method selects the codec its endpoint uses.
	jsonapi *jsonAPICodec
	plain   *plainJSONCodec

	// sleep waits d before a retry and returns the context's error if it ends first. Tests
	// replace it to record the waits.
	sleep func(ctx context.Context, d time.Duration) error

	// granted holds the ids of the users this client made or kept platform administrators, and
	// grantedMu orders those grants with the revokes (PlatformService).
	grantedMu sync.Mutex
	granted   map[string]bool

	// Services. One field per resource family (added over the native waves).
	AnsiblePlaybooks *AnsiblePlaybooksService
}

// inventoryBusyCode is the JSON:API error code of the 409 a hand write answers when a sync or another
// change holds the inventory; the API guarantees nothing was saved, so the request is safe to send
// again.
const inventoryBusyCode = "inventory-busy"

// retryWaits are the waits between the attempts of a request that is sent again (retryable): six attempts
// in all, whatever mix of answers it meets.
var retryWaits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}

// maxRetryAfter bounds a wait the API names in Retry-After.
const maxRetryAfter = time.Minute

// retryable reports whether an answer is worth another attempt. The API answers a 429 and the inventory
// busy 409 without having changed anything, so any method is sent again. A gateway's 502, 503 or 504 does
// not say whether the request was applied, so only a read is: a repeated delete could remove an object
// that another writer created at the same address meanwhile.
func retryable(method string, status int, body []byte) bool {
	switch status {
	case http.StatusTooManyRequests:
		return true
	case http.StatusConflict:
		return newAPIError(status, body).Code == inventoryBusyCode
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return method == http.MethodGet
	}
	return false
}

// retryWait is the wait before the attempt after attempt: as long as a Retry-After header asks, in
// seconds or as a date and at most maxRetryAfter, and never less than the attempt's own wait.
func retryWait(attempt int, retryAfter string) time.Duration {
	var asked time.Duration
	if retryAfter != "" && strings.Trim(retryAfter, "0123456789") == "" {
		// Out of range, ParseInt returns the largest value it can hold.
		seconds, _ := strconv.ParseInt(retryAfter, 10, 64)
		asked = time.Duration(min(seconds, int64(maxRetryAfter/time.Second))) * time.Second
	} else if at, err := http.ParseTime(retryAfter); err == nil {
		asked = time.Until(at)
	}
	return max(retryWaits[attempt], min(asked, maxRetryAfter))
}

// sleepContext waits d, or returns ctx's error when ctx ends first.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// NewClient constructs a native Stackweaver Client from cfg.
func NewClient(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, errors.New("stackweaver: BaseURL is required")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("stackweaver: Token is required")
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	sleep := cfg.Sleep
	if sleep == nil {
		sleep = sleepContext
	}

	c := &Client{
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		token:      cfg.Token,
		httpClient: httpClient,
		jsonapi:    &jsonAPICodec{},
		plain:      &plainJSONCodec{},
		sleep:      sleep,
	}

	c.AnsiblePlaybooks = &AnsiblePlaybooksService{client: c}

	return c, nil
}

// do executes an authenticated request against baseURL+apiPrefix+path. body is an
// already-encoded request body (nil for GET/DELETE). On success it returns the
// raw response body; callers decode it with the codec their endpoint uses. Error
// mapping: a 404 with an error document (APIError.documented) becomes ErrNotFound for reads and a
// documented *APIError wrapping ErrNotFound for writes; any other non-2xx becomes an *APIError
// carrying the decoded error envelope.
//
// send retries what is worth another attempt; the final error keeps the API's detail.
func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	status, respBody, err := c.send(ctx, method, path, body)
	if err != nil {
		return nil, err
	}

	if status < 200 || status >= 300 {
		apiErr := c.apiError(status, respBody, method, path)
		if status == http.StatusNotFound && apiErr.documented() {
			if method == http.MethodGet || method == http.MethodHead {
				return nil, ErrNotFound
			}
			apiErr.notFound = true
		}
		return nil, apiErr
	}

	return respBody, nil
}

// send executes an authenticated request against baseURL+apiPrefix+path and returns the status
// and body of the response, whatever the status. A request worth another attempt (retryable) is sent
// again with the same body, among them a hand write that could not take the inventory's locks, the 409
// with the code inventory-busy (CodeInventoryBusy in Stackweaver's hosts.go, #1165). The last answer is
// returned when the attempts run out.
func (c *Client) send(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	for attempt := 0; ; attempt++ {
		status, respBody, retryAfter, err := c.sendOnce(ctx, method, path, body)
		if err != nil || attempt >= len(retryWaits) || !retryable(method, status, respBody) {
			return status, respBody, err
		}
		if err := c.sleep(ctx, retryWait(attempt, retryAfter)); err != nil {
			return 0, nil, err
		}
	}
}

// sendOnce sends one request; send adds the retries around it. retryAfter is the Retry-After header.
func (c *Client) sendOnce(ctx context.Context, method, path string, body []byte) (status int, respBody []byte, retryAfter string, err error) {
	url := c.baseURL + apiPrefix + path

	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return 0, nil, "", fmt.Errorf("stackweaver: build request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.api+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/vnd.api+json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// url.Error repeats the whole address; its cause says what went wrong.
		var urlErr *neturl.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return 0, nil, "", fmt.Errorf("stackweaver: execute %s: %w", requestLabel(method, path), err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err = io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, "", fmt.Errorf("stackweaver: read response body: %w", err)
	}

	return resp.StatusCode, respBody, resp.Header.Get("Retry-After"), nil
}

// documented reports whether the answer has a readable JSON:API error. Stackweaver handlers
// send one. Gateway pages and unknown routes may return something else.
func (e *APIError) documented() bool {
	return e.Title != "" || e.Detail != ""
}

// Refused reports whether err shows that a request had no effect: a 4xx with an error document, the
// 404 that becomes ErrNotFound included. After any other error the outcome is unknown.
func Refused(err error) bool {
	var apiErr *APIError
	return errors.Is(err, ErrNotFound) ||
		errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 && apiErr.documented()
}

// requestLabel names a request in an error, without its query, which can hold an email address.
func requestLabel(method, path string) string {
	path, _, _ = strings.Cut(path, "?")
	return method + " " + path
}

// during records the request that e refused.
func (e *APIError) during(method, path string) *APIError {
	e.Request = requestLabel(method, path)
	return e
}

const redactedToken = "[REDACTED]"

// redactToken removes the configured bearer token and its trimmed form as sent by HTTP.
func redactToken(s, token string) string {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return s
	}
	if trimmed != token {
		return strings.NewReplacer(token, redactedToken, trimmed, redactedToken).Replace(s)
	}
	return strings.ReplaceAll(s, token, redactedToken)
}

// apiError decodes a non-2xx response into an *APIError for method and path, redacting the
// client's configured token from every field formatted into errors.
func (c *Client) apiError(status int, body []byte, method, path string) *APIError {
	apiErr := newAPIError(status, body).during(method, path)
	apiErr.Detail = redactToken(apiErr.Detail, c.token)
	apiErr.Title = redactToken(apiErr.Title, c.token)
	apiErr.Code = redactToken(apiErr.Code, c.token)
	apiErr.Request = redactToken(apiErr.Request, c.token)
	return apiErr
}

// newAPIError decodes the JSON:API error envelope ({"errors":[{...}]}) from body when possible; any
// other body leaves only the status. It keeps the first code and title and the distinct human-readable
// details, because the raw body and error metadata may contain request values.
func newAPIError(status int, body []byte) *APIError {
	apiErr := &APIError{StatusCode: status}

	var env struct {
		Errors []struct {
			Code   string `json:"code"`
			Title  string `json:"title"`
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &env); err == nil && len(env.Errors) > 0 {
		apiErr.Code = env.Errors[0].Code
		apiErr.Title = env.Errors[0].Title
		var details []string
		seen := make(map[string]bool)
		for _, item := range env.Errors {
			detail := strings.TrimSpace(item.Detail)
			if detail != "" && !seen[detail] {
				details = append(details, detail)
				seen[detail] = true
			}
		}
		apiErr.Detail = strings.Join(details, "\n")
	}

	return apiErr
}
