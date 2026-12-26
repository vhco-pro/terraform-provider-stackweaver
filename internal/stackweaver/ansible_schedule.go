// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// scheduleResourceType is the JSON:API `type` member the backend requires on a
// schedule create body and stamps on the create response (handler
// CreateScheduleRequest / formatScheduleResponse). Note it is "schedules", NOT
// "ansible-schedules".
const scheduleResourceType = "schedules"

// AnsibleSchedulesService is a native service for cron schedules that trigger an
// Ansible target (job template / inventory-source sync / playbook sync /
// workflow). It is built stand-alone via NewAnsibleSchedulesService.
//
// Every verb speaks JSON:API (handlers/ansible/schedules.go):
//   - Create sends a "schedules" document whose attributes carry the target ids
//     and the date window.
//   - Update sends a "schedules" document whose attributes are the in-place
//     updatable ones (name, description, cron-expression, timezone, config,
//     start-date-time, end-date-time, misfire-grace). Each is optional and an omitted one
//     is left as it is, a null date is cleared, a null misfire-grace is the default again; the type and target cannot change in
//     place (they are ForceNew).
//   - Create, Read and Update all answer a "schedules" resource object
//     (formatScheduleResponse), decoded into the one AnsibleSchedule model.
//
// Wire contract (all paths relative to /api/v2):
//
//	Create: POST   /organizations/:org/ansible/schedules
//	Read:   GET    /ansible/schedules/:schedule_id
//	Update: PATCH  /ansible/schedules/:schedule_id
//	Delete: DELETE /ansible/schedules/:schedule_id
//
// The enable/disable/run-now actions (POST .../actions/{enable,disable,run-now})
// are ephemeral, not CRUD, and are not modeled here.
type AnsibleSchedulesService struct {
	client *Client
}

// NewAnsibleSchedulesService constructs the service over c.
func NewAnsibleSchedulesService(c *Client) *AnsibleSchedulesService {
	return &AnsibleSchedulesService{client: c}
}

// AnsibleSchedule is the native representation of a schedule.
type AnsibleSchedule struct {
	ID                string
	OrganizationID    string
	Name              string
	Description       string
	Type              string
	Status            string
	JobTemplateID     string
	InventorySourceID string
	PlaybookID        string
	WorkflowID        string
	InventoryID       string
	CronExpression    string
	Timezone          string
	StartDateTime     string
	EndDateTime       string
	Config            map[string]interface{}
	NextRunAt         string
	LastRunAt         string
	LastRunStatus     string
	LastJobID         string
	RunCount          int
	// LastWorkItemID is the work item the last run requested (inventory and inventory source
	// syncs); LastRunError is the reason the last run requested no work, empty otherwise.
	LastWorkItemID string
	LastRunError   string
	// LastSkippedAt is when the schedule last skipped an occurrence, and LastSkipReason why: late,
	// previous_occurrence_queued or queue_full. Both are empty when it skipped none and, for a workflow
	// schedule, when the caller may not read the workflow's runs.
	LastSkippedAt  string
	LastSkipReason string
	// RelatesWorkflow is whether the read carried last-run-followed, which every schedule read from
	// Stackweaver 5.157.0 on does. Only such a read returns the workflow relationship, so only it can
	// tell a deleted workflow from an API that never names one. The run attributes cannot tell: they are
	// left out once the workflow is deleted, or when the caller may not read its runs.
	RelatesWorkflow bool
	// MisfireGrace is how many seconds late the scheduler may reach an occurrence and still launch
	// it, 0 for no limit; nil from an API that does not return it.
	MisfireGrace *int
}

// AnsibleScheduleCreateOptions are the fields accepted on create. Organization is
// the org NAME scoping the create URL. Exactly one target id must match Type.
type AnsibleScheduleCreateOptions struct {
	Organization      string
	Name              string
	Description       string
	Type              string
	JobTemplateID     string
	InventorySourceID string
	PlaybookID        string
	WorkflowID        string
	// InventoryID is the target of an inventory_sync schedule, sent as inventory-id.
	InventoryID    string
	CronExpression string
	Timezone       string
	StartDateTime  string
	EndDateTime    string
	Config         map[string]interface{}
	// Status is "enabled" or "disabled", stored in the create's own insert; "" leaves it out, so the
	// API applies its default (enabled). An API whose list meta does not name status in
	// schedule-create-attributes ignores it (CreateAttributes).
	Status string
	// MisfireGrace is the limit on lateness in seconds, 0 for none; nil leaves it out, so the API
	// applies its default. An older API ignores it, as it does Status.
	MisfireGrace *int
}

// AnsibleScheduleUpdateOptions are the in-place-updatable fields (a nil pointer /
// nil Config leaves the field unchanged). Type and target are ForceNew.
type AnsibleScheduleUpdateOptions struct {
	Name           *string
	Description    *string
	CronExpression *string
	Timezone       *string
	Config         map[string]interface{}
	// StartDateTime and EndDateTime set a date to an RFC 3339 value, or clear it with "", which is
	// sent as null. A nil pointer leaves the date as it is.
	StartDateTime *string
	EndDateTime   *string
	// MisfireGrace sets the limit on lateness; ResetMisfireGrace sends null instead, which returns the
	// schedule to the API's default.
	MisfireGrace      *int
	ResetMisfireGrace bool
}

// scheduleCreateRequest is the JSON:API create envelope.
type scheduleCreateRequest struct {
	Data scheduleCreateData `json:"data"`
}

type scheduleCreateData struct {
	Type       string                   `json:"type"`
	Attributes scheduleCreateAttributes `json:"attributes"`
}

type scheduleCreateAttributes struct {
	Name              string                 `json:"name"`
	Description       string                 `json:"description,omitempty"`
	ScheduleType      string                 `json:"schedule-type"`
	JobTemplateID     string                 `json:"job-template-id,omitempty"`
	InventorySourceID string                 `json:"inventory-source-id,omitempty"`
	PlaybookID        string                 `json:"playbook-id,omitempty"`
	WorkflowID        string                 `json:"workflow-id,omitempty"`
	InventoryID       string                 `json:"inventory-id,omitempty"`
	CronExpression    string                 `json:"cron-expression"`
	Timezone          string                 `json:"timezone"`
	StartDateTime     string                 `json:"start-date-time,omitempty"`
	EndDateTime       string                 `json:"end-date-time,omitempty"`
	Config            map[string]interface{} `json:"config,omitempty"`
	Status            string                 `json:"status,omitempty"`
	MisfireGrace      *int                   `json:"misfire-grace,omitempty"`
}

// scheduleUpdateAttributes are the attributes of the update document
// (UpdateScheduleRequest), built by newScheduleUpdateAttributes. A nil pointer
// is omitted, which the server reads as "leave this attribute as it is".
type scheduleUpdateAttributes struct {
	Name           *string                 `json:"name,omitempty"`
	Description    *string                 `json:"description,omitempty"`
	CronExpression *string                 `json:"cron-expression,omitempty"`
	Timezone       *string                 `json:"timezone,omitempty"`
	Config         *map[string]interface{} `json:"config,omitempty"`
	StartDateTime  *scheduleDate           `json:"start-date-time,omitempty"`
	EndDateTime    *scheduleDate           `json:"end-date-time,omitempty"`
	// MisfireGrace holds the number to store, or null for the default again.
	MisfireGrace json.RawMessage `json:"misfire-grace,omitempty"`
}

// scheduleDate is a date in an update document: an empty value is sent as null, which clears the
// date, and any other value as the RFC 3339 string it holds.
type scheduleDate string

// MarshalJSON writes null for an empty date.
func (d scheduleDate) MarshalJSON() ([]byte, error) {
	if d == "" {
		return []byte("null"), nil
	}
	return json.Marshal(string(d))
}

// newScheduleUpdateAttributes builds the update attributes. A non-nil Config is always sent, an
// empty one as {}, which replaces the stored config whole; a nil Config is omitted.
func newScheduleUpdateAttributes(o AnsibleScheduleUpdateOptions) scheduleUpdateAttributes {
	a := scheduleUpdateAttributes{
		Name:           o.Name,
		Description:    o.Description,
		CronExpression: o.CronExpression,
		Timezone:       o.Timezone,
	}
	if o.Config != nil {
		cfg := o.Config
		a.Config = &cfg
	}
	if o.StartDateTime != nil {
		d := scheduleDate(*o.StartDateTime)
		a.StartDateTime = &d
	}
	if o.EndDateTime != nil {
		d := scheduleDate(*o.EndDateTime)
		a.EndDateTime = &d
	}
	switch {
	case o.ResetMisfireGrace:
		a.MisfireGrace = json.RawMessage("null")
	case o.MisfireGrace != nil:
		a.MisfireGrace = strconv.AppendInt(nil, int64(*o.MisfireGrace), 10)
	}
	return a
}

// scheduleJSONAPIResource mirrors the "schedules" resource object every verb
// answers with (formatScheduleResponse). Stackweaver 5.157.0 and later relate the workflow; an older
// server does not, so its workflow target is not echoed back.
type scheduleJSONAPIResource struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Name           string         `json:"name"`
		Description    string         `json:"description"`
		ScheduleType   string         `json:"schedule-type"`
		Status         string         `json:"status"`
		CronExpression string         `json:"cron-expression"`
		Timezone       string         `json:"timezone"`
		Config         scheduleConfig `json:"config"`
		StartDateTime  string         `json:"start-date-time"`
		EndDateTime    string         `json:"end-date-time"`
		NextRunAt      string         `json:"next-run-at"`
		LastRunAt      string         `json:"last-run-at"`
		LastRunStatus  string         `json:"last-run-status"`
		RunCount       int            `json:"run-count"`
		LastRunError   string         `json:"last-run-error"`
		LastSkippedAt  string         `json:"last-skipped-at"`
		LastSkipReason string         `json:"last-skip-reason"`
		InventoryID    string         `json:"inventory-id"`
		// LastRunFollowed is read for its presence alone (AnsibleSchedule.RelatesWorkflow).
		LastRunFollowed *bool `json:"last-run-followed"`
		MisfireGrace    *int  `json:"misfire-grace"`
	} `json:"attributes"`
	Relationships struct {
		Organization    jsonAPIRelationship `json:"organization"`
		JobTemplate     jsonAPIRelationship `json:"job-template"`
		InventorySource jsonAPIRelationship `json:"inventory-source"`
		Playbook        jsonAPIRelationship `json:"playbook"`
		LastJob         jsonAPIRelationship `json:"last-job"`
		LastWorkItem    jsonAPIRelationship `json:"last-work-item"`
		Workflow        jsonAPIRelationship `json:"workflow"`
	} `json:"relationships"`
}

// scheduleConfig is a schedule's config as read. It decodes numbers as json.Number, so a large
// integer in extra_vars keeps every digit when the provider turns it into a string (R-14 F-04).
type scheduleConfig map[string]interface{}

// UnmarshalJSON decodes the config with UseNumber.
func (c *scheduleConfig) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]interface{}
	if err := dec.Decode(&m); err != nil {
		return err
	}
	*c = m
	return nil
}

func (r *scheduleJSONAPIResource) toModel() *AnsibleSchedule {
	s := &AnsibleSchedule{
		ID:              r.ID,
		Name:            r.Attributes.Name,
		Description:     r.Attributes.Description,
		Type:            r.Attributes.ScheduleType,
		Status:          r.Attributes.Status,
		CronExpression:  r.Attributes.CronExpression,
		Timezone:        r.Attributes.Timezone,
		Config:          map[string]interface{}(r.Attributes.Config),
		StartDateTime:   r.Attributes.StartDateTime,
		EndDateTime:     r.Attributes.EndDateTime,
		NextRunAt:       r.Attributes.NextRunAt,
		LastRunAt:       r.Attributes.LastRunAt,
		LastRunStatus:   r.Attributes.LastRunStatus,
		RunCount:        r.Attributes.RunCount,
		LastRunError:    r.Attributes.LastRunError,
		LastSkippedAt:   r.Attributes.LastSkippedAt,
		LastSkipReason:  r.Attributes.LastSkipReason,
		InventoryID:     r.Attributes.InventoryID,
		RelatesWorkflow: r.Attributes.LastRunFollowed != nil,
		MisfireGrace:    r.Attributes.MisfireGrace,
	}
	if r.Relationships.Workflow.Data != nil {
		s.WorkflowID = r.Relationships.Workflow.Data.ID
	}
	if r.Relationships.LastWorkItem.Data != nil {
		s.LastWorkItemID = r.Relationships.LastWorkItem.Data.ID
	}
	if r.Relationships.Organization.Data != nil {
		s.OrganizationID = r.Relationships.Organization.Data.ID
	}
	if r.Relationships.JobTemplate.Data != nil {
		s.JobTemplateID = r.Relationships.JobTemplate.Data.ID
	}
	if r.Relationships.InventorySource.Data != nil {
		s.InventorySourceID = r.Relationships.InventorySource.Data.ID
	}
	if r.Relationships.Playbook.Data != nil {
		s.PlaybookID = r.Relationships.Playbook.Data.ID
	}
	if r.Relationships.LastJob.Data != nil {
		s.LastJobID = r.Relationships.LastJob.Data.ID
	}
	return s
}

// Create creates a schedule under options.Organization.
func (s *AnsibleSchedulesService) Create(ctx context.Context, options AnsibleScheduleCreateOptions) (*AnsibleSchedule, error) {
	if options.Organization == "" {
		return nil, fmt.Errorf("stackweaver: Create requires an Organization")
	}

	reqBody, err := s.client.plain.Marshal(scheduleCreateRequest{
		Data: scheduleCreateData{
			Type: scheduleResourceType,
			Attributes: scheduleCreateAttributes{
				Name:              options.Name,
				Description:       options.Description,
				ScheduleType:      options.Type,
				JobTemplateID:     options.JobTemplateID,
				InventorySourceID: options.InventorySourceID,
				PlaybookID:        options.PlaybookID,
				WorkflowID:        options.WorkflowID,
				InventoryID:       options.InventoryID,
				CronExpression:    options.CronExpression,
				Timezone:          options.Timezone,
				StartDateTime:     options.StartDateTime,
				EndDateTime:       options.EndDateTime,
				Config:            options.Config,
				Status:            options.Status,
				MisfireGrace:      options.MisfireGrace,
			},
		},
	})
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/organizations/%s/ansible/schedules", url.PathEscape(options.Organization))
	respBody, err := s.client.do(ctx, http.MethodPost, path, reqBody)
	if err != nil {
		return nil, err
	}

	return s.decode(respBody)
}

// Read returns the schedule identified by id.
func (s *AnsibleSchedulesService) Read(ctx context.Context, id string) (*AnsibleSchedule, error) {
	if id == "" {
		return nil, fmt.Errorf("stackweaver: Read requires an id")
	}
	path := fmt.Sprintf("/ansible/schedules/%s", url.PathEscape(id))
	body, err := s.client.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	return s.decode(body)
}

// Update applies the in-place-updatable fields to the schedule identified by id.
func (s *AnsibleSchedulesService) Update(ctx context.Context, id string, options AnsibleScheduleUpdateOptions) (*AnsibleSchedule, error) {
	if id == "" {
		return nil, fmt.Errorf("stackweaver: Update requires an id")
	}

	reqBody, err := s.client.jsonapi.Marshal(scheduleResourceType, newScheduleUpdateAttributes(options))
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/ansible/schedules/%s", url.PathEscape(id))
	body, err := s.client.do(ctx, http.MethodPatch, path, reqBody)
	if err != nil {
		return nil, err
	}

	return s.decode(body)
}

// Delete removes the schedule identified by id.
func (s *AnsibleSchedulesService) Delete(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("stackweaver: Delete requires an id")
	}
	path := fmt.Sprintf("/ansible/schedules/%s", url.PathEscape(id))
	_, err := s.client.do(ctx, http.MethodDelete, path, nil)
	return err
}

// decode unmarshals a single "schedules" resource document into the model.
func (s *AnsibleSchedulesService) decode(body []byte) (*AnsibleSchedule, error) {
	var resource scheduleJSONAPIResource
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return resource.toModel(), nil
}

// TargetExists reports whether the resource at path, relative to /api/v2 (such as
// /ansible/job-templates/<id>), answers a GET: false on a 404 with an error document, an error on any other failure. The provider
// uses it at plan to check that a schedule's configured target exists before a replacement.
func (s *AnsibleSchedulesService) TargetExists(ctx context.Context, path string) (bool, error) {
	if _, err := s.client.do(ctx, http.MethodGet, path, nil); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// SetEnabled enables or disables the schedule through its actions/enable or actions/disable route and
// returns the schedule as the action answers it.
func (s *AnsibleSchedulesService) SetEnabled(ctx context.Context, id string, enabled bool) (*AnsibleSchedule, error) {
	action := "disable"
	if enabled {
		action = "enable"
	}
	path := fmt.Sprintf("/ansible/schedules/%s/actions/%s", url.PathEscape(id), action)
	body, err := s.client.do(ctx, http.MethodPost, path, nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// CreateAttributes returns the optional create attributes the API accepts, from the schedule list's
// meta schedule-create-attributes. An API that predates the member answers none.
func (s *AnsibleSchedulesService) CreateAttributes(ctx context.Context, organization string) ([]string, error) {
	path := fmt.Sprintf("/organizations/%s/ansible/schedules?page%%5Bsize%%5D=1", url.PathEscape(organization))
	body, err := s.client.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Meta struct {
			ScheduleCreateAttributes []string `json:"schedule-create-attributes"`
		} `json:"meta"`
	}
	if err := s.client.plain.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	return doc.Meta.ScheduleCreateAttributes, nil
}
