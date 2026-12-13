// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// nameLength checks a name's length in Unicode code points, as the API's validator counts it
// (go-playground/validator's min and max on a string use utf8.RuneCountInString), so a name of
// multibyte characters is held to the same limit (R-23 F-02). max 0 means no upper limit.
type nameLength struct {
	max     int
	message string
}

// scheduleNameLength is the schedule create binding's min=1,max=255 (CreateScheduleRequest).
var scheduleNameLength = nameLength{max: 255, message: "name must be 1 to 255 characters (Unicode code points): Stackweaver refuses another length when it creates a schedule, so a replacement with it would fail after the old schedule was removed."}

// groupNameLength is the group create binding's required (CreateGroupRequest), which refuses "".
var groupNameLength = nameLength{message: "name must not be empty: Stackweaver requires a group name when it creates a group, so a replacement with an empty name would fail after the old group was removed."}

// errorFor returns the refusal for a known name outside the limits, or "" for a valid, null or
// unknown one, which is judged once known.
func (n nameLength) errorFor(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	count := utf8.RuneCountInString(v.ValueString())
	if count < 1 || (n.max > 0 && count > n.max) {
		return n.message
	}
	return ""
}

func (n nameLength) Description(context.Context) string {
	if n.max > 0 {
		return fmt.Sprintf("1 to %d Unicode code points", n.max)
	}
	return "at least 1 Unicode code point"
}

func (n nameLength) MarkdownDescription(ctx context.Context) string { return n.Description(ctx) }

func (n nameLength) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if msg := n.errorFor(req.ConfigValue); msg != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid name", msg)
	}
}
