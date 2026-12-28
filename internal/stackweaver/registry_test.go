// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func newRegistryTestService(t *testing.T, route func(r *http.Request) platformTestReply) (*RegistryService, *platformTestServer) {
	t.Helper()
	ts := &platformTestServer{route: route}
	srv := httptest.NewServer(ts)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return NewRegistryService(c), ts
}

func i64ptr(v int64) *int64 { return &v }

func TestRegistryReadStorage(t *testing.T) {
	svc, ts := newRegistryTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{200, `{"data":{"id":"org-uuid-1","type":"registry-storage","attributes":{
  "used-bytes":1048576,"removing-bytes":4096,"limit-bytes":53687091200,"limit-level":"deployment"}}}`}
	})

	st, err := svc.ReadStorage(context.Background(), "acme")
	if err != nil {
		t.Fatalf("ReadStorage: %v", err)
	}
	want := RegistryStorage{
		ID:            "org-uuid-1",
		UsedBytes:     i64ptr(1048576),
		RemovingBytes: i64ptr(4096),
		LimitBytes:    i64ptr(53687091200),
		LimitLevel:    "deployment",
	}
	if !reflect.DeepEqual(*st, want) {
		t.Fatalf("storage = %+v, want %+v", *st, want)
	}
	if got := ts.seen(); len(got) != 1 || got[0] != "GET /api/v2/organizations/acme/registry/storage" {
		t.Fatalf("requests = %v", got)
	}
}

func TestRegistryReadStorageMissingNullAndZero(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attrs   string
		wantNil bool
	}{
		{"missing", `"limit-level":"deployment"`, true},
		{"null", `"used-bytes":null,"removing-bytes":null,"limit-bytes":null,"limit-level":"deployment"`, true},
		{"zero", `"used-bytes":0,"removing-bytes":0,"limit-bytes":0,"limit-level":"deployment"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newRegistryTestService(t, func(*http.Request) platformTestReply {
				return platformTestReply{200, `{"data":{"id":"org-uuid-1","type":"registry-storage","attributes":{` + tc.attrs + `}}}`}
			})
			st, err := svc.ReadStorage(context.Background(), "acme")
			if err != nil {
				t.Fatalf("ReadStorage: %v", err)
			}
			for name, p := range map[string]*int64{
				"UsedBytes":     st.UsedBytes,
				"RemovingBytes": st.RemovingBytes,
				"LimitBytes":    st.LimitBytes,
			} {
				if tc.wantNil {
					if p != nil {
						t.Errorf("%s = %d, want nil", name, *p)
					}
				} else {
					if p == nil || *p != 0 {
						t.Errorf("%s = %v, want pointer to 0", name, p)
					}
				}
			}
		})
	}
}

func TestRegistryReadStorageErrors(t *testing.T) {
	for status, detail := range map[int]string{
		http.StatusForbidden:           "You are not a member of this organization",
		http.StatusNotFound:            "Organization not found",
		http.StatusConflict:            "Organization is pending deletion",
		http.StatusUnprocessableEntity: "Invalid organization name",
	} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			svc, _ := newRegistryTestService(t, func(*http.Request) platformTestReply {
				return platformTestReply{status, fmt.Sprintf(`{"errors":[{"status":"%d","title":"%s","detail":%q}]}`, status, http.StatusText(status), detail)}
			})
			_, err := svc.ReadStorage(context.Background(), "acme")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != status {
				t.Fatalf("err = %v, want *APIError with status %d", err, status)
			}
			if !strings.Contains(err.Error(), detail) {
				t.Errorf("err %q does not contain %q", err.Error(), detail)
			}
		})
	}
}

func TestRegistryListProviderVersionsEveryPage(t *testing.T) {
	vDoc := func(id, version, keyID string, size int64) string {
		return fmt.Sprintf(`{"id":%q,"type":"registry-provider-versions","attributes":{
  "version":%q,"key-id":%q,"protocols":["5.0","6.0"],"shasums-uploaded":true,"shasums-sig-uploaded":true,
  "size-bytes":%d,"created-at":"2026-12-20T10:00:00Z","updated-at":"2026-12-20T10:05:00Z"}}`, id, version, keyID, size)
	}
	svc, ts := newRegistryTestService(t, func(r *http.Request) platformTestReply {
		if r.URL.Query().Get("page[number]") == "2" {
			return platformTestReply{200, `{"data":[` + vDoc("v-2", "1.1.0", "KEY2", 2048) + `],"meta":` + platformPageMeta(2, 100, 2, "null") + `}`}
		}
		return platformTestReply{200, `{"data":[` + vDoc("v-1", "1.0.0", "KEY1", 1024) + `],"meta":` + platformPageMeta(1, 100, 2, "2") + `}`}
	})

	versions, err := svc.ListProviderVersions(context.Background(), "acme", "private", "acme", "demo")
	if err != nil {
		t.Fatalf("ListProviderVersions: %v", err)
	}
	want := []RegistryProviderVersion{
		{
			ID: "v-1", Version: "1.0.0", KeyID: "KEY1", Protocols: []string{"5.0", "6.0"},
			ShasumsUploaded: true, ShasumsSigUploaded: true, SizeBytes: i64ptr(1024),
			CreatedAt: "2026-12-20T10:00:00Z", UpdatedAt: "2026-12-20T10:05:00Z",
		},
		{
			ID: "v-2", Version: "1.1.0", KeyID: "KEY2", Protocols: []string{"5.0", "6.0"},
			ShasumsUploaded: true, ShasumsSigUploaded: true, SizeBytes: i64ptr(2048),
			CreatedAt: "2026-12-20T10:00:00Z", UpdatedAt: "2026-12-20T10:05:00Z",
		},
	}
	if len(versions) != len(want) {
		t.Fatalf("got %d versions, want %d", len(versions), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(*versions[i], want[i]) {
			t.Errorf("version %d = %+v, want %+v", i, *versions[i], want[i])
		}
	}
	wantReqs := []string{
		"GET /api/v2/organizations/acme/registry-providers/private/acme/demo/versions?page%5Bnumber%5D=1&page%5Bsize%5D=100",
		"GET /api/v2/organizations/acme/registry-providers/private/acme/demo/versions?page%5Bnumber%5D=2&page%5Bsize%5D=100",
	}
	if got := ts.seen(); strings.Join(got, "\n") != strings.Join(wantReqs, "\n") {
		t.Errorf("requests =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantReqs, "\n"))
	}
}

func TestRegistryListProviderVersionsSizeBytesMissingNullAndZero(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sizeAttr string
		wantNil  bool
	}{
		{"missing", "", true},
		{"null", `,"size-bytes":null`, true},
		{"zero", `,"size-bytes":0`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newRegistryTestService(t, func(*http.Request) platformTestReply {
				return platformTestReply{200, `{"data":[{"id":"v-1","type":"registry-provider-versions","attributes":{
  "version":"1.0.0","key-id":"KEY1","protocols":["5.0"],"shasums-uploaded":true,"shasums-sig-uploaded":true` + tc.sizeAttr + `,
  "created-at":"2026-12-20T10:00:00Z","updated-at":"2026-12-20T10:05:00Z"}}],"meta":` + platformPageMeta(1, 100, 1, "null") + `}`}
			})
			versions, err := svc.ListProviderVersions(context.Background(), "acme", "private", "acme", "demo")
			if err != nil {
				t.Fatalf("ListProviderVersions: %v", err)
			}
			if len(versions) != 1 {
				t.Fatalf("got %d versions, want 1", len(versions))
			}
			if tc.wantNil {
				if versions[0].SizeBytes != nil {
					t.Errorf("SizeBytes = %d, want nil", *versions[0].SizeBytes)
				}
			} else {
				if versions[0].SizeBytes == nil || *versions[0].SizeBytes != 0 {
					t.Errorf("SizeBytes = %v, want pointer to 0", versions[0].SizeBytes)
				}
			}
		})
	}
}

func TestRegistryListProviderVersionsErrors(t *testing.T) {
	for status, detail := range map[int]string{
		http.StatusForbidden:           "You are not a member of this organization",
		http.StatusNotFound:            "Registry provider not found",
		http.StatusConflict:            "Provider is being deleted",
		http.StatusUnprocessableEntity: "Invalid registry name",
	} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			svc, _ := newRegistryTestService(t, func(*http.Request) platformTestReply {
				return platformTestReply{status, fmt.Sprintf(`{"errors":[{"status":"%d","title":"%s","detail":%q}]}`, status, http.StatusText(status), detail)}
			})
			_, err := svc.ListProviderVersions(context.Background(), "acme", "private", "acme", "demo")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != status {
				t.Fatalf("err = %v, want *APIError with status %d", err, status)
			}
			if !strings.Contains(err.Error(), detail) {
				t.Errorf("err %q does not contain %q", err.Error(), detail)
			}
		})
	}
}
