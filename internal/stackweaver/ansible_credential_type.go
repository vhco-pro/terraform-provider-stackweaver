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

// Native client for the Ansible credential types of an organization, which have no Terraform Enterprise
// equivalent. A type holds no secret: it says which fields a credential has and how their values reach a job.

const credentialTypeResourceType = "ansible-credential-types" //nolint:gosec // G101: a resource type, not a credential

// AnsibleCredentialTypesService manages credential types.
type AnsibleCredentialTypesService struct {
	client *Client
}

// NewAnsibleCredentialTypesService returns the credential types service of c.
func NewAnsibleCredentialTypesService(c *Client) *AnsibleCredentialTypesService {
	return &AnsibleCredentialTypesService{client: c}
}

// AnsibleCredentialType is a credential type as the API reports it. Inputs and Injectors are JSON objects
// with the member names of AWX.
type AnsibleCredentialType struct {
	ID          string
	Name        string
	Description string
	Inputs      json.RawMessage
	Injectors   json.RawMessage
	// InputsVersion names these inputs. It is empty from a Stackweaver version that has none.
	InputsVersion   string
	CredentialCount int64
}

// AnsibleCredentialField is a field of a credential type, as far as a credential of it needs it.
type AnsibleCredentialField struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Secret  bool   `json:"secret"`
	Default any    `json:"default"`
}

// Fields are the fields of the type, by ID.
func (t *AnsibleCredentialType) Fields() (map[string]AnsibleCredentialField, error) {
	var inputs struct {
		Fields []AnsibleCredentialField `json:"fields"`
	}
	if err := json.Unmarshal(t.Inputs, &inputs); err != nil {
		return nil, fmt.Errorf("stackweaver: decode the inputs of credential type %q: %w", t.Name, err)
	}
	fields := make(map[string]AnsibleCredentialField, len(inputs.Fields))
	for _, field := range inputs.Fields {
		fields[field.ID] = field
	}
	return fields, nil
}

// AnsibleCredentialTypeOptions are the attributes a create or update sends; nil ones are omitted.
type AnsibleCredentialTypeOptions struct {
	Name        *string
	Description *string
	Inputs      json.RawMessage
	Injectors   json.RawMessage
}

type credentialTypeResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Name            string          `json:"name"`
		Description     string          `json:"description"`
		Inputs          json.RawMessage `json:"inputs"`
		Injectors       json.RawMessage `json:"injectors"`
		InputsVersion   string          `json:"inputs-version"`
		CredentialCount int64           `json:"credential-count"`
	} `json:"attributes"`
}

func (r *credentialTypeResource) toModel() *AnsibleCredentialType {
	a := r.Attributes
	return &AnsibleCredentialType{
		ID: r.ID, Name: a.Name, Description: a.Description, Inputs: a.Inputs, Injectors: a.Injectors,
		InputsVersion: a.InputsVersion, CredentialCount: a.CredentialCount,
	}
}

// Create creates a credential type in organization org.
func (s *AnsibleCredentialTypesService) Create(ctx context.Context, org string, o AnsibleCredentialTypeOptions) (*AnsibleCredentialType, error) {
	return s.write(ctx, http.MethodPost, fmt.Sprintf("/organizations/%s/ansible/credential-types", url.PathEscape(org)), o)
}

// Read returns credential type id; a missing one is ErrNotFound.
func (s *AnsibleCredentialTypesService) Read(ctx context.Context, id string) (*AnsibleCredentialType, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/ansible/credential-types/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update sends the given attributes of credential type id. The API refuses other inputs with a 409 while a
// credential uses the type.
func (s *AnsibleCredentialTypesService) Update(ctx context.Context, id string, o AnsibleCredentialTypeOptions) (*AnsibleCredentialType, error) {
	return s.write(ctx, http.MethodPatch, "/ansible/credential-types/"+url.PathEscape(id), o)
}

// Delete removes credential type id. The API refuses it with a 409 while a credential uses the type.
func (s *AnsibleCredentialTypesService) Delete(ctx context.Context, id string) error {
	_, err := s.client.do(ctx, http.MethodDelete, "/ansible/credential-types/"+url.PathEscape(id), nil)
	return err
}

// List returns every credential type of organization org, reading every page.
func (s *AnsibleCredentialTypesService) List(ctx context.Context, org string) ([]*AnsibleCredentialType, error) {
	var out []*AnsibleCredentialType
	err := s.client.eachPage(ctx, fmt.Sprintf("/organizations/%s/ansible/credential-types", url.PathEscape(org)), func(data json.RawMessage) error {
		var page []credentialTypeResource
		if err := json.Unmarshal(data, &page); err != nil {
			return fmt.Errorf("stackweaver: decode credential types: %w", err)
		}
		for i := range page {
			out = append(out, page[i].toModel())
		}
		return nil
	})
	return out, err
}

func (s *AnsibleCredentialTypesService) write(ctx context.Context, method, path string, o AnsibleCredentialTypeOptions) (*AnsibleCredentialType, error) {
	attributes := map[string]any{}
	if o.Name != nil {
		attributes["name"] = *o.Name
	}
	if o.Description != nil {
		attributes["description"] = *o.Description
	}
	if o.Inputs != nil {
		attributes["inputs"] = o.Inputs
	}
	if o.Injectors != nil {
		attributes["injectors"] = o.Injectors
	}
	body, err := s.client.jsonapi.Marshal(credentialTypeResourceType, attributes)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return s.decode(resp)
}

func (s *AnsibleCredentialTypesService) decode(body []byte) (*AnsibleCredentialType, error) {
	var r credentialTypeResource
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	return r.toModel(), nil
}
