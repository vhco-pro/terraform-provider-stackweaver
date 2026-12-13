// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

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
