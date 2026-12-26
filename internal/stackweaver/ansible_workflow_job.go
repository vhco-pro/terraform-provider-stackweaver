// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// workflowNodeJobType is the JSON:API type of a workflow run's included steps.
const workflowNodeJobType = "ansible-workflow-node-jobs"

// AnsibleWorkflowJobsService reads runs of an Ansible workflow. Launching, canceling and relaunching
// a run are actions, not state, so the service only reads.
//
// Wire contract (path relative to /api/v2):
//
//	Read: GET /ansible/workflow-jobs/:id, the run in data and its steps in included
type AnsibleWorkflowJobsService struct {
	client *Client
}

// NewAnsibleWorkflowJobsService constructs the service over c.
func NewAnsibleWorkflowJobsService(c *Client) *AnsibleWorkflowJobsService {
	return &AnsibleWorkflowJobsService{client: c}
}

// AnsibleWorkflowJob is one run of a workflow with its steps.
type AnsibleWorkflowJob struct {
	ID         string
	WorkflowID string
	Name       string
	Status     string
	NodeJobs   []AnsibleWorkflowNodeJob
}

// AnsibleWorkflowNodeJob is one step of a workflow run.
type AnsibleWorkflowNodeJob struct {
	ID         string
	Identifier string
	NodeType   string
	Status     string
	// JobID is the Ansible job the step launched. Empty for a step that launched none.
	JobID string
	// ReceivedArtifactNames are the values published by earlier steps that this step's job was given.
	// Nil from an API without the member.
	ReceivedArtifactNames []string
	// WithheldArtifactNames are the published values it was not given. Nil from an API without the member.
	WithheldArtifactNames []WithheldArtifactName
	// OmittedArtifactCount is how many values it was not given that WithheldArtifactNames does not list.
	// Nil from an API without the member.
	OmittedArtifactCount *int64
}

// WithheldArtifactName is a published value a step was not given, and why.
type WithheldArtifactName struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type workflowJobDocument struct {
	Data *struct {
		ID         string `json:"id"`
		Attributes struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"attributes"`
		Relationships struct {
			Workflow jsonAPIRelationship `json:"workflow"`
		} `json:"relationships"`
	} `json:"data"`
	Included []struct {
		ID            string          `json:"id"`
		Type          string          `json:"type"`
		Attributes    json.RawMessage `json:"attributes"`
		Relationships struct {
			Job jsonAPIRelationship `json:"job"`
		} `json:"relationships"`
	} `json:"included"`
}

// Read returns the workflow run identified by id, its steps in the API's order. A missing run
// surfaces as ErrNotFound.
func (s *AnsibleWorkflowJobsService) Read(ctx context.Context, id string) (*AnsibleWorkflowJob, error) {
	if id == "" {
		return nil, errors.New("stackweaver: Read requires an id")
	}
	body, err := s.client.do(ctx, http.MethodGet, "/ansible/workflow-jobs/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	var doc workflowJobDocument
	if err := s.client.plain.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if doc.Data == nil {
		return nil, errors.New("stackweaver: the workflow run response has no data member")
	}
	run := &AnsibleWorkflowJob{ID: doc.Data.ID, Name: doc.Data.Attributes.Name, Status: doc.Data.Attributes.Status}
	if workflow := doc.Data.Relationships.Workflow.Data; workflow != nil {
		run.WorkflowID = workflow.ID
	}
	for _, included := range doc.Included {
		if included.Type != workflowNodeJobType {
			continue
		}
		var attributes struct {
			Identifier            string                 `json:"identifier"`
			NodeType              string                 `json:"node-type"`
			Status                string                 `json:"status"`
			ReceivedArtifactNames []string               `json:"received-artifact-names"`
			WithheldArtifactNames []WithheldArtifactName `json:"withheld-artifact-names"`
			OmittedArtifactCount  *int64                 `json:"omitted-artifact-count"`
		}
		if err := json.Unmarshal(included.Attributes, &attributes); err != nil {
			return nil, fmt.Errorf("stackweaver: decoding workflow step %s: %w", included.ID, err)
		}
		step := AnsibleWorkflowNodeJob{
			ID:                    included.ID,
			Identifier:            attributes.Identifier,
			NodeType:              attributes.NodeType,
			Status:                attributes.Status,
			ReceivedArtifactNames: attributes.ReceivedArtifactNames,
			WithheldArtifactNames: attributes.WithheldArtifactNames,
			OmittedArtifactCount:  attributes.OmittedArtifactCount,
		}
		if job := included.Relationships.Job.Data; job != nil {
			step.JobID = job.ID
		}
		run.NodeJobs = append(run.NodeJobs, step)
	}
	return run, nil
}
