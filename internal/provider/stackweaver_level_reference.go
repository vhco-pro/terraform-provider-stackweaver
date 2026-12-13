// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// levelReference refuses an explicit "" for a run image or identity binding selection. The API
// reads "" as clearing the selection and the read stores the unset selection as null, so a
// configured "" would fail the apply after the API accepted it. Removing the argument inherits.
type levelReference struct{}

func (levelReference) Description(context.Context) string {
	return "must not be empty; remove the argument to inherit"
}

func (v levelReference) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (levelReference) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.ValueString() != "" {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Empty selection",
		req.Path.String()+" is empty. To inherit the selection of the next level, remove the argument instead of setting \"\".")
}
