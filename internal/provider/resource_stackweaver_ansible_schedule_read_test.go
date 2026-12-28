// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestScheduleRefreshMapsLastRunError pins D6 with API-shaped documents (R-12 F-05): an
// occurrence that requested a sync has a last-work-item and no last-run-error; one that requested no
// work has the API's reason and no last-work-item, and the refresh clears a work item stored before.
func TestScheduleRefreshMapsLastRunError(t *testing.T) {
	const ran = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"sync","schedule-type":"inventory_sync","inventory-id":"inv-1","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{},"last-run-status":"pending"},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "last-work-item":{"data":{"id":"wi-1","type":"work-items"}}}}}`
	got := refreshScheduleFromDoc(t, ran)
	if got.LastWorkItemID.ValueString() != "wi-1" || !got.LastRunError.IsNull() {
		t.Errorf("a run that requested a sync: last_work_item_id %v, last_run_error %v; want wi-1 and null", got.LastWorkItemID, got.LastRunError)
	}

	const noWork = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"sync","schedule-type":"inventory_sync","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{},"last-run-status":"failed",
	  "last-run-error":"the inventory was deleted"},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`
	got = refreshScheduleFromDoc(t, noWork)
	if got.LastRunError.ValueString() != "the inventory was deleted" || !got.LastWorkItemID.IsNull() {
		t.Errorf("a run that requested no work: last_run_error %v, last_work_item_id %v; want the API's reason and null (the prior wi-1 cleared)", got.LastRunError, got.LastWorkItemID)
	}
}

// TestScheduleRefreshMapsSkip pins the skip attributes of a workflow schedule: read when the API reports
// them, null when it leaves them out.
func TestScheduleRefreshMapsSkip(t *testing.T) {
	doc := func(skip string) string {
		return `{"data":{"id":"sch-1","type":"schedules","attributes":{"name":"flow","schedule-type":"workflow","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{}` + skip + `},"relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`
	}
	got := refreshScheduleFromDoc(t, doc(`,"last-skipped-at":"2026-12-26T10:00:00Z","last-skip-reason":"queue_full"`))
	if got.LastSkippedAt.ValueString() != "2026-12-26T10:00:00Z" || got.LastSkipReason.ValueString() != "queue_full" {
		t.Errorf("last_skipped_at %v, last_skip_reason %v; want the API's", got.LastSkippedAt, got.LastSkipReason)
	}
	if got = refreshScheduleFromDoc(t, doc("")); !got.LastSkippedAt.IsNull() || !got.LastSkipReason.IsNull() {
		t.Errorf("last_skipped_at %v, last_skip_reason %v; want null", got.LastSkippedAt, got.LastSkipReason)
	}
}

// refreshScheduleFromDoc refreshes a schedule whose prior state targets inventory inv-1 against a
// fake API answering GET /ansible/schedules/sch-1 with doc, and returns the refreshed state.
func refreshScheduleFromDoc(t *testing.T, doc string) modelStackweaverAnsibleSchedule {
	t.Helper()
	return refreshScheduleWith(t, doc, nil)
}

// refreshScheduleWith is refreshScheduleFromDoc with edit applied to the prior state first.
func refreshScheduleWith(t *testing.T, doc string, edit func(*modelStackweaverAnsibleSchedule)) modelStackweaverAnsibleSchedule {
	t.Helper()
	got, diags := refreshScheduleDiags(t, doc, edit)
	if diags.HasError() {
		t.Fatal(diags)
	}
	return got
}

// refreshScheduleDiags is refreshScheduleWith returning the Read diagnostics instead of failing on
// them.
func refreshScheduleDiags(t *testing.T, doc string, edit func(*modelStackweaverAnsibleSchedule)) (modelStackweaverAnsibleSchedule, diag.Diagnostics) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/ansible/schedules/sch-1") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = w.Write([]byte(doc))
	}))
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	r := &resourceStackweaverAnsibleSchedule{}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})

	sch := scheduleSchema(2)
	prior := modelStackweaverAnsibleSchedule{
		ID: types.StringValue("sch-1"), Name: types.StringValue("sync"), Type: types.StringValue("inventory_sync"),
		JobTemplateID: types.StringNull(), InventorySourceID: types.StringNull(), PlaybookID: types.StringNull(),
		WorkflowID: types.StringNull(), InventoryID: types.StringValue("inv-1"),
		CronExpression: types.StringValue("0 4 * * *"), Timezone: types.StringValue("UTC"),
		Description: types.StringNull(), StartDateTime: types.StringNull(), EndDateTime: types.StringNull(),
		ExtraVars: types.DynamicNull(), Limit: types.StringNull(), Tags: types.StringNull(), SkipTags: types.StringNull(),
		Status: types.StringNull(), NextRunAt: types.StringNull(), LastRunAt: types.StringNull(),
		LastRunStatus: types.StringNull(), LastJobID: types.StringNull(),
		LastWorkItemID: types.StringValue("wi-1"), LastRunError: types.StringNull(), RunCount: types.Int64Null(),
	}
	if edit != nil {
		edit(&prior)
	}
	state := tfsdk.State{Schema: sch}
	if d := state.Set(context.Background(), prior); d.HasError() {
		t.Fatal(d)
	}
	resp := &resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, resp)
	var got modelStackweaverAnsibleSchedule
	if !resp.Diagnostics.HasError() {
		if d := resp.State.Get(context.Background(), &got); d.HasError() {
			t.Fatal(d)
		}
	}
	return got, resp.Diagnostics
}

// TestScheduleRefreshClearsDeletedInventory pins R-8 F-01: when the target inventory is deleted, the
// API clears the schedule's inventory and omits inventory-id, so a refresh stores a null
// inventory_id and a configuration naming the inventory plans the schedule's replacement.
func TestScheduleRefreshClearsDeletedInventory(t *testing.T) {
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"sync","schedule-type":"inventory_sync","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`
	if got := refreshScheduleFromDoc(t, doc); !got.InventoryID.IsNull() {
		t.Errorf("inventory_id = %q after the inventory was deleted, want null", got.InventoryID.ValueString())
	}
}

// TestScheduleRefreshKeepsNumberPrecision pins R-14 F-04 on the read path: a large integer in
// extra_vars, alone or inside an object, reads back with every digit, as a number since #55.
func TestScheduleRefreshKeepsNumberPrecision(t *testing.T) {
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled",
	  "config":{"extra_vars":{"big":9007199254740993,"obj":{"n":9007199254740993}}}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`
	got := refreshScheduleFromDoc(t, doc)
	want := testDyn(t, map[string]attr.Value{
		"big": testNumber(t, "9007199254740993"),
		"obj": testObject(t, map[string]attr.Value{"n": testNumber(t, "9007199254740993")}),
	})
	if !got.ExtraVars.Equal(want) {
		t.Errorf("extra_vars = %s, want %s", got.ExtraVars, want)
	}
}

// TestScheduleRefreshClearsDeletedTargets pins R-17 F-02: a refresh reads job_template_id,
// inventory_source_id and playbook_id from the API's relationships, so a deleted target, which the
// API clears, reads null and the next plan replaces the schedule; a target still there keeps the
// configured spelling.
func TestScheduleRefreshClearsDeletedTargets(t *testing.T) {
	const upper = "5C1E0A3E-7D42-4B8F-9A10-000000000003"
	doc := func(typ, rel string) string {
		r := ""
		if rel != "" {
			r = `,` + rel
		}
		return `{"data":{"id":"sch-1","type":"schedules","attributes":{"name":"s","schedule-type":"` + typ + `",
		  "cron-expression":"0 4 * * *","timezone":"UTC","status":"enabled","config":{}},
		  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}` + r + `}}}`
	}
	for _, c := range []struct {
		typ, rel string
		set      func(*modelStackweaverAnsibleSchedule, types.String)
		get      func(modelStackweaverAnsibleSchedule) types.String
	}{
		{"job_template", `"job-template":{"data":{"id":"5c1e0a3e-7d42-4b8f-9a10-000000000003","type":"ansible-job-templates"}}`,
			func(m *modelStackweaverAnsibleSchedule, v types.String) { m.JobTemplateID = v },
			func(m modelStackweaverAnsibleSchedule) types.String { return m.JobTemplateID }},
		{"inventory_source", `"inventory-source":{"data":{"id":"5c1e0a3e-7d42-4b8f-9a10-000000000003","type":"inventory-sources"}}`,
			func(m *modelStackweaverAnsibleSchedule, v types.String) { m.InventorySourceID = v },
			func(m modelStackweaverAnsibleSchedule) types.String { return m.InventorySourceID }},
		{"playbook_sync", `"playbook":{"data":{"id":"5c1e0a3e-7d42-4b8f-9a10-000000000003","type":"ansible-playbooks"}}`,
			func(m *modelStackweaverAnsibleSchedule, v types.String) { m.PlaybookID = v },
			func(m modelStackweaverAnsibleSchedule) types.String { return m.PlaybookID }},
	} {
		prior := func(m *modelStackweaverAnsibleSchedule) {
			m.Type, m.InventoryID = types.StringValue(c.typ), types.StringNull()
			c.set(m, types.StringValue(upper))
		}
		if got := c.get(refreshScheduleWith(t, doc(c.typ, ""), prior)); !got.IsNull() {
			t.Errorf("%s with its target deleted: %v, want null", c.typ, got)
		}
		if got := c.get(refreshScheduleWith(t, doc(c.typ, c.rel), prior)); got.ValueString() != upper {
			t.Errorf("%s with its target: %v, want the configured %s", c.typ, got, upper)
		}
	}
}

// TestScheduleUpgradeThenRefreshReadsStoredNumber pins R-18 F-04 and D5 of #55: when 0.4.1 or the API
// already rounded a large extra_vars number, the state upgrade keeps the exact number the old config
// held, and the next refresh reads the rounded number the API stores, so a configuration writing that
// stored number plans nothing; writing the original digits quoted sends them as a string instead.
func TestScheduleUpgradeThenRefreshReadsStoredNumber(t *testing.T) {
	upgraded, resp := upgradeScheduleState(t, scheduleStateV0(types.StringValue(`{"extra_vars":{"big":9007199254740993}}`)))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if want := testDyn(t, map[string]attr.Value{"big": testNumber(t, "9007199254740993")}); !upgraded.ExtraVars.Equal(want) {
		t.Fatalf("upgraded extra_vars = %s, want the exact number the old config held, %s", upgraded.ExtraVars, want)
	}
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{"extra_vars":{"big":9007199254740992}}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "job-template":{"data":{"id":"jt-1","type":"job-templates"}}}}}`
	got := refreshScheduleWith(t, doc, func(p *modelStackweaverAnsibleSchedule) { *p = upgraded })
	stored := testDyn(t, map[string]attr.Value{"big": testNumber(t, "9007199254740992")})
	if !got.ExtraVars.Equal(stored) {
		t.Errorf("refreshed extra_vars = %s, want the API's stored number %s", got.ExtraVars, stored)
	}
	configured := scheduleLaunchValues{
		ExtraVars: testDyn(t, map[string]attr.Value{"big": types.StringValue("9007199254740993")}),
		Limit:     types.StringNull(), Tags: types.StringNull(), SkipTags: types.StringNull(),
	}
	cfg, err := configured.config()
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"extra_vars":{"big":"9007199254740993"}}`; string(body) != want {
		t.Errorf("quoted digits send config %s, want %s", body, want)
	}
}

// TestScheduleRefreshWarnsOfLegacyConfigKeys pins R-28 F-02: a schedule whose stored config holds a
// key other than the four launch values (data an older Stackweaver accepted) reads its supported
// values and warns, naming the keys and what to do, instead of looking clean.
func TestScheduleRefreshWarnsOfLegacyConfigKeys(t *testing.T) {
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{"limit":"web","forks":5,"verbosity":2}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`
	got, diags := refreshScheduleDiags(t, doc, func(p *modelStackweaverAnsibleSchedule) {
		p.Type, p.InventoryID, p.JobTemplateID = types.StringValue("job_template"), types.StringNull(), types.StringValue("jt-1")
	})
	if diags.HasError() {
		t.Fatalf("refresh failed: %v", diags)
	}
	if got.Limit.ValueString() != "web" {
		t.Errorf("limit = %v, want the supported value web", got.Limit)
	}
	if diags.WarningsCount() != 1 {
		t.Fatalf("warnings = %d, want one naming the keys", diags.WarningsCount())
	}
	w := diags.Warnings()[0].Detail()
	for _, want := range []string{"2 unsupported keys", "refuses to launch", "remove"} {
		if !strings.Contains(w, want) {
			t.Errorf("warning %q does not say %q", w, want)
		}
	}
	for _, secret := range []string{"forks", "verbosity"} {
		if strings.Contains(w, secret) {
			t.Errorf("warning %q echoed unsupported key %q", w, secret)
		}
	}
}

// TestScheduleRefreshWarnsOfMistypedLaunchValues pins R-29 F-02: a stored config with a recognized key
// of the wrong type (an older Stackweaver accepted {"limit":42}) keeps the other values it can read,
// reads the mistyped one as unset, and warns naming it.
func TestScheduleRefreshWarnsOfMistypedLaunchValues(t *testing.T) {
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"job_template","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"enabled","config":{"limit":42,"tags":"nightly"}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},
	  "job-template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`
	got, diags := refreshScheduleDiags(t, doc, func(p *modelStackweaverAnsibleSchedule) {
		p.Type, p.InventoryID, p.JobTemplateID = types.StringValue("job_template"), types.StringNull(), types.StringValue("jt-1")
		p.Limit = types.StringValue("web")
	})
	if diags.HasError() {
		t.Fatalf("refresh failed: %v", diags)
	}
	if got.Tags.ValueString() != "nightly" {
		t.Errorf("tags = %v, want the valid nightly", got.Tags)
	}
	if !got.Limit.IsNull() {
		t.Errorf("limit = %v, want unset: the stored value is not a string", got.Limit)
	}
	if diags.WarningsCount() != 1 || !strings.Contains(diags.Warnings()[0].Detail(), "limit") {
		t.Fatalf("warnings = %v, want one naming limit", diags.Warnings())
	}
}

// TestScheduleImportRefusesWorkflow pins R-29 F-03: an ID-only import of a workflow schedule is
// refused, because the read returns no workflow target (michielvha/stackweaver#1327) and a matching
// configuration would then plan a replacement; a refresh of a managed workflow schedule is not.
func TestScheduleImportRefusesWorkflow(t *testing.T) {
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"nightly","schedule-type":"workflow","cron-expression":"0 4 * * *",
	  "timezone":"UTC","status":"disabled","config":{}},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`
	_, diags := refreshScheduleDiags(t, doc, func(p *modelStackweaverAnsibleSchedule) {
		id := p.ID
		*p = modelStackweaverAnsibleSchedule{ID: id}
		nullStrings(p)
	})
	if !diags.HasError() || !strings.Contains(diags.Errors()[0].Detail(), "workflow") {
		t.Fatalf("diagnostics = %v, want the import refused for a workflow schedule", diags)
	}
	_, diags = refreshScheduleDiags(t, doc, func(p *modelStackweaverAnsibleSchedule) {
		p.Type, p.InventoryID, p.WorkflowID = types.StringValue("workflow"), types.StringNull(), types.StringValue("wf-1")
	})
	if diags.HasError() {
		t.Fatalf("a managed workflow schedule's refresh: %v, want no error", diags)
	}
}

// nullStrings sets every unset field of an import-shaped prior state to null of its type.
func nullStrings(p *modelStackweaverAnsibleSchedule) {
	for _, f := range []*types.String{&p.Name, &p.Description, &p.Type, &p.JobTemplateID, &p.InventorySourceID, &p.PlaybookID,
		&p.WorkflowID, &p.InventoryID, &p.CronExpression, &p.Timezone, &p.StartDateTime, &p.EndDateTime, &p.Limit, &p.Tags,
		&p.SkipTags, &p.Status, &p.NextRunAt, &p.LastRunAt, &p.LastRunStatus, &p.LastJobID, &p.LastWorkItemID, &p.LastRunError} {
		*f = types.StringNull()
	}
	p.ExtraVars = types.DynamicNull()
	p.RunCount = types.Int64Null()
}

// TestScheduleRefreshDates pins AC-02 and AC-03: a refresh keeps the stored spelling of the instant
// the API returns, compared after truncating both to the whole second as the API formats them, takes
// a different instant, and keeps a stored empty date while the API has none.
func TestScheduleRefreshDates(t *testing.T) {
	const doc = `{"data":{"id":"sch-1","type":"schedules","attributes":{
	  "name":"sync","schedule-type":"inventory_sync","cron-expression":"0 4 * * *","timezone":"UTC",
	  "status":"enabled","config":{},"inventory-id":"inv-1","start-date-time":"2027-01-01T06:00:00Z"},
	  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}}}}}`
	for _, c := range []struct{ prior, start, end string }{
		{"2027-01-01T08:00:00+02:00", "2027-01-01T08:00:00+02:00", ""},
		{"2027-01-01T06:00:00.600Z", "2027-01-01T06:00:00.600Z", ""},
		{"2027-01-01T09:00:00Z", "2027-01-01T06:00:00Z", ""},
	} {
		got, diags := refreshScheduleDiags(t, doc, func(p *modelStackweaverAnsibleSchedule) {
			p.StartDateTime, p.EndDateTime = types.StringValue(c.prior), types.StringValue("")
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		if got.StartDateTime.ValueString() != c.start || got.EndDateTime.IsNull() || got.EndDateTime.ValueString() != c.end {
			t.Errorf("prior %s: start %v, end %v; want %s and an empty end", c.prior, got.StartDateTime, got.EndDateTime, c.start)
		}
	}
}

// TestScheduleRefreshReadsWorkflow pins AC-04, AC-05 and AC-06: a read that carries last-run-followed
// gives the workflow, clears a deleted one and imports it; one without keeps workflow_id from state.
func TestScheduleRefreshReadsWorkflow(t *testing.T) {
	read := func(followed, workflow string) string {
		rel := `"organization":{"data":{"id":"org-1","type":"organizations"}}`
		if workflow != "" {
			rel += `,"workflow":{"data":{"id":"` + workflow + `","type":"ansible-workflows"}}`
		}
		attrs := `"name":"flow","schedule-type":"workflow","cron-expression":"0 4 * * *","timezone":"UTC","status":"enabled","config":{}`
		if followed != "" {
			attrs += `,"last-run-followed":` + followed
		}
		return `{"data":{"id":"sch-1","type":"schedules","attributes":{` + attrs + `},"relationships":{` + rel + `}}}`
	}
	managed := func(p *modelStackweaverAnsibleSchedule) {
		p.Type, p.InventoryID, p.WorkflowID, p.LastWorkItemID = types.StringValue("workflow"), types.StringNull(), types.StringValue("wf-1"), types.StringNull()
	}
	for _, c := range []struct {
		name, doc string
		want      types.String
	}{
		{"current read", read("false", "wf-1"), types.StringValue("wf-1")},
		{"deleted workflow", read("false", ""), types.StringNull()},
		{"older API", read("", ""), types.StringValue("wf-1")},
	} {
		got, diags := refreshScheduleDiags(t, c.doc, managed)
		if diags.HasError() {
			t.Fatalf("%s: %v", c.name, diags)
		}
		if !got.WorkflowID.Equal(c.want) {
			t.Errorf("%s: workflow_id %v, want %v", c.name, got.WorkflowID, c.want)
		}
	}
	got, diags := refreshScheduleDiags(t, read("false", "wf-1"), func(p *modelStackweaverAnsibleSchedule) {
		id := p.ID
		*p = modelStackweaverAnsibleSchedule{ID: id}
		nullStrings(p)
	})
	if diags.HasError() || got.WorkflowID.ValueString() != "wf-1" || got.Type.ValueString() != "workflow" {
		t.Fatalf("import: %v, workflow_id %v, type %v; want wf-1 and workflow", diags, got.WorkflowID, got.Type)
	}
}
