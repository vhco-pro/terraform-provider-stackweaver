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

// ErrNotFound is the sentinel returned by do when the API answers 404. Resources
// detect it (via errors.Is) to distinguish a deleted/absent resource from a real
// error, so Read can drop the resource from state instead of failing the plan.
var ErrNotFound = errors.New("stackweaver: resource not found")

// APIError is the typed error returned for a non-2xx (and non-404) response. It
// carries the HTTP status plus the decoded JSON:API error envelope when present.
type APIError struct {
	StatusCode int
	// Code is the JSON:API error code, such as inventory-busy, when the API sends one.
	Code   string
	Title  string
	Detail string
	// Body is the raw response body, retained for diagnostics when the payload
	// is not a recognizable JSON:API error envelope.
	Body string
}

// Error implements the error interface.
func (e *APIError) Error() string {
	switch {
	case e.Detail != "":
		return fmt.Sprintf("stackweaver: API error %d: %s", e.StatusCode, e.Detail)
	case e.Title != "":
		return fmt.Sprintf("stackweaver: API error %d: %s", e.StatusCode, e.Title)
	case e.Body != "":
		return fmt.Sprintf("stackweaver: API error %d: %s", e.StatusCode, e.Body)
	default:
		return fmt.Sprintf("stackweaver: API error %d", e.StatusCode)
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

// busyRetryWaits are the waits between the attempts of a request the API answered with the
// inventory busy 409: six attempts in all.
var busyRetryWaits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}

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

	c := &Client{
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		token:      cfg.Token,
		httpClient: httpClient,
		jsonapi:    &jsonAPICodec{},
		plain:      &plainJSONCodec{},
		sleep:      sleepContext,
	}

	c.AnsiblePlaybooks = &AnsiblePlaybooksService{client: c}

	return c, nil
}

// do executes an authenticated request against baseURL+apiPrefix+path. body is an
// already-encoded request body (nil for GET/DELETE). On success it returns the
// raw response body; callers decode it with the codec their endpoint uses. Error
// mapping: a 404 becomes ErrNotFound (so resources can detect deletion), any
// other non-2xx becomes an *APIError carrying the decoded error envelope.
//
// A 409 with the JSON:API error code inventory-busy, the API's client contract for a hand write that
// could not take the inventory's locks (CodeInventoryBusy in Stackweaver's hosts.go, #1165), is sent
// again, with the same body, after each wait in busyRetryWaits; any other 409 is returned at once.
// The final error keeps the API's detail.
func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		out, err := c.doOnce(ctx, method, path, body)
		var apiErr *APIError
		if attempt >= len(busyRetryWaits) || !errors.As(err, &apiErr) ||
			apiErr.StatusCode != http.StatusConflict || apiErr.Code != inventoryBusyCode {
			return out, err
		}
		if serr := c.sleep(ctx, busyRetryWaits[attempt]); serr != nil {
			return nil, serr
		}
	}
}

// doOnce sends one request; do adds the busy retry around it.
func (c *Client) doOnce(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	status, respBody, err := c.send(ctx, method, path, body)
	if err != nil {
		return nil, err
	}

	if status == http.StatusNotFound {
		return nil, ErrNotFound
	}

	if status < 200 || status >= 300 {
		return nil, newAPIError(status, respBody)
	}

	return respBody, nil
}

// send executes an authenticated request against baseURL+apiPrefix+path and returns the status
// and body of the response, whatever the status.
func (c *Client) send(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	url := c.baseURL + apiPrefix + path

	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return 0, nil, fmt.Errorf("stackweaver: build request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.api+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/vnd.api+json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("stackweaver: execute %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("stackweaver: read response body: %w", err)
	}

	return resp.StatusCode, respBody, nil
}

// newAPIError decodes the JSON:API error envelope ({"errors":[{...}]}) from body
// when possible, falling back to the raw body.
func newAPIError(status int, body []byte) *APIError {
	apiErr := &APIError{StatusCode: status, Body: strings.TrimSpace(string(body))}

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
		apiErr.Detail = env.Errors[0].Detail
	}

	return apiErr
}
