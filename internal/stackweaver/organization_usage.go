// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Organization monthly usage summary:
//
//	Read: GET /organizations/:name/usage?month=YYYY-MM (type usage-summaries)

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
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
// (hosted launchers or the organization's own launchers) in one UTC month. Pointer fields
// preserve presence so missing or null metrics stay nil instead of decoding as zero.
type OrganizationUsageCapacity struct {
	Runs    *int64
	Jobs    *int64
	Syncs   *int64
	Seconds *json.Number
	Minutes *int64
}

// OrganizationUsage is one UTC month's usage summary for an organization.
type OrganizationUsage struct {
	ID               string
	OrganizationName string
	Month            string
	MemberCount      *int64
	Hosted           *OrganizationUsageCapacity
	Own              *OrganizationUsageCapacity
}

type organizationUsageCapacityWire struct {
	Runs    *int64          `json:"runs"`
	Jobs    *int64          `json:"jobs"`
	Syncs   *int64          `json:"syncs"`
	Seconds json.RawMessage `json:"seconds"`
	Minutes *int64          `json:"minutes"`
}

func (w *organizationUsageCapacityWire) toModel() (*OrganizationUsageCapacity, error) {
	if w == nil {
		return nil, nil
	}
	seconds, err := decodeUsageSeconds(w.Seconds)
	if err != nil {
		return nil, err
	}
	return &OrganizationUsageCapacity{
		Runs:    w.Runs,
		Jobs:    w.Jobs,
		Syncs:   w.Syncs,
		Seconds: seconds,
		Minutes: w.Minutes,
	}, nil
}

func decodeUsageSeconds(raw json.RawMessage) (*json.Number, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9') {
		return nil, errors.New("stackweaver: organization usage seconds must be a JSON number")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var tok any
	if err := dec.Decode(&tok); err != nil {
		return nil, fmt.Errorf("stackweaver: decode organization usage seconds: %w", err)
	}
	num, ok := tok.(json.Number)
	if !ok {
		return nil, errors.New("stackweaver: organization usage seconds must be a JSON number")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("stackweaver: organization usage seconds has trailing data")
	}
	f, _, err := big.ParseFloat(num.String(), 10, 512, big.ToNearestEven)
	if err != nil || f.IsInf() {
		return nil, fmt.Errorf("stackweaver: organization usage seconds %q is not a finite number", num.String())
	}
	return &num, nil
}

func validUsageMonth(month string) bool {
	if len(month) != 7 || month[4] != '-' {
		return false
	}
	_, err := time.Parse("2006-01", month)
	return err == nil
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
		Type       string `json:"type"`
		Attributes *struct {
			OrganizationName string                         `json:"organization-name"`
			Month            string                         `json:"month"`
			MemberCount      *int64                         `json:"member-count"`
			Hosted           *organizationUsageCapacityWire `json:"hosted"`
			Own              *organizationUsageCapacityWire `json:"own"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.ID) == "" {
		return nil, errors.New("stackweaver: organization usage response has no id")
	}
	if r.Type != "usage-summaries" {
		return nil, fmt.Errorf("stackweaver: organization usage response has unexpected type %q", r.Type)
	}
	if r.Attributes == nil {
		return nil, errors.New("stackweaver: organization usage response has no attributes")
	}
	a := r.Attributes
	if strings.TrimSpace(a.OrganizationName) == "" {
		return nil, errors.New("stackweaver: organization usage response has no organization-name")
	}
	if !validUsageMonth(a.Month) {
		return nil, fmt.Errorf("stackweaver: organization usage response has invalid month %q", a.Month)
	}
	if month != "" && a.Month != month {
		return nil, fmt.Errorf("stackweaver: organization usage response month %q does not match requested month %q", a.Month, month)
	}
	hosted, err := a.Hosted.toModel()
	if err != nil {
		return nil, fmt.Errorf("hosted capacity: %w", err)
	}
	own, err := a.Own.toModel()
	if err != nil {
		return nil, fmt.Errorf("own capacity: %w", err)
	}
	return &OrganizationUsage{
		ID:               r.ID,
		OrganizationName: a.OrganizationName,
		Month:            a.Month,
		MemberCount:      a.MemberCount,
		Hosted:           hosted,
		Own:              own,
	}, nil
}
