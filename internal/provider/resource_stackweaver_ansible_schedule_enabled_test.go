// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// scheduleEnabledAPI is a fake schedules API: it creates schedules enabled, answers PATCH with the
// stored schedule and flips status on the enable and disable actions, unless refuse names an action
// and the sentence it answers with.
type scheduleEnabledAPI struct {
	mu          sync.Mutex
	status      string
	description string
	refuse      map[string]string // action -> 400 sentence
	onDisable   func()            // called when a disable arrives, such as a cancel of the apply
	requests    []string
}

func (a *scheduleEnabledAPI) doc() string {
	return fmt.Sprintf(`{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":%q,"description":%q,"config":{}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`, a.status, a.description)
}

func (a *scheduleEnabledAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var in struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &in)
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
		if action == "disable" && a.onDisable != nil {
			a.onDisable()
		}
		if sentence, ok := a.refuse[action]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"errors":[{"status":"400","title":"Bad Request","detail":%q}]}`, sentence)
			return
		}
		a.status = map[string]string{"enable": "enabled", "disable": "disabled"}[action]
	case r.Method == http.MethodDelete:
		if sentence, ok := a.refuse["delete"]; ok {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, `{"errors":[{"status":"500","title":"Internal Server Error","detail":%q}]}`, sentence)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case r.Method == http.MethodPatch:
		if d, ok := in.Data.Attributes["description"].(string); ok {
			a.description = d
		}
	case r.Method == http.MethodGet:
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
	return scheduleCreateCtx(t, context.Background(), r, plan)
}

func scheduleCreateCtx(t *testing.T, ctx context.Context, r *resourceStackweaverAnsibleSchedule, plan modelStackweaverAnsibleSchedule) (modelStackweaverAnsibleSchedule, *resource.CreateResponse) {
	t.Helper()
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

// TestScheduleCreateDisableRefusedDeletes pins R-9 F-01: when the disable after a create fails, the
// provider deletes the schedule it just created and returns an error with the API's reason, so
// nothing is left running and no state is saved; when that delete fails too, the error names the
// schedule so the operator can remove it.
func TestScheduleCreateDisableRefusedDeletes(t *testing.T) {
	api := &scheduleEnabledAPI{refuse: map[string]string{"disable": "the scheduler is restarting"}}
	r := newScheduleEnabledResource(t, api)
	_, resp := scheduleCreate(t, r, scheduleEnabledModel(types.BoolValue(false)))
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "the scheduler is restarting") {
		t.Fatalf("diagnostics = %v, want an error with the API's reason", resp.Diagnostics)
	}
	if !resp.State.Raw.IsNull() {
		t.Errorf("state = %v, want none saved", resp.State.Raw)
	}
	if reqs := api.take(); len(reqs) != 3 || reqs[1] != "POST /ansible/schedules/sch-1/actions/disable" || reqs[2] != "DELETE /ansible/schedules/sch-1" {
		t.Fatalf("requests = %v, want the create, the disable and the delete", reqs)
	}

	api.mu.Lock()
	api.refuse["delete"] = "the database is unavailable"
	api.mu.Unlock()
	_, resp = scheduleCreate(t, r, scheduleEnabledModel(types.BoolValue(false)))
	if !resp.Diagnostics.HasError() {
		t.Fatal("a failed disable and delete returned no error")
	}
	d := resp.Diagnostics.Errors()[0].Detail()
	for _, want := range []string{"sch-1", "the scheduler is restarting", "the database is unavailable"} {
		if !strings.Contains(d, want) {
			t.Errorf("error %q does not name %q", d, want)
		}
	}
	if !resp.State.Raw.IsNull() {
		t.Errorf("state = %v, want none saved", resp.State.Raw)
	}
}

// scheduleEnabledState is a stored job_template schedule with enabled and status as given.
func scheduleEnabledState(enabled bool) modelStackweaverAnsibleSchedule {
	m := scheduleEnabledModel(types.BoolValue(enabled))
	m.ID, m.Status = types.StringValue("sch-1"), types.StringValue(map[bool]string{true: "enabled", false: "disabled"}[enabled])
	m.NextRunAt, m.LastRunAt, m.LastRunStatus, m.LastJobID = types.StringNull(), types.StringNull(), types.StringNull(), types.StringNull()
	m.LastWorkItemID, m.LastRunError, m.RunCount = types.StringNull(), types.StringNull(), types.Int64Value(0)
	return m
}

// scheduleEnabledPlan is the plan for state with enabled as given and the computed values unknown.
func scheduleEnabledPlan(state modelStackweaverAnsibleSchedule, enabled types.Bool) modelStackweaverAnsibleSchedule {
	p := state
	p.Enabled, p.Status = enabled, types.StringUnknown()
	return p
}

// TestScheduleUpdateToggleOnly pins R-9 F-05: an update that changes only enabled sends only the
// enable or disable action, never a PATCH, so the next run is not recalculated.
func TestScheduleUpdateToggleOnly(t *testing.T) {
	api := &scheduleEnabledAPI{status: "disabled"}
	r := newScheduleEnabledResource(t, api)
	state := scheduleEnabledState(false)
	got, resp := scheduleUpdate(t, r, state, scheduleEnabledPlan(state, types.BoolValue(true)))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 1 || reqs[0] != "POST /ansible/schedules/sch-1/actions/enable" {
		t.Fatalf("requests = %v, want only the enable action", reqs)
	}
	if !got.Enabled.ValueBool() || got.Status.ValueString() != "enabled" {
		t.Errorf("state enabled %v, status %v, want true and enabled", got.Enabled, got.Status)
	}

	// A refused toggle keeps the stored state and the API's sentence.
	const sentence = "only a VCS inventory with a repository and path can be synced on a schedule"
	api.mu.Lock()
	api.status, api.refuse = "disabled", map[string]string{"enable": sentence}
	api.mu.Unlock()
	got, resp = scheduleUpdate(t, r, state, scheduleEnabledPlan(state, types.BoolValue(true)))
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), sentence) {
		t.Fatalf("refused enable: %v, want an error with the API's sentence", resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 1 {
		t.Errorf("requests = %v, want only the refused action", reqs)
	}
	if got.Enabled.ValueBool() || got.Status.ValueString() != "disabled" {
		t.Errorf("state after the refusal: enabled %v, status %v, want the stored false and disabled", got.Enabled, got.Status)
	}
}

// TestScheduleUpdateFieldAndToggle pins R-9 F-05: an update that changes a PATCH field and enabled
// sends the PATCH then the action; when the action fails after the PATCH succeeded, state holds what
// Stackweaver holds: the PATCH's changes and the status it still reports.
func TestScheduleUpdateFieldAndToggle(t *testing.T) {
	api := &scheduleEnabledAPI{status: "disabled"}
	r := newScheduleEnabledResource(t, api)
	state := scheduleEnabledState(false)
	plan := scheduleEnabledPlan(state, types.BoolValue(true))
	plan.Description = types.StringValue("changed")
	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 2 || reqs[0] != "PATCH /ansible/schedules/sch-1" || reqs[1] != "POST /ansible/schedules/sch-1/actions/enable" {
		t.Fatalf("requests = %v, want the PATCH then the enable action", reqs)
	}
	if !got.Enabled.ValueBool() || got.Description.ValueString() != "changed" {
		t.Errorf("state enabled %v, description %v, want true and changed", got.Enabled, got.Description)
	}

	const sentence = "only a VCS inventory with a repository and path can be synced on a schedule"
	api.mu.Lock()
	api.status, api.refuse = "disabled", map[string]string{"enable": sentence}
	api.mu.Unlock()
	got, resp = scheduleUpdate(t, r, state, plan)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), sentence) {
		t.Fatalf("refused enable after the PATCH: %v, want an error with the API's sentence", resp.Diagnostics)
	}
	if got.Description.ValueString() != "changed" || got.Enabled.ValueBool() || got.Status.ValueString() != "disabled" {
		t.Errorf("state description %v, enabled %v, status %v; want the PATCH's changed, false and disabled", got.Description, got.Enabled, got.Status)
	}
}

// TestScheduleUpdateKeepsExternalStatus pins R-9 F-02: with enabled left out, the plan leaves it
// unknown, so an update after someone disabled the schedule elsewhere sends no action, succeeds and
// records the live status.
func TestScheduleUpdateKeepsExternalStatus(t *testing.T) {
	api := &scheduleEnabledAPI{status: "disabled"} // disabled through the API after the plan
	r := newScheduleEnabledResource(t, api)
	state := scheduleEnabledState(true)
	plan := scheduleEnabledPlan(state, types.BoolUnknown())
	plan.Description = types.StringValue("changed")
	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 1 || reqs[0] != "PATCH /ansible/schedules/sch-1" {
		t.Fatalf("requests = %v, want only the PATCH", reqs)
	}
	if got.Enabled.IsUnknown() || got.Enabled.ValueBool() || got.Status.ValueString() != "disabled" {
		t.Errorf("state enabled %v, status %v, want the live false and disabled", got.Enabled, got.Status)
	}
}

// TestScheduleEnabledPlanModifiers pins R-9 F-02: enabled has no UseStateForUnknown, so a plan with
// enabled left out leaves it unknown when the schedule changes.
func TestScheduleEnabledPlanModifiers(t *testing.T) {
	a, ok := scheduleSchema(1).Attributes["enabled"].(schema.BoolAttribute)
	if !ok || !a.Optional || !a.Computed || len(a.PlanModifiers) != 0 {
		t.Errorf("enabled = %+v, want Optional and Computed with no plan modifier", a)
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

// TestScheduleToggleKeepsUnknownDescription pins R-10 F-01: a toggle-only plan can leave an
// unconfigured description unknown; that is not a change, so the only write is the status action
// and state takes the server's description.
func TestScheduleToggleKeepsUnknownDescription(t *testing.T) {
	api := &scheduleEnabledAPI{status: "disabled", description: "set in the UI"}
	r := newScheduleEnabledResource(t, api)
	state := scheduleEnabledState(false)
	state.Description = types.StringValue("set in the UI")
	plan := scheduleEnabledPlan(state, types.BoolValue(true))
	plan.Description = types.StringUnknown()
	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 1 || reqs[0] != "POST /ansible/schedules/sch-1/actions/enable" {
		t.Fatalf("requests = %v, want only the enable action", reqs)
	}
	if got.Description.ValueString() != "set in the UI" {
		t.Errorf("description = %v, want the server's", got.Description)
	}
	if a := scheduleSchema(1).Attributes["description"].(schema.StringAttribute); len(a.PlanModifiers) == 0 {
		t.Errorf("description has no plan modifier, want UseStateForUnknown so a plan keeps the stored value")
	}
}

// TestScheduleUpdateReconcilesExternalEnable pins R-10 F-05: with enabled = false configured and
// in state, someone enables the schedule between plan and apply; the description edit's PATCH
// answers enabled, so the provider calls disable and the result matches the plan.
func TestScheduleUpdateReconcilesExternalEnable(t *testing.T) {
	api := &scheduleEnabledAPI{status: "enabled"} // enabled through the API after the plan
	r := newScheduleEnabledResource(t, api)
	state := scheduleEnabledState(false)
	plan := scheduleEnabledPlan(state, types.BoolValue(false))
	plan.Description = types.StringValue("changed")
	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if reqs := api.take(); len(reqs) != 2 || reqs[0] != "PATCH /ansible/schedules/sch-1" || reqs[1] != "POST /ansible/schedules/sch-1/actions/disable" {
		t.Fatalf("requests = %v, want the PATCH then the disable action", reqs)
	}
	if got.Enabled.ValueBool() || got.Status.ValueString() != "disabled" {
		t.Errorf("state enabled %v, status %v, want false and disabled as planned", got.Enabled, got.Status)
	}
}

// TestScheduleCreateCancelledCleansUp pins R-10 F-03: when the apply is cancelled while the disable
// after the create is in flight, the disable fails, and the cleanup delete still runs on its own bounded context; the error
// says the deletion was confirmed.
func TestScheduleCreateCancelledCleansUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api := &scheduleEnabledAPI{onDisable: cancel}
	r := newScheduleEnabledResource(t, api)
	_, resp := scheduleCreateCtx(t, ctx, r, scheduleEnabledModel(types.BoolValue(false)))
	if !resp.Diagnostics.HasError() {
		t.Fatal("a cancelled create returned no error")
	}
	reqs := api.take()
	if len(reqs) == 0 || reqs[len(reqs)-1] != "DELETE /ansible/schedules/sch-1" {
		t.Fatalf("requests = %v, want the cleanup delete last", reqs)
	}
	if d := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(d, "deleted") || strings.Contains(d, "could not be confirmed") {
		t.Errorf("error %q, want a confirmed deletion", d)
	}
}

// TestScheduleCreateUnconfirmedCleanup pins R-10 F-03: when the cleanup delete fails, the error
// says the deletion is unconfirmed, names the schedule and says how to find and remove it.
func TestScheduleCreateUnconfirmedCleanup(t *testing.T) {
	api := &scheduleEnabledAPI{refuse: map[string]string{"disable": "the scheduler is restarting", "delete": "the database is unavailable"}}
	r := newScheduleEnabledResource(t, api)
	_, resp := scheduleCreate(t, r, scheduleEnabledModel(types.BoolValue(false)))
	if !resp.Diagnostics.HasError() {
		t.Fatal("no error")
	}
	d := resp.Diagnostics.Errors()[0].Detail()
	for _, want := range []string{"could not be confirmed", "sch-1", "/ansible/schedules/sch-1", "terraform import"} {
		if !strings.Contains(d, want) {
			t.Errorf("error %q does not contain %q", d, want)
		}
	}
}
