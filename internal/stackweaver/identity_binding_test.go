// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
)

const identityBindingDoc = `{"data":{"id":"ib1","type":"identity-bindings","attributes":{
  "name":"azure","mechanism":"azure-workload-identity","service-account":"sw-jobs",
  "annotations":{"azure.workload.identity/client-id":"c1"},"per-job-sa":false,"reference":false,
  "declared-externally":false,"external-manager":"","object-present":null},
  "relationships":{"agent-pool":{"data":{"id":"pool1","type":"agent-pools"}}}}}`

func TestIdentityBindingDocuments(t *testing.T) {
	c, cs := newDocCaptureClient(t, identityBindingDoc)
	svc := NewIdentityBindingsService(c)
	b, err := svc.Create(context.Background(), "pool1", IdentityBindingOptions{
		Name: sp("azure"), Mechanism: sp("azure-workload-identity"), ServiceAccount: sp("sw-jobs"),
		Annotations: &map[string]string{"azure.workload.identity/client-id": "c1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	attrs := cs.last(t)
	if attrs["name"] != "azure" || attrs["service-account"] != "sw-jobs" {
		t.Errorf("create attributes = %v", attrs)
	}
	if b.AgentPoolID != "pool1" || b.Annotations["azure.workload.identity/client-id"] != "c1" || b.ObjectPresent != nil {
		t.Errorf("decoded = %+v", b)
	}
	if _, err := svc.Update(context.Background(), "ib1", IdentityBindingOptions{Annotations: &map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if got := cs.last(t); !reflect.DeepEqual(got, map[string]any{"annotations": map[string]any{}}) {
		t.Errorf("clearing update attributes = %v, want only an empty annotations object", got)
	}
}

// TestIdentityBindingListOrganizationReadsEveryPage pins D4's paging: the organization list is
// read at page[size]=100 until the pagination meta reports the last page.
func TestIdentityBindingListOrganizationReadsEveryPage(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		page := r.URL.Query().Get("page[number]")
		pages = append(pages, page+"/"+r.URL.Query().Get("page[size]"))
		n, _ := strconv.Atoi(page)
		doc := map[string]any{
			"data": []any{map[string]any{"id": "ib" + page, "type": "identity-bindings",
				"attributes": map[string]any{"name": "same", "agent-pool-name": "pool-" + page}}},
			"meta": map[string]any{"pagination": map[string]any{"current-page": n, "total-pages": 2, "next-page": map[bool]any{true: nil, false: n + 1}[n == 2]}},
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_ = json.NewEncoder(w).Encode(doc)
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewIdentityBindingsService(c).ListOrganization(context.Background(), "org")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pages, []string{"1/100", "2/100"}) {
		t.Errorf("pages requested = %v, want 1/100 and 2/100", pages)
	}
	if len(got) != 2 || got[0].AgentPoolName != "pool-1" || got[1].AgentPoolName != "pool-2" {
		t.Errorf("listed = %+v", got)
	}
}
