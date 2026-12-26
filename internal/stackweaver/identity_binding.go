// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Identity bindings: the pod identities a customer agent pool offers its jobs.
//
//	List:     GET    /agent-pools/:id/identity-bindings
//	List org: GET    /organizations/:name/identity-bindings (paged, at most 100 per page)
//	Create:   POST   /agent-pools/:id/identity-bindings
//	Read:     GET    /identity-bindings/:id
//	Update:   PATCH  /identity-bindings/:id
//	Delete:   DELETE /identity-bindings/:id

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

const identityBindingResourceType = "identity-bindings"

// IdentityBindingsService manages identity bindings.
type IdentityBindingsService struct {
	client *Client
}

// NewIdentityBindingsService returns the identity bindings service of c.
func NewIdentityBindingsService(c *Client) *IdentityBindingsService {
	return &IdentityBindingsService{client: c}
}

// IdentityBinding is an identity binding as the API reports it. ObjectPresent is nil when the
// launcher has not reported the ServiceAccount yet. AgentPoolName, Hosted and DeploymentManaged
// are set on the organization list only.
type IdentityBinding struct {
	ID                 string
	AgentPoolID        string
	Name               string
	Mechanism          string
	ServiceAccount     string
	Annotations        map[string]string
	PerJobSA           bool
	Reference          bool
	DeclaredExternally bool
	ExternalManager    string
	ObjectPresent      *bool
	AgentPoolName      string
	Hosted             bool
	DeploymentManaged  bool
	// AzureSubscriptionID is empty for a binding without one.
	AzureSubscriptionID string
}

// IdentityBindingOptions are the attributes a create or update sends; nil fields are omitted, and
// an empty, non-nil Annotations map clears the annotations, as an empty AzureSubscriptionID clears the
// subscription.
type IdentityBindingOptions struct {
	Name           *string
	Mechanism      *string
	ServiceAccount *string
	Annotations    *map[string]string
	PerJobSA       *bool
	Reference      *bool

	AzureSubscriptionID *string
}

type identityBindingResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Name               string            `json:"name"`
		Mechanism          string            `json:"mechanism"`
		ServiceAccount     string            `json:"service-account"`
		Annotations        map[string]string `json:"annotations"`
		PerJobSA           bool              `json:"per-job-sa"`
		Reference          bool              `json:"reference"`
		DeclaredExternally bool              `json:"declared-externally"`
		ExternalManager    string            `json:"external-manager"`
		ObjectPresent      *bool             `json:"object-present"`
		AgentPoolName      string            `json:"agent-pool-name"`
		Hosted             bool              `json:"hosted"`
		DeploymentManaged  bool              `json:"deployment-managed"`

		AzureSubscriptionID string `json:"azure-subscription-id"`
	} `json:"attributes"`
	Relationships struct {
		AgentPool jsonAPIRelationship `json:"agent-pool"`
	} `json:"relationships"`
}

func (r *identityBindingResource) toModel() *IdentityBinding {
	b := &IdentityBinding{
		ID:                 r.ID,
		Name:               r.Attributes.Name,
		Mechanism:          r.Attributes.Mechanism,
		ServiceAccount:     r.Attributes.ServiceAccount,
		Annotations:        r.Attributes.Annotations,
		PerJobSA:           r.Attributes.PerJobSA,
		Reference:          r.Attributes.Reference,
		DeclaredExternally: r.Attributes.DeclaredExternally,
		ExternalManager:    r.Attributes.ExternalManager,
		ObjectPresent:      r.Attributes.ObjectPresent,
		AgentPoolName:      r.Attributes.AgentPoolName,
		Hosted:             r.Attributes.Hosted,
		DeploymentManaged:  r.Attributes.DeploymentManaged,

		AzureSubscriptionID: r.Attributes.AzureSubscriptionID,
	}
	if r.Relationships.AgentPool.Data != nil {
		b.AgentPoolID = r.Relationships.AgentPool.Data.ID
	}
	return b
}

func (o IdentityBindingOptions) attributes() map[string]any {
	a := map[string]any{}
	if o.Name != nil {
		a["name"] = *o.Name
	}
	if o.Mechanism != nil {
		a["mechanism"] = *o.Mechanism
	}
	if o.ServiceAccount != nil {
		a["service-account"] = *o.ServiceAccount
	}
	if o.Annotations != nil {
		a["annotations"] = *o.Annotations
	}
	if o.PerJobSA != nil {
		a["per-job-sa"] = *o.PerJobSA
	}
	if o.Reference != nil {
		a["reference"] = *o.Reference
	}
	if o.AzureSubscriptionID != nil {
		a["azure-subscription-id"] = *o.AzureSubscriptionID
	}
	return a
}

// Create creates a binding on the agent pool poolID.
func (s *IdentityBindingsService) Create(ctx context.Context, poolID string, o IdentityBindingOptions) (*IdentityBinding, error) {
	return s.write(ctx, http.MethodPost, fmt.Sprintf("/agent-pools/%s/identity-bindings", url.PathEscape(poolID)), o)
}

// Read returns the binding id; a missing binding is ErrNotFound.
func (s *IdentityBindingsService) Read(ctx context.Context, id string) (*IdentityBinding, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/identity-bindings/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update sends the given attributes of binding id.
func (s *IdentityBindingsService) Update(ctx context.Context, id string, o IdentityBindingOptions) (*IdentityBinding, error) {
	return s.write(ctx, http.MethodPatch, "/identity-bindings/"+url.PathEscape(id), o)
}

// Delete removes binding id.
func (s *IdentityBindingsService) Delete(ctx context.Context, id string) error {
	_, err := s.client.do(ctx, http.MethodDelete, "/identity-bindings/"+url.PathEscape(id), nil)
	return err
}

// ListOrganization returns every binding of the organization, the hosted binding included,
// reading every page at page[size]=100.
func (s *IdentityBindingsService) ListOrganization(ctx context.Context, org string) ([]*IdentityBinding, error) {
	var out []*IdentityBinding
	err := s.client.eachPage(ctx, fmt.Sprintf("/organizations/%s/identity-bindings", url.PathEscape(org)), func(data json.RawMessage) error {
		var page []identityBindingResource
		if err := json.Unmarshal(data, &page); err != nil {
			return fmt.Errorf("stackweaver: decode identity bindings: %w", err)
		}
		for i := range page {
			out = append(out, page[i].toModel())
		}
		return nil
	})
	return out, err
}

func (s *IdentityBindingsService) write(ctx context.Context, method, path string, o IdentityBindingOptions) (*IdentityBinding, error) {
	body, err := s.client.jsonapi.Marshal(identityBindingResourceType, o.attributes())
	if err != nil {
		return nil, err
	}
	resp, err := s.client.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return s.decode(resp)
}

func (s *IdentityBindingsService) decode(body []byte) (*IdentityBinding, error) {
	var r identityBindingResource
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	return r.toModel(), nil
}

// eachPage reads every page of a paged JSON:API collection at path with page[size]=100, handing
// each page's data member to fn, until the pagination meta reports no next page.
func (c *Client) eachPage(ctx context.Context, path string, fn func(data json.RawMessage) error) error {
	for page := 1; ; page++ {
		q := url.Values{}
		q.Set("page[number]", fmt.Sprint(page))
		q.Set("page[size]", "100")
		body, err := c.do(ctx, http.MethodGet, path+"?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		var doc struct {
			Data json.RawMessage `json:"data"`
			Meta struct {
				Pagination struct {
					NextPage   *int `json:"next-page"`
					TotalPages *int `json:"total-pages"`
				} `json:"pagination"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			return fmt.Errorf("stackweaver: decode json:api page: %w", err)
		}
		if err := fn(doc.Data); err != nil {
			return err
		}
		p := doc.Meta.Pagination
		if p.NextPage == nil || *p.NextPage <= page || (p.TotalPages != nil && page >= *p.TotalPages) {
			return nil
		}
	}
}
