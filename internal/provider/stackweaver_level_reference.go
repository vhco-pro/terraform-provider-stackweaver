// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/google/uuid"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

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
	resp.Diagnostics.AddAttributeError(req.Path, "Empty selection", levelReferenceEmptyDetail(req.Path))
}

// levelReferenceEmptyDetail is the refusal of an explicit "" at p.
func levelReferenceEmptyDetail(p path.Path) string {
	return p.String() + " is empty. To inherit the selection of the next level, remove the argument instead of setting \"\"."
}

// levelReferencesAtApply repeats the plan-time refusal at apply, before any request, for a value
// that was unknown at plan and resolved to "" (R-12 F-02).
func levelReferencesAtApply(refs map[string]types.String) diag.Diagnostics {
	var diags diag.Diagnostics
	for name, v := range refs {
		if !v.IsNull() && !v.IsUnknown() && v.ValueString() == "" {
			diags.AddAttributeError(path.Root(name), "Empty selection", levelReferenceEmptyDetail(path.Root(name)))
		}
	}
	return diags
}

// keepIDSpelling returns prior when it and api name the same UUID in different spellings, else api.
// Stackweaver accepts any spelling of a UUID and answers in lowercase, so an uppercase id in the
// configuration would otherwise fail the apply as an inconsistent result, or plan a change (a
// replacement, for a ForceNew target) on every refresh (R-16 F-02). A different UUID or a cleared
// value is taken from the API, so a real change still shows.
func keepIDSpelling(prior, api types.String) types.String {
	if prior.IsNull() || prior.IsUnknown() || api.IsNull() || api.IsUnknown() {
		return api
	}
	p, perr := uuid.Parse(prior.ValueString())
	a, aerr := uuid.Parse(api.ValueString())
	if perr != nil || aerr != nil || p != a {
		return api
	}
	return prior
}
