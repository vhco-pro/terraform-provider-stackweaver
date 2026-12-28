// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/go-tfe"
)

func TestCreateRunPreservesTransportError(t *testing.T) {
	cause := errors.New("connection refused")
	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, cause
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	client, err := NewClient(Config{
		BaseURL:    "https://example.invalid",
		Token:      "test-token",
		HTTPClient: &http.Client{Transport: transport},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CreateRun(t.Context(), tfe.RunCreateOptions{
		Variables: []*tfe.RunVariable{{Key: "tags", Value: `["a"]`}},
	})
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "execute POST /runs: connection refused") {
		t.Fatalf("CreateRun error = %v, want POST /runs context and the wrapped transport error", err)
	}
}

func TestRedactRunCreateErrorPreservesNotFound(t *testing.T) {
	err := redactRunCreateError(ErrNotFound, []*tfe.RunVariable{{Key: "tags", Value: `["a"]`}})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestRedactRunCreateErrorPreservesUndocumentedGatewayTimeout(t *testing.T) {
	apiErr := newAPIError(http.StatusGatewayTimeout, nil).during(http.MethodPost, "/runs")
	err := redactRunCreateError(apiErr, []*tfe.RunVariable{{Key: "tags", Value: `["a"]`}})
	if !errors.Is(err, apiErr) || err.Error() != apiErr.Error() {
		t.Fatalf("error = %v, want the original error %v", err, apiErr)
	}
}

func TestRedactRunCreateErrorSuppressesStringsWithEscapes(t *testing.T) {
	for _, tc := range []struct{ name, value, echo string }{
		{"quoted JSON escapes", `"p\u0026ss\u003cword"`, fmt.Sprintf("%q", `"p\u0026ss\u003cword"`)},
		{"escaped quote", `"p\"ssword"`, fmt.Sprintf("%q", `"p\"ssword"`)},
		{"escaped backslash", `"p\\ssword"`, fmt.Sprintf("%q", `"p\\ssword"`)},
		{"HTML characters", `"p&ss<word>"`, `"p\u0026ss\u003cword\u003e"`},
		{"line separator", "\"p\u2028ssword\"", `"p\u2028ssword"`},
		{"nonbreaking space in Go quote", "\"p\u00a0ssword\"", fmt.Sprintf("%q", "\"p\u00a0ssword\"")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			apiErr := &APIError{StatusCode: http.StatusUnprocessableEntity, Detail: "rejected value " + tc.echo}
			err := redactRunCreateError(apiErr, []*tfe.RunVariable{{Key: "password", Value: tc.value}})
			const want = `stackweaver: API error 422: run creation failed. The API error could contain sensitive values for "password". Check that each value is an HCL expression, for example jsonencode(...).`
			if err.Error() != want {
				t.Fatalf("error = %q, want %q", err, want)
			}
		})
	}
}

func TestRedactRunCreateErrorSuppressesReformattedNumbers(t *testing.T) {
	for _, tc := range []struct{ value, echo string }{
		{"0123", "123"},
		{"1.50", "1.5"},
		{"1e3", "1000"},
		{"-0", "0"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			apiErr := &APIError{StatusCode: http.StatusUnprocessableEntity, Detail: "rejected value " + tc.echo}
			err := redactRunCreateError(apiErr, []*tfe.RunVariable{{Key: "threshold", Value: tc.value}})
			var safe *APIError
			if !errors.As(err, &safe) || safe.StatusCode != apiErr.StatusCode ||
				strings.Contains(safe.Detail, tc.echo) || !strings.Contains(safe.Detail, `"threshold"`) {
				t.Fatalf("error = %v, want the API status and variable key without the echoed value", err)
			}
		})
	}
}
