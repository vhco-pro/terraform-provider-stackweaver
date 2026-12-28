// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

// Runner settings reads and the just-in-time registration token:
//
//	JIT token:          POST /agent-pools/:id/jit-token                 (type agent-jit-tokens)
//	Hosted capacity:    GET  /organizations/:name/hosted-capacity       (type hosted-capacities)
//	Effective settings: GET  <object path>/effective-settings           (type effective-settings)

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

const jitTokenResourceType = "agent-jit-tokens"

// RunnerSettingsService mints just-in-time tokens and reads hosted capacity and effective
// settings.
type RunnerSettingsService struct {
	client *Client
}

// NewRunnerSettingsService returns the runner settings service of c.
func NewRunnerSettingsService(c *Client) *RunnerSettingsService {
	return &RunnerSettingsService{client: c}
}

// JITToken is a just-in-time launcher registration token; Token is shown once.
type JITToken struct {
	ID        string
	Token     string
	ExpiresAt string
}

// CreateJITToken mints a token for agent pool poolID. expiresIn is the lifetime in seconds; nil
// sends no body, so the API's default lifetime applies.
func (s *RunnerSettingsService) CreateJITToken(ctx context.Context, poolID string, expiresIn *int64) (*JITToken, error) {
	var body []byte
	if expiresIn != nil {
		b, err := s.client.jsonapi.Marshal(jitTokenResourceType, map[string]any{"expires-in": *expiresIn})
		if err != nil {
			return nil, err
		}
		body = b
	}
	resp, err := s.client.do(ctx, http.MethodPost, fmt.Sprintf("/agent-pools/%s/jit-token", url.PathEscape(poolID)), body)
	if err != nil {
		return nil, err
	}
	var r struct {
		ID         string `json:"id"`
		Attributes struct {
			Token     string `json:"token"`
			ExpiresAt string `json:"expires-at"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(resp, &r); err != nil {
		return nil, err
	}
	if r.Attributes.Token == "" {
		return nil, fmt.Errorf("stackweaver: the jit-token answer carries no token")
	}
	return &JITToken{ID: r.ID, Token: r.Attributes.Token, ExpiresAt: r.Attributes.ExpiresAt}, nil
}

// HostedCapacity is an organization's view of its hosted capacity.
type HostedCapacity struct {
	ID                string
	PoolID            string
	MaxConcurrentJobs int64
	PlacementGroup    string
	InFlight          int64
	Queued            int64
	LaunchersOnline   int64
	QueueReason       string
}

// ReadHostedCapacity reads the hosted capacity of organization org. A refusal, a 404 included,
// is an *APIError carrying the API's sentence ("You are not a member of this organization", "the
// organization has no hosted capacity").
func (s *RunnerSettingsService) ReadHostedCapacity(ctx context.Context, org string) (*HostedCapacity, error) {
	path := fmt.Sprintf("/organizations/%s/hosted-capacity", url.PathEscape(org))
	status, body, err := s.client.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, s.client.apiError(status, body, http.MethodGet, path)
	}
	var r struct {
		ID         string `json:"id"`
		Attributes struct {
			PoolID            string `json:"pool-id"`
			MaxConcurrentJobs int64  `json:"max-concurrent-jobs"`
			PlacementGroup    string `json:"placement-group"`
			InFlight          int64  `json:"in-flight"`
			Queued            int64  `json:"queued"`
			LaunchersOnline   int64  `json:"launchers-online"`
			QueueReason       string `json:"queue-reason"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	a := r.Attributes
	return &HostedCapacity{
		ID: r.ID, PoolID: a.PoolID, MaxConcurrentJobs: a.MaxConcurrentJobs, PlacementGroup: a.PlacementGroup,
		InFlight: a.InFlight, Queued: a.Queued, LaunchersOnline: a.LaunchersOnline, QueueReason: a.QueueReason,
	}, nil
}

// EffectiveSetting is one resolved setting. Value is the raw JSON value (a string, a number or
// null); Level is the level it came from, empty when the API sends null.
type EffectiveSetting struct {
	Value json.RawMessage
	Level string
}

// ReadEffectiveSettings reads the effective settings of the object at objectPath (for example
// "/workspaces/ws-1"), keyed by the API's dash-cased setting name. Only the settings the API
// returns for that object are present. Plain attributes beside the settings are ignored.
func (s *RunnerSettingsService) ReadEffectiveSettings(ctx context.Context, objectPath string) (map[string]EffectiveSetting, error) {
	body, err := s.client.do(ctx, http.MethodGet, objectPath+"/effective-settings", nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		Attributes map[string]json.RawMessage `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make(map[string]EffectiveSetting, len(r.Attributes))
	for name, raw := range r.Attributes {
		// Only an object is a setting; the API may put plain members, such as agent-pool-name, beside them.
		if raw = bytes.TrimSpace(raw); len(raw) == 0 || raw[0] != '{' {
			continue
		}
		var v struct {
			Value json.RawMessage `json:"value"`
			Level *string         `json:"level"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("stackweaver: decode effective setting %s: %w", name, err)
		}
		e := EffectiveSetting{Value: bytes.TrimSpace(v.Value)}
		if v.Level != nil {
			e.Level = *v.Level
		}
		out[name] = e
	}
	return out, nil
}
