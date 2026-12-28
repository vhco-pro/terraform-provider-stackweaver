// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/jsonapi"
)

// CreateRun queues a run that uses Stackweaver run options. Reuse the go-tfe
// document types so the workspace relationship and run response match its client.
func (c *Client) CreateRun(ctx context.Context, options tfe.RunCreateOptions) (*tfe.Run, error) {
	var body bytes.Buffer
	if err := jsonapi.MarshalPayloadWithoutIncluded(&body, &options); err != nil {
		return nil, errors.New("stackweaver: could not encode run request")
	}
	response, err := c.do(ctx, http.MethodPost, "/runs", body.Bytes())
	if err != nil {
		return nil, redactRunCreateError(err, options.Variables)
	}

	var run tfe.Run
	if err := jsonapi.UnmarshalPayload(bytes.NewReader(response), &run); err != nil {
		return nil, errors.New("stackweaver: could not decode run response")
	}
	if run.ID == "" {
		return nil, errors.New("stackweaver: run response has no ID")
	}
	return &run, nil
}

func redactRunCreateError(err error, variables []*tfe.RunVariable) error {
	if len(variables) == 0 {
		return err
	}
	var secrets []string
	for _, variable := range variables {
		if variable.Value == "" {
			continue
		}
		secrets = append(secrets, variable.Value)
		// An API error can quote the submitted expression or echo its decoded string.
		if value, err := strconv.Unquote(strings.TrimSpace(variable.Value)); err == nil && value != "" {
			secrets = append(secrets, value)
		}
	}
	// Match a full expression before a shorter value that prefixes it.
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	var replacements []string
	for _, secret := range secrets {
		replacements = append(replacements, secret, "[redacted]")
	}
	redact := strings.NewReplacer(replacements...).Replace

	var apiErr *APIError
	if errors.As(err, &apiErr) {
		safe := *apiErr
		safe.Title = redact(safe.Title)
		safe.Detail = redact(safe.Detail)
		safe.Code = redact(safe.Code)
		return &safe
	}
	if msg := redact(err.Error()); msg != err.Error() {
		return errors.New(msg)
	}
	return err
}
