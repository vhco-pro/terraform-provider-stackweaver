// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Stored data of an organization and the storage quota in effect:
//
//	Read: GET /organizations/:name/storage (type storage-usage)

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// OrganizationStorageService reads how much an organization stores.
type OrganizationStorageService struct {
	client *Client
}

// NewOrganizationStorageService returns the organization storage service of c.
func NewOrganizationStorageService(c *Client) *OrganizationStorageService {
	return &OrganizationStorageService{client: c}
}

// OrganizationStorage is the last measurement of an organization's stored data and its limits. A
// pointer is nil when the API sends null or omits the attribute.
type OrganizationStorage struct {
	StateBytes         *int64 `json:"state-bytes"`
	ConfigurationBytes *int64 `json:"configuration-bytes"`
	LogsBytes          *int64 `json:"logs-bytes"`
	ArtifactsBytes     *int64 `json:"artifacts-bytes"`
	CacheBytes         *int64 `json:"cache-bytes"`
	RegistryBytes      *int64 `json:"registry-bytes"`
	TotalBytes         *int64 `json:"total-bytes"`
	// MeasuredAt is nil before the first measurement.
	MeasuredAt   *string `json:"measured-at"`
	Complete     *bool   `json:"complete"`
	UnsizedCount *int64  `json:"unsized-count"`
	// StorageQuota is the quota in effect, nil when there is none.
	StorageQuota         *int64  `json:"storage-quota"`
	StorageQuotaLevel    *string `json:"storage-quota-level"`
	OverQuota            *bool   `json:"over-quota"`
	CacheSizeLimit       *int64  `json:"cache-size-limit"`
	RegistryStorageLimit *int64  `json:"registry-storage-limit"`
}

// Read returns the stored data of organization org. Refusals are returned as *APIError with the
// API's explanation when present.
func (s *OrganizationStorageService) Read(ctx context.Context, org string) (*OrganizationStorage, error) {
	if org == "" {
		return nil, errors.New("stackweaver: reading organization storage requires an organization")
	}
	path := fmt.Sprintf("/organizations/%s/storage", url.PathEscape(org))
	status, body, err := s.client.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, s.client.apiError(status, body, http.MethodGet, path)
	}
	var r struct {
		Type       string               `json:"type"`
		Attributes *OrganizationStorage `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if r.Type != "storage-usage" {
		return nil, fmt.Errorf("stackweaver: organization storage response has unexpected type %q", r.Type)
	}
	if r.Attributes == nil {
		return nil, errors.New("stackweaver: organization storage response has no attributes")
	}
	return r.Attributes, nil
}
