// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// An apply fails when the API did not store the repository it was sent, and only then.
func TestInventoryRepositoryIgnored(t *testing.T) {
	for name, tc := range map[string]struct {
		planned  types.String
		answered string
		want     bool
	}{
		"stored":      {types.StringValue("acme/inventory"), "acme/inventory", false},
		"not stored":  {types.StringValue("acme/inventory"), "", true},
		"left out":    {types.StringNull(), "", false},
		"set to none": {types.StringValue(""), "", false},
	} {
		plan := modelStackweaverAnsibleInventory{VCSRepository: tc.planned}
		if got := inventoryRepositoryIgnored(plan, &stackweaver.AnsibleInventory{VCSRepository: tc.answered}).HasError(); got != tc.want {
			t.Errorf("%s: error = %v, want %v", name, got, tc.want)
		}
	}
}
