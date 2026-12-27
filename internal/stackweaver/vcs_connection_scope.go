// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Project scope of a VCS connection: whether it serves the whole organization or only selected projects.
//
//	Read:   GET   /vcs-connections/:id
//	Update: PATCH /vcs-connections/:id

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
)

// VCSConnectionScopeService reads and updates the project scope of a VCS connection.
type VCSConnectionScopeService struct {
	client *Client
}

// NewVCSConnectionScopeService returns the VCS connection scope service of c.
func NewVCSConnectionScopeService(c *Client) *VCSConnectionScopeService {
	return &VCSConnectionScopeService{client: c}
}

// VCSConnectionScope is the project scope of a VCS connection as the API reports it.
// OrganizationScoped is nil when an older API omits the attribute. ProjectIDs is nil when the API
// omits the allowed-projects relationship, and an empty non-nil slice when it reports none.
type VCSConnectionScope struct {
	ID                 string
	OrganizationScoped *bool
	ProjectIDs         []string
}

// VCSConnectionScopeOptions are what a scope update sends; nil fields are omitted so the server
// keeps their current values. A non-nil empty ProjectIDs clears the allowed projects.
type VCSConnectionScopeOptions struct {
	OrganizationScoped *bool
	ProjectIDs         []string
}

func (o VCSConnectionScopeOptions) document() map[string]any {
	data := map[string]any{"type": vcsConnectionResourceType}
	if o.OrganizationScoped != nil {
		data["attributes"] = map[string]any{"organization-scoped": *o.OrganizationScoped}
	}
	if o.ProjectIDs != nil {
		ids := slices.Clone(o.ProjectIDs)
		sort.Strings(ids)
		data["relationships"] = map[string]any{
			"allowed-projects": toMany("projects", ids),
		}
	}
	return map[string]any{"data": data}
}

// allowedProjectIDs converts an optional allowed-projects relationship to a slice of project IDs,
// preserving nil when the relationship was absent from the response.
func allowedProjectIDs(rel *jsonAPIToMany) []string {
	if rel == nil {
		return nil
	}
	ids := make([]string, 0, len(rel.Data))
	for _, ref := range rel.Data {
		ids = append(ids, ref.ID)
	}
	return ids
}

// vcsScopeNotFoundError wraps a documented 404 so errors.Is matches ErrNotFound while Error keeps
// the API's detail text for create and update diagnostics.
type vcsScopeNotFoundError struct {
	apiErr *APIError
}

func (e *vcsScopeNotFoundError) Error() string   { return e.apiErr.Error() }
func (e *vcsScopeNotFoundError) Unwrap() []error { return []error{ErrNotFound, e.apiErr} }

// vcsScopeConflictError wraps a 409 APIError and appends any counts and affected users from meta.
type vcsScopeConflictError struct {
	apiErr *APIError
	extra  string
}

func (e *vcsScopeConflictError) Error() string {
	if e.extra == "" {
		return e.apiErr.Error()
	}
	return e.apiErr.Error() + " (" + e.extra + ")"
}

func (e *vcsScopeConflictError) Unwrap() error { return e.apiErr }

// formatVCSScopeConflictMeta formats counts and named users from a 409 response's meta member.
func formatVCSScopeConflictMeta(body []byte) string {
	var doc struct {
		Meta *struct {
			Counts map[string]int `json:"counts"`
			Users  []struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
				ID   string `json:"id"`
			} `json:"users"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(body, &doc); err != nil || doc.Meta == nil {
		return ""
	}
	var parts []string
	if len(doc.Meta.Counts) > 0 {
		keys := make([]string, 0, len(doc.Meta.Counts))
		for k, n := range doc.Meta.Counts {
			if n > 0 {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		var counts []string
		for _, k := range keys {
			counts = append(counts, fmt.Sprintf("%s: %d", k, doc.Meta.Counts[k]))
		}
		if len(counts) > 0 {
			parts = append(parts, strings.Join(counts, ", "))
		}
	}
	if len(doc.Meta.Users) > 0 {
		var users []string
		for _, u := range doc.Meta.Users {
			label := strings.TrimSpace(u.Kind + " " + u.Name)
			if label == "" {
				label = u.ID
			}
			if label != "" {
				users = append(users, label)
			}
		}
		if len(users) > 0 {
			parts = append(parts, "affected: "+strings.Join(users, ", "))
		}
	}
	return strings.Join(parts, "; ")
}

func (s *VCSConnectionScopeService) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	status, respBody, err := s.client.send(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if status >= 200 && status < 300 {
		return respBody, nil
	}
	apiErr := newAPIError(status, respBody).during(method, path)
	if status == http.StatusNotFound && apiErr.documented() {
		return nil, &vcsScopeNotFoundError{apiErr: apiErr}
	}
	if status == http.StatusConflict {
		return nil, &vcsScopeConflictError{apiErr: apiErr, extra: formatVCSScopeConflictMeta(respBody)}
	}
	return nil, apiErr
}

// Read returns the scope of VCS connection id. A documented 404 matches ErrNotFound.
func (s *VCSConnectionScopeService) Read(ctx context.Context, id string) (*VCSConnectionScope, error) {
	if id == "" {
		return nil, errors.New("stackweaver: reading a VCS connection scope requires an id")
	}
	body, err := s.do(ctx, http.MethodGet, "/vcs-connections/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update changes the scope of VCS connection id through PATCH /vcs-connections/:id.
func (s *VCSConnectionScopeService) Update(ctx context.Context, id string, o VCSConnectionScopeOptions) (*VCSConnectionScope, error) {
	if id == "" {
		return nil, errors.New("stackweaver: updating a VCS connection scope requires an id")
	}
	body, err := json.Marshal(o.document())
	if err != nil {
		return nil, fmt.Errorf("stackweaver: encoding the VCS connection scope: %w", err)
	}
	resp, err := s.do(ctx, http.MethodPatch, "/vcs-connections/"+url.PathEscape(id), body)
	if err != nil {
		return nil, err
	}
	return s.decode(resp)
}

func (s *VCSConnectionScopeService) decode(body []byte) (*VCSConnectionScope, error) {
	var r struct {
		ID         string `json:"id"`
		Attributes struct {
			OrganizationScoped *bool `json:"organization-scoped"`
		} `json:"attributes"`
		Relationships struct {
			AllowedProjects *jsonAPIToMany `json:"allowed-projects"`
		} `json:"relationships"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	return &VCSConnectionScope{
		ID:                 r.ID,
		OrganizationScoped: r.Attributes.OrganizationScoped,
		ProjectIDs:         allowedProjectIDs(r.Relationships.AllowedProjects),
	}, nil
}
