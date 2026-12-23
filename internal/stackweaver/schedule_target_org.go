// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// TargetOrganization is the organization a schedule target belongs to. Stackweaver names it two
// ways: an inventory's organization relationship carries the organization's UUID, and a project's
// (the TFE projects endpoint) carries its name. Exactly one field is set.
type TargetOrganization struct {
	Name string
	ID   string
}

// ScheduleTargetOrganization reads the organization of the schedule target the argument names
// (job_template_id, inventory_source_id, playbook_id, workflow_id or inventory_id): an inventory or a
// workflow directly, an inventory source through its inventory, and a job template or playbook
// through its project.
// A 404 with an error document at any step returns ErrNotFound.
func (s *AnsibleSchedulesService) ScheduleTargetOrganization(ctx context.Context, argument, id string) (TargetOrganization, error) {
	switch argument {
	case "inventory_id":
		orgID, err := s.relationshipID(ctx, "/ansible/inventories/"+url.PathEscape(id), "organization")
		return TargetOrganization{ID: orgID}, err
	case "workflow_id":
		orgID, err := s.relationshipID(ctx, "/ansible/workflows/"+url.PathEscape(id), "organization")
		return TargetOrganization{ID: orgID}, err
	case "inventory_source_id":
		inv, err := s.relationshipID(ctx, "/ansible/inventory-sources/"+url.PathEscape(id), "inventory")
		if err != nil {
			return TargetOrganization{}, err
		}
		return s.ScheduleTargetOrganization(ctx, "inventory_id", inv)
	case "job_template_id", "playbook_id":
		base := map[string]string{"job_template_id": "/ansible/job-templates/", "playbook_id": "/ansible/playbooks/"}[argument]
		project, err := s.relationshipID(ctx, base+url.PathEscape(id), "project")
		if err != nil {
			return TargetOrganization{}, err
		}
		name, err := s.relationshipID(ctx, "/projects/"+url.PathEscape(project), "organization")
		return TargetOrganization{Name: name}, err
	}
	return TargetOrganization{}, fmt.Errorf("stackweaver: no organization lookup for schedule target %s", argument)
}

// OrganizationExternalID returns the UUID of the organization with the given name (its external-id).
func (s *AnsibleSchedulesService) OrganizationExternalID(ctx context.Context, name string) (string, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/organizations/"+url.PathEscape(name), nil)
	if err != nil {
		return "", err
	}
	var doc struct {
		Data struct {
			Attributes struct {
				ExternalID string `json:"external-id"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", fmt.Errorf("decoding organization %s: %w", name, err)
	}
	if doc.Data.Attributes.ExternalID == "" {
		return "", fmt.Errorf("organization %s answered no external-id", name)
	}
	return doc.Data.Attributes.ExternalID, nil
}

// relationshipID reads the resource at path and returns the id of its to-one relationship rel.
func (s *AnsibleSchedulesService) relationshipID(ctx context.Context, path, rel string) (string, error) {
	body, err := s.client.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	var doc struct {
		Data struct {
			Relationships map[string]jsonAPIRelationship `json:"relationships"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", fmt.Errorf("decoding %s: %w", path, err)
	}
	r, ok := doc.Data.Relationships[rel]
	if !ok || r.Data == nil || r.Data.ID == "" {
		return "", fmt.Errorf("%s answered no %s relationship", path, rel)
	}
	return r.Data.ID, nil
}
