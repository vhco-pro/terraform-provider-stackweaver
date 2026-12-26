// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// jobTemplateSourceModeIgnored reports a configured ask_source_mode_on_launch that the API answered
// without, because it predates the attribute. Without the error an update would store the planned value
// and every later plan would show the difference again.
func jobTemplateSourceModeIgnored(plan modelStackweaverAnsibleJobTemplate, template *stackweaver.AnsibleJobTemplate) diag.Diagnostics {
	var diags diag.Diagnostics
	configured := !plan.AskSourceModeOnLaunch.IsNull() && !plan.AskSourceModeOnLaunch.IsUnknown()
	if configured && template.AskSourceModeOnLaunch == nil {
		diags.AddAttributeError(path.Root("ask_source_mode_on_launch"), "The playbook source prompt is not available",
			"This Stackweaver does not support ask_source_mode_on_launch on a job template, and ignored it. Upgrade Stackweaver, or remove the argument.")
	}
	return diags
}
