// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"net/http"
	"reflect"
	"strings"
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

// TestAnsibleScheduleEnableDisable pins the enabled argument's wire contract: each action is a POST
// without a body to /ansible/schedules/:id/actions/{enable,disable}, answered with the schedule; a
// refusal keeps the API's sentence.
func TestAnsibleScheduleEnableDisable(t *testing.T) {
	c, got := newRecordingClient(t, http.StatusOK, scheduleReadResponse)
	s, err := NewAnsibleSchedulesService(c).Disable(t.Context(), testScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	assertRequest(t, got, http.MethodPost, "/api/v2/ansible/schedules/"+testScheduleID+"/actions/disable", "")
	if s.Status != "disabled" {
		t.Errorf("status = %q, want the response's disabled", s.Status)
	}

	c, got = newRecordingClient(t, http.StatusOK, scheduleReadResponse)
	if _, err := NewAnsibleSchedulesService(c).Enable(t.Context(), testScheduleID); err != nil {
		t.Fatal(err)
	}
	assertRequest(t, got, http.MethodPost, "/api/v2/ansible/schedules/"+testScheduleID+"/actions/enable", "")

	const sentence = "the inventory must sync successfully once before it can be synced on a schedule"
	c, _ = newRecordingClient(t, http.StatusBadRequest, `{"errors":[{"status":"400","title":"Bad Request","detail":"`+sentence+`"}]}`)
	if _, err := NewAnsibleSchedulesService(c).Enable(t.Context(), testScheduleID); err == nil || !strings.Contains(err.Error(), sentence) {
		t.Errorf("refused enable: %v, want the API's sentence", err)
	}
}
