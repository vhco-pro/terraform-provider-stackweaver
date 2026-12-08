// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Run images: the images an organization's OpenTofu runs and Ansible jobs run in.
//
//	List:   GET    /organizations/:name/run-images
//	Create: POST   /organizations/:name/run-images
//	Read:   GET    /run-images/:id
//	Update: PATCH  /run-images/:id
//	Delete: DELETE /run-images/:id

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

const runImageResourceType = "run-images"

// RunImagesService manages run images.
type RunImagesService struct {
	client *Client
}

// NewRunImagesService returns the run images service of c.
func NewRunImagesService(c *Client) *RunImagesService {
	return &RunImagesService{client: c}
}

// RunImage is a run image as the API reports it. OrganizationID is the organization's UUID,
// which the routes do not accept in place of its name.
type RunImage struct {
	ID                   string
	OrganizationID       string
	Name                 string
	Kind                 string
	Image                string
	Digest               string
	RegistryCredentialID string
	Description          string
}

// RunImageOptions are the attributes a create or update sends; nil fields are omitted, and an
// empty string clears digest, description or the registry credential.
type RunImageOptions struct {
	Name                 *string
	Kind                 *string
	Image                *string
	Digest               *string
	RegistryCredentialID *string
	Description          *string
}

type runImageResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Name                 string  `json:"name"`
		Kind                 string  `json:"kind"`
		Image                string  `json:"image"`
		Digest               string  `json:"digest"`
		RegistryCredentialID *string `json:"registry-credential-id"`
		Description          string  `json:"description"`
	} `json:"attributes"`
	Relationships struct {
		Organization jsonAPIRelationship `json:"organization"`
	} `json:"relationships"`
}

func (r *runImageResource) toModel() *RunImage {
	ri := &RunImage{
		ID:                   r.ID,
		Name:                 r.Attributes.Name,
		Kind:                 r.Attributes.Kind,
		Image:                r.Attributes.Image,
		Digest:               r.Attributes.Digest,
		RegistryCredentialID: derefString(r.Attributes.RegistryCredentialID),
		Description:          r.Attributes.Description,
	}
	if r.Relationships.Organization.Data != nil {
		ri.OrganizationID = r.Relationships.Organization.Data.ID
	}
	return ri
}

func (o RunImageOptions) attributes() map[string]any {
	a := map[string]any{}
	for key, v := range map[string]*string{
		"name": o.Name, "kind": o.Kind, "image": o.Image, "digest": o.Digest,
		"registry-credential-id": o.RegistryCredentialID, "description": o.Description,
	} {
		if v != nil {
			a[key] = *v
		}
	}
	return a
}

// Create creates a run image in organization org.
func (s *RunImagesService) Create(ctx context.Context, org string, o RunImageOptions) (*RunImage, error) {
	return s.write(ctx, http.MethodPost, fmt.Sprintf("/organizations/%s/run-images", url.PathEscape(org)), o)
}

// Read returns run image id; a missing one is ErrNotFound.
func (s *RunImagesService) Read(ctx context.Context, id string) (*RunImage, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/run-images/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	return s.decode(body)
}

// Update sends the given attributes of run image id.
func (s *RunImagesService) Update(ctx context.Context, id string, o RunImageOptions) (*RunImage, error) {
	return s.write(ctx, http.MethodPatch, "/run-images/"+url.PathEscape(id), o)
}

// Delete removes run image id.
func (s *RunImagesService) Delete(ctx context.Context, id string) error {
	_, err := s.client.do(ctx, http.MethodDelete, "/run-images/"+url.PathEscape(id), nil)
	return err
}

// List returns every run image of organization org, reading every page.
func (s *RunImagesService) List(ctx context.Context, org string) ([]*RunImage, error) {
	var out []*RunImage
	err := s.client.eachPage(ctx, fmt.Sprintf("/organizations/%s/run-images", url.PathEscape(org)), func(data json.RawMessage) error {
		var page []runImageResource
		if err := json.Unmarshal(data, &page); err != nil {
			return fmt.Errorf("stackweaver: decode run images: %w", err)
		}
		for i := range page {
			out = append(out, page[i].toModel())
		}
		return nil
	})
	return out, err
}

func (s *RunImagesService) write(ctx context.Context, method, path string, o RunImageOptions) (*RunImage, error) {
	body, err := s.client.jsonapi.Marshal(runImageResourceType, o.attributes())
	if err != nil {
		return nil, err
	}
	resp, err := s.client.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return s.decode(resp)
}

func (s *RunImagesService) decode(body []byte) (*RunImage, error) {
	var r runImageResource
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	return r.toModel(), nil
}
