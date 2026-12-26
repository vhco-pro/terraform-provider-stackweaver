// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// inventoryRepositoryIgnored reports a vcs_repository that the API answered without. An API with older
// names for an inventory's repository ignores the current ones and stores the rest of the request.
func inventoryRepositoryIgnored(plan modelStackweaverAnsibleInventory, inv *stackweaver.AnsibleInventory) diag.Diagnostics {
	var diags diag.Diagnostics
	if plan.VCSRepository.ValueString() != "" && inv.VCSRepository == "" {
		diags.AddAttributeError(path.Root("vcs_repository"), "The repository was not stored",
			"This Stackweaver is older than the provider needs, and ignored the repository, branch and path of the inventory. "+
				"Upgrade Stackweaver, or go back to the provider version you used with it.")
	}
	return diags
}
