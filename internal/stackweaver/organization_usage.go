// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Organization monthly usage summary:
//
//	Read: GET /organizations/:name/usage?month=YYYY-MM (type usage-summaries)

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// OrganizationUsageService reads monthly usage summaries for an organization.
type OrganizationUsageService struct {
	client *Client
}

// NewOrganizationUsageService returns the organization usage service of c.
func NewOrganizationUsageService(c *Client) *OrganizationUsageService {
	return &OrganizationUsageService{client: c}
}

// OrganizationUsageCapacity holds the execution counts and duration for one capacity class
// (hosted launchers or the organization's own launchers) in one UTC month.
type OrganizationUsageCapacity struct {
	Runs    int64   `json:"runs"`
	Jobs    int64   `json:"jobs"`
	Syncs   int64   `json:"syncs"`
	Seconds float64 `json:"seconds"`
	Minutes int64   `json:"minutes"`
}

// OrganizationUsage is one UTC month's usage summary for an organization.
type OrganizationUsage struct {
	ID               string
	OrganizationName string
	Month            string
	MemberCount      int64
	Hosted           *OrganizationUsageCapacity
	Own              *OrganizationUsageCapacity
}

// Read returns one UTC month of usage for organization org. When month is empty, the API returns
// the current UTC month. Refusals, including 403, 404, 409 and 422, are returned as *APIError with
// the API's explanation when present.
func (s *OrganizationUsageService) Read(ctx context.Context, org, month string) (*OrganizationUsage, error) {
	if org == "" {
		return nil, errors.New("stackweaver: reading organization usage requires an organization")
	}
	path := fmt.Sprintf("/organizations/%s/usage", url.PathEscape(org))
	if month != "" {
		q := url.Values{}
		q.Set("month", month)
		path += "?" + q.Encode()
	}
	status, body, err := s.client.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, newAPIError(status, body).during(http.MethodGet, path)
	}
	var r struct {
		ID         string `json:"id"`
		Attributes struct {
			OrganizationName string                     `json:"organization-name"`
			Month            string                     `json:"month"`
			MemberCount      int64                      `json:"member-count"`
			Hosted           *OrganizationUsageCapacity `json:"hosted"`
			Own              *OrganizationUsageCapacity `json:"own"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	a := r.Attributes
	return &OrganizationUsage{
		ID:               r.ID,
		OrganizationName: a.OrganizationName,
		Month:            a.Month,
		MemberCount:      a.MemberCount,
		Hosted:           a.Hosted,
		Own:              a.Own,
	}, nil
}
