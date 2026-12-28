// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const (
	testScheduleID    = "5c1e0a3e-7d42-4b8f-9a10-000000000001"
	testScheduleOrgID = "5c1e0a3e-7d42-4b8f-9a10-000000000002"
	testScheduleJTID  = "5c1e0a3e-7d42-4b8f-9a10-000000000003"
)

// scheduleReadResponse is golden reads/get_api_v2_ansible_schedules_schedule_id.json.
const scheduleReadResponse = `{
  "data": {
    "attributes": {
      "config": {},
      "created-at": "2026-10-15T08:00:00Z",
      "cron-expression": "0 2 * * *",
      "description": "Applies the patch baseline across the fleet overnight.",
      "name": "nightly-patch-baseline",
      "schedule-type": "job_template",
      "status": "disabled",
      "timezone": "UTC",
      "updated-at": "2026-10-15T08:00:00Z"
    },
    "id": "` + testScheduleID + `",
    "relationships": {
      "job-template": {"data": {"id": "` + testScheduleJTID + `", "type": "ansible-job-templates"}},
      "organization": {"data": {"id": "` + testScheduleOrgID + `", "type": "organizations"}}
    },
    "type": "schedules"
  }
}`

// scheduleUpdateRequest and scheduleUpdateResponse are request.body and response
// of golden writes/patch_api_v2_ansible_schedules_schedule_id.json.
const scheduleUpdateRequest = `{
  "data": {
    "attributes": {
      "config": {"extra_vars": {"reboot": false}},
      "cron-expression": "15 1 * * *",
      "description": "Updated by the golden write harness",
      "name": "nightly-patch-baseline",
      "timezone": "Europe/Brussels"
    },
    "type": "schedules"
  }
}`

const scheduleUpdateResponse = `{
  "data": {
    "attributes": {
      "config": {"extra_vars": {"reboot": false}},
      "created-at": "2026-10-15T08:00:00Z",
      "cron-expression": "15 1 * * *",
      "description": "Updated by the golden write harness",
      "name": "nightly-patch-baseline",
      "next-run-at": "2026-10-16T23:15:00Z",
      "schedule-type": "job_template",
      "status": "disabled",
      "timezone": "Europe/Brussels",
      "updated-at": "2026-10-15T09:00:00Z"
    },
    "id": "` + testScheduleID + `",
    "relationships": {
      "job-template": {"data": {"id": "` + testScheduleJTID + `", "type": "ansible-job-templates"}},
      "organization": {"data": {"id": "` + testScheduleOrgID + `", "type": "organizations"}}
    },
    "type": "schedules"
  }
}`

func TestAnsibleSchedulesDocuments(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	updated := &AnsibleSchedule{
		ID:             testScheduleID,
		OrganizationID: testScheduleOrgID,
		Name:           "nightly-patch-baseline",
		Description:    "Updated by the golden write harness",
		Type:           "job_template",
		Status:         "disabled",
		JobTemplateID:  testScheduleJTID,
		CronExpression: "15 1 * * *",
		Timezone:       "Europe/Brussels",
		Config:         map[string]interface{}{"extra_vars": map[string]interface{}{"reboot": false}},
		NextRunAt:      "2026-10-16T23:15:00Z",
	}

	tests := []struct {
		name       string
		call       func(context.Context, *AnsibleSchedulesService) (*AnsibleSchedule, error)
		response   string
		wantMethod string
		wantBody   string
		want       *AnsibleSchedule
	}{
		{
			name: "read decodes a schedules resource",
			call: func(ctx context.Context, s *AnsibleSchedulesService) (*AnsibleSchedule, error) {
				return s.Read(ctx, testScheduleID)
			},
			response:   scheduleReadResponse,
			wantMethod: http.MethodGet,
			want: &AnsibleSchedule{
				ID:             testScheduleID,
				OrganizationID: testScheduleOrgID,
				Name:           "nightly-patch-baseline",
				Description:    "Applies the patch baseline across the fleet overnight.",
				Type:           "job_template",
				Status:         "disabled",
				JobTemplateID:  testScheduleJTID,
				CronExpression: "0 2 * * *",
				Timezone:       "UTC",
				Config:         map[string]interface{}{},
			},
		},
		{
			name: "update sends the schedules document the server accepted",
			call: func(ctx context.Context, s *AnsibleSchedulesService) (*AnsibleSchedule, error) {
				return s.Update(ctx, testScheduleID, AnsibleScheduleUpdateOptions{
					Name:           strPtr("nightly-patch-baseline"),
					Description:    strPtr("Updated by the golden write harness"),
					CronExpression: strPtr("15 1 * * *"),
					Timezone:       strPtr("Europe/Brussels"),
					Config:         map[string]interface{}{"extra_vars": map[string]interface{}{"reboot": false}},
				})
			},
			response:   scheduleUpdateResponse,
			wantMethod: http.MethodPatch,
			wantBody:   scheduleUpdateRequest,
			want:       updated,
		},
		{
			name: "update omits the attributes it leaves untouched",
			call: func(ctx context.Context, s *AnsibleSchedulesService) (*AnsibleSchedule, error) {
				return s.Update(ctx, testScheduleID, AnsibleScheduleUpdateOptions{
					CronExpression: strPtr("15 1 * * *"),
				})
			},
			response:   scheduleUpdateResponse,
			wantMethod: http.MethodPatch,
			wantBody:   `{"data":{"type":"schedules","attributes":{"cron-expression":"15 1 * * *"}}}`,
			want:       updated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, got := newRecordingClient(t, http.StatusOK, tt.response)
			schedule, err := tt.call(t.Context(), NewAnsibleSchedulesService(c))
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			assertRequest(t, got, tt.wantMethod, "/api/v2/ansible/schedules/"+testScheduleID, tt.wantBody)
			if !reflect.DeepEqual(schedule, tt.want) {
				t.Errorf("decoded\n%+v\nwant\n%+v", schedule, tt.want)
			}
		})
	}
}

// TestAnsibleScheduleUpdateSendsEmptyConfig pins D5: a non-nil config is always sent, so removing
// every launch value sends {} and the server drops the stored values; a nil config is omitted.
func TestAnsibleScheduleUpdateSendsEmptyConfig(t *testing.T) {
	c, got := newRecordingClient(t, http.StatusOK, scheduleUpdateResponse)
	if _, err := NewAnsibleSchedulesService(c).Update(t.Context(), testScheduleID, AnsibleScheduleUpdateOptions{
		Config: map[string]interface{}{},
	}); err != nil {
		t.Fatal(err)
	}
	assertRequest(t, got, http.MethodPatch, "/api/v2/ansible/schedules/"+testScheduleID,
		`{"data":{"type":"schedules","attributes":{"config":{}}}}`)
}

// TestAnsibleScheduleDecodesTrackingAttributes pins D6: last_work_item_id comes from the
// last-work-item relationship and last_run_error from the last-run-error attribute.
func TestAnsibleScheduleDecodesTrackingAttributes(t *testing.T) {
	const doc = `{"data":{"id":"` + testScheduleID + `","type":"schedules","attributes":{
	  "name":"sync","schedule-type":"inventory_source","last-run-status":"failed",
	  "last-run-error":"the inventory was deleted"},
	  "relationships":{"organization":{"data":{"id":"` + testScheduleOrgID + `","type":"organizations"}},
	  "last-work-item":{"data":{"id":"wi-1","type":"work-items"}}}}}`
	c, _ := newRecordingClient(t, http.StatusOK, doc)
	s, err := NewAnsibleSchedulesService(c).Read(t.Context(), testScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if s.LastWorkItemID != "wi-1" || s.LastRunError != "the inventory was deleted" {
		t.Errorf("last work item %q, last run error %q", s.LastWorkItemID, s.LastRunError)
	}
}

// TestAnsibleScheduleDecodesSkips pins that the skip attributes of a workflow schedule are read, and are
// empty when the response leaves them out.
func TestAnsibleScheduleDecodesSkips(t *testing.T) {
	for attributes, want := range map[string][2]string{
		`,"last-skipped-at":"2026-12-26T10:00:00Z","last-skip-reason":"queue_full"`: {"2026-12-26T10:00:00Z", "queue_full"},
		``: {"", ""},
	} {
		c, _ := newRecordingClient(t, http.StatusOK, `{"data":{"id":"`+testScheduleID+`","type":"schedules","attributes":{"name":"flow","schedule-type":"workflow"`+attributes+`}}}`)
		s, err := NewAnsibleSchedulesService(c).Read(t.Context(), testScheduleID)
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]string{s.LastSkippedAt, s.LastSkipReason}; got != want {
			t.Errorf("skip %v, want %v", got, want)
		}
	}
}

// TestAnsibleScheduleInventorySync pins D7: an inventory_sync create carries inventory-id and no
// other target key; an update carries neither the type nor a target; a read decodes inventory-id.
func TestAnsibleScheduleInventorySync(t *testing.T) {
	const doc = `{"data":{"id":"` + testScheduleID + `","type":"schedules","attributes":{
	  "name":"inv-sync","schedule-type":"inventory_sync","inventory-id":"inv-1","cron-expression":"0 * * * *","timezone":"UTC"},
	  "relationships":{"organization":{"data":{"id":"` + testScheduleOrgID + `","type":"organizations"}},
	  "inventory":{"data":{"id":"inv-1","type":"ansible-inventories"}}}}}`
	c, got := newReplayClient(t, http.StatusOK, doc, doc)
	svc := NewAnsibleSchedulesService(c)
	s, err := svc.Create(t.Context(), AnsibleScheduleCreateOptions{
		Organization: "org", Name: "inv-sync", Type: "inventory_sync", InventoryID: "inv-1",
		CronExpression: "0 * * * *", Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertRequest(t, &(*got)[0], http.MethodPost, "/api/v2/organizations/org/ansible/schedules",
		`{"data":{"type":"schedules","attributes":{"name":"inv-sync","schedule-type":"inventory_sync","inventory-id":"inv-1","cron-expression":"0 * * * *","timezone":"UTC"}}}`)
	if s.InventoryID != "inv-1" || s.Type != "inventory_sync" {
		t.Errorf("decoded inventory %q type %q", s.InventoryID, s.Type)
	}

	cron := "30 * * * *"
	if _, err := svc.Update(t.Context(), testScheduleID, AnsibleScheduleUpdateOptions{CronExpression: &cron, Config: map[string]interface{}{}}); err != nil {
		t.Fatal(err)
	}
	assertRequest(t, &(*got)[1], http.MethodPatch, "/api/v2/ansible/schedules/"+testScheduleID,
		`{"data":{"type":"schedules","attributes":{"cron-expression":"30 * * * *","config":{}}}}`)
}

// TestScheduleCreateSendsStatus pins #60 at the client: a status set on create is sent, and an empty one
// is left out so an older API keeps its default.
func TestScheduleCreateSendsStatus(t *testing.T) {
	const doc = `{"data":{"id":"s1","type":"schedules","attributes":{"name":"n","schedule-type":"job_template","status":"disabled"}}}`
	c, cs := newCaptureClient(t, doc)
	svc := NewAnsibleSchedulesService(c)
	got, err := svc.Create(context.Background(), AnsibleScheduleCreateOptions{Organization: "org", Name: "n", Type: "job_template", JobTemplateID: "jt", Status: "disabled"})
	if err != nil {
		t.Fatal(err)
	}
	if cs.last(t)["status"] != "disabled" || got.Status != "disabled" {
		t.Errorf("create sent status %v and read %q, want disabled both", cs.last(t)["status"], got.Status)
	}
	if _, err := svc.Create(context.Background(), AnsibleScheduleCreateOptions{Organization: "org", Name: "n", Type: "job_template", JobTemplateID: "jt"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cs.last(t)["status"]; ok {
		t.Errorf("an empty status was sent: %v", cs.last(t))
	}
}

// TestScheduleSetEnabledAndCreateAttributes pins #60's enable and disable actions and the list meta
// schedule-create-attributes, which an older API omits.
func TestScheduleSetEnabledAndCreateAttributes(t *testing.T) {
	var paths []string
	meta := `"schedule-create-attributes":["status"]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/vnd.api+json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[],"meta":{"pagination":{"total-count":0},`+meta+`}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"id":"s1","type":"schedules","attributes":{"status":"disabled"}}}`)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAnsibleSchedulesService(c)
	if s, err := svc.SetEnabled(context.Background(), "s1", false); err != nil || s.Status != "disabled" {
		t.Fatalf("disable: %v, %v", s, err)
	}
	if _, err := svc.SetEnabled(context.Background(), "s1", true); err != nil {
		t.Fatal(err)
	}
	attrs, err := svc.CreateAttributes(context.Background(), "org")
	if err != nil || !reflect.DeepEqual(attrs, []string{"status"}) {
		t.Fatalf("create attributes = %v, %v; want [status]", attrs, err)
	}
	meta = `"schedule-types":["job_template"]`
	if attrs, err = svc.CreateAttributes(context.Background(), "org"); err != nil || len(attrs) != 0 {
		t.Fatalf("an older API: create attributes = %v, %v; want none", attrs, err)
	}
	want := []string{"POST /api/v2/ansible/schedules/s1/actions/disable", "POST /api/v2/ansible/schedules/s1/actions/enable", "GET /api/v2/organizations/org/ansible/schedules", "GET /api/v2/organizations/org/ansible/schedules"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("requests = %v, want %v", paths, want)
	}
}

// TestAnsibleScheduleUpdateSendsDates pins the Schedules redesign's in-place window: a date set in
// the options is sent as its value, an empty one as null, which clears it, and a nil one is left out
// (AC-01, AC-02).
func TestAnsibleScheduleUpdateSendsDates(t *testing.T) {
	start, cleared := "2027-01-01T00:00:00Z", ""
	c, got := newRecordingClient(t, http.StatusOK, scheduleUpdateResponse)
	if _, err := NewAnsibleSchedulesService(c).Update(t.Context(), testScheduleID, AnsibleScheduleUpdateOptions{
		StartDateTime: &start, EndDateTime: &cleared,
	}); err != nil {
		t.Fatal(err)
	}
	assertRequest(t, got, http.MethodPatch, "/api/v2/ansible/schedules/"+testScheduleID,
		`{"data":{"type":"schedules","attributes":{"start-date-time":"2027-01-01T00:00:00Z","end-date-time":null}}}`)
}

// TestAnsibleScheduleReadsWorkflow pins the read of the redesign's workflow relationship, and whether
// the read carries last-run-followed, which tells an API that returns the workflow from one that never
// does (AC-04, AC-06), also when it leaves the run attributes out because the workflow is deleted.
func TestAnsibleScheduleReadsWorkflow(t *testing.T) {
	const current = `{"data":{"id":"` + testScheduleID + `","type":"schedules","attributes":{
	  "name":"flow","schedule-type":"workflow",
	  "last-run-followed":false},
	  "relationships":{"workflow":{"data":{"id":"wf-1","type":"ansible-workflows"}}}}}`
	c, _ := newRecordingClient(t, http.StatusOK, current)
	s, err := NewAnsibleSchedulesService(c).Read(t.Context(), testScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if s.WorkflowID != "wf-1" || !s.RelatesWorkflow {
		t.Errorf("workflow %q, relates %v; want wf-1 and true", s.WorkflowID, s.RelatesWorkflow)
	}
	const deleted = `{"data":{"id":"` + testScheduleID + `","type":"schedules","attributes":{
	  "name":"flow","schedule-type":"workflow","last-run-followed":false}}}`
	c, _ = newRecordingClient(t, http.StatusOK, deleted)
	if s, err = NewAnsibleSchedulesService(c).Read(t.Context(), testScheduleID); err != nil {
		t.Fatal(err)
	}
	if s.WorkflowID != "" || !s.RelatesWorkflow {
		t.Errorf("a deleted workflow: workflow %q, relates %v; want none and true", s.WorkflowID, s.RelatesWorkflow)
	}
	const older = `{"data":{"id":"` + testScheduleID + `","type":"schedules","attributes":{
	  "name":"flow","schedule-type":"workflow"}}}`
	c, _ = newRecordingClient(t, http.StatusOK, older)
	if s, err = NewAnsibleSchedulesService(c).Read(t.Context(), testScheduleID); err != nil {
		t.Fatal(err)
	}
	if s.WorkflowID != "" || s.RelatesWorkflow {
		t.Errorf("an older read: workflow %q, relates %v; want none", s.WorkflowID, s.RelatesWorkflow)
	}
}

// TestScheduleTargetOrganizationWorkflow pins the replacement check's workflow case: a workflow
// relates its organization by UUID, as an inventory does (AC-05).
func TestScheduleTargetOrganizationWorkflow(t *testing.T) {
	const doc = `{"data":{"id":"wf-1","type":"ansible-workflows","attributes":{"name":"flow"},
	  "relationships":{"organization":{"data":{"id":"` + testScheduleOrgID + `","type":"organizations"}}}}}`
	c, got := newRecordingClient(t, http.StatusOK, doc)
	org, err := NewAnsibleSchedulesService(c).ScheduleTargetOrganization(t.Context(), "workflow_id", "wf-1")
	if err != nil {
		t.Fatal(err)
	}
	if org != (TargetOrganization{ID: testScheduleOrgID}) {
		t.Errorf("organization = %+v, want ID %s", org, testScheduleOrgID)
	}
	assertRequest(t, got, http.MethodGet, "/api/v2/ansible/workflows/wf-1", "")
}

// TestAnsibleScheduleMisfireGrace pins the limit on lateness at the client: a create and an update send
// a set limit, 0 included, a reset sends null, and an unset one is left out. A read decodes the limit and
// the last skip, and an API without the attribute reads as no limit known.
func TestAnsibleScheduleMisfireGrace(t *testing.T) {
	const doc = `{"data":{"id":"` + testScheduleID + `","type":"schedules","attributes":{
	  "name":"n","schedule-type":"job_template","misfire-grace":0,
	  "last-skipped-at":"2026-12-26T02:00:00Z","last-skip-reason":"late"}}}`
	zero, half := 0, 1800
	for _, tt := range []struct {
		name string
		opts AnsibleScheduleUpdateOptions
		want string
	}{
		{"a limit", AnsibleScheduleUpdateOptions{MisfireGrace: &half}, `{"misfire-grace":1800}`},
		{"no limit", AnsibleScheduleUpdateOptions{MisfireGrace: &zero}, `{"misfire-grace":0}`},
		{"the default again", AnsibleScheduleUpdateOptions{ResetMisfireGrace: true}, `{"misfire-grace":null}`},
		{"unchanged", AnsibleScheduleUpdateOptions{}, `{}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, got := newRecordingClient(t, http.StatusOK, doc)
			s, err := NewAnsibleSchedulesService(c).Update(t.Context(), testScheduleID, tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			assertRequest(t, got, http.MethodPatch, "/api/v2/ansible/schedules/"+testScheduleID,
				`{"data":{"type":"schedules","attributes":`+tt.want+`}}`)
			if s.MisfireGrace == nil || *s.MisfireGrace != 0 || s.LastSkippedAt != "2026-12-26T02:00:00Z" || s.LastSkipReason != "late" {
				t.Errorf("decoded limit %v, skip %q %q", s.MisfireGrace, s.LastSkippedAt, s.LastSkipReason)
			}
		})
	}

	c, cs := newCaptureClient(t, `{"data":{"id":"s1","type":"schedules","attributes":{"name":"n"}}}`)
	svc := NewAnsibleSchedulesService(c)
	opts := AnsibleScheduleCreateOptions{Organization: "org", Name: "n", Type: "job_template", JobTemplateID: "jt", MisfireGrace: &zero}
	s, err := svc.Create(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := cs.last(t)["misfire-grace"]; !ok || got != float64(0) {
		t.Errorf("create sent misfire-grace %v, want 0", got)
	}
	if s.MisfireGrace != nil {
		t.Errorf("an API without the attribute read as a limit of %d", *s.MisfireGrace)
	}
	opts.MisfireGrace = nil
	if _, err := svc.Create(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	if got, ok := cs.last(t)["misfire-grace"]; ok {
		t.Errorf("create sent misfire-grace %v for no limit set", got)
	}
}
