// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Generic Git connections: VCS connections to any Git server over HTTPS or SSH.
//
//	Create: POST   /organizations/:name/vcs-connections (provider git)
//	Read:   GET    /vcs-connections/:id
//	Update: PATCH  /vcs-connections/:id
//	Delete: DELETE /vcs-connections/:id

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

const vcsConnectionResourceType = "vcs-connections"

// VCSProviderGit is the VCS provider of a Generic Git connection.
const VCSProviderGit = "git"

// The authentication methods of a Generic Git connection.
const (
	GitAuthToken  = "token" //nolint:gosec // G101: a method name, not a credential
	GitAuthSSHKey = "ssh_key"
	GitAuthNone   = "none"
)

// VCSGitConnectionsService manages Generic Git connections.
type VCSGitConnectionsService struct {
	client *Client
}

// NewVCSGitConnectionsService returns the Generic Git connections service of c.
func NewVCSGitConnectionsService(c *Client) *VCSGitConnectionsService {
	return &VCSGitConnectionsService{client: c}
}

// VCSGitConnection is a Generic Git connection as the API reports it. No token, private key or
// passphrase is ever read back.
type VCSGitConnection struct {
	ID            string
	Provider      string
	Name          string
	URL           string
	AuthMethod    string
	Username      string
	PublicKey     string
	KnownHosts    string
	CACertificate string
	// VerifiedAt is nil until a test of the active credential passed.
	VerifiedAt   *string
	Capabilities []string
}

// VCSGitConnectionOptions are what a create or update sends; nil fields are omitted. Name, URL and
// AuthMethod are sent on create only, because the API refuses to change them. An empty CACertificate
// is sent as null, which removes the authority.
type VCSGitConnectionOptions struct {
	Name           *string
	URL            *string
	AuthMethod     *string
	Username       *string
	Token          *string
	PrivateKey     *string
	Passphrase     *string
	GenerateKey    bool
	KnownHosts     *string
	CACertificate  *string
	TestRepository *string
}

func (o VCSGitConnectionOptions) document(create bool) map[string]any {
	a := map[string]any{}
	for key, v := range map[string]*string{
		"account_name": o.Name, "url": o.URL, "auth-method": o.AuthMethod, "username": o.Username,
		"token": o.Token, "private-key": o.PrivateKey, "passphrase": o.Passphrase,
		"known-hosts": o.KnownHosts, "test-repository": o.TestRepository,
	} {
		if v != nil {
			a[key] = *v
		}
	}
	if o.CACertificate != nil {
		if *o.CACertificate == "" {
			a["ca-certificate"] = nil
		} else {
			a["ca-certificate"] = *o.CACertificate
		}
	}
	if o.GenerateKey {
		a["generate-key"] = true
	}
	if create {
		a["provider"] = VCSProviderGit
	}
	return map[string]any{"data": map[string]any{"type": vcsConnectionResourceType, "attributes": a}}
}

// Create creates a Generic Git connection in organization org. Unless the API generates the key, it
// first tests the connection against TestRepository and stores nothing when that fails.
func (s *VCSGitConnectionsService) Create(ctx context.Context, org string, o VCSGitConnectionOptions) (*VCSGitConnection, error) {
	return s.write(ctx, http.MethodPost, fmt.Sprintf("/organizations/%s/vcs-connections", url.PathEscape(org)), o.document(true))
}

// Read returns connection id; a missing one is ErrNotFound.
func (s *VCSGitConnectionsService) Read(ctx context.Context, id string) (*VCSGitConnection, error) {
	if id == "" {
		return nil, errors.New("stackweaver: reading a VCS connection requires an id")
	}
	body, err := s.client.do(ctx, http.MethodGet, "/vcs-connections/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update replaces settings of connection id. The API tests them against TestRepository and stores
// nothing when that fails.
func (s *VCSGitConnectionsService) Update(ctx context.Context, id string, o VCSGitConnectionOptions) (*VCSGitConnection, error) {
	o.Name, o.URL, o.AuthMethod = nil, nil, nil
	return s.write(ctx, http.MethodPatch, "/vcs-connections/"+url.PathEscape(id), o.document(false))
}

// Delete removes connection id.
func (s *VCSGitConnectionsService) Delete(ctx context.Context, id string) error {
	_, err := s.client.do(ctx, http.MethodDelete, "/vcs-connections/"+url.PathEscape(id), nil)
	return err
}

func (s *VCSGitConnectionsService) write(ctx context.Context, method, path string, doc map[string]any) (*VCSGitConnection, error) {
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("stackweaver: encoding the VCS connection: %w", err)
	}
	resp, err := s.client.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return s.decode(resp)
}

func (s *VCSGitConnectionsService) decode(body []byte) (*VCSGitConnection, error) {
	var r struct {
		ID         string `json:"id"`
		Attributes struct {
			Provider      string   `json:"provider"`
			AccountName   string   `json:"account_name"`
			URL           string   `json:"url"`
			AuthMethod    string   `json:"auth-method"`
			Username      string   `json:"username"`
			PublicKey     string   `json:"public-key"`
			KnownHosts    string   `json:"known-hosts"`
			CACertificate string   `json:"ca-certificate"`
			VerifiedAt    *string  `json:"verified-at"`
			Capabilities  []string `json:"capabilities"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	a := r.Attributes
	return &VCSGitConnection{
		ID: r.ID, Provider: a.Provider, Name: a.AccountName, URL: a.URL, AuthMethod: a.AuthMethod,
		Username: a.Username, PublicKey: a.PublicKey, KnownHosts: a.KnownHosts, CACertificate: a.CACertificate,
		VerifiedAt: a.VerifiedAt, Capabilities: a.Capabilities,
	}, nil
}
