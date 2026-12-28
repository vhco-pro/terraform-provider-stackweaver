// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// modifyPlanAPI answers GET of the schedule with the given config and GET of known targets; any other
// path is 404. It records each request.
type modifyPlanAPI struct {
	mu      sync.Mutex
	config  string
	targets map[string]bool
	bodies  map[string]string // a target path answered with this document
	// projectOrg is the organization name /projects/prj-1 answers (default acme, the provider's), and
	// inventoryOrg the organization UUID /ansible/inventories/inv-1 answers (default acme's).
	projectOrg, inventoryOrg string
	requests                 []string
}

// testAcmeOrgID is the UUID /organizations/acme answers as its external-id.
const testAcmeOrgID = "0e9a6b9e-0000-4000-8000-00000000ac3e"

// testTargetRelationships links a fake target to project prj-1, inventory inv-1 and acme.
const testTargetRelationships = `"relationships":{"project":{"data":{"id":"prj-1","type":"projects"}},
  "inventory":{"data":{"id":"inv-1","type":"ansible-inventories"}},
  "organization":{"data":{"id":"` + testAcmeOrgID + `","type":"organizations"}}}`

func (a *modifyPlanAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/v2")
	a.requests = append(a.requests, r.Method+" "+p)
	w.Header().Set("Content-Type", "application/vnd.api+json")
	switch {
	case r.Method == http.MethodGet && p == "/ansible/schedules/sch-1":
		_, _ = w.Write([]byte(`{"data":{"id":"sch-1","type":"schedules","attributes":{"name":"nightly","schedule-type":"job_template",
		  "cron-expression":"0 4 * * *","timezone":"UTC","status":"disabled","config":` + a.config + `},
		  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`))
	case r.Method == http.MethodGet && a.bodies[p] != "":
		_, _ = w.Write([]byte(a.bodies[p]))
	case r.Method == http.MethodGet && a.targets[p]:
		_, _ = w.Write([]byte(`{"data":{"id":"x","type":"t","attributes":{},` + testTargetRelationships + `}}`))
	case r.Method == http.MethodGet && p == "/projects/prj-1":
		org := a.projectOrg
		if org == "" {
			org = "acme"
		}
		_, _ = w.Write([]byte(`{"data":{"id":"prj-1","type":"projects","relationships":{"organization":{"data":{"id":"` + org + `","type":"organizations"}}}}}`))
	case r.Method == http.MethodGet && p == "/ansible/inventories/inv-1":
		org := a.inventoryOrg
		if org == "" {
			org = testAcmeOrgID
		}
		_, _ = w.Write([]byte(`{"data":{"id":"inv-1","type":"ansible-inventories","relationships":{"organization":{"data":{"id":"` + org + `","type":"organizations"}}}}}`))
	case r.Method == http.MethodGet && p == "/organizations/acme":
		_, _ = w.Write([]byte(`{"data":{"id":"acme","type":"organizations","attributes":{"external-id":"` + testAcmeOrgID + `"}}}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"status":"404","title":"Not Found","detail":"resource not found"}]}`))
	}
}

// scheduleModifyPlan runs the resource's ModifyPlan from state to plan with the given replacement
// paths already planned, against api.
func scheduleModifyPlan(t *testing.T, api *modifyPlanAPI, state, plan modelStackweaverAnsibleSchedule, replace ...string) *resource.ModifyPlanResponse {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r := &resourceStackweaverAnsibleSchedule{}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	ctx := context.Background()
	sch := scheduleSchema(2)
	p, s := tfsdk.Plan{Schema: sch}, tfsdk.State{Schema: sch}
	if d := p.Set(ctx, plan); d.HasError() {
		t.Fatal(d)
	}
	if d := s.Set(ctx, state); d.HasError() {
		t.Fatal(d)
	}
	resp := &resource.ModifyPlanResponse{Plan: p}
	for _, a := range replace {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root(a))
	}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{State: s, Plan: p}, resp)
	return resp
}

// TestSchedulePlanRefusesMissingTarget pins R-30 F-01: when refresh found the schedule's own target
// cleared and the configuration still names a known id, the plan reads that target; while it is
// missing (404) the plan fails and nothing is replaced. A target that exists passes.
func TestSchedulePlanRefusesMissingTarget(t *testing.T) {
	const jt = "5c1e0a3e-7d42-4b8f-9a10-000000000001"
	state := scheduleStoredState("")
	state.JobTemplateID = types.StringNull()
	plan := state
	plan.JobTemplateID = types.StringValue(jt)
	api := &modifyPlanAPI{config: "{}"}
	resp := scheduleModifyPlan(t, api, state, plan, "job_template_id")
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), jt) {
		t.Fatalf("diagnostics = %v, want the plan refused naming the missing job template", resp.Diagnostics)
	}
	api = &modifyPlanAPI{config: "{}", targets: map[string]bool{"/ansible/job-templates/" + jt: true}}
	if resp := scheduleModifyPlan(t, api, state, plan, "job_template_id"); resp.Diagnostics.HasError() {
		t.Fatalf("an existing target: %v, want the replacement allowed", resp.Diagnostics)
	}
}

// TestSchedulePlanRefusesLegacyConfigReplacement pins R-30 F-02: a replacement deletes the schedule and
// creates it from the four typed launch values, so while its stored config holds values Terraform
// cannot manage, the plan is refused and the original keeps its config. Without a replacement, or with
// a clean config, the plan passes.
func TestSchedulePlanRefusesLegacyConfigReplacement(t *testing.T) {
	state := scheduleStoredState("")
	plan := state
	// A type change replaces the schedule; a date change no longer does (the Schedules redesign).
	plan.Type, plan.JobTemplateID, plan.PlaybookID = types.StringValue("playbook_sync"), types.StringNull(), types.StringValue("pb-1")
	jt := map[string]bool{"/ansible/playbooks/pb-1": true}
	api := &modifyPlanAPI{config: `{"limit":"web","forks":5}`, targets: jt}
	resp := scheduleModifyPlan(t, api, state, plan, "type")
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "1 unsupported key") || strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "forks") {
		t.Fatalf("diagnostics = %v, want the replacement refused reporting 1 unsupported key without echoing forks", resp.Diagnostics)
	}
	for _, req := range api.requests {
		if !strings.HasPrefix(req, "GET") {
			t.Errorf("sent %s, want only reads", req)
		}
	}
	api = &modifyPlanAPI{config: `{"limit":"web"}`, targets: jt}
	if resp := scheduleModifyPlan(t, api, state, plan, "type"); resp.Diagnostics.HasError() {
		t.Fatalf("a clean config: %v, want the replacement allowed", resp.Diagnostics)
	}
	api = &modifyPlanAPI{config: `{"forks":5}`}
	if resp := scheduleModifyPlan(t, api, state, state); resp.Diagnostics.HasError() || len(api.requests) != 0 {
		t.Fatalf("no replacement: %v, requests %v; want no refusal and no read", resp.Diagnostics, api.requests)
	}
}

// TestSchedulePlanRefusesIneligibleInventory pins R-31 F-02: when refresh found an inventory_sync
// schedule's inventory cleared and the configuration names a known inventory, the plan reads it and
// fails unless Stackweaver would accept it: a VCS inventory with a connection, a repository and a path
// that has an applied sync, which the read shows as a set last-sync-at.
func TestSchedulePlanRefusesIneligibleInventory(t *testing.T) {
	const inv = "5c1e0a3e-7d42-4b8f-9a10-000000000009"
	state := scheduleStoredState("")
	state.Type, state.JobTemplateID, state.InventoryID = types.StringValue("inventory_sync"), types.StringNull(), types.StringNull()
	plan := state
	plan.InventoryID = types.StringValue(inv)
	doc := func(attrs string) string {
		return `{"data":{"id":"` + inv + `","type":"ansible-inventories","attributes":{"name":"b","inventory-type":"vcs",` + attrs + `},` + testTargetRelationships + `}}`
	}
	for name, attrs := range map[string]string{
		"never synced":  `"vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","last-sync-at":null,"last-sync-status":"syncing"`,
		"no connection": `"vcs-repository":"r","inventory-path":"p","last-sync-at":"2026-12-01T00:00:00Z","last-sync-status":"successful"`,
	} {
		api := &modifyPlanAPI{config: "{}", bodies: map[string]string{"/ansible/inventories/" + inv: doc(attrs)}}
		resp := scheduleModifyPlan(t, api, state, plan)
		if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "first sync") {
			t.Errorf("%s: diagnostics = %v, want the plan refused with what makes the inventory eligible", name, resp.Diagnostics)
		}
	}
	api := &modifyPlanAPI{config: "{}", bodies: map[string]string{"/ansible/inventories/" + inv: doc(
		`"vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","last-sync-at":"2026-12-01T00:00:00Z","last-sync-status":"failed"`)}}
	if resp := scheduleModifyPlan(t, api, state, plan); resp.Diagnostics.HasError() {
		t.Errorf("an inventory with an applied sync: %v, want the replacement allowed", resp.Diagnostics)
	}
}

// TestSchedulePlanRefusesUnknownType pins #70: an existing schedule's type unknown at plan would
// replace it, and Stackweaver creates the replacement enabled without its run history, so the plan is
// refused before any request; a known type passes.
func TestSchedulePlanRefusesUnknownType(t *testing.T) {
	state := scheduleStoredState("")
	plan := state
	plan.Type = types.StringUnknown()
	api := &modifyPlanAPI{config: "{}"}
	resp := scheduleModifyPlan(t, api, state, plan, "type")
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "type must be known at plan") {
		t.Fatalf("diagnostics = %v, want the unknown type refused", resp.Diagnostics)
	}
	if len(api.requests) != 0 {
		t.Errorf("requests %v, want none", api.requests)
	}
	if resp := scheduleModifyPlan(t, &modifyPlanAPI{config: "{}"}, state, state); resp.Diagnostics.HasError() {
		t.Errorf("a known type: %v, want no refusal", resp.Diagnostics)
	}
}

// TestScheduleReplacedConfigRefusal pins #74: the create half of a replacement Terraform selects
// outside the provider's plan (lifecycle.replace_triggered_by, -replace) reads the replaced schedule
// named in private state and fails while its stored config holds values Terraform cannot manage; a
// clean config, a schedule that is gone, and a first create (no private id) pass.
func TestScheduleReplacedConfigRefusal(t *testing.T) {
	if got := scheduleReplacedID([]byte(`{"id":"sch-1"}`)); got != "sch-1" {
		t.Errorf("scheduleReplacedID = %q, want sch-1", got)
	}
	for _, raw := range []string{"", "null", "{}", "not json"} {
		if got := scheduleReplacedID([]byte(raw)); got != "" {
			t.Errorf("scheduleReplacedID(%q) = %q, want none", raw, got)
		}
	}
	refusal := func(api *modifyPlanAPI, id string) []string {
		t.Helper()
		srv := httptest.NewServer(api)
		t.Cleanup(srv.Close)
		c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
		if err != nil {
			t.Fatal(err)
		}
		r := &resourceStackweaverAnsibleSchedule{}
		r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
		var details []string
		for _, d := range r.replacedConfigRefusal(context.Background(), id).Errors() {
			details = append(details, d.Detail())
		}
		return details
	}
	got := refusal(&modifyPlanAPI{config: `{"limit":"web","forks":5}`}, "sch-1")
	if len(got) != 1 || !strings.Contains(got[0], "1 unsupported key") || strings.Contains(got[0], "forks") || !strings.Contains(got[0], "replace_triggered_by") {
		t.Fatalf("errors = %v, want one refusal reporting 1 unsupported key and replace_triggered_by without echoing forks", got)
	}
	if got := refusal(&modifyPlanAPI{config: `{"limit":"web"}`}, "sch-1"); len(got) != 0 {
		t.Errorf("a clean config: %v, want the replacement allowed", got)
	}
	if got := refusal(&modifyPlanAPI{config: `{"forks":5}`}, "sch-gone"); len(got) != 0 {
		t.Errorf("a schedule that is gone: %v, want the replacement allowed", got)
	}
}

// TestSchedulePlanRefusesReplacementTargetGaps pins #73: every planned replacement reads its known own
// target, so a type change to a missing target fails at plan, and a target of another organization
// than the provider's fails as well, whether Stackweaver names that organization by name (a job
// template's project) or by UUID (an inventory source's inventory). The same targets in the
// provider's organization pass.
func TestSchedulePlanRefusesReplacementTargetGaps(t *testing.T) {
	const src = "5c1e0a3e-7d42-4b8f-9a10-000000000005"
	state := scheduleStoredState("")
	typeChange := state
	typeChange.Type, typeChange.JobTemplateID, typeChange.InventorySourceID = types.StringValue("inventory_source"), types.StringNull(), types.StringValue(src)
	resp := scheduleModifyPlan(t, &modifyPlanAPI{config: "{}"}, state, typeChange, "type")
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), src+" does not exist") {
		t.Errorf("a type change to a missing target: %v, want the plan refused naming it", resp.Diagnostics)
	}
	srcTarget := map[string]bool{"/ansible/inventory-sources/" + src: true}
	if resp := scheduleModifyPlan(t, &modifyPlanAPI{config: "{}", targets: srcTarget}, state, typeChange, "type"); resp.Diagnostics.HasError() {
		t.Errorf("a type change to an existing target of acme: %v, want the replacement allowed", resp.Diagnostics)
	}
	resp = scheduleModifyPlan(t, &modifyPlanAPI{config: "{}", targets: srcTarget, inventoryOrg: "0e9a6b9e-0000-4000-8000-0000000000be"}, state, typeChange, "type")
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "another organization") {
		t.Errorf("an inventory source of another organization: %v, want the plan refused", resp.Diagnostics)
	}

	const jt = "5c1e0a3e-7d42-4b8f-9a10-000000000002"
	move := state
	move.JobTemplateID = types.StringValue(jt)
	jtTarget := map[string]bool{"/ansible/job-templates/" + jt: true}
	resp = scheduleModifyPlan(t, &modifyPlanAPI{config: "{}", targets: jtTarget, projectOrg: "other"}, state, move, "job_template_id")
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "another organization") {
		t.Errorf("a job template of another organization: %v, want the plan refused", resp.Diagnostics)
	}
	if resp := scheduleModifyPlan(t, &modifyPlanAPI{config: "{}", targets: jtTarget}, state, move, "job_template_id"); resp.Diagnostics.HasError() {
		t.Errorf("a job template of acme: %v, want the replacement allowed", resp.Diagnostics)
	}
}

// TestScheduleDateChangeIsNoReplacement pins AC-01 and AC-02: a changed or removed date updates the
// schedule in place, so the plan reads nothing for it even while the stored config holds values
// Terraform cannot manage, and an empty date against a null one is no change.
func TestScheduleDateChangeIsNoReplacement(t *testing.T) {
	state := scheduleStoredState("")
	state.EndDateTime = types.StringValue("2027-06-01T00:00:00Z")
	plan := state
	plan.StartDateTime = types.StringValue("2027-01-01T00:00:00Z")
	plan.EndDateTime = types.StringNull()
	if scheduleReplacementPlanned(state, plan) {
		t.Error("a date change plans a replacement, want an update in place")
	}
	api := &modifyPlanAPI{config: `{"forks":5}`}
	if resp := scheduleModifyPlan(t, api, state, plan); resp.Diagnostics.HasError() || len(api.requests) != 0 {
		t.Fatalf("diagnostics %v, requests %v; want neither for a date change", resp.Diagnostics, api.requests)
	}
	for _, c := range []struct{ plan, state types.String }{
		{types.StringValue(""), types.StringNull()}, {types.StringNull(), types.StringValue("")},
		{types.StringValue(""), types.StringValue("")}, {types.StringUnknown(), types.StringValue("2027-01-01T00:00:00Z")},
	} {
		if scheduleDateChanged(c.plan, c.state) {
			t.Errorf("plan %v against state %v is a change, want none", c.plan, c.state)
		}
	}
	if !scheduleDateChanged(types.StringNull(), types.StringValue("2027-01-01T00:00:00Z")) {
		t.Error("a removed date is no change, want one that clears it")
	}
}

// TestSchedulePlanChecksWorkflowOrganization pins AC-05: a replacement onto a workflow reads the
// workflow's organization, and passes for one of the provider's organization and fails for another's.
func TestSchedulePlanChecksWorkflowOrganization(t *testing.T) {
	state := scheduleStoredState("")
	state.Type, state.JobTemplateID, state.WorkflowID = types.StringValue("workflow"), types.StringNull(), types.StringValue("wf-old")
	plan := state
	plan.WorkflowID = types.StringValue("wf-new")
	workflow := func(org string) map[string]string {
		return map[string]string{"/ansible/workflows/wf-new": `{"data":{"id":"wf-new","type":"ansible-workflows","attributes":{},
		  "relationships":{"organization":{"data":{"id":"` + org + `","type":"organizations"}}}}}`}
	}
	api := &modifyPlanAPI{config: "{}", bodies: workflow(testAcmeOrgID)}
	if resp := scheduleModifyPlan(t, api, state, plan, "workflow_id"); resp.Diagnostics.HasError() {
		t.Fatalf("a workflow of acme: %v, want the replacement allowed", resp.Diagnostics)
	}
	api = &modifyPlanAPI{config: "{}", bodies: workflow("0e9a6b9e-0000-4000-8000-0000000000ff")}
	resp := scheduleModifyPlan(t, api, state, plan, "workflow_id")
	if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Schedule target in another organization" {
		t.Fatalf("diagnostics = %v, want the replacement refused for another organization's workflow", resp.Diagnostics)
	}
}

// assertOnlyReads fails the test if any recorded request was not a GET, proving a refused plan does
// not delete or mutate the schedule or its run record.
func assertOnlyReads(t *testing.T, requests []string) {
	t.Helper()
	for _, req := range requests {
		if !strings.HasPrefix(req, "GET ") {
			t.Errorf("sent %s, want only reads so the schedule and its run record stay", req)
		}
	}
}

// TestSchedulePlanClearedTargetInventoryEligibility pins that a replacement after refresh cleared an
// inventory_sync target uses sync-schedulable when the API reports it: an inventory synced long ago
// (last-sync-at set) with sync-schedulable false fails with one error, an inventory with
// sync-schedulable true passes even without last-sync-at, an inventory with sync-schedulable false
// and no last-sync-at produces one error (not two), and an inventory of another organization with
// sync-schedulable false stops at the organization error.
func TestSchedulePlanClearedTargetInventoryEligibility(t *testing.T) {
	const inv = "5c1e0a3e-7d42-4b8f-9a10-000000000019"
	const otherOrg = "0e9a6b9e-0000-4000-8000-0000000000be"
	state := scheduleStoredState("")
	state.Type = types.StringValue("inventory_sync")
	state.JobTemplateID = types.StringNull()
	state.InventoryID = types.StringNull()
	state.RunCount = types.Int64Value(7)
	state.LastRunAt = types.StringValue("2026-12-01T00:00:00Z")
	plan := state
	plan.InventoryID = types.StringValue(inv)

	invDoc := func(orgID, attrs string) map[string]string {
		return map[string]string{
			"/ansible/inventories/" + inv: `{"data":{"id":"` + inv + `","type":"ansible-inventories","attributes":{"name":"fleet","inventory-type":"vcs",` + attrs + `},` +
				`"relationships":{"organization":{"data":{"id":"` + orgID + `","type":"organizations"}}}}}`,
		}
	}

	t.Run("synced long ago with sync-schedulable false fails with one error", func(t *testing.T) {
		api := &modifyPlanAPI{
			config: "{}",
			bodies: invDoc(testAcmeOrgID, `"vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","last-sync-at":"2025-01-01T00:00:00Z","last-sync-status":"successful","sync-schedulable":false`),
		}
		// scheduleInventoryEligibility itself must honor sync-schedulable.
		srv := httptest.NewServer(api)
		t.Cleanup(srv.Close)
		c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
		if err != nil {
			t.Fatal(err)
		}
		if d := scheduleInventoryEligibility(t.Context(), c, inv); !d.HasError() {
			t.Fatalf("scheduleInventoryEligibility passed for sync-schedulable=false with last-sync-at set; want refusal")
		}
		api.requests = nil
		resp := scheduleModifyPlan(t, api, state, plan, "inventory_id")
		if resp.Diagnostics.ErrorsCount() != 1 {
			t.Fatalf("errors = %v, want 1 refusal", resp.Diagnostics)
		}
		assertOnlyReads(t, api.requests)
	})

	t.Run("never synced with sync-schedulable false fails with one error", func(t *testing.T) {
		api := &modifyPlanAPI{
			config: "{}",
			bodies: invDoc(testAcmeOrgID, `"vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","last-sync-at":null,"sync-schedulable":false`),
		}
		resp := scheduleModifyPlan(t, api, state, plan, "inventory_id")
		if resp.Diagnostics.ErrorsCount() != 1 {
			t.Fatalf("errors = %v, want 1 refusal (no duplicate eligibility error)", resp.Diagnostics)
		}
		detail := resp.Diagnostics.Errors()[0].Detail()
		for _, want := range []string{"not yet a valid target", "cannot be the target of an inventory_sync schedule"} {
			if !strings.Contains(detail, want) {
				t.Errorf("error detail %q missing %q", detail, want)
			}
		}
		assertOnlyReads(t, api.requests)
	})

	t.Run("sync-schedulable true passes even without last-sync-at", func(t *testing.T) {
		api := &modifyPlanAPI{
			config: "{}",
			bodies: invDoc(testAcmeOrgID, `"vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","sync-schedulable":true`),
		}
		resp := scheduleModifyPlan(t, api, state, plan, "inventory_id")
		if resp.Diagnostics.HasError() {
			t.Fatalf("sync-schedulable=true refused: %v, want allowed", resp.Diagnostics)
		}
		assertOnlyReads(t, api.requests)
	})

	t.Run("other organization with sync-schedulable false reports only the organization error", func(t *testing.T) {
		api := &modifyPlanAPI{
			config: "{}",
			bodies: invDoc(otherOrg, `"vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","last-sync-at":null,"sync-schedulable":false`),
		}
		resp := scheduleModifyPlan(t, api, state, plan, "inventory_id")
		if resp.Diagnostics.ErrorsCount() != 1 || resp.Diagnostics.Errors()[0].Summary() != "Schedule target in another organization" {
			t.Fatalf("diagnostics = %v, want only the organization error", resp.Diagnostics)
		}
		assertOnlyReads(t, api.requests)
	})
}

// TestSchedulePlanClearedTargetOrganizationAndTypeChange pins the organization and type-change gaps
// when refresh cleared the old target: a replacement naming another organization's target fails with
// no writes, and a change of type after the target was deleted checks the new type's target.
func TestSchedulePlanClearedTargetOrganizationAndTypeChange(t *testing.T) {
	const (
		otherOrg = "0e9a6b9e-0000-4000-8000-0000000000be"
		inv      = "5c1e0a3e-7d42-4b8f-9a10-000000000021"
		pb       = "5c1e0a3e-7d42-4b8f-9a10-000000000022"
		missing  = "5c1e0a3e-7d42-4b8f-9a10-000000000023"
	)
	cleared := func(typ string) modelStackweaverAnsibleSchedule {
		s := scheduleStoredState("")
		s.Type = types.StringValue(typ)
		s.JobTemplateID = types.StringNull()
		s.InventorySourceID = types.StringNull()
		s.PlaybookID = types.StringNull()
		s.WorkflowID = types.StringNull()
		s.InventoryID = types.StringNull()
		s.RunCount = types.Int64Value(4)
		s.LastRunAt = types.StringValue("2026-12-01T00:00:00Z")
		return s
	}

	t.Run("playbook in another organization after cleared target", func(t *testing.T) {
		state := cleared("playbook_sync")
		plan := state
		plan.PlaybookID = types.StringValue(pb)
		api := &modifyPlanAPI{config: "{}", targets: map[string]bool{"/ansible/playbooks/" + pb: true}, projectOrg: "other"}
		resp := scheduleModifyPlan(t, api, state, plan, "playbook_id")
		if resp.Diagnostics.ErrorsCount() != 1 || resp.Diagnostics.Errors()[0].Summary() != "Schedule target in another organization" {
			t.Fatalf("diagnostics = %v, want only the organization error", resp.Diagnostics)
		}
		assertOnlyReads(t, api.requests)
	})

	t.Run("type change after cleared target to missing target", func(t *testing.T) {
		state := cleared("job_template")
		plan := state
		plan.Type = types.StringValue("playbook_sync")
		plan.PlaybookID = types.StringValue(missing)
		api := &modifyPlanAPI{config: "{}"}
		resp := scheduleModifyPlan(t, api, state, plan, "type", "playbook_id")
		if resp.Diagnostics.ErrorsCount() != 1 || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), missing+" does not exist") {
			t.Fatalf("diagnostics = %v, want missing target refusal naming %s", resp.Diagnostics, missing)
		}
		assertOnlyReads(t, api.requests)
	})

	t.Run("type change after cleared target to ineligible inventory", func(t *testing.T) {
		state := cleared("job_template")
		plan := state
		plan.Type = types.StringValue("inventory_sync")
		plan.InventoryID = types.StringValue(inv)
		api := &modifyPlanAPI{
			config: "{}",
			bodies: map[string]string{
				"/ansible/inventories/" + inv: `{"data":{"id":"` + inv + `","type":"ansible-inventories","attributes":{"name":"old","inventory-type":"vcs","vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","last-sync-at":"2025-01-01T00:00:00Z","sync-schedulable":false},"relationships":{"organization":{"data":{"id":"` + testAcmeOrgID + `","type":"organizations"}}}}}`,
			},
		}
		resp := scheduleModifyPlan(t, api, state, plan, "type", "inventory_id")
		if resp.Diagnostics.ErrorsCount() != 1 {
			t.Fatalf("diagnostics = %v, want 1 eligibility refusal", resp.Diagnostics)
		}
		assertOnlyReads(t, api.requests)
	})

	t.Run("type change after cleared target to other organization inventory", func(t *testing.T) {
		state := cleared("job_template")
		plan := state
		plan.Type = types.StringValue("inventory_sync")
		plan.InventoryID = types.StringValue(inv)
		api := &modifyPlanAPI{
			config: "{}",
			bodies: map[string]string{
				"/ansible/inventories/" + inv: `{"data":{"id":"` + inv + `","type":"ansible-inventories","attributes":{"name":"other","inventory-type":"vcs","vcs-connection-id":"c-1","vcs-repository":"r","inventory-path":"p","last-sync-at":"2026-12-01T00:00:00Z","sync-schedulable":true},"relationships":{"organization":{"data":{"id":"` + otherOrg + `","type":"organizations"}}}}}`,
			},
		}
		resp := scheduleModifyPlan(t, api, state, plan, "type", "inventory_id")
		if resp.Diagnostics.ErrorsCount() != 1 || resp.Diagnostics.Errors()[0].Summary() != "Schedule target in another organization" {
			t.Fatalf("diagnostics = %v, want only the organization error", resp.Diagnostics)
		}
		assertOnlyReads(t, api.requests)
	})

	t.Run("type change after cleared target to unknown new target is refused", func(t *testing.T) {
		state := cleared("job_template")
		plan := state
		plan.Type = types.StringValue("playbook_sync")
		plan.PlaybookID = types.StringUnknown()
		api := &modifyPlanAPI{config: "{}"}
		resp := scheduleModifyPlan(t, api, state, plan, "type")
		if resp.Diagnostics.ErrorsCount() != 1 || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "playbook_id must be known at plan when changing") {
			t.Fatalf("diagnostics = %v, want unknown target on type change refused", resp.Diagnostics)
		}
		if len(api.requests) != 0 {
			t.Errorf("requests = %v, want none before refusal", api.requests)
		}
	})

	t.Run("type change with held target to unknown new target is refused", func(t *testing.T) {
		state := scheduleStoredState("")
		plan := state
		plan.Type = types.StringValue("playbook_sync")
		plan.JobTemplateID = types.StringNull()
		plan.PlaybookID = types.StringUnknown()
		api := &modifyPlanAPI{config: "{}"}
		resp := scheduleModifyPlan(t, api, state, plan, "type")
		if resp.Diagnostics.ErrorsCount() != 1 || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "playbook_id must be known at plan when changing") {
			t.Fatalf("diagnostics = %v, want unknown target on type change refused", resp.Diagnostics)
		}
		if len(api.requests) != 0 {
			t.Errorf("requests = %v, want none before refusal", api.requests)
		}
	})

	t.Run("same-type recreation after cleared target allows unknown target", func(t *testing.T) {
		state := cleared("playbook_sync")
		plan := state
		plan.PlaybookID = types.StringUnknown()
		api := &modifyPlanAPI{config: "{}"}
		resp := scheduleModifyPlan(t, api, state, plan, "playbook_id")
		if resp.Diagnostics.HasError() {
			t.Fatalf("same-type recreation after cleared target refused: %v, want allowed", resp.Diagnostics)
		}
		assertOnlyReads(t, api.requests)
	})
}
