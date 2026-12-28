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
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/jsonapi"
	"github.com/zclconf/go-cty/cty"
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
var runVariableToken = regexp.MustCompile(`[+-]?[[:alnum:]_]+(?:[.+-][[:alnum:]_]+|\[\d+\])*`)

func redactRunCreateError(err error, variables []*tfe.RunVariable) error {
	if len(variables) == 0 {
		return err
	}
	var secrets []string
	tokens := make(map[string]bool)
	for _, variable := range variables {
		if variable.Value == "" {
			continue
		}
		value := strings.TrimSpace(variable.Value)
		source := []byte(value)
		expression, diagnostics := hclsyntax.ParseExpression(source, "run variable", hcl.InitialPos)
		if diagnostics.HasErrors() {
			const detail = "run creation failed. The API error could contain a sensitive variable value"
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				safe := *apiErr
				safe.Title, safe.Code, safe.Detail = "", "", detail
				return &safe
			}
			return errors.New(detail)
		}
		// An API error can reformat an expression or echo one of its values.
		hclsyntax.VisitAll(expression, func(node hclsyntax.Node) hcl.Diagnostics {
			switch node := node.(type) {
			case *hclsyntax.LiteralValueExpr, *hclsyntax.TemplateExpr, *hclsyntax.UnaryOpExpr:
				decoded, diagnostics := node.(hclsyntax.Expression).Value(nil)
				if diagnostics.HasErrors() || decoded.IsNull() {
					return nil
				}
				switch decoded.Type() {
				case cty.Bool, cty.Number:
					token := string(node.Range().SliceBytes(source))
					if runVariableToken.FindString(token) == token {
						tokens[token] = true
					}
				case cty.String:
					secret := decoded.AsString()
					if secret != "" {
						quoted := strconv.Quote(secret)
						secrets = append(secrets, secret, quoted[1:len(quoted)-1])
					}
				}
			}
			return nil
		})
		if !tokens[value] {
			secrets = append(secrets, value)
			if value != variable.Value {
				secrets = append(secrets, variable.Value)
			}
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
