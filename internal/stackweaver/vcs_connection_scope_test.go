// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type vcsScopeTestRequest struct {
	method string
	path   string
	body   string
}

func newVCSScopeTestService(t *testing.T, handler func(r *http.Request, body string) (int, string)) (*VCSConnectionScopeService, *[]vcsScopeTestRequest) {
	t.Helper()
	var mu sync.Mutex
	var reqs []vcsScopeTestRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, vcsScopeTestRequest{method: r.Method, path: r.URL.RequestURI(), body: string(raw)})
		mu.Unlock()
		status, resp := handler(r, string(raw))
		w.Header().Set("Content-Type", "application/vnd.api+json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return NewVCSConnectionScopeService(c), &reqs
}

func TestVCSConnectionScopeRead(t *testing.T) {
	const connID = "6e7f8091-a2b3-4c4d-9e5f-000000000001"
	const proj1 = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
	const proj2 = "1c6d8b3f-4a5e-4f2b-8d9c-8e7f6a5b4c3d"
	yes, no := true, false

	for name, tc := range map[string]struct {
		body string
		want VCSConnectionScope
	}{
		"organization scoped with empty projects": {
			body: `{"data":{"id":"` + connID + `","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","organization-scoped":true},"relationships":{"allowed-projects":{"data":[],"meta":{"total":0}}}}}`,
			want: VCSConnectionScope{ID: connID, OrganizationScoped: &yes, ProjectIDs: []string{}},
		},
		"limited to two projects": {
			body: `{"data":{"id":"` + connID + `","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","organization-scoped":false},"relationships":{"allowed-projects":{"data":[{"id":"` + proj1 + `","type":"projects"},{"id":"` + proj2 + `","type":"projects"}],"meta":{"total":2}}}}}`,
			want: VCSConnectionScope{ID: connID, OrganizationScoped: &no, ProjectIDs: []string{proj1, proj2}},
		},
		"older API without scope members": {
			body: `{"data":{"id":"` + connID + `","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme"}}}`,
			want: VCSConnectionScope{ID: connID, OrganizationScoped: nil, ProjectIDs: nil},
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, reqs := newVCSScopeTestService(t, func(*http.Request, string) (int, string) {
				return http.StatusOK, tc.body
			})
			got, err := svc.Read(context.Background(), connID)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if len(*reqs) != 1 || (*reqs)[0].method != http.MethodGet || (*reqs)[0].path != "/api/v2/vcs-connections/"+connID {
				t.Fatalf("requests = %+v", *reqs)
			}
			if !reflect.DeepEqual(*got, tc.want) {
				t.Errorf("got %+v, want %+v", *got, tc.want)
			}
		})
	}
}

func TestVCSConnectionScopeUpdateRequestShape(t *testing.T) {
	const connID = "6e7f8091-a2b3-4c4d-9e5f-000000000001"
	const proj1 = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
	const proj2 = "1c6d8b3f-4a5e-4f2b-8d9c-8e7f6a5b4c3d"
	yes, no := true, false

	for name, tc := range map[string]struct {
		opts     VCSConnectionScopeOptions
		wantBody string
	}{
		"both scope and sorted projects": {
			opts:     VCSConnectionScopeOptions{OrganizationScoped: &no, ProjectIDs: []string{proj2, proj1}},
			wantBody: `{"data":{"attributes":{"organization-scoped":false},"relationships":{"allowed-projects":{"data":[{"type":"projects","id":"` + proj1 + `"},{"type":"projects","id":"` + proj2 + `"}]}},"type":"vcs-connections"}}`,
		},
		"organization scoped only omits relationships": {
			opts:     VCSConnectionScopeOptions{OrganizationScoped: &yes},
			wantBody: `{"data":{"attributes":{"organization-scoped":true},"type":"vcs-connections"}}`,
		},
		"empty non-nil projects sends empty relationship data": {
			opts:     VCSConnectionScopeOptions{OrganizationScoped: &no, ProjectIDs: []string{}},
			wantBody: `{"data":{"attributes":{"organization-scoped":false},"relationships":{"allowed-projects":{"data":[]}},"type":"vcs-connections"}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, reqs := newVCSScopeTestService(t, func(*http.Request, string) (int, string) {
				return http.StatusOK, `{"data":{"id":"` + connID + `","type":"vcs-connections","attributes":{"organization-scoped":true},"relationships":{"allowed-projects":{"data":[],"meta":{"total":0}}}}}`
			})
			if _, err := svc.Update(context.Background(), connID, tc.opts); err != nil {
				t.Fatalf("Update: %v", err)
			}
			if len(*reqs) != 1 || (*reqs)[0].method != http.MethodPatch || (*reqs)[0].path != "/api/v2/vcs-connections/"+connID {
				t.Fatalf("requests = %+v", *reqs)
			}
			var gotObj, wantObj any
			if err := json.Unmarshal([]byte((*reqs)[0].body), &gotObj); err != nil {
				t.Fatalf("invalid sent json %q: %v", (*reqs)[0].body, err)
			}
			if err := json.Unmarshal([]byte(tc.wantBody), &wantObj); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotObj, wantObj) {
				t.Errorf("sent body = %s\nwant body = %s", (*reqs)[0].body, tc.wantBody)
			}
		})
	}
}

func TestVCSConnectionScopeErrors(t *testing.T) {
	const connID = "6e7f8091-a2b3-4c4d-9e5f-000000000001"
	no := false

	t.Run("documented 404 on Read and Update matches ErrNotFound and keeps detail", func(t *testing.T) {
		svc, _ := newVCSScopeTestService(t, func(*http.Request, string) (int, string) {
			return http.StatusNotFound, `{"errors":[{"status":"404","title":"Not Found","detail":"VCS connection not found"}]}`
		})
		_, err := svc.Read(context.Background(), connID)
		if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "VCS connection not found") {
			t.Errorf("Read 404 err = %v, want ErrNotFound with detail", err)
		}
		_, err = svc.Update(context.Background(), connID, VCSConnectionScopeOptions{OrganizationScoped: &no})
		if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "VCS connection not found") {
			t.Errorf("Update 404 err = %v, want ErrNotFound with detail", err)
		}
	})

	t.Run("undocumented 404 is not ErrNotFound", func(t *testing.T) {
		svc, _ := newVCSScopeTestService(t, func(*http.Request, string) (int, string) {
			return http.StatusNotFound, `<html>404 Not Found</html>`
		})
		_, err := svc.Read(context.Background(), connID)
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("undocumented 404 err = %v, want non-ErrNotFound error", err)
		}
	})

	t.Run("403 and 422 keep API detail", func(t *testing.T) {
		for _, tc := range []struct {
			status int
			detail string
		}{
			{http.StatusForbidden, "managing VCS connections requires manage-vcs-settings permission"},
			{http.StatusUnprocessableEntity, "project 00000000-0000-0000-0000-000000000099 does not exist in this organization"},
		} {
			svc, _ := newVCSScopeTestService(t, func(*http.Request, string) (int, string) {
				return tc.status, `{"errors":[{"status":"` + http.StatusText(tc.status) + `","title":"Error","detail":"` + tc.detail + `"}]}`
			})
			_, err := svc.Update(context.Background(), connID, VCSConnectionScopeOptions{OrganizationScoped: &no})
			if err == nil || !strings.Contains(err.Error(), tc.detail) {
				t.Errorf("status %d err = %v, want detail %q", tc.status, err, tc.detail)
			}
		}
	})

	t.Run("409 conflict keeps detail and formats counts and users without retrying", func(t *testing.T) {
		svc, reqs := newVCSScopeTestService(t, func(*http.Request, string) (int, string) {
			return http.StatusConflict, `{
				"errors":[{"status":"409","title":"Conflict","detail":"VCS connection is still used outside the proposed scope"}],
				"meta":{
					"counts":{"workspaces":1},
					"users":[{"id":"ws-1","kind":"workspace","name":"prod","project":{"id":"p-other","name":"other"}}]
				}
			}`
		})
		_, err := svc.Update(context.Background(), connID, VCSConnectionScopeOptions{OrganizationScoped: &no, ProjectIDs: []string{}})
		if len(*reqs) != 1 {
			t.Fatalf("409 was retried: %d requests", len(*reqs))
		}
		if err == nil {
			t.Fatal("expected error for 409")
		}
		for _, want := range []string{"VCS connection is still used outside the proposed scope", "workspaces: 1", "workspace prod"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("409 err = %q, want substring %q", err.Error(), want)
			}
		}
	})
}
