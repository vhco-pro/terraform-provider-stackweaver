// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"bytes"
	"context"
	"encoding/json"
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
	const path = "/runs"
	status, response, err := c.send(ctx, http.MethodPost, path, body.Bytes())
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		apiErr := newAPIError(status, response).during(http.MethodPost, path)
		return nil, redactRunCreateError(apiErr, options.Variables)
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

// Match plain decimal forms that do not need leading zeros, fractional zeros or an exponent.
var runVariableNumber = regexp.MustCompile(`^(?:0|-?[1-9]\d*|-?(?:0|[1-9]\d*)\.\d*[1-9])$`)

func redactRunCreateError(err error, variables []*tfe.RunVariable) error {
	var apiErr *APIError
	if len(variables) == 0 || !errors.As(err, &apiErr) || !apiErr.documented() {
		return err
	}
	safe := *apiErr
	var unsafeKeys []string
	var secrets []string
	tokens := make(map[string]bool)
	for _, variable := range variables {
		value := strings.TrimSpace(variable.Value)
		if value == "true" || value == "false" || runVariableNumber.MatchString(value) {
			tokens[value] = true
			continue
		}

		secret, errUnquote := strconv.Unquote(value)
		encoded, _ := json.Marshal(secret)
		short := len([]rune(secret)) <= 3
		// Only match strings that need no escapes in the expression, JSON or Go quotes.
		if errUnquote != nil || !strings.HasPrefix(value, `"`) || strings.Contains(value, "${") || strings.Contains(value, "%{") ||
			value[1:len(value)-1] != secret || string(encoded) != value || strconv.Quote(secret) != value ||
			(short && runVariableToken.FindString(secret) != secret) {
			unsafeKeys = append(unsafeKeys, strconv.Quote(variable.Key))
			continue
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
	}
	if len(unsafeKeys) > 0 {
		safe.Title, safe.Code = "", ""
		if safe.StatusCode == http.StatusForbidden {
			safe.Detail = "run creation was forbidden. Check that the token has permission to queue runs and write workspace variables."
			return &safe
		}
		safe.Detail = "run creation failed. The API error could contain sensitive values for " + strings.Join(unsafeKeys, ", ") +
			". Check that each value is an HCL expression, for example jsonencode(...)."
		return &safe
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

	safe.Title = redact(safe.Title)
	safe.Detail = redact(safe.Detail)
	safe.Code = redact(safe.Code)
	return &safe
}
