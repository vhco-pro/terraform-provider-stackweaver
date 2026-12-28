// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// RegistryService reads an organization's private registry storage usage and lists published
// versions of a registry provider.
//
// Wire contract (all paths relative to /api/v2):
//
//	Storage:  GET /organizations/:name/registry/storage (type registry-storage)
//	Versions: GET /organizations/:name/registry-providers/:registry_name/:namespace/:provider_name/versions (paged, type registry-provider-versions)
type RegistryService struct {
	client *Client
}

// NewRegistryService constructs the service over c.
func NewRegistryService(c *Client) *RegistryService {
	return &RegistryService{client: c}
}

// RegistryStorage is an organization's registry storage usage and effective limit. Byte counts
// are nil when the API omits them or returns null.
type RegistryStorage struct {
	ID            string
	UsedBytes     *int64
	RemovingBytes *int64
	LimitBytes    *int64
	LimitLevel    string
}

// ReadStorage returns the registry storage usage and effective limit of organization. Refusals,
// including 404, return an *APIError carrying the API's detail.
func (s *RegistryService) ReadStorage(ctx context.Context, organization string) (*RegistryStorage, error) {
	if organization == "" {
		return nil, errors.New("stackweaver: ReadStorage requires an organization")
	}
	path := fmt.Sprintf("/organizations/%s/registry/storage", url.PathEscape(organization))
	status, body, err := s.client.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, s.client.apiError(status, body, http.MethodGet, path)
	}
	var resource struct {
		ID         string `json:"id"`
		Attributes struct {
			UsedBytes     *int64 `json:"used-bytes"`
			RemovingBytes *int64 `json:"removing-bytes"`
			LimitBytes    *int64 `json:"limit-bytes"`
			LimitLevel    string `json:"limit-level"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	a := resource.Attributes
	return &RegistryStorage{
		ID:            resource.ID,
		UsedBytes:     a.UsedBytes,
		RemovingBytes: a.RemovingBytes,
		LimitBytes:    a.LimitBytes,
		LimitLevel:    a.LimitLevel,
	}, nil
}

// RegistryProviderVersion is one published version of a registry provider. SizeBytes is nil when
// the API omits it or returns null.
type RegistryProviderVersion struct {
	ID                 string
	Version            string
	KeyID              string
	Protocols          []string
	ShasumsUploaded    bool
	ShasumsSigUploaded bool
	SizeBytes          *int64
	CreatedAt          string
	UpdatedAt          string
}

type registryProviderVersionResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Version            string   `json:"version"`
		KeyID              string   `json:"key-id"`
		Protocols          []string `json:"protocols"`
		ShasumsUploaded    bool     `json:"shasums-uploaded"`
		ShasumsSigUploaded bool     `json:"shasums-sig-uploaded"`
		SizeBytes          *int64   `json:"size-bytes"`
		CreatedAt          string   `json:"created-at"`
		UpdatedAt          string   `json:"updated-at"`
	} `json:"attributes"`
}

func (r *registryProviderVersionResource) toModel() *RegistryProviderVersion {
	a := r.Attributes
	return &RegistryProviderVersion{
		ID:                 r.ID,
		Version:            a.Version,
		KeyID:              a.KeyID,
		Protocols:          a.Protocols,
		ShasumsUploaded:    a.ShasumsUploaded,
		ShasumsSigUploaded: a.ShasumsSigUploaded,
		SizeBytes:          a.SizeBytes,
		CreatedAt:          a.CreatedAt,
		UpdatedAt:          a.UpdatedAt,
	}
}

// ListProviderVersions returns every published version of the registry provider, reading every
// page. Refusals, including 404, return an *APIError carrying the API's detail.
func (s *RegistryService) ListProviderVersions(ctx context.Context, organization, registryName, namespace, name string) ([]*RegistryProviderVersion, error) {
	if organization == "" || registryName == "" || namespace == "" || name == "" {
		return nil, errors.New("stackweaver: ListProviderVersions requires organization, registryName, namespace and name")
	}
	path := fmt.Sprintf(
		"/organizations/%s/registry-providers/%s/%s/%s/versions",
		url.PathEscape(organization),
		url.PathEscape(registryName),
		url.PathEscape(namespace),
		url.PathEscape(name),
	)
	resources, err := platformCollectPages[registryProviderVersionResource](s.client, path, nil, 0, func(p string) ([]byte, error) {
		status, body, err := s.client.send(ctx, http.MethodGet, p, nil)
		if err != nil {
			return nil, err
		}
		if status < 200 || status >= 300 {
			return nil, s.client.apiError(status, body, http.MethodGet, p)
		}
		return body, nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]*RegistryProviderVersion, 0, len(resources))
	for i := range resources {
		out = append(out, resources[i].toModel())
	}
	return out, nil
}
