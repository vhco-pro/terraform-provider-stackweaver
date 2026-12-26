// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// The cloud credential of a VCS inventory: credential_id of stackweaver_ansible_inventory.

func inventoryCredentialAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Description: "ID of the stored aws, azure, gcp or vmware credential the inventory's file sync hands to the inventory plugin. " +
			"Only an inventory of type vcs accepts it, and not together with identity_binding_id. Anyone who can push to the inventory's branch can use and read the credential.",
		Optional: true,
		Validators: []validator.String{
			stringvalidator.LengthAtLeast(1),
			stringvalidator.ConflictsWith(path.MatchRoot("identity_binding_id")),
		},
	}
}

// inventoryCredentialRule is the API's exact sentence (core/services/ansible/inventory_credential.go),
// followed by what to do in Terraform.
const inventoryCredentialRule = "Only an inventory of type vcs has a credential; a static inventory's cloud sources have their own. " +
	"Remove credential_id, or set type = \"vcs\"."

// checkInventoryCredential refuses credential_id in a configuration for an inventory of type typ, unless
// that is vcs. An unknown value is not judged at plan time; the API refuses it then.
func checkInventoryCredential(ctx context.Context, config tfsdk.Config, typ types.String) diag.Diagnostics {
	var credential types.String
	diags := config.GetAttribute(ctx, path.Root("credential_id"), &credential)
	if !diags.HasError() && !credential.IsNull() && !credential.IsUnknown() && !typ.IsUnknown() && typ.ValueString() != "vcs" {
		diags.AddAttributeError(path.Root("credential_id"), "A credential needs a VCS inventory", inventoryCredentialRule)
	}
	return diags
}

// inventoryCredentialIgnored is an error when the plan names a credential and the response has no
// credential relationship: that Stackweaver has no such setting and dropped it, which must not pass for
// a success.
func inventoryCredentialIgnored(plan modelStackweaverAnsibleInventory, inv *stackweaver.AnsibleInventory) diag.Diagnostics {
	var diags diag.Diagnostics
	if plan.CredentialID.ValueString() != "" && !inv.CredentialReported {
		diags.AddAttributeError(path.Root("credential_id"), "A credential is not available",
			"This Stackweaver does not support credential_id on an inventory, and ignored it. Upgrade Stackweaver, or remove the argument.")
	}
	return diags
}
