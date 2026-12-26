// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// The refresh requirement of an inventory: require_refresh of stackweaver_ansible_inventory. It has a
// default, off, so removing the argument resets it, as for the resource's other arguments.

func inventoryRequireRefreshAttribute() schema.BoolAttribute {
	return schema.BoolAttribute{
		Description: "Whether a job on the inventory fails, instead of running on the hosts the inventory holds, when a refresh before it did not succeed: " +
			"the sync of a source with update_on_launch, a constructed inventory's rebuild, or a VCS inventory's own file sync. Defaults to false.",
		Optional: true,
		Computed: true,
		Default:  booldefault.StaticBool(false),
	}
}

// inventoryRequireRefreshState is the argument as the API reports it. One that predates it reads as off,
// which is how it behaves, so a configuration without the argument plans no change on it.
func inventoryRequireRefreshState(inv *stackweaver.AnsibleInventory) types.Bool {
	return types.BoolValue(inv.RequireRefresh != nil && *inv.RequireRefresh)
}

// inventoryRequireRefreshIgnored is an error when the plan turns the requirement on and the response does
// not report it: that Stackweaver has no such setting and dropped it, so its jobs would still run on
// hosts a failed refresh left behind.
func inventoryRequireRefreshIgnored(plan modelStackweaverAnsibleInventory, inv *stackweaver.AnsibleInventory) diag.Diagnostics {
	var diags diag.Diagnostics
	if plan.RequireRefresh.ValueBool() && inv.RequireRefresh == nil {
		diags.AddError("The refresh requirement is not available",
			"This Stackweaver does not support require_refresh on an inventory, and ignored it: a job still runs when a refresh before it fails. Upgrade Stackweaver, or remove the argument.")
	}
	return diags
}
