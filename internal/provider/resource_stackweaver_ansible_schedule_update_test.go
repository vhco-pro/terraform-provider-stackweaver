// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// scheduleUpdateAPI is a fake schedules API that keeps one job_template schedule, records each
// request and its body, and answers PATCH and GET with the stored schedule.
type scheduleUpdateAPI struct {
	mu          sync.Mutex
	description string
	cron        string
	config      string // the stored config JSON; "" means {}
	playbook    bool   // a playbook_sync schedule on pb-1 instead of a job_template one
	requests    []string
	bodies      []map[string]any
}

func (a *scheduleUpdateAPI) doc() string {
	typ, rel := "job_template", `"job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}`
	if a.playbook {
		typ, rel = "playbook_sync", `"playbook":{"data":{"id":"pb-1","type":"ansible-playbooks"}}`
	}
	return fmt.Sprintf(`{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":%q,"cron-expression":%q,
	  "timezone":"UTC","status":"enabled","description":%q,"config":%s},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  %s}}}`, typ, a.cron, a.description, cmp.Or(a.config, "{}"), rel)
}

func (a *scheduleUpdateAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	a.bodies = append(a.bodies, in.Data.Attributes)
	w.Header().Set("Content-Type", "application/vnd.api+json")
	switch r.Method {
	case http.MethodPatch:
		if d, ok := in.Data.Attributes["description"].(string); ok {
			a.description = d
		}
		if c, ok := in.Data.Attributes["cron-expression"].(string); ok {
			a.cron = c
		}
		if cfg, ok := in.Data.Attributes["config"]; ok {
			b, _ := json.Marshal(cfg)
			a.config = string(b)
		}
	case http.MethodGet:
	default:
		http.NotFound(w, r)
		return
	}
	_, _ = io.WriteString(w, a.doc())
}

// newScheduleUpdateResource returns a schedule resource configured against api.
func newScheduleUpdateResource(t *testing.T, api *scheduleUpdateAPI) *resourceStackweaverAnsibleSchedule {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r := &resourceStackweaverAnsibleSchedule{}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	return r
}

// scheduleStoredState is a stored job_template schedule with the given description.
func scheduleStoredState(description string) modelStackweaverAnsibleSchedule {
	return modelStackweaverAnsibleSchedule{
		ID: types.StringValue("sch-1"), Name: types.StringValue("nightly"), Type: types.StringValue("job_template"),
		JobTemplateID: types.StringValue("jt-1"), InventorySourceID: types.StringNull(), PlaybookID: types.StringNull(),
		WorkflowID: types.StringNull(), InventoryID: types.StringNull(),
		CronExpression: types.StringValue("0 4 * * *"), Timezone: types.StringValue("UTC"),
		Description: types.StringValue(description), StartDateTime: types.StringNull(), EndDateTime: types.StringNull(),
		ExtraVars: types.DynamicNull(), Limit: types.StringNull(), Tags: types.StringNull(), SkipTags: types.StringNull(),
		Status: types.StringValue("enabled"), NextRunAt: types.StringNull(), LastRunAt: types.StringNull(),
		LastRunStatus: types.StringNull(), LastJobID: types.StringNull(),
		LastWorkItemID: types.StringNull(), LastRunError: types.StringNull(), RunCount: types.Int64Value(0),
	}
}

// scheduleUpdate runs the resource's Update from state to plan and returns the state it writes.
func scheduleUpdate(t *testing.T, r *resourceStackweaverAnsibleSchedule, state, plan modelStackweaverAnsibleSchedule) (modelStackweaverAnsibleSchedule, *resource.UpdateResponse) {
	t.Helper()
	ctx := context.Background()
	sch := scheduleSchema(2)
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

// TestScheduleUpdateKeepsUnconfiguredDescription pins R-10 F-01 without the enabled argument: a plan
// leaves an unconfigured description unknown (Optional and Computed, no plan modifier), so an edit
// of the cron expression must not send it, or the description set in Stackweaver would be cleared.
func TestScheduleUpdateKeepsUnconfiguredDescription(t *testing.T) {
	api := &scheduleUpdateAPI{description: "set in the UI", cron: "0 4 * * *"}
	r := newScheduleUpdateResource(t, api)
	state := scheduleStoredState("set in the UI")
	plan := state
	plan.CronExpression = types.StringValue("0 5 * * *")
	plan.Description, plan.Status, plan.NextRunAt = types.StringUnknown(), types.StringUnknown(), types.StringUnknown()

	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(api.requests) != 1 || api.requests[0] != "PATCH /ansible/schedules/sch-1" {
		t.Fatalf("requests = %v, want one PATCH", api.requests)
	}
	if _, sent := api.bodies[0]["description"]; sent {
		t.Errorf("the PATCH sent description %v, want it left out", api.bodies[0]["description"])
	}
	if got.Description.ValueString() != "set in the UI" || got.CronExpression.ValueString() != "0 5 * * *" {
		t.Errorf("state description %v, cron %v; want the server's description and 0 5 * * *", got.Description, got.CronExpression)
	}
}

// TestScheduleUpdateClearsObsoleteLaunchValues pins R-16 F-03: a playbook_sync schedule whose 0.4.1
// state held {"limit":"web"} upgrades to limit "web"; a configuration without launch values, the only
// one D5 accepts for that type, updates it in place with an empty config, keeping its id.
func TestScheduleUpdateClearsObsoleteLaunchValues(t *testing.T) {
	old, resp := upgradeScheduleState(t, func() modelStackweaverAnsibleScheduleV0 {
		v0 := scheduleStateV0(types.StringValue(`{"limit":"web"}`))
		v0.Type, v0.JobTemplateID, v0.PlaybookID = types.StringValue("playbook_sync"), types.StringNull(), types.StringValue("pb-1")
		return v0
	}())
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if old.Limit.ValueString() != "web" {
		t.Fatalf("upgraded limit = %v, want web", old.Limit)
	}
	// The API holds the same playbook_sync schedule with the obsolete value the state upgraded from
	// (R-33 F-02), so the pre-write read sees what the update clears.
	api := &scheduleUpdateAPI{cron: "0 4 * * *", playbook: true, config: `{"limit":"web"}`}
	r := newScheduleUpdateResource(t, api)
	old.Description = types.StringValue("")
	plan := old
	plan.Limit = types.StringNull()
	plan.Status, plan.NextRunAt = types.StringUnknown(), types.StringUnknown()
	got, uresp := scheduleUpdate(t, r, old, plan)
	if uresp.Diagnostics.HasError() {
		t.Fatal(uresp.Diagnostics)
	}
	// A config write first reads the schedule for unmanaged keys (R-28 F-02), then sends one PATCH.
	if len(api.requests) != 2 || api.requests[0] != "GET /ansible/schedules/sch-1" || api.requests[1] != "PATCH /ansible/schedules/sch-1" {
		t.Fatalf("requests = %v, want a GET, then one PATCH of the same schedule", api.requests)
	}
	if cfg, ok := api.bodies[1]["config"].(map[string]any); !ok || len(cfg) != 0 {
		t.Errorf("PATCH config = %v, want {}", api.bodies[1]["config"])
	}
	if api.config != "{}" {
		t.Errorf("the API's config after the update = %s, want {}", api.config)
	}
	if got.ID.ValueString() != "sch-1" || !got.Limit.IsNull() {
		t.Errorf("state id %v, limit %v; want sch-1 and null", got.ID, got.Limit)
	}
}

// TestScheduleEmptyConfigNeedsNoUpdate pins R-20 F-05: a playbook_sync schedule whose 0.4.1 state held
// an empty config upgrades to four null launch values, which equal a configuration without launch
// values, so the plan has no launch change; an update of another attribute sends no config.
func TestScheduleEmptyConfigNeedsNoUpdate(t *testing.T) {
	old, resp := upgradeScheduleState(t, func() modelStackweaverAnsibleScheduleV0 {
		v0 := scheduleStateV0(types.StringValue(`{}`))
		v0.Type, v0.JobTemplateID, v0.PlaybookID = types.StringValue("playbook_sync"), types.StringNull(), types.StringValue("pb-1")
		return v0
	}())
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if old.launchValues().any() {
		t.Fatalf("upgraded launch values %+v, want all null", old.launchValues())
	}
	api := &scheduleUpdateAPI{cron: "0 5 * * *"}
	r := newScheduleUpdateResource(t, api)
	old.Description = types.StringValue("")
	plan := old
	plan.CronExpression = types.StringValue("0 5 * * *")
	plan.Status, plan.NextRunAt = types.StringUnknown(), types.StringUnknown()
	if _, uresp := scheduleUpdate(t, r, old, plan); uresp.Diagnostics.HasError() {
		t.Fatal(uresp.Diagnostics)
	}
	if len(api.bodies) != 1 {
		t.Fatalf("requests = %v, want one PATCH", api.requests)
	}
	if _, sent := api.bodies[0]["config"]; sent {
		t.Errorf("PATCH sent config %v, want none for an already-empty config", api.bodies[0]["config"])
	}
}

// TestScheduleUpdateRemovesOneLaunchValue pins R-21 F-05: removing extra_vars, tags or skip_tags alone
// sends a config without that key and with every other launch value unchanged, so a stale override
// never stays on the schedule.
func TestScheduleUpdateRemovesOneLaunchValue(t *testing.T) {
	full := func() modelStackweaverAnsibleSchedule {
		m := scheduleStoredState("")
		m.ExtraVars = types.DynamicValue(types.ObjectValueMust(map[string]attr.Type{"env": types.StringType}, map[string]attr.Value{"env": types.StringValue("staging")}))
		m.Limit, m.Tags, m.SkipTags = types.StringValue("web"), types.StringValue("deploy"), types.StringValue("slow")
		return m
	}
	all := map[string]any{"extra_vars": map[string]any{"env": "staging"}, "limit": "web", "tags": "deploy", "skip_tags": "slow"}
	for key, remove := range map[string]func(*modelStackweaverAnsibleSchedule){
		"extra_vars": func(m *modelStackweaverAnsibleSchedule) { m.ExtraVars = types.DynamicNull() },
		"tags":       func(m *modelStackweaverAnsibleSchedule) { m.Tags = types.StringNull() },
		"skip_tags":  func(m *modelStackweaverAnsibleSchedule) { m.SkipTags = types.StringNull() },
	} {
		t.Run(key, func(t *testing.T) {
			api := &scheduleUpdateAPI{cron: "0 4 * * *"}
			r := newScheduleUpdateResource(t, api)
			state, plan := full(), full()
			remove(&plan)
			plan.Status, plan.NextRunAt = types.StringUnknown(), types.StringUnknown()
			if _, resp := scheduleUpdate(t, r, state, plan); resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if len(api.requests) != 2 || api.requests[1] != "PATCH /ansible/schedules/sch-1" {
				t.Fatalf("requests = %v, want a GET, then one PATCH", api.requests)
			}
			want := map[string]any{}
			for k, v := range all {
				if k != key {
					want[k] = v
				}
			}
			if got, _ := api.bodies[1]["config"].(map[string]any); !reflect.DeepEqual(got, want) {
				t.Errorf("PATCH config = %#v, want %#v", got, want)
			}
		})
	}
}

// TestScheduleUpdateRefusesLegacyConfigRewrite pins R-28 F-02: an update that changes a launch value
// rewrites the whole config, so when the stored config holds keys the provider does not manage, the
// update reads the schedule and refuses before any write, rather than dropping those keys.
func TestScheduleUpdateRefusesLegacyConfigRewrite(t *testing.T) {
	api := &scheduleUpdateAPI{cron: "0 4 * * *", config: `{"limit":"web","forks":5}`}
	r := newScheduleUpdateResource(t, api)
	state := scheduleStoredState("")
	state.Limit = types.StringValue("web")
	plan := state
	plan.Limit = types.StringValue("db")
	plan.Status, plan.NextRunAt = types.StringUnknown(), types.StringUnknown()
	_, resp := scheduleUpdate(t, r, state, plan)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "1 unsupported key") || strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "forks") {
		t.Fatalf("diagnostics = %v, want a refusal reporting 1 unsupported key without echoing forks", resp.Diagnostics)
	}
	for _, req := range api.requests {
		if strings.HasPrefix(req, "PATCH") {
			t.Errorf("sent %s, want no write", req)
		}
	}
	// An update that changes no launch value sends no config and goes ahead.
	api2 := &scheduleUpdateAPI{cron: "0 4 * * *", config: `{"limit":"web","forks":5}`}
	r2 := newScheduleUpdateResource(t, api2)
	plan2 := state
	plan2.CronExpression = types.StringValue("0 5 * * *")
	plan2.Status, plan2.NextRunAt = types.StringUnknown(), types.StringUnknown()
	if _, resp2 := scheduleUpdate(t, r2, state, plan2); resp2.Diagnostics.HasError() {
		t.Fatalf("a cron edit: %v, want it to apply", resp2.Diagnostics)
	}
	if _, sent := api2.bodies[len(api2.bodies)-1]["config"]; sent {
		t.Error("a cron edit sent config, want none")
	}
}

// TestScheduleUpdateRefusesMistypedConfigRewrite pins R-29 F-02: an update that would rewrite the
// config is refused before any write while a recognized key holds the wrong type.
func TestScheduleUpdateRefusesMistypedConfigRewrite(t *testing.T) {
	api := &scheduleUpdateAPI{cron: "0 4 * * *", config: `{"limit":42,"tags":"nightly"}`}
	r := newScheduleUpdateResource(t, api)
	state := scheduleStoredState("")
	state.Tags = types.StringValue("nightly")
	plan := state
	plan.Tags = types.StringValue("deploy")
	plan.Status, plan.NextRunAt = types.StringUnknown(), types.StringUnknown()
	_, resp := scheduleUpdate(t, r, state, plan)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "limit") {
		t.Fatalf("diagnostics = %v, want a refusal naming limit", resp.Diagnostics)
	}
	for _, req := range api.requests {
		if strings.HasPrefix(req, "PATCH") {
			t.Errorf("sent %s, want no write", req)
		}
	}
}

// TestScheduleStateAfterUpdateKeepsPlan pins D3 and AC-05 for schedules: a description-only update sends
// no config, and the state it writes keeps the planned extra_vars even though the response carries
// another writer's extra_vars, so Terraform accepts the apply; the next refresh shows the other value.
func TestScheduleStateAfterUpdateKeepsPlan(t *testing.T) {
	api := &scheduleUpdateAPI{description: "old", cron: "0 4 * * *", config: `{"extra_vars":{"retries":3,"n":7}}`}
	r := newScheduleUpdateResource(t, api)
	planned := types.DynamicValue(types.ObjectValueMust(map[string]attr.Type{"retries": types.NumberType},
		map[string]attr.Value{"retries": types.NumberValue(big.NewFloat(3))}))
	state := scheduleStoredState("old")
	state.ExtraVars = planned
	plan := state
	plan.Description = types.StringValue("new")
	got, resp := scheduleUpdate(t, r, state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	for _, b := range api.bodies {
		if _, ok := b["config"]; ok {
			t.Errorf("a description-only update sent config: %v", b)
		}
	}
	if !got.ExtraVars.Equal(planned) {
		t.Errorf("extra_vars = %s, want the planned %s", got.ExtraVars, planned)
	}
}
