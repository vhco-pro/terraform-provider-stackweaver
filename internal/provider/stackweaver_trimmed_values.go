// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// trimmedValueMessage is the plan-time refusal of a value the API would trim.
const trimmedValueMessage = "must not be empty or start or end with whitespace, because Stackweaver trims it"

// trimmedValue refuses, at plan, a value the API would trim with strings.TrimSpace: an empty value
// or one with leading or trailing whitespace, Unicode whitespace included, would read back
// different from the configuration, and a whitespace-only value the API stores as unset, which for
// a run image's digest clears its pin.
func trimmedValue() validator.String { return trimmedValueValidator{} }

type trimmedValueValidator struct{}

func (trimmedValueValidator) Description(context.Context) string         { return trimmedValueMessage }
func (trimmedValueValidator) MarkdownDescription(context.Context) string { return trimmedValueMessage }

func (trimmedValueValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if v := req.ConfigValue.ValueString(); v == "" || strings.TrimSpace(v) != v {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", req.Path.String()+" "+trimmedValueMessage+".")
	}
}

// trimmedLimit reports whether v is a valid agent pool limit: "" (the reset value) or a value
// strings.TrimSpace leaves unchanged.
func trimmedLimit(v string) bool { return v == "" || strings.TrimSpace(v) == v }

// canonicalIDMessage is the plan-time refusal of an id the API would return in another spelling.
const canonicalIDMessage = "must be a UUID in canonical lowercase form, such as 0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c, because Stackweaver returns it that way"

// canonicalID refuses, at plan, an id that is not a UUID in the canonical lowercase form the API
// returns: another spelling of a valid UUID would read back different from the configuration.
func canonicalID() validator.String { return canonicalIDValidator{} }

type canonicalIDValidator struct{}

func (canonicalIDValidator) Description(context.Context) string         { return canonicalIDMessage }
func (canonicalIDValidator) MarkdownDescription(context.Context) string { return canonicalIDMessage }

func (canonicalIDValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v := req.ConfigValue.ValueString()
	if id, err := uuid.Parse(v); err != nil || id.String() != v {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid ID", req.Path.String()+" "+canonicalIDMessage+".")
	}
}
