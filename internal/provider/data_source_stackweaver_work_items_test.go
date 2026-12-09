// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// workItemListTestAPI serves an organization's work items newest first, ids wi-0 (newest) to
// wi-<total-1>, in pages of page[size]. kindOf names each item's kind; repeat, when set, makes
// page 2 start with the last item of page 1, as a new item arriving between the reads does.
func workItemListTestAPI(total int, kindOf func(i int) string, repeat bool) func(r *http.Request) (int, string) {
	return func(r *http.Request) (int, string) {
		number, _ := strconv.Atoi(r.URL.Query().Get("page[number]"))
		size, _ := strconv.Atoi(r.URL.Query().Get("page[size]"))
		start := (number - 1) * size
		if repeat && number > 1 {
			start--
		}
		var docs []string
		for i := start; i < start+size && i < total; i++ {
			docs = append(docs, workItemTestDoc("wi-"+strconv.Itoa(i), kindOf(i), "", workItemTestPlacementNulls, workItemTestRels))
		}
		next := "null"
		if number*size < total {
			next = strconv.Itoa(number + 1)
		}
		return 200, fmt.Sprintf(`{"data":[%s],"meta":{"pagination":{"current-page":%d,"page-size":%d,"next-page":%s,"total-count":%d}}}`,
			strings.Join(docs, ","), number, size, next, total)
	}
}

func workItemListTestConfig(limit int64, kind string) map[string]tftypes.Value {
	config := map[string]tftypes.Value{}
	if limit > 0 {
		config["limit"] = tftypes.NewValue(tftypes.Number, limit)
	}
	if kind != "" {
		config["kind"] = tftypes.NewValue(tftypes.String, kind)
	}
	return config
}

func TestWorkItemsDataSourceSchema(t *testing.T) {
	s := platformDataSourceSchema(t, NewWorkItemsDataSource())
	for _, k := range []string{"id", "organization", "kind", "limit", "items"} {
		if _, ok := s.Attributes[k]; !ok {
			t.Errorf("the schema has no %q attribute", k)
		}
	}
	keys := platformListNestedKeys(t, s, "items")
	if keys["output"] {
		t.Error("items carries output, which the list does not send")
	}
	for _, k := range []string{"id", "kind", "status", "triggered_by", "image", "image_level", "timeout_seconds", "commit", "error_message", "queued_at", "started_at", "finished_at", "created_at", "placement", "organization_id", "agent_pool_id", "playbook_id", "inventory_id", "inventory_source_id", "run_id"} {
		if !keys[k] {
			t.Errorf("items has no %q attribute", k)
		}
	}
	if _, ok := s.Attributes["limit"].(dsschema.Int64Attribute); !ok {
		t.Error("limit is not an int64 attribute")
	}
}

func TestWorkItemsDataSourceWindow(t *testing.T) {
	c, api := newPlatformDataTestClient(t, workItemListTestAPI(500, func(int) string { return "configuration_snapshot" }, false))
	st, diags := platformDataSourceRead(t, NewWorkItemsDataSource(), c, workItemListTestConfig(150, ""))
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 2 {
		t.Fatalf("requests = %v, want exactly two pages for limit 150", got)
	}
	items := platformStateValue[types.List](t, st, path.Root("items"))
	if n := len(items.Elements()); n != 150 {
		t.Fatalf("items = %d, want 150", n)
	}
	if v := platformStateValue[types.String](t, st, path.Root("items").AtListIndex(0).AtName("id")); v.ValueString() != "wi-0" {
		t.Errorf("items[0].id = %s, want the newest", v)
	}
	if v := platformStateValue[types.String](t, st, path.Root("organization")); v.ValueString() != "acme" {
		t.Errorf("organization = %s, want the provider default", v)
	}
	item0 := path.Root("items").AtListIndex(0)
	if v := platformStateValue[types.String](t, st, item0.AtName("started_at")); !v.IsNull() {
		t.Errorf("items[0].started_at = %s, want null", v)
	}
	if v := platformStateValue[types.Int64](t, st, item0.AtName("placement").AtName("queue_cap")); !v.IsNull() {
		t.Errorf("items[0].placement.queue_cap = %s, want null", v)
	}
	if v := platformStateValue[types.String](t, st, item0.AtName("inventory_id")); v.ValueString() != "inv-1" {
		t.Errorf("items[0].inventory_id = %s", v)
	}
}

func TestWorkItemsDataSourceDefaultLimit(t *testing.T) {
	c, api := newPlatformDataTestClient(t, workItemListTestAPI(500, func(int) string { return "configuration_snapshot" }, false))
	st, diags := platformDataSourceRead(t, NewWorkItemsDataSource(), c, workItemListTestConfig(0, ""))
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 1 {
		t.Fatalf("requests = %v, want one page for the default limit", got)
	}
	if v := platformStateValue[types.Int64](t, st, path.Root("limit")); v.ValueInt64() != 100 {
		t.Errorf("limit = %s, want the default 100", v)
	}
	if n := len(platformStateValue[types.List](t, st, path.Root("items")).Elements()); n != 100 {
		t.Errorf("items = %d, want 100", n)
	}
}

func TestWorkItemsDataSourceKindWithinWindow(t *testing.T) {
	// The only inventory sync is the 101st newest item, beyond a window of 100.
	kindOf := func(i int) string {
		if i == 100 {
			return "inventory_file_sync"
		}
		return "configuration_snapshot"
	}
	c, api := newPlatformDataTestClient(t, workItemListTestAPI(300, kindOf, false))
	st, diags := platformDataSourceRead(t, NewWorkItemsDataSource(), c, workItemListTestConfig(100, "inventory_file_sync"))
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 1 {
		t.Fatalf("requests = %v, want one page and no further request for the rare kind", got)
	}
	items := platformStateValue[types.List](t, st, path.Root("items"))
	if items.IsNull() || len(items.Elements()) != 0 {
		t.Fatalf("items = %s, want an empty list", items)
	}

	// Within the window the filter keeps only the kind asked for.
	st, diags = platformDataSourceRead(t, NewWorkItemsDataSource(), c, workItemListTestConfig(200, "inventory_file_sync"))
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	items = platformStateValue[types.List](t, st, path.Root("items"))
	if len(items.Elements()) != 1 {
		t.Fatalf("items = %d, want the one inventory sync", len(items.Elements()))
	}
	if v := platformStateValue[types.String](t, st, path.Root("items").AtListIndex(0).AtName("id")); v.ValueString() != "wi-100" {
		t.Errorf("items[0].id = %s", v)
	}
}

func TestWorkItemsDataSourceDeduplicates(t *testing.T) {
	c, api := newPlatformDataTestClient(t, workItemListTestAPI(500, func(int) string { return "configuration_snapshot" }, true))
	st, diags := platformDataSourceRead(t, NewWorkItemsDataSource(), c, workItemListTestConfig(200, ""))
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 2 {
		t.Fatalf("requests = %v, want two pages and no third", got)
	}
	items := platformStateValue[types.List](t, st, path.Root("items"))
	if n := len(items.Elements()); n != 199 {
		t.Fatalf("items = %d, want 199 unique", n)
	}
	seen := map[string]bool{}
	for i := range items.Elements() {
		id := platformStateValue[types.String](t, st, path.Root("items").AtListIndex(i).AtName("id")).ValueString()
		if seen[id] {
			t.Fatalf("items holds %s twice", id)
		}
		seen[id] = true
	}
}

func TestWorkItemsDataSourceLimitBounds(t *testing.T) {
	for _, limit := range []int64{0, -1, 1001} {
		c, api := newPlatformDataTestClient(t, workItemListTestAPI(10, func(int) string { return "configuration_snapshot" }, false))
		config := map[string]tftypes.Value{"limit": tftypes.NewValue(tftypes.Number, limit)}
		_, diags := platformDataSourceRead(t, NewWorkItemsDataSource(), c, config)
		if !diags.HasError() {
			t.Errorf("limit %d: read succeeded, want an error", limit)
		}
		if got := api.seen(); len(got) != 0 {
			t.Errorf("limit %d: requests = %v, want none", limit, got)
		}
	}
}
