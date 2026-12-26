// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"math"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Update on launch of a VCS inventory: update_on_launch and update_cache_timeout of
// stackweaver_ansible_inventory. Both have a default, off and 0, so removing one resets it, as for the
// resource's other arguments.

func inventoryUpdateOnLaunchAttribute() schema.BoolAttribute {
	return schema.BoolAttribute{
		Description: "Whether a job launched on the inventory first waits for a sync of its file, unless a successful sync is recent enough for update_cache_timeout. " +
			"Only an inventory of type vcs can turn it on. Defaults to false.",
		Optional: true,
		Computed: true,
		Default:  booldefault.StaticBool(false),
	}
}

func inventoryUpdateCacheTimeoutAttribute() schema.Int64Attribute {
	return schema.Int64Attribute{
		Description: "How old, in seconds, a successful sync may be for a launch to reuse it when update_on_launch is on; 0 syncs before every job. " +
			"Only an inventory of type vcs accepts a value above 0. Defaults to 0.",
		Optional:   true,
		Computed:   true,
		Default:    int64default.StaticInt64(0),
		Validators: []validator.Int64{int64validator.Between(0, math.MaxInt32)},
	}
}

// inventoryUpdateOnLaunchRule is the API's exact sentence
// (backend/internal/api/v2/handlers/ansible/inventories.go), followed by what to do in Terraform.
const inventoryUpdateOnLaunchRule = "update-on-launch and update-cache-timeout apply only to VCS inventories. " +
	"Remove update_on_launch and update_cache_timeout, or set type = \"vcs\"."

// inventoryUpdateOnLaunchError returns inventoryUpdateOnLaunchRule when the configuration turns update on
// launch on, or sets a cache timeout above 0, on an inventory whose type is not vcs, and "" otherwise.
// An unknown value is not judged at plan time; the API refuses it then.
func inventoryUpdateOnLaunchError(typ types.String, enabled types.Bool, timeout types.Int64) string {
	if typ.IsUnknown() || typ.ValueString() == "vcs" {
		return ""
	}
	if enabled.ValueBool() || timeout.ValueInt64() > 0 {
		return inventoryUpdateOnLaunchRule
	}
	return ""
}

// checkInventoryUpdateOnLaunch applies inventoryUpdateOnLaunchError to a configuration for an inventory of
// type typ.
func checkInventoryUpdateOnLaunch(ctx context.Context, config tfsdk.Config, typ types.String) diag.Diagnostics {
	var diags diag.Diagnostics
	var enabled types.Bool
	var timeout types.Int64
	diags.Append(config.GetAttribute(ctx, path.Root("update_on_launch"), &enabled)...)
	diags.Append(config.GetAttribute(ctx, path.Root("update_cache_timeout"), &timeout)...)
	if diags.HasError() {
		return diags
	}
	if msg := inventoryUpdateOnLaunchError(typ, enabled, timeout); msg != "" {
		at := path.Root("update_on_launch")
		if !enabled.ValueBool() {
			at = path.Root("update_cache_timeout")
		}
		diags.AddAttributeError(at, "Update on launch needs a VCS inventory", msg)
	}
	return diags
}

// inventoryUpdateOnLaunchState is both arguments as the API reports them. One that predates them reads as
// off and 0, which is how it behaves, so a configuration without the arguments plans no change on it.
func inventoryUpdateOnLaunchState(inv *stackweaver.AnsibleInventory) (types.Bool, types.Int64) {
	enabled, timeout := types.BoolValue(false), types.Int64Value(0)
	if inv.UpdateOnLaunch != nil {
		enabled = types.BoolValue(*inv.UpdateOnLaunch)
	}
	if inv.UpdateCacheTimeout != nil {
		timeout = types.Int64Value(*inv.UpdateCacheTimeout)
	}
	return enabled, timeout
}

// inventoryUpdateOnLaunchIgnored is an error when the plan turns update on launch on, or sets a timeout,
// and the response reports neither: that Stackweaver has no such setting and dropped it, which must not
// pass for a success.
func inventoryUpdateOnLaunchIgnored(plan modelStackweaverAnsibleInventory, inv *stackweaver.AnsibleInventory) diag.Diagnostics {
	var diags diag.Diagnostics
	planned := plan.UpdateOnLaunch.ValueBool() || plan.UpdateCacheTimeout.ValueInt64() > 0
	if planned && inv.UpdateOnLaunch == nil && inv.UpdateCacheTimeout == nil {
		diags.AddError("Update on launch is not available",
			"This Stackweaver does not support update_on_launch and update_cache_timeout on an inventory, and ignored them. Upgrade Stackweaver, or remove both arguments.")
	}
	return diags
}
