// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// workItemTestDoc is a work item resource object. placement is the placement object's JSON and
// rels the relationships object's JSON.
func workItemTestDoc(id, kind, extra, placement, rels string) string {
	return fmt.Sprintf(`{"id":%q,"type":"work-items","attributes":{"kind":%q,"status":"completed","triggered-by":"manual","image":"ghcr.io/acme/ansible:1","image-level":"platform","timeout-seconds":600,"commit":"abc123","error-message":"","queued-at":"2026-12-01T10:00:00Z","started-at":null,"finished-at":null,"created-at":"2026-12-01T09:59:59Z",%s"placement":%s},"relationships":%s}`,
		id, kind, extra, placement, rels)
}

const workItemTestPlacementNulls = `{"attempt":1,"driver":"container","placement-id":"ctr-1","image":"ghcr.io/acme/ansible:1","image-digest":"sha256:aa","image-level":"platform","identity-binding-id":null,"node":"","queue-reason":"","queue-cap":null,"queue-in-flight":null,"queue-position":null}`

const workItemTestPlacementQueued = `{"attempt":0,"driver":"","placement-id":"","image":"","image-digest":"","image-level":"","identity-binding-id":"ib-1","node":"","queue-reason":"hosted_capacity_cap","queue-cap":0,"queue-in-flight":3,"queue-position":2}`

const workItemTestRels = `{"organization":{"data":{"id":"org-1","type":"organizations"}},"inventory":{"data":{"id":"inv-1","type":"ansible-inventories"}}}`

func TestWorkItemDataSourceRead(t *testing.T) {
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 200, `{"data":` + workItemTestDoc("wi-1", "constructed_rebuild", `"output":"PLAY RECAP",`, workItemTestPlacementNulls, workItemTestRels) + `}`
	})
	st, diags := platformDataSourceRead(t, NewWorkItemDataSource(), c, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, "wi-1"),
	})
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/work-items/wi-1" {
		t.Fatalf("requests = %v", got)
	}
	for name, want := range map[string]string{
		"kind": "constructed_rebuild", "status": "completed", "triggered_by": "manual", "image": "ghcr.io/acme/ansible:1",
		"image_level": "platform", "commit": "abc123", "error_message": "", "output": "PLAY RECAP",
		"queued_at": "2026-12-01T10:00:00Z", "created_at": "2026-12-01T09:59:59Z",
		"organization_id": "org-1", "inventory_id": "inv-1", "agent_pool_id": "", "playbook_id": "",
		"inventory_source_id": "", "run_id": "",
	} {
		v := platformStateValue[types.String](t, st, path.Root(name))
		if v.IsNull() || v.ValueString() != want {
			t.Errorf("%s = %s, want %q", name, v, want)
		}
	}
	if v := platformStateValue[types.Int64](t, st, path.Root("timeout_seconds")); v.ValueInt64() != 600 {
		t.Errorf("timeout_seconds = %s", v)
	}
	for _, name := range []string{"started_at", "finished_at"} {
		if v := platformStateValue[types.String](t, st, path.Root(name)); !v.IsNull() {
			t.Errorf("%s = %s, want null as on the wire", name, v)
		}
	}
	p := path.Root("placement")
	if v := platformStateValue[types.String](t, st, p.AtName("driver")); v.ValueString() != "container" {
		t.Errorf("placement.driver = %s", v)
	}
	if v := platformStateValue[types.Int64](t, st, p.AtName("attempt")); v.ValueInt64() != 1 {
		t.Errorf("placement.attempt = %s", v)
	}
	if v := platformStateValue[types.String](t, st, p.AtName("identity_binding_id")); !v.IsNull() {
		t.Errorf("placement.identity_binding_id = %s, want null", v)
	}
	for _, name := range []string{"queue_cap", "queue_in_flight", "queue_position"} {
		if v := platformStateValue[types.Int64](t, st, p.AtName(name)); !v.IsNull() {
			t.Errorf("placement.%s = %s, want null, never 0", name, v)
		}
	}
}

func TestWorkItemDataSourceQueuedPlacementAndAbsentOutput(t *testing.T) {
	c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 200, `{"data":` + workItemTestDoc("wi-2", "playbook_snapshot", "", workItemTestPlacementQueued, `{"organization":{"data":{"id":"org-1","type":"organizations"}}}`) + `}`
	})
	st, diags := platformDataSourceRead(t, NewWorkItemDataSource(), c, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, "wi-2"),
	})
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if v := platformStateValue[types.String](t, st, path.Root("output")); !v.IsNull() {
		t.Errorf("output = %s, want null when the API sends none", v)
	}
	p := path.Root("placement")
	if v := platformStateValue[types.Int64](t, st, p.AtName("queue_cap")); v.IsNull() || v.ValueInt64() != 0 {
		t.Errorf("placement.queue_cap = %s, want 0 (unlimited), not null", v)
	}
	if v := platformStateValue[types.Int64](t, st, p.AtName("queue_position")); v.ValueInt64() != 2 {
		t.Errorf("placement.queue_position = %s", v)
	}
	if v := platformStateValue[types.String](t, st, p.AtName("queue_reason")); v.ValueString() != "hosted_capacity_cap" {
		t.Errorf("placement.queue_reason = %s", v)
	}
	if v := platformStateValue[types.String](t, st, p.AtName("identity_binding_id")); v.ValueString() != "ib-1" {
		t.Errorf("placement.identity_binding_id = %s", v)
	}
}

func TestWorkItemDataSourceSchema(t *testing.T) {
	s := platformDataSourceSchema(t, NewWorkItemDataSource())
	for _, k := range []string{"id", "kind", "status", "triggered_by", "image", "image_level", "timeout_seconds", "commit", "error_message", "output", "queued_at", "started_at", "finished_at", "created_at", "placement", "organization_id", "agent_pool_id", "playbook_id", "inventory_id", "inventory_source_id", "run_id"} {
		if _, ok := s.Attributes[k]; !ok {
			t.Errorf("the schema has no %q attribute", k)
		}
	}
}

// workItemAccFinished reports whether a work item status is final.
func workItemAccFinished(status string) bool {
	return status == "completed" || status == "failed" || status == "canceled"
}

// platformAccWaitFor polls check every five seconds until it returns true or timeout passes.
func platformAccWaitFor(t *testing.T, what string, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(5 * time.Second)
	}
}

// workItemAccSync creates a static inventory and a constructed inventory over it, requests the
// constructed inventory's sync, waits until the launcher finishes the work item, and returns its
// id. The inventories are deleted at the end of the test.
func workItemAccSync(t *testing.T, org string) string {
	t.Helper()
	input := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "inventories",
		map[string]any{"name": testAccName("wi-input")}, nil, "/ansible/inventories/%s")
	constructed := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "inventories",
		map[string]any{"name": testAccName("wi-constructed"), "inventory-type": "constructed", "input-inventory-ids": []string{input}},
		nil, "/ansible/inventories/%s")
	testAccAPI(t, http.MethodPost, "/ansible/inventories/"+constructed+"/actions/sync", nil)

	var id string
	platformAccWaitFor(t, "the constructed inventory's sync to finish", 10*time.Minute, func() bool {
		out := testAccAPI(t, http.MethodGet, "/organizations/"+org+"/work-items?page%5Bsize%5D=50", nil)
		items, _ := out["data"].([]any)
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			doc := map[string]any{"data": item}
			if testAccRelationshipID(doc, "inventory") != constructed {
				continue
			}
			status, _ := testAccAttribute(doc, "status").(string)
			if workItemAccFinished(status) {
				id, _ = item["id"].(string)
				return true
			}
		}
		return false
	})
	return id
}

// TestAccStackweaverWorkItemDataSources_basic proves the work item half of AC-06 on a slot with a
// launcher: after a constructed inventory's sync finishes, stackweaver_work_item reads its status
// and a placement with a driver, and stackweaver_work_items with limit = 1 returns the item the
// API lists first at the same moment.
func TestAccStackweaverWorkItemDataSources_basic(t *testing.T) {
	org := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0]
	id := workItemAccSync(t, org)
	item := "data.stackweaver_work_item.test"
	list := "data.stackweaver_work_items.test"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
data "stackweaver_work_item" "test" {
  id = %q
}

data "stackweaver_work_items" "test" {
  organization = %q
  limit        = 1
}
`, id, org),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(item, "kind", "constructed_rebuild"),
					tfresource.TestCheckResourceAttrSet(item, "placement.driver"),
					tfresource.TestCheckResourceAttrSet(item, "organization_id"),
					func(s *terraform.State) error {
						out := testAccAPI(t, http.MethodGet, "/work-items/"+id, nil)
						status, _ := testAccAttribute(out, "status").(string)
						return tfresource.TestCheckResourceAttr(item, "status", status)(s)
					},
					tfresource.TestCheckResourceAttr(list, "items.#", "1"),
					func(s *terraform.State) error {
						out := testAccAPI(t, http.MethodGet, "/organizations/"+org+"/work-items?page%5Bsize%5D=1", nil)
						items, _ := out["data"].([]any)
						if len(items) != 1 {
							return fmt.Errorf("the API lists %d work items on a page of one", len(items))
						}
						first, _ := items[0].(map[string]any)
						want, _ := first["id"].(string)
						return tfresource.TestCheckResourceAttr(list, "items.0.id", want)(s)
					},
				),
			},
		},
	})
}
