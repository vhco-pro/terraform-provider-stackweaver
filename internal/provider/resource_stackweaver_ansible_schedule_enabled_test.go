// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// scheduleEnabledAPI is a fake schedules API: it creates schedules enabled, answers PATCH with the
// stored schedule and flips status on the enable and disable actions, unless refuse names an action
// and the sentence it answers with.
type scheduleEnabledAPI struct {
	mu       sync.Mutex
	status   string
	refuse   map[string]string // action -> 400 sentence
	requests []string
}

func (a *scheduleEnabledAPI) doc() string {
	return fmt.Sprintf(`{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":%q,"config":{}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`, a.status)
}

func (a *scheduleEnabledAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api/v2"))
	w.Header().Set("Content-Type", "application/vnd.api+json")
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/organizations/acme/ansible/schedules"):
		a.status = "enabled"
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/actions/"):
		action := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if sentence, ok := a.refuse[action]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"errors":[{"status":"400","title":"Bad Request","detail":%q}]}`, sentence)
			return
		}
		a.status = map[string]string{"enable": "enabled", "disable": "disabled"}[action]
	case r.Method == http.MethodPatch, r.Method == http.MethodGet:
	default:
		http.NotFound(w, r)
		return
	}
	_, _ = io.WriteString(w, a.doc())
}

func (a *scheduleEnabledAPI) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.requests
	a.requests = nil
	return out
}

func newScheduleEnabledResource(t *testing.T, api *scheduleEnabledAPI) *resourceStackweaverAnsibleSchedule {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r := &resourceStackweaverAnsibleSchedule{}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	return r
}

// scheduleEnabledModel is a job_template schedule with enabled as given and every computed value
// unknown, as a plan has it.
func scheduleEnabledModel(enabled types.Bool) modelStackweaverAnsibleSchedule {
	return modelStackweaverAnsibleSchedule{
		ID: types.StringUnknown(), Name: types.StringValue("nightly"), Type: types.StringValue("job_template"),
		JobTemplateID: types.StringValue("jt-1"), InventorySourceID: types.StringNull(), PlaybookID: types.StringNull(),
		WorkflowID: types.StringNull(), InventoryID: types.StringNull(),
		CronExpression: types.StringValue("0 4 * * *"), Timezone: types.StringValue("UTC"),
		Description: types.StringNull(), StartDateTime: types.StringNull(), EndDateTime: types.StringNull(),
		ExtraVars: types.MapNull(types.StringType), Limit: types.StringNull(), Tags: types.StringNull(), SkipTags: types.StringNull(),
		Enabled: enabled, Status: types.StringUnknown(), NextRunAt: types.StringUnknown(), LastRunAt: types.StringUnknown(),
		LastRunStatus: types.StringUnknown(), LastJobID: types.StringUnknown(),
		LastWorkItemID: types.StringUnknown(), LastRunError: types.StringUnknown(), RunCount: types.Int64Unknown(),
	}
}

func scheduleCreate(t *testing.T, r *resourceStackweaverAnsibleSchedule, plan modelStackweaverAnsibleSchedule) (modelStackweaverAnsibleSchedule, *resource.CreateResponse) {
	t.Helper()
	ctx := context.Background()
	sch := scheduleSchema(1)
	p := tfsdk.Plan{Schema: sch}
	if d := p.Set(ctx, plan); d.HasError() {
		t.Fatal(d)
	}
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: sch}}
	r.Create(ctx, resource.CreateRequest{Plan: p}, resp)
	var got modelStackweaverAnsibleSchedule
	if !resp.State.Raw.IsNull() {
		if d := resp.State.Get(ctx, &got); d.HasError() {
			t.Fatal(d)
		}
	}
	return got, resp
}

func scheduleUpdate(t *testing.T, r *resourceStackweaverAnsibleSchedule, state, plan modelStackweaverAnsibleSchedule) (modelStackweaverAnsibleSchedule, *resource.UpdateResponse) {
	t.Helper()
	ctx := context.Background()
	sch := scheduleSchema(1)
	p, s := tfsdk.Plan{Schema: sch}, tfsdk.State{Schema: sch}
	if d := p.Set(ctx, plan); d.HasError() {
		t.Fatal(d)
	}
	if d := s.Set(ctx, state); d.HasError() {
		t.Fatal(d)
	}
	resp := &resource.UpdateResponse{State: s}
	r.Update(ctx, resource.UpdateRequest{Plan: p, State: s}, resp)
	var got modelStackweaverAnsibleSchedule
	if d := resp.State.Get(ctx, &got); d.HasError() {
		t.Fatal(d)
	}
	return got, resp
}

// TestScheduleCreateDisabled: a schedule configured enabled = false is created, then disabled with
// one action call, and state reads it disabled.
func TestScheduleCreateDisabled(t *testing.T) {
	api := &scheduleEnabledAPI{}
	r := newScheduleEnabledResource(t, api)
	got, resp := scheduleCreate(t, r, scheduleEnabledModel(types.BoolValue(false)))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	reqs := api.take()
	if len(reqs) != 2 || reqs[0] != "POST /organizations/acme/ansible/schedules" || reqs[1] != "POST /ansible/schedules/sch-1/actions/disable" {
		t.Fatalf("requests = %v, want the create then the disable action", reqs)
	}
	if got.Enabled.ValueBool() || got.Status.ValueString() != "disabled" {
		t.Errorf("state enabled = %v, status = %v, want false and disabled", got.Enabled, got.Status)
	}

	// Without enabled in the configuration, no action is sent and state reads the API's enabled.
	got, resp = scheduleCreate(t, r, scheduleEnabledModel(types.BoolUnknown()))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 1 {
		t.Errorf("requests = %v, want only the create", reqs)
	}
	if !got.Enabled.ValueBool() {
		t.Errorf("state enabled = %v, want the API's true", got.Enabled)
	}
}

// TestScheduleCreateDisableRefusedWarns: when the disable after a create fails, the create returns a
// warning naming the API's reason, not an error that would taint the schedule; state keeps the
// configured enabled, and status reads the API's enabled, so the next refresh and plan disable it.
func TestScheduleCreateDisableRefusedWarns(t *testing.T) {
	api := &scheduleEnabledAPI{refuse: map[string]string{"disable": "the scheduler is restarting"}}
	r := newScheduleEnabledResource(t, api)
	got, resp := scheduleCreate(t, r, scheduleEnabledModel(types.BoolValue(false)))
	if resp.Diagnostics.HasError() {
		t.Fatalf("a refused disable after create returned an error, which taints the schedule: %v", resp.Diagnostics)
	}
	if resp.Diagnostics.WarningsCount() != 1 || !strings.Contains(resp.Diagnostics.Warnings()[0].Detail(), "the scheduler is restarting") {
		t.Fatalf("diagnostics = %v, want one warning with the API's reason", resp.Diagnostics)
	}
	if got.ID.ValueString() != "sch-1" || got.Enabled.ValueBool() || got.Status.ValueString() != "enabled" {
		t.Errorf("state id %v, enabled %v, status %v; want sch-1, the configured false and the API's enabled", got.ID, got.Enabled, got.Status)
	}
}

// TestScheduleUpdateEnabled: a changed enabled sends the matching action after the PATCH; an
// unchanged one sends none; a refused enable is an error that keeps the API's sentence.
func TestScheduleUpdateEnabled(t *testing.T) {
	api := &scheduleEnabledAPI{status: "disabled"}
	r := newScheduleEnabledResource(t, api)
	state := scheduleEnabledModel(types.BoolValue(false))
	state.ID, state.Status = types.StringValue("sch-1"), types.StringValue("disabled")
	state.NextRunAt, state.LastRunAt, state.LastRunStatus, state.LastJobID = types.StringNull(), types.StringNull(), types.StringNull(), types.StringNull()
	state.LastWorkItemID, state.LastRunError, state.RunCount = types.StringNull(), types.StringNull(), types.Int64Value(0)
	plan := state
	plan.Enabled = types.BoolValue(true)
	plan.Status = types.StringUnknown()

	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 2 || reqs[0] != "PATCH /ansible/schedules/sch-1" || reqs[1] != "POST /ansible/schedules/sch-1/actions/enable" {
		t.Fatalf("requests = %v, want the PATCH then the enable action", reqs)
	}
	if !got.Enabled.ValueBool() || got.Status.ValueString() != "enabled" {
		t.Errorf("state enabled %v, status %v, want true and enabled", got.Enabled, got.Status)
	}

	// Unchanged: no action.
	unchanged := got
	unchanged.Description = types.StringValue("changed")
	if _, resp = scheduleUpdate(t, r, got, unchanged); resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 1 {
		t.Errorf("requests = %v, want only the PATCH", reqs)
	}

	// A refused enable keeps the API's sentence.
	const sentence = "the inventory must sync successfully once before it can be synced on a schedule"
	api.mu.Lock()
	api.status, api.refuse = "disabled", map[string]string{"enable": sentence}
	api.mu.Unlock()
	if _, resp = scheduleUpdate(t, r, state, plan); !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), sentence) {
		t.Errorf("refused enable: %v, want an error with the API's sentence", resp.Diagnostics)
	}
}

// TestScheduleRefreshReadsEnabled: a refresh takes enabled from the API's status, so a change made
// elsewhere shows as drift.
func TestScheduleRefreshReadsEnabled(t *testing.T) {
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"sync","schedule-type":"inventory_sync","inventory-id":"inv-1","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"disabled","config":{}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`
	if got := refreshScheduleFromDoc(t, doc); got.Enabled.IsNull() || got.Enabled.ValueBool() {
		t.Errorf("enabled = %v after a refresh of a disabled schedule, want false", got.Enabled)
	}
}
