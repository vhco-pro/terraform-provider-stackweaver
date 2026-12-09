// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newSelfSignedServer answers every request with 204, behind httptest's self-signed certificate.
func newSelfSignedServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "https://")
}

// TestNativeClientHonoursSSLSkipVerify pins that the native client verifies certificates the way
// the go-tfe client does: it skips verification when ssl_skip_verify is true or
// TFE_SSL_SKIP_VERIFY is true, and verifies otherwise.
func TestNativeClientHonoursSSLSkipVerify(t *testing.T) {
	cases := []struct {
		name      string
		insecure  bool
		env       string
		wantError bool
	}{
		{name: "ssl_skip_verify true", insecure: true},
		{name: "TFE_SSL_SKIP_VERIFY true", env: "true"},
		{name: "verification on", wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newSelfSignedServer(t)
			t.Setenv("TFE_SSL_SKIP_VERIFY", tc.env)
			c := newNativeClient(host, "t", tc.insecure)
			if c == nil {
				t.Fatal("newNativeClient returned nil for a configured host and token")
			}
			err := c.AnsiblePlaybooks.Delete(context.Background(), "pb-1")
			switch {
			case tc.wantError && err == nil:
				t.Fatal("a self-signed certificate was accepted with verification on")
			case tc.wantError && !strings.Contains(err.Error(), "certificate"):
				t.Fatalf("err = %v, want a certificate error", err)
			case !tc.wantError && err != nil:
				t.Fatalf("err = %v, want the request to reach the server", err)
			}
		})
	}
}
