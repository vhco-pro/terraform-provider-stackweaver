// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Workspace preparation: the generator tool of a workspace, such as CDK Terrain or a command of
// the workspace's own, that runs before the plan.
//
//	Read:   GET   /workspaces/:id/preparation
//	Update: PATCH /workspaces/:id/preparation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

const workspacePreparationResourceType = "workspace-preparation"

// WorkspacePreparationService reads and updates the preparation settings of a workspace.
type WorkspacePreparationService struct {
	client *Client
}

// NewWorkspacePreparationService returns the workspace preparation service of c.
func NewWorkspacePreparationService(c *Client) *WorkspacePreparationService {
	return &WorkspacePreparationService{client: c}
}

// WorkspacePreparation is the preparation of a workspace as the API reports it. The API answers ""
// for what is not set. Tool is "" for a workspace without a generator. The resolved values and the
// language describe the last preparation and are empty until one has run.
type WorkspacePreparation struct {
	ID              string
	Tool            string
	Directory       string
	Command         string
	RunImageID      string
	ResolvedCommand string
	ResolvedImage   string
	Language        string
}

// WorkspacePreparationOptions are what an update sends. Every argument is sent; a nil RunImageID
// is sent as null, which removes the run image.
type WorkspacePreparationOptions struct {
	Tool       string
	Directory  string
	Command    string
	RunImageID *string
}

func (o WorkspacePreparationOptions) document(workspaceID string) map[string]any {
	var image any
	if o.RunImageID != nil {
		image = *o.RunImageID
	}
	return map[string]any{"data": map[string]any{
		"id":   workspaceID,
		"type": workspacePreparationResourceType,
		"attributes": map[string]any{
			"tool":         o.Tool,
			"directory":    o.Directory,
			"command":      o.Command,
			"run-image-id": image,
		},
	}}
}

// Read returns the preparation of workspace workspaceID. A documented 404 matches ErrNotFound.
func (s *WorkspacePreparationService) Read(ctx context.Context, workspaceID string) (*WorkspacePreparation, error) {
	if workspaceID == "" {
		return nil, errors.New("stackweaver: reading a workspace preparation requires a workspace ID")
	}
	body, err := s.client.do(ctx, http.MethodGet, preparationPath(workspaceID), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update sends every argument of o to workspace workspaceID.
func (s *WorkspacePreparationService) Update(ctx context.Context, workspaceID string, o WorkspacePreparationOptions) (*WorkspacePreparation, error) {
	if workspaceID == "" {
		return nil, errors.New("stackweaver: updating a workspace preparation requires a workspace ID")
	}
	payload, err := json.Marshal(o.document(workspaceID))
	if err != nil {
		return nil, fmt.Errorf("stackweaver: encoding the workspace preparation: %w", err)
	}
	body, err := s.client.do(ctx, http.MethodPatch, preparationPath(workspaceID), payload)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Clear removes the tool of workspace workspaceID, which removes all its preparation settings.
func (s *WorkspacePreparationService) Clear(ctx context.Context, workspaceID string) error {
	if workspaceID == "" {
		return errors.New("stackweaver: clearing a workspace preparation requires a workspace ID")
	}
	payload, err := json.Marshal(map[string]any{"data": map[string]any{
		"id":         workspaceID,
		"type":       workspacePreparationResourceType,
		"attributes": map[string]any{"tool": ""},
	}})
	if err != nil {
		return fmt.Errorf("stackweaver: encoding the workspace preparation: %w", err)
	}
	_, err = s.client.do(ctx, http.MethodPatch, preparationPath(workspaceID), payload)
	return err
}

func preparationPath(workspaceID string) string {
	return "/workspaces/" + url.PathEscape(workspaceID) + "/preparation"
}

func (s *WorkspacePreparationService) decode(body []byte) (*WorkspacePreparation, error) {
	var r struct {
		ID         string `json:"id"`
		Attributes struct {
			Tool            string `json:"tool"`
			Directory       string `json:"directory"`
			Command         string `json:"command"`
			RunImageID      string `json:"run-image-id"`
			ResolvedCommand string `json:"resolved-command"`
			ResolvedImage   string `json:"resolved-image"`
			Language        string `json:"language"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	a := r.Attributes
	return &WorkspacePreparation{
		ID: r.ID, Tool: a.Tool, Directory: a.Directory, Command: a.Command, RunImageID: a.RunImageID,
		ResolvedCommand: a.ResolvedCommand, ResolvedImage: a.ResolvedImage, Language: a.Language,
	}, nil
}
