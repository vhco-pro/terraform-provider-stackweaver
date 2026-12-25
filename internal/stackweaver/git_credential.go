// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Git credentials: the credentials OpenTofu runs fetch private Git module sources with.
//
//	List:   GET    /organizations/:name/git-credentials
//	Create: POST   /organizations/:name/git-credentials
//	Read:   GET    /git-credentials/:id
//	Update: PATCH  /git-credentials/:id (grant relationships are ignored)
//	Delete: DELETE /git-credentials/:id
//	Grants: POST and DELETE /git-credentials/:id/relationships/workspaces and /relationships/projects

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

const gitCredentialResourceType = "git-credentials"

// The kinds of Git credential.
const (
	GitCredentialKindGitHubApp  = "github-app" //nolint:gosec // G101: a kind name, not a credential
	GitCredentialKindHTTPSToken = "https-token"
	GitCredentialKindSSHKey     = "ssh-key"
)

// GitCredentialsService manages Git credentials and their grants.
type GitCredentialsService struct {
	client *Client
}

// NewGitCredentialsService returns the Git credentials service of c.
func NewGitCredentialsService(c *Client) *GitCredentialsService {
	return &GitCredentialsService{client: c}
}

// GitCredential is a Git credential as the API reports it. No token or private key is ever read
// back; SecretSet reports whether one is stored. Organization is the organization's name.
type GitCredential struct {
	ID              string
	Organization    string
	Name            string
	Kind            string
	Host            string
	PathPrefix      string
	Username        string
	KnownHosts      string
	Global          bool
	SecretSet       bool
	VCSConnectionID string
	WorkspaceIDs    []string
	ProjectIDs      []string
	CreatedAt       string
	UpdatedAt       string
}

// GitCredentialOptions are what a create or update sends; nil fields are omitted. An empty
// VCSConnectionID clears the connection. WorkspaceIDs and ProjectIDs are sent on create only: an
// update changes grants through the relationship routes.
type GitCredentialOptions struct {
	Name            *string
	Kind            *string
	Host            *string
	PathPrefix      *string
	Username        *string
	Token           *string
	PrivateKey      *string
	KnownHosts      *string
	Global          *bool
	VCSConnectionID *string
	WorkspaceIDs    []string
	ProjectIDs      []string
}

type gitCredentialResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Name       string `json:"name"`
		Kind       string `json:"kind"`
		Host       string `json:"host"`
		PathPrefix string `json:"path-prefix"`
		Username   string `json:"username"`
		KnownHosts string `json:"known-hosts"`
		Global     bool   `json:"global"`
		SecretSet  bool   `json:"secret-set"`
		CreatedAt  string `json:"created-at"`
		UpdatedAt  string `json:"updated-at"`
	} `json:"attributes"`
	Relationships struct {
		Organization  jsonAPIRelationship `json:"organization"`
		VCSConnection jsonAPIRelationship `json:"vcs-connection"`
		Workspaces    jsonAPIToMany       `json:"workspaces"`
		Projects      jsonAPIToMany       `json:"projects"`
	} `json:"relationships"`
}

// jsonAPIToMany is a to-many relationship member ({"data":[{"type","id"}]}).
type jsonAPIToMany struct {
	Data []jsonAPIResourceRef `json:"data"`
}

func (r *gitCredentialResource) toModel() *GitCredential {
	g := &GitCredential{
		ID:         r.ID,
		Name:       r.Attributes.Name,
		Kind:       r.Attributes.Kind,
		Host:       r.Attributes.Host,
		PathPrefix: r.Attributes.PathPrefix,
		Username:   r.Attributes.Username,
		KnownHosts: r.Attributes.KnownHosts,
		Global:     r.Attributes.Global,
		SecretSet:  r.Attributes.SecretSet,
		CreatedAt:  r.Attributes.CreatedAt,
		UpdatedAt:  r.Attributes.UpdatedAt,
	}
	if d := r.Relationships.Organization.Data; d != nil {
		g.Organization = d.ID
	}
	if d := r.Relationships.VCSConnection.Data; d != nil {
		g.VCSConnectionID = d.ID
	}
	for _, ref := range r.Relationships.Workspaces.Data {
		g.WorkspaceIDs = append(g.WorkspaceIDs, ref.ID)
	}
	for _, ref := range r.Relationships.Projects.Data {
		g.ProjectIDs = append(g.ProjectIDs, ref.ID)
	}
	return g
}

func (o GitCredentialOptions) document() map[string]any {
	a := map[string]any{}
	for key, v := range map[string]*string{
		"name": o.Name, "kind": o.Kind, "host": o.Host, "path-prefix": o.PathPrefix,
		"username": o.Username, "token": o.Token, "private-key": o.PrivateKey, "known-hosts": o.KnownHosts,
	} {
		if v != nil {
			a[key] = *v
		}
	}
	if o.Global != nil {
		a["global"] = *o.Global
	}
	data := map[string]any{"type": gitCredentialResourceType, "attributes": a}
	rel := map[string]any{}
	if o.VCSConnectionID != nil {
		link := jsonAPIRelationship{}
		if *o.VCSConnectionID != "" {
			link.Data = &jsonAPIResourceRef{Type: "vcs-connections", ID: *o.VCSConnectionID}
		}
		rel["vcs-connection"] = link
	}
	if o.WorkspaceIDs != nil {
		rel["workspaces"] = toMany("workspaces", o.WorkspaceIDs)
	}
	if o.ProjectIDs != nil {
		rel["projects"] = toMany("projects", o.ProjectIDs)
	}
	if len(rel) > 0 {
		data["relationships"] = rel
	}
	return map[string]any{"data": data}
}

func toMany(resourceType string, ids []string) jsonAPIToMany {
	m := jsonAPIToMany{Data: make([]jsonAPIResourceRef, 0, len(ids))}
	for _, id := range ids {
		m.Data = append(m.Data, jsonAPIResourceRef{Type: resourceType, ID: id})
	}
	return m
}

// Create creates a Git credential in organization org, with its initial grants.
func (s *GitCredentialsService) Create(ctx context.Context, org string, o GitCredentialOptions) (*GitCredential, error) {
	return s.write(ctx, http.MethodPost, fmt.Sprintf("/organizations/%s/git-credentials", url.PathEscape(org)), o)
}

// Read returns Git credential id; a missing one is ErrNotFound.
func (s *GitCredentialsService) Read(ctx context.Context, id string) (*GitCredential, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/git-credentials/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update sends the given attributes and connection of Git credential id. Grants in o are ignored.
func (s *GitCredentialsService) Update(ctx context.Context, id string, o GitCredentialOptions) (*GitCredential, error) {
	o.WorkspaceIDs, o.ProjectIDs = nil, nil
	return s.write(ctx, http.MethodPatch, "/git-credentials/"+url.PathEscape(id), o)
}

// Delete removes Git credential id.
func (s *GitCredentialsService) Delete(ctx context.Context, id string) error {
	_, err := s.client.do(ctx, http.MethodDelete, "/git-credentials/"+url.PathEscape(id), nil)
	return err
}

// List returns every Git credential of organization org, reading every page.
func (s *GitCredentialsService) List(ctx context.Context, org string) ([]*GitCredential, error) {
	var out []*GitCredential
	err := s.client.eachPage(ctx, fmt.Sprintf("/organizations/%s/git-credentials", url.PathEscape(org)), func(data json.RawMessage) error {
		var page []gitCredentialResource
		if err := json.Unmarshal(data, &page); err != nil {
			return fmt.Errorf("stackweaver: decode Git credentials: %w", err)
		}
		for i := range page {
			out = append(out, page[i].toModel())
		}
		return nil
	})
	return out, err
}

// GrantWorkspaces grants Git credential id to the workspaces ids.
func (s *GitCredentialsService) GrantWorkspaces(ctx context.Context, id string, ids []string) error {
	return s.grants(ctx, http.MethodPost, id, "workspaces", ids)
}

// RevokeWorkspaces revokes Git credential id from the workspaces ids.
func (s *GitCredentialsService) RevokeWorkspaces(ctx context.Context, id string, ids []string) error {
	return s.grants(ctx, http.MethodDelete, id, "workspaces", ids)
}

// GrantProjects grants Git credential id to the projects ids.
func (s *GitCredentialsService) GrantProjects(ctx context.Context, id string, ids []string) error {
	return s.grants(ctx, http.MethodPost, id, "projects", ids)
}

// RevokeProjects revokes Git credential id from the projects ids.
func (s *GitCredentialsService) RevokeProjects(ctx context.Context, id string, ids []string) error {
	return s.grants(ctx, http.MethodDelete, id, "projects", ids)
}

// grants sends one relationship write; an empty ids sends nothing.
func (s *GitCredentialsService) grants(ctx context.Context, method, id, kind string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	body, err := json.Marshal(toMany(kind, ids))
	if err != nil {
		return fmt.Errorf("stackweaver: encode %s grants: %w", kind, err)
	}
	_, err = s.client.do(ctx, method, fmt.Sprintf("/git-credentials/%s/relationships/%s", url.PathEscape(id), kind), body)
	return err
}

func (s *GitCredentialsService) write(ctx context.Context, method, path string, o GitCredentialOptions) (*GitCredential, error) {
	body, err := json.Marshal(o.document())
	if err != nil {
		return nil, fmt.Errorf("stackweaver: encode Git credential: %w", err)
	}
	resp, err := s.client.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return s.decode(resp)
}

func (s *GitCredentialsService) decode(body []byte) (*GitCredential, error) {
	var r gitCredentialResource
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	return r.toModel(), nil
}
