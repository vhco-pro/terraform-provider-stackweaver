// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// inventorySource is what a request sends of an inventory's source. A nil value was not sent.
type inventorySource struct {
	connection, repository, branch, path *string
}

// inventorySourceNotStored reports every value of sent that the answer does not hold, so that it does not
// reach the state as if it were stored. An API with older names for these members ignores the current ones
// and stores the rest of the request.
func inventorySourceNotStored(sent inventorySource, inv *stackweaver.AnsibleInventory) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, member := range []struct {
		attribute string
		sent      *string
		answered  string
	}{
		{"vcs_connection_id", sent.connection, inv.VCSConnectionID},
		{"vcs_repository", sent.repository, inv.VCSRepository},
		{"vcs_branch", sent.branch, inv.VCSBranch},
		{"inventory_path", sent.path, inv.InventoryPath},
	} {
		if member.sent == nil {
			continue
		}
		if inv.OlderNames || *member.sent != "" && member.answered == "" {
			diags.AddAttributeError(path.Root(member.attribute), "The source of the inventory was not stored",
				"This Stackweaver is older than the provider needs, and ignored the connection, repository, branch and path of the inventory. "+
					"Upgrade Stackweaver, or go back to the provider version you used with it.")
			return diags
		}
		// Stackweaver answers an empty branch with the default branch of the repository.
		if member.attribute == "vcs_branch" && *member.sent == "" {
			continue
		}
		if !keepIDSpelling(types.StringValue(*member.sent), types.StringValue(member.answered)).Equal(types.StringValue(*member.sent)) {
			diags.AddAttributeError(path.Root(member.attribute), "The source of the inventory was not stored as sent",
				fmt.Sprintf("Stackweaver was sent %q and answered with %q. Another client may have changed the inventory at the same time. Plan again to see what it holds.", *member.sent, member.answered))
		}
	}
	return diags
}

// inventoryDetachRefused reports an empty vcs_connection_id for a VCS inventory that has a connection. The
// API detaches the connection of an inventory of any other type only.
func inventoryDetachRefused(typ, planned, stored types.String) diag.Diagnostics {
	var diags diag.Diagnostics
	empty := !planned.IsNull() && !planned.IsUnknown() && planned.ValueString() == ""
	if typ.ValueString() == "vcs" && empty && stored.ValueString() != "" {
		diags.AddAttributeError(path.Root("vcs_connection_id"), "The connection cannot be removed",
			"Stackweaver cannot detach the connection of a VCS inventory. Remove vcs_connection_id from the configuration to keep the connection, or set it to the ID of another one.")
	}
	return diags
}
