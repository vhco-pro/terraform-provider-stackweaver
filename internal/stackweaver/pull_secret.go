// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Pull Secrets: the registry Secrets a customer agent pool pulls run images with.
//
//	List:   GET    /agent-pools/:id/pull-secrets
//	Create: POST   /agent-pools/:id/pull-secrets
//	Read:   GET    /pull-secrets/:id
//	Update: PATCH  /pull-secrets/:id
//	Delete: DELETE /pull-secrets/:id

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

const pullSecretResourceType = "pull-secrets"

// PullSecretsService manages pull Secrets.
type PullSecretsService struct {
	client *Client
}

// NewPullSecretsService returns the pull Secrets service of c.
func NewPullSecretsService(c *Client) *PullSecretsService {
	return &PullSecretsService{client: c}
}

// PullSecret is a pull Secret as the API reports it. RegistryCredentialID is "" when the API
// reports null; ObjectPresent is nil until the launcher reports the Secret.
type PullSecret struct {
	ID                   string
	AgentPoolID          string
	Name                 string
	SecretName           string
	Registry             string
	RegistryCredentialID string
	Reference            bool
	DeclaredExternally   bool
	ExternalManager      string
	ObjectPresent        *bool
}

// PullSecretOptions are the attributes a create or update sends; nil fields are omitted, and an
// empty RegistryCredentialID clears the credential.
type PullSecretOptions struct {
	Name                 *string
	SecretName           *string
	Registry             *string
	RegistryCredentialID *string
	Reference            *bool
}

type pullSecretResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Name                 string  `json:"name"`
		SecretName           string  `json:"secret-name"`
		Registry             string  `json:"registry"`
		RegistryCredentialID *string `json:"registry-credential-id"`
		Reference            bool    `json:"reference"`
		DeclaredExternally   bool    `json:"declared-externally"`
		ExternalManager      string  `json:"external-manager"`
		ObjectPresent        *bool   `json:"object-present"`
	} `json:"attributes"`
	Relationships struct {
		AgentPool jsonAPIRelationship `json:"agent-pool"`
	} `json:"relationships"`
}

func (r *pullSecretResource) toModel() *PullSecret {
	p := &PullSecret{
		ID:                   r.ID,
		Name:                 r.Attributes.Name,
		SecretName:           r.Attributes.SecretName,
		Registry:             r.Attributes.Registry,
		RegistryCredentialID: derefString(r.Attributes.RegistryCredentialID),
		Reference:            r.Attributes.Reference,
		DeclaredExternally:   r.Attributes.DeclaredExternally,
		ExternalManager:      r.Attributes.ExternalManager,
		ObjectPresent:        r.Attributes.ObjectPresent,
	}
	if r.Relationships.AgentPool.Data != nil {
		p.AgentPoolID = r.Relationships.AgentPool.Data.ID
	}
	return p
}

func (o PullSecretOptions) attributes() map[string]any {
	a := map[string]any{}
	if o.Name != nil {
		a["name"] = *o.Name
	}
	if o.SecretName != nil {
		a["secret-name"] = *o.SecretName
	}
	if o.Registry != nil {
		a["registry"] = *o.Registry
	}
	if o.RegistryCredentialID != nil {
		a["registry-credential-id"] = *o.RegistryCredentialID
	}
	if o.Reference != nil {
		a["reference"] = *o.Reference
	}
	return a
}

// Create creates a pull Secret on the agent pool poolID.
func (s *PullSecretsService) Create(ctx context.Context, poolID string, o PullSecretOptions) (*PullSecret, error) {
	return s.write(ctx, http.MethodPost, fmt.Sprintf("/agent-pools/%s/pull-secrets", url.PathEscape(poolID)), o)
}

// Read returns pull Secret id; a missing one is ErrNotFound.
func (s *PullSecretsService) Read(ctx context.Context, id string) (*PullSecret, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/pull-secrets/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update sends the given attributes of pull Secret id.
func (s *PullSecretsService) Update(ctx context.Context, id string, o PullSecretOptions) (*PullSecret, error) {
	return s.write(ctx, http.MethodPatch, "/pull-secrets/"+url.PathEscape(id), o)
}

// Delete removes pull Secret id.
func (s *PullSecretsService) Delete(ctx context.Context, id string) error {
	_, err := s.client.do(ctx, http.MethodDelete, "/pull-secrets/"+url.PathEscape(id), nil)
	return err
}

// List returns every pull Secret of the agent pool poolID, reading every page.
func (s *PullSecretsService) List(ctx context.Context, poolID string) ([]*PullSecret, error) {
	var out []*PullSecret
	err := s.client.eachPage(ctx, fmt.Sprintf("/agent-pools/%s/pull-secrets", url.PathEscape(poolID)), func(data json.RawMessage) error {
		var page []pullSecretResource
		if err := json.Unmarshal(data, &page); err != nil {
			return fmt.Errorf("stackweaver: decode pull Secrets: %w", err)
		}
		for i := range page {
			out = append(out, page[i].toModel())
		}
		return nil
	})
	return out, err
}

func (s *PullSecretsService) write(ctx context.Context, method, path string, o PullSecretOptions) (*PullSecret, error) {
	body, err := s.client.jsonapi.Marshal(pullSecretResourceType, o.attributes())
	if err != nil {
		return nil, err
	}
	resp, err := s.client.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return s.decode(resp)
}

func (s *PullSecretsService) decode(body []byte) (*PullSecret, error) {
	var r pullSecretResource
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	return r.toModel(), nil
}
