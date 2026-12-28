// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"regexp"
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

// Match scalar values separately from text such as ws-1 or terraform_data.example[1].
var runVariableToken = regexp.MustCompile(`[+-]?[\pL\pM\pN_]+(?:[.+-][\pL\pM\pN_]+|\[\d+\])*`)
var runVariableNumber = regexp.MustCompile(`^-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?$`)

func redactRunCreateError(err error, variables []*tfe.RunVariable) error {
	if len(variables) == 0 {
		return err
	}
	var secrets []string
	tokens := make(map[string]bool)
	for _, variable := range variables {
		value := strings.TrimSpace(variable.Value)
		if value == "true" || value == "false" || runVariableNumber.MatchString(value) {
			tokens[value] = true
			continue
		}

		secret, errUnquote := strconv.Unquote(value)
		short := len([]rune(secret)) <= 2
		// Keep the API detail only when we can identify the whole value and its unquoted form.
		if errUnquote != nil || !strings.HasPrefix(value, `"`) || strings.Contains(value, "${") || strings.Contains(value, "%{") ||
			(short && runVariableToken.FindString(secret) != secret) {
			detail := "run creation failed. The API error could contain a sensitive value for variable " + strconv.Quote(variable.Key) +
				". Its value must be an HCL expression, for example jsonencode(...)."
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				safe := *apiErr
				safe.Title, safe.Code, safe.Detail = "", "", detail
				return &safe
			}
			return errors.New(detail)
		}
		secrets = append(secrets, value)
		if value != variable.Value {
			secrets = append(secrets, variable.Value)
		}
		if secret == "" {
			continue
		}
		if short {
			tokens[secret] = true
		} else {
			secrets = append(secrets, secret)
		}
		if encoded := value[1 : len(value)-1]; encoded != secret {
			secrets = append(secrets, encoded)
		}
	}
	// Match a full expression before a shorter value that prefixes it.
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	var replacements []string
	for _, secret := range secrets {
		replacements = append(replacements, secret, "[redacted]")
	}
	replacer := strings.NewReplacer(replacements...)
	redact := func(message string) string {
		message = replacer.Replace(message)
		return runVariableToken.ReplaceAllStringFunc(message, func(token string) string {
			if tokens[token] {
				return "[redacted]"
			}
			return token
		})
	}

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
