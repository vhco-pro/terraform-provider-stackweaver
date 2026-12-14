// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// nameLength checks a name's length in Unicode code points, as the API's validator counts it
// (go-playground/validator's min and max on a string use utf8.RuneCountInString), so a name of
// multibyte characters is held to the same limit (R-23 F-02). max 0 means no upper limit.
type nameLength struct {
	max     int
	message string
	title   string // the diagnostic's summary; "" means "Invalid name"
}

// scheduleNameLength is the schedule create binding's min=1,max=255 (CreateScheduleRequest).
var scheduleNameLength = nameLength{max: 255, message: "name must be 1 to 255 characters (Unicode code points): Stackweaver refuses another length when it creates a schedule, so a replacement with it would fail after the old schedule was removed."}

// groupNameLength is the group create binding's required (CreateGroupRequest), which refuses "", and
// the name column's varchar(255) (AnsibleInventoryGroup in core/models/ansible_inventory.go), which
// PostgreSQL counts in characters (R-23 F-01, R-24 F-01).
var groupNameLength = nameLength{max: 255, message: "name must not be empty and must be 1 to 255 characters (Unicode code points): Stackweaver requires a group name and stores at most 255 characters, so a replacement with another length would fail after the old group was removed."}

// timezoneNotEmpty refuses an explicit timezone = "": Stackweaver's create requires a timezone, while
// its update stores "" (time.LoadLocation reads it as UTC), so a later replacement with "" would fail
// after the old schedule was removed. Leaving timezone out keeps the UTC default (R-24 F-03).
var timezoneNotEmpty = nameLength{title: "Invalid timezone", message: "timezone must not be empty: leave timezone out for UTC, or set an IANA timezone such as Europe/Brussels. Stackweaver refuses an empty timezone when it creates a schedule."}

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
		title := n.title
		if title == "" {
			title = "Invalid name"
		}
		resp.Diagnostics.AddAttributeError(req.Path, title, msg)
	}
}

// uuidSyntax refuses a known id that uuid.Parse, which the API uses, does not accept, with the API's
// sentence, so a replacement onto a mistyped id fails at plan and keeps the object (R-25 F-02). ""
// is left to the attribute's own rule.
type uuidSyntax struct {
	sentence, argument string
}

// groupInventoryIDSyntax and groupParentIDSyntax carry the group create handler's refusals
// (backend/internal/api/v2/handlers/ansible/groups.go:140-165 at 70610744d).
var (
	groupInventoryIDSyntax = uuidSyntax{"Invalid inventory ID", "inventory_id"}
	groupParentIDSyntax    = uuidSyntax{"Invalid parent group ID", "parent_id"}
)

func (u uuidSyntax) errorFor(v types.String) string {
	if v.IsNull() || v.IsUnknown() || (u.argument == "parent_id" && v.ValueString() == "") {
		return ""
	}
	if _, err := uuid.Parse(v.ValueString()); err != nil {
		return u.sentence + ": " + u.argument + " must be a UUID, the id Stackweaver gave the " + map[string]string{"inventory_id": "inventory", "parent_id": "parent group"}[u.argument] + "."
	}
	return ""
}

func (u uuidSyntax) Description(context.Context) string { return "a UUID" }

func (u uuidSyntax) MarkdownDescription(ctx context.Context) string { return u.Description(ctx) }

func (u uuidSyntax) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if msg := u.errorFor(req.ConfigValue); msg != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid id", msg)
	}
}
