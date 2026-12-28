// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestAnsibleInventorySyncSchedulable pins #82: the inventory resource and data source read
// sync-schedulable.
func TestAnsibleInventorySyncSchedulable(t *testing.T) {
	ctx := context.Background()
	m, d := modelFromInventory(ctx, &stackweaver.AnsibleInventory{ID: "inv1", SyncSchedulable: new(true)}, modelStackweaverAnsibleInventory{})
	if d.HasError() || !m.SyncSchedulable.ValueBool() {
		t.Errorf("resource sync_schedulable = %v, %v; want true", m.SyncSchedulable, d)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/ansible/inventories/inv1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = io.WriteString(w, `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"repo","inventory-type":"vcs","sync-schedulable":true}}}`)
	}))
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ds := &dataSourceStackweaverAnsibleInventory{config: ConfiguredClient{Stackweaver: c}}
	var sr datasource.SchemaResponse
	ds.Schema(ctx, datasource.SchemaRequest{}, &sr)
	cfg := tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)}
	if d := cfg.SetAttribute(ctx, path.Root("id"), "inv1"); d.HasError() {
		t.Fatal(d)
	}
	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: sr.Schema}}
	ds.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(cfg)}, resp)
	var got modelStackweaverAnsibleInventoryDataSource
	if resp.Diagnostics.HasError() || resp.State.Get(ctx, &got).HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	if !got.SyncSchedulable.Equal(types.BoolValue(true)) || got.Name.ValueString() != "repo" || got.Type.ValueString() != "vcs" {
		t.Errorf("data source = %+v, want repo, vcs, sync_schedulable true", got)
	}
}

// TestAnsibleInventoryDataSourceProject pins #84 on the data source: project_id is the API's project
// relationship, null for an inventory without a project and on an API that does not report it.
func TestAnsibleInventoryDataSourceProject(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		rel  string
		want types.String
	}{
		"project":    {`"relationships":{"project":{"data":{"id":"prj-1","type":"projects"}}}`, types.StringValue("prj-1")},
		"no project": {`"relationships":{"project":{"data":null}}`, types.StringNull()},
		"older API":  {`"relationships":{}`, types.StringNull()},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/vnd.api+json")
				_, _ = io.WriteString(w, `{"data":{"id":"inv1","type":"ansible-inventories","attributes":{"name":"i","inventory-type":"static"},`+tc.rel+`}}`)
			}))
			t.Cleanup(srv.Close)
			c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			ds := &dataSourceStackweaverAnsibleInventory{config: ConfiguredClient{Stackweaver: c}}
			var sr datasource.SchemaResponse
			ds.Schema(ctx, datasource.SchemaRequest{}, &sr)
			cfg := tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)}
			if d := cfg.SetAttribute(ctx, path.Root("id"), "inv1"); d.HasError() {
				t.Fatal(d)
			}
			resp := &datasource.ReadResponse{State: tfsdk.State{Schema: sr.Schema}}
			ds.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(cfg)}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("read: %v", resp.Diagnostics)
			}
			var got types.String
			if d := resp.State.GetAttribute(ctx, path.Root("project_id"), &got); d.HasError() {
				t.Fatal(d)
			}
			if !got.Equal(tc.want) {
				t.Errorf("project_id = %s, want %s", got, tc.want)
			}
		})
	}
}
