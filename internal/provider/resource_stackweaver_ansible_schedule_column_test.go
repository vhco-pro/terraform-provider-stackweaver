// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// scheduleColumnAPI is a fake API for the column-scoped schedule rules: it records every request and
// its attributes, answers the schedule list with meta, creates and toggles one schedule, and reads one
// inventory.
type scheduleColumnAPI struct {
	mu              sync.Mutex
	createAttrs     string // the list meta's schedule-create-attributes JSON, "" to leave it out
	status          string
	syncSchedulable string // the inventory's sync-schedulable JSON, "" to leave it out
	requests        []string
	bodies          []map[string]any
}

func (a *scheduleColumnAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var in struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &in)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r.Method+" "+r.URL.Path)
	a.bodies = append(a.bodies, in.Data.Attributes)
	w.Header().Set("Content-Type", "application/vnd.api+json")
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/ansible/schedules"):
		meta := `"pagination":{"total-count":0}`
		if a.createAttrs != "" {
			meta += `,"schedule-create-attributes":` + a.createAttrs
		}
		_, _ = io.WriteString(w, `{"data":[],"meta":{`+meta+`}}`)
	case strings.HasPrefix(r.URL.Path, "/api/v2/ansible/inventories/"):
		attrs := `"name":"inv","inventory-type":"vcs"`
		if a.syncSchedulable != "" {
			attrs += `,"sync-schedulable":` + a.syncSchedulable
		}
		_, _ = io.WriteString(w, `{"data":{"id":"inv-1","type":"ansible-inventories","attributes":{`+attrs+`}}}`)
	default:
		switch {
		case strings.HasSuffix(r.URL.Path, "/actions/disable"):
			a.status = "disabled"
		case strings.HasSuffix(r.URL.Path, "/actions/enable"):
			a.status = "enabled"
		case r.Method == http.MethodPost:
			if st, ok := in.Data.Attributes["status"].(string); ok {
				a.status = st
			}
		}
		_, _ = io.WriteString(w, `{"data":{"id":"sch-1","type":"schedules","attributes":{"name":"nightly","schedule-type":"job_template",`+
			`"cron-expression":"0 4 * * *","timezone":"UTC","status":"`+a.status+`","config":{}},`+
			`"relationships":{"job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`)
	}
}

func newScheduleColumnResource(t *testing.T, api *scheduleColumnAPI) (*resourceStackweaverAnsibleSchedule, *stackweaver.Client) {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r := &resourceStackweaverAnsibleSchedule{}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	return r, c
}

// scheduleCreate runs the resource's Create with plan and returns the response.
func scheduleCreate(t *testing.T, r *resourceStackweaverAnsibleSchedule, plan modelStackweaverAnsibleSchedule) *resource.CreateResponse {
	t.Helper()
	ctx := context.Background()
	sch := scheduleSchema(2)
	p := tfsdk.Plan{Schema: sch}
	if d := p.Set(ctx, plan); d.HasError() {
		t.Fatal(d)
	}
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: sch, Raw: tftypes.NewValue(sch.Type().TerraformType(ctx), nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: p}, resp)
	return resp
}

// TestScheduleCreateDisabled pins #60: enabled = false creates the schedule disabled in its one create
// request against an API that accepts status, and against one that does not, the create stops before
// any write, naming the version it needs.
func TestScheduleCreateDisabled(t *testing.T) {
	plan := scheduleStoredState("")
	plan.ID = types.StringUnknown()
	plan.JobTemplateID = types.StringValue("3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f")
	plan.Enabled = types.BoolValue(false)

	api := &scheduleColumnAPI{createAttrs: `["status"]`}
	r, _ := newScheduleColumnResource(t, api)
	resp := scheduleCreate(t, r, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var posts []string
	for i, req := range api.requests {
		if strings.HasPrefix(req, "POST") {
			posts = append(posts, req)
			if api.bodies[i]["status"] != "disabled" {
				t.Errorf("create sent status %v, want disabled", api.bodies[i]["status"])
			}
		}
	}
	if len(posts) != 1 || !strings.HasSuffix(posts[0], "/organizations/acme/ansible/schedules") {
		t.Errorf("POST requests = %v, want the one create and no disable action", posts)
	}
	var got modelStackweaverAnsibleSchedule
	if d := resp.State.Get(context.Background(), &got); d.HasError() || got.Enabled.ValueBool() || got.Status.ValueString() != "disabled" {
		t.Errorf("state enabled %v status %v, want false and disabled", got.Enabled, got.Status)
	}

	older := &scheduleColumnAPI{}
	r, _ = newScheduleColumnResource(t, older)
	resp = scheduleCreate(t, r, plan)
	if resp.Diagnostics.ErrorsCount() != 1 || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), scheduleCreateStatusMinimum) {
		t.Errorf("an API without status: %v, want one refusal naming %q", resp.Diagnostics, scheduleCreateStatusMinimum)
	}
	for _, req := range older.requests {
		if strings.HasPrefix(req, "POST") {
			t.Errorf("an API without status received %s", req)
		}
	}
}

// TestScheduleUpdateSendsOnlyChanged pins #83: a rename sends no cron expression, though the plan knows
// one, and the state keeps the planned cron even when the API answers another writer's; a change of
// enabled goes through the disable action.
func TestScheduleUpdateSendsOnlyChanged(t *testing.T) {
	api := &scheduleUpdateAPI{description: "d", cron: "0 5 * * *"}
	r := newScheduleUpdateResource(t, api)
	state := scheduleStoredState("d")
	state.Enabled = types.BoolValue(true)
	plan := state
	plan.Name = types.StringValue("renamed")
	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	for _, b := range api.bodies {
		for _, k := range []string{"cron-expression", "timezone", "description", "config"} {
			if _, ok := b[k]; ok {
				t.Errorf("a rename sent %s: %v", k, b)
			}
		}
	}
	if got.CronExpression.ValueString() != "0 4 * * *" || got.Name.ValueString() != "renamed" {
		t.Errorf("state cron %v name %v, want the planned 0 4 * * * and renamed", got.CronExpression, got.Name)
	}

	col := &scheduleColumnAPI{status: "enabled"}
	cr, _ := newScheduleColumnResource(t, col)
	plan = state
	plan.Enabled = types.BoolValue(false)
	got, resp = scheduleUpdate(t, cr, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if col.requests[len(col.requests)-1] != "POST /api/v2/ansible/schedules/sch-1/actions/disable" || got.Enabled.ValueBool() {
		t.Errorf("requests %v, enabled %v; want the disable action and false", col.requests, got.Enabled)
	}
	for _, req := range col.requests {
		if strings.HasPrefix(req, "PATCH") {
			t.Errorf("a change of enabled alone sent %s", req)
		}
	}
}

// TestScheduleInventorySyncRefusal pins #82: a replacement's inventory_sync target that Stackweaver
// reports as not schedulable fails the plan; a schedulable one, an API that does not report it, and
// another type pass.
func TestScheduleInventorySyncRefusal(t *testing.T) {
	ctx := context.Background()
	inv := types.StringValue("inv-1")
	for _, c := range []struct {
		report, typ string
		refused     bool
	}{
		{"false", "inventory_sync", true},
		{"true", "inventory_sync", false},
		{"", "inventory_sync", false},
		{"false", "job_template", false},
	} {
		_, client := newScheduleColumnResource(t, &scheduleColumnAPI{syncSchedulable: c.report})
		d := scheduleInventorySyncRefusal(ctx, client, types.StringValue(c.typ), inv)
		if d.HasError() != c.refused {
			t.Errorf("sync-schedulable %q on %s: %v, want refused=%v", c.report, c.typ, d, c.refused)
		}
		if c.refused && !strings.Contains(d.Errors()[0].Detail(), "delete it before Stackweaver refuses") {
			t.Errorf("refusal %q does not say why", d.Errors()[0].Detail())
		}
	}
}
