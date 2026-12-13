// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// trimmedValue refuses, at plan, a value the API would trim: an empty value or one with leading or
// trailing whitespace would read back different from the configuration, and a whitespace-only
// value the API stores as unset, which for a run image's digest clears its pin.
func trimmedValue() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`(?s)^\S(.*\S)?$`),
		"must not be empty or start or end with whitespace, because Stackweaver trims it")
}
