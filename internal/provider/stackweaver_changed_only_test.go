// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// testChangedOnlyUpdate runs res's Update from a state holding attrs to a plan that changes only
// description, against a server that answers every request with response, and returns the attribute
// keys each PATCH sent and the state written.
func testChangedOnlyUpdate(t *testing.T, res fwresource.Resource, attrs map[string]any, response string) ([][]string, tfsdk.State) {
	t.Helper()
	ctx := context.Background()
	var sent [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPatch {
			var in struct {
				Data struct {
					Attributes map[string]any `json:"attributes"`
				} `json:"data"`
			}
			_ = json.Unmarshal(b, &in)
			var keys []string
			for k := range in.Data.Attributes {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			sent = append(sent, keys)
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	res.(fwresource.ResourceWithConfigure).Configure(ctx, fwresource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &fwresource.ConfigureResponse{})
	var sr fwresource.SchemaResponse
	res.Schema(ctx, fwresource.SchemaRequest{}, &sr)
	value := func(description string) tfsdk.State {
		st := tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)}
		for k, v := range attrs {
			if d := st.SetAttribute(ctx, path.Root(k), v); d.HasError() {
				t.Fatal(d)
			}
		}
		if d := st.SetAttribute(ctx, path.Root("description"), description); d.HasError() {
			t.Fatal(d)
		}
		return st
	}
	state, plan := value("old"), value("new")
	resp := &fwresource.UpdateResponse{State: state}
	res.Update(ctx, fwresource.UpdateRequest{
		Plan: tfsdk.Plan(plan), State: state,
		Config: tfsdk.Config{Schema: sr.Schema, Raw: plan.Raw},
	}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return sent, resp.State
}

// TestJobTemplateUpdateSendsOnlyChanged pins #63: a description edit sends only description, not the
// configured, unchanged name, limit or retention_days, and the state keeps the planned name although the
// response carries another writer's.
func TestJobTemplateUpdateSendsOnlyChanged(t *testing.T) {
	const resp = `{"data":{"id":"jt-1","type":"ansible-job-templates","attributes":{"name":"renamed by another writer","description":"new","limit":"db","retention-days":30,"forks":5,"verbosity":0,"enabled":true,"timeout-seconds":0,"job-slice-count":1}}}`
	sent, st := testChangedOnlyUpdate(t, NewAnsibleJobTemplateResource(), map[string]any{
		"id": "jt-1", "organization": "acme", "name": "deploy", "limit": "web", "retention_days": int64(30),
		"playbook_id": "2a3b4c5d-6e7f-4801-9234-56789abcdef0", "inventory_id": "6f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f",
		"forks": int64(5), "verbosity": int64(0), "enabled": true, "timeout_seconds": int64(0), "job_slice_count": int64(1),
	}, resp)
	if !reflect.DeepEqual(sent, [][]string{{"description"}}) {
		t.Errorf("PATCH attributes = %v, want only description", sent)
	}
	var name, limit string
	st.GetAttribute(context.Background(), path.Root("name"), &name)
	st.GetAttribute(context.Background(), path.Root("limit"), &limit)
	if name != "deploy" || limit != "web" {
		t.Errorf("state name %q limit %q, want the planned deploy and web", name, limit)
	}
}

// TestInventoryUpdateSendsOnlyChanged pins #63 for inventories.
func TestInventoryUpdateSendsOnlyChanged(t *testing.T) {
	const resp = `{"data":{"id":"inv-1","type":"ansible-inventories","attributes":{"name":"renamed by another writer","description":"new","inventory-type":"static","source":"other","variables":{}}}}`
	sent, st := testChangedOnlyUpdate(t, NewAnsibleInventoryResource(), map[string]any{
		"id": "inv-1", "organization": "acme", "name": "prod", "type": "static", "source": "plugin",
	}, resp)
	if !reflect.DeepEqual(sent, [][]string{{"description"}}) {
		t.Errorf("PATCH attributes = %v, want only description", sent)
	}
	var name, source string
	st.GetAttribute(context.Background(), path.Root("name"), &name)
	st.GetAttribute(context.Background(), path.Root("source"), &source)
	if name != "prod" || source != "plugin" {
		t.Errorf("state name %q source %q, want the planned prod and plugin", name, source)
	}
}
