// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	acc "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// scheduleGraceAPI is a fake schedules API that keeps one schedule's limit on lateness. An older one
// neither reads nor stores it.
type scheduleGraceAPI struct {
	mu       sync.Mutex
	older    bool
	grace    any
	requests []string
	bodies   []map[string]any
}

func (a *scheduleGraceAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var in struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &in)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api/v2"))
	a.bodies = append(a.bodies, in.Data.Attributes)
	w.Header().Set("Content-Type", "application/vnd.api+json")
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/ansible/schedules") {
		accepted := `["status","misfire-grace"]`
		if a.older {
			accepted = `["status"]`
		}
		_, _ = io.WriteString(w, `{"data":[],"meta":{"pagination":{"total-count":0},"schedule-create-attributes":`+accepted+`}}`)
		return
	}
	if v, sent := in.Data.Attributes["misfire-grace"]; sent && !a.older {
		if v == nil {
			v = 3600
		}
		a.grace = v
	}
	limit := ""
	if !a.older {
		if a.grace == nil {
			a.grace = 3600
		}
		limit = fmt.Sprintf(`,"misfire-grace":%v,"last-skipped-at":"2026-12-26T02:00:00Z","last-skip-reason":"late"`, a.grace)
	}
	_, _ = io.WriteString(w, `{"data":{"id":"sch-1","type":"schedules","attributes":{"name":"nightly","schedule-type":"job_template",`+
		`"cron-expression":"0 4 * * *","timezone":"UTC","status":"enabled","config":{}`+limit+`},`+
		`"relationships":{"job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`)
}

func newScheduleGraceResource(t *testing.T, api *scheduleGraceAPI) *resourceStackweaverAnsibleSchedule {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r := &resourceStackweaverAnsibleSchedule{}
	r.Configure(t.Context(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	return r
}

// scheduleGraceConfig is a configuration whose misfire_grace is the given value; no other attribute
// is read from it.
func scheduleGraceConfig(t *testing.T, grace types.Int64) tfsdk.Config {
	t.Helper()
	m := scheduleStoredState("")
	m.MisfireGrace = grace
	s := tfsdk.State{Schema: scheduleSchema(2)}
	if d := s.Set(t.Context(), m); d.HasError() {
		t.Fatal(d)
	}
	return tfsdk.Config(s)
}

func scheduleWithGrace(grace types.Int64) modelStackweaverAnsibleSchedule {
	m := scheduleStoredState("")
	m.MisfireGrace, m.Enabled = grace, types.BoolValue(true)
	return m
}

// TestScheduleMisfireGracePlan pins the planned limit: a configuration without one plans the default
// when the schedule holds another, with the attributes Stackweaver computes unknown because the update
// reads them again; it plans nothing when the schedule holds the default or the API has no limit.
func TestScheduleMisfireGracePlan(t *testing.T) {
	for _, tt := range []struct {
		name                string
		config, state, want types.Int64
		computedAgain       bool
	}{
		{"removed", types.Int64Null(), types.Int64Value(0), types.Int64Value(3600), true},
		{"already the default", types.Int64Null(), types.Int64Value(3600), types.Int64Value(3600), false},
		{"an API without it", types.Int64Null(), types.Int64Null(), types.Int64Null(), false},
		{"configured", types.Int64Value(0), types.Int64Value(0), types.Int64Value(0), false},
		{"configured, unknown yet", types.Int64Unknown(), types.Int64Value(0), types.Int64Value(0), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			r := newScheduleGraceResource(t, &scheduleGraceAPI{})
			s := tfsdk.State{Schema: scheduleSchema(2)}
			if d := s.Set(ctx, scheduleWithGrace(tt.state)); d.HasError() {
				t.Fatal(d)
			}
			p := tfsdk.Plan(s)
			resp := &resource.ModifyPlanResponse{Plan: p}
			r.ModifyPlan(ctx, resource.ModifyPlanRequest{Config: scheduleGraceConfig(t, tt.config), State: s, Plan: p}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			var got modelStackweaverAnsibleSchedule
			if d := resp.Plan.Get(ctx, &got); d.HasError() {
				t.Fatal(d)
			}
			if !got.MisfireGrace.Equal(tt.want) {
				t.Errorf("planned misfire_grace %v, want %v", got.MisfireGrace, tt.want)
			}
			for name, unknown := range map[string]bool{
				"next_run_at": got.NextRunAt.IsUnknown(), "run_count": got.RunCount.IsUnknown(),
				"last_skipped_at": got.LastSkippedAt.IsUnknown(), "status": got.Status.IsUnknown(),
			} {
				if unknown != tt.computedAgain {
					t.Errorf("%s unknown = %v, want %v", name, unknown, tt.computedAgain)
				}
			}
		})
	}
}

// TestScheduleMisfireGraceUpdate pins what an update sends: a changed limit as its value, a removed one
// as null, and an unchanged one not at all. An API without the attribute refuses a configured limit
// before any write.
func TestScheduleMisfireGraceUpdate(t *testing.T) {
	for _, tt := range []struct {
		name                string
		older               bool
		config, state, plan types.Int64
		want                map[string]any // the PATCH's attributes, nil for no PATCH
		wantState           types.Int64
		wantError           string
	}{
		{"changed", false, types.Int64Value(0), types.Int64Value(3600), types.Int64Value(0), map[string]any{"misfire-grace": float64(0)}, types.Int64Value(0), ""},
		{"removed", false, types.Int64Null(), types.Int64Value(0), types.Int64Value(3600), map[string]any{"misfire-grace": nil}, types.Int64Value(3600), ""},
		{"unchanged", false, types.Int64Value(3600), types.Int64Value(3600), types.Int64Value(3600), nil, types.Int64Value(3600), ""},
		{"not configured, never read", false, types.Int64Null(), types.Int64Null(), types.Int64Unknown(), nil, types.Int64Value(3600), ""},
		{"an API without it", true, types.Int64Value(0), types.Int64Null(), types.Int64Value(0), nil, types.Int64Null(), "misfire_grace needs"},
		{"out of range, known at apply", false, types.Int64Value(59), types.Int64Value(3600), types.Int64Value(59), nil, types.Int64Value(3600), "0, or 60 to 604800"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			api := &scheduleGraceAPI{older: tt.older}
			r := newScheduleGraceResource(t, api)
			s, p := tfsdk.State{Schema: scheduleSchema(2)}, tfsdk.Plan{Schema: scheduleSchema(2)}
			if d := s.Set(ctx, scheduleWithGrace(tt.state)); d.HasError() {
				t.Fatal(d)
			}
			if d := p.Set(ctx, scheduleWithGrace(tt.plan)); d.HasError() {
				t.Fatal(d)
			}
			resp := &resource.UpdateResponse{State: s}
			r.Update(ctx, resource.UpdateRequest{Config: scheduleGraceConfig(t, tt.config), Plan: p, State: s}, resp)
			if tt.wantError == "" && resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if tt.wantError != "" && (!resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), tt.wantError)) {
				t.Errorf("diagnostics = %v, want an error with %q", resp.Diagnostics, tt.wantError)
			}
			var sent map[string]any
			for i, req := range api.requests {
				if strings.HasPrefix(req, http.MethodPatch) {
					sent = api.bodies[i]
				}
			}
			if !reflect.DeepEqual(sent, tt.want) {
				t.Errorf("the PATCH sent %v, want %v", sent, tt.want)
			}
			var got modelStackweaverAnsibleSchedule
			if d := resp.State.Get(ctx, &got); d.HasError() {
				t.Fatal(d)
			}
			if !got.MisfireGrace.Equal(tt.wantState) {
				t.Errorf("state misfire_grace %v, want %v", got.MisfireGrace, tt.wantState)
			}
		})
	}
}

// TestScheduleMisfireGraceCreate pins the create: a configured limit is sent, 0 included, one left out is
// not and reads as Stackweaver's default, and an API without the attribute refuses a configured limit
// before it creates anything.
func TestScheduleMisfireGraceCreate(t *testing.T) {
	for _, tt := range []struct {
		name      string
		older     bool
		plan      types.Int64
		want      any // misfire-grace in the POST, nil when it is left out
		wantState types.Int64
		wantError bool
	}{
		{"no limit", false, types.Int64Value(0), float64(0), types.Int64Value(0), false},
		{"left out", false, types.Int64Unknown(), nil, types.Int64Value(3600), false},
		{"left out, an API without it", true, types.Int64Unknown(), nil, types.Int64Null(), false},
		{"an API without it", true, types.Int64Value(0), nil, types.Int64Null(), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api := &scheduleGraceAPI{older: tt.older}
			plan := scheduleWithGrace(tt.plan)
			plan.ID, plan.JobTemplateID = types.StringUnknown(), types.StringValue("3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f")
			resp := scheduleCreate(t, newScheduleGraceResource(t, api), plan)
			if resp.Diagnostics.HasError() != tt.wantError {
				t.Fatalf("diagnostics = %v, want an error: %v", resp.Diagnostics, tt.wantError)
			}
			posts := 0
			for i, req := range api.requests {
				if strings.HasPrefix(req, http.MethodPost) {
					posts++
					if got := api.bodies[i]["misfire-grace"]; got != tt.want {
						t.Errorf("the create sent misfire-grace %v, want %v", got, tt.want)
					}
				}
			}
			if tt.wantError {
				if posts != 0 {
					t.Errorf("%d creates after the refusal, want none", posts)
				}
				return
			}
			var got modelStackweaverAnsibleSchedule
			if d := resp.State.Get(t.Context(), &got); d.HasError() {
				t.Fatal(d)
			}
			if !got.MisfireGrace.Equal(tt.wantState) {
				t.Errorf("state misfire_grace %v, want %v", got.MisfireGrace, tt.wantState)
			}
		})
	}
}

// TestScheduleReadsLastSkip pins the refresh: the limit and the last skip as Stackweaver returns them,
// null while the schedule has skipped nothing or the API does not return them.
func TestScheduleReadsLastSkip(t *testing.T) {
	r := &resourceStackweaverAnsibleSchedule{}
	grace := 0
	got := r.stateFromSchedule(&stackweaver.AnsibleSchedule{
		MisfireGrace: &grace, LastSkippedAt: "2026-12-26T02:00:00Z", LastSkipReason: "queue_full",
	}, scheduleWithGrace(types.Int64Value(3600)), false)
	if got.MisfireGrace.ValueInt64() != 0 || got.MisfireGrace.IsNull() ||
		got.LastSkippedAt.ValueString() != "2026-12-26T02:00:00Z" || got.LastSkipReason.ValueString() != "queue_full" {
		t.Errorf("limit %v, last skip %v %v", got.MisfireGrace, got.LastSkippedAt, got.LastSkipReason)
	}
	got = r.stateFromSchedule(&stackweaver.AnsibleSchedule{}, scheduleWithGrace(types.Int64Null()), false)
	if !got.MisfireGrace.IsNull() || !got.LastSkippedAt.IsNull() || !got.LastSkipReason.IsNull() {
		t.Errorf("an older API read as limit %v, last skip %v %v; want null", got.MisfireGrace, got.LastSkippedAt, got.LastSkipReason)
	}
}

// TestScheduleMisfireGraceRange holds the attribute to the API's range at both ends.
func TestScheduleMisfireGraceRange(t *testing.T) {
	for v, valid := range map[int64]bool{-1: false, 0: true, 1: false, 59: false, 60: true, 604800: true, 604801: false} {
		if got := scheduleMisfireGraceError(types.Int64Value(v)) == ""; got != valid {
			t.Errorf("misfire_grace = %d valid %v, want %v", v, got, valid)
		}
	}
	if msg := scheduleMisfireGraceError(types.Int64Unknown()) + scheduleMisfireGraceError(types.Int64Null()); msg != "" {
		t.Errorf("an unknown or absent limit is refused: %s", msg)
	}
}

// TestAccStackweaverAnsibleSchedule_misfireGrace creates a schedule with a limit, changes it, removes it
// and finds the default with no change planned after it, and finds a limit changed in Stackweaver as
// drift.
func TestAccStackweaverAnsibleSchedule_misfireGrace(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org, token := testAccOrganization(), os.Getenv("TFE_TOKEN")
	inv, name := testAccName("inv-grace"), testAccName("sched-grace")
	const addr = "stackweaver_ansible_schedule.s"
	config := func(grace string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory_source" "src" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[2]q
  source_type  = "aws"
}

resource "stackweaver_ansible_schedule" "s" {
  name                = %[3]q
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.src.id
  cron_expression     = "0 4 * * *"
%[4]s}
`, org, inv, name, grace)
	}
	var id string
	// api reads the limit through the API and checks that the schedule kept its id.
	api := func(want float64) acc.TestCheckFunc {
		return func(s *terraform.State) error {
			got := s.RootModule().Resources[addr].Primary.ID
			if id == "" {
				id = got
			}
			if got != id {
				return fmt.Errorf("schedule id %s, want %s kept", got, id)
			}
			doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, token)
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("reading the schedule: %d, %w", status, err)
			}
			if v := testAccAttribute(doc, "misfire-grace"); v != want {
				return fmt.Errorf("misfire-grace %v, want %v", v, want)
			}
			return nil
		}
	}
	state := func(want int64) []statecheck.StateCheck {
		return []statecheck.StateCheck{
			statecheck.ExpectKnownValue(addr, tfjsonpath.New("misfire_grace"), knownvalue.Int64Exact(want)),
		}
	}
	update := acc.ConfigPlanChecks{
		PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
		PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
	}
	acc.Test(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []acc.TestStep{
			{
				Config:      config("  misfire_grace       = 59\n"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`0, or 60 to\s+604800`),
			},
			{Config: config("  misfire_grace       = 1800\n"), Check: api(1800), ConfigStateChecks: state(1800)},
			{Config: config("  misfire_grace       = 0\n"), ConfigPlanChecks: update, Check: api(0), ConfigStateChecks: state(0)},
			{Config: config(""), ConfigPlanChecks: update, Check: api(3600), ConfigStateChecks: state(3600)},
			{
				// A limit set through the API is drift: the plan returns the schedule to the default.
				PreConfig: func() {
					if _, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/schedules/"+id, map[string]any{
						"data": map[string]any{"type": "schedules", "attributes": map[string]any{"misfire-grace": 86400}},
					}, token); err != nil || status >= 300 {
						t.Fatalf("setting the limit through the API: %d, %v", status, err)
					}
				},
				Config: config(""), ConfigPlanChecks: update, Check: api(3600), ConfigStateChecks: state(3600),
			},
		},
	})
}

// TestAccStackweaverAnsibleSchedule_lastSkip imports a schedule that has skipped an occurrence and
// finds the skip the API returns. The scheduler decides when a schedule skips, so the test takes one
// that already has.
func TestAccStackweaverAnsibleSchedule_lastSkip(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	id := testAccRequireEnv(t, "STACKWEAVER_ACC_SKIPPED_SCHEDULE_ID")[0]
	doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+id, nil, os.Getenv("TFE_TOKEN"))
	if err != nil || status != http.StatusOK {
		t.Fatalf("reading the schedule: %d, %v", status, err)
	}
	at, _ := testAccAttribute(doc, "last-skipped-at").(string)
	reason, _ := testAccAttribute(doc, "last-skip-reason").(string)
	if at == "" || reason == "" {
		t.Fatalf("schedule %s has skipped nothing: %q %q", id, at, reason)
	}
	acc.Test(t, acc.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []acc.TestStep{{
			Config: fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_schedule" "s" {
  name            = "imported"
  type            = "workflow"
  workflow_id     = "00000000-0000-0000-0000-000000000000"
  cron_expression = "0 4 * * *"
}
`, testAccOrganization()),
			ResourceName:  "stackweaver_ansible_schedule.s",
			ImportState:   true,
			ImportStateId: id,
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				if len(states) != 1 {
					return fmt.Errorf("imported %d states, want 1", len(states))
				}
				if a := states[0].Attributes; a["last_skipped_at"] != at || a["last_skip_reason"] != reason {
					return fmt.Errorf("last skip %q %q, want %q %q", a["last_skipped_at"], a["last_skip_reason"], at, reason)
				}
				return nil
			},
		}},
	})
}
