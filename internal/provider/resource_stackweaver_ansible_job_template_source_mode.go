// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// jobTemplateSourceModeIgnored reports a configured ask_source_mode_on_launch that the API answered
// without, because it predates the attribute, or that it answered with another value than it was sent. sent
// is nil when the request left it out. Without the error an update would store the planned value and every
// later plan would show the difference again.
func jobTemplateSourceModeIgnored(plan modelStackweaverAnsibleJobTemplate, sent *bool, template *stackweaver.AnsibleJobTemplate) diag.Diagnostics {
	var diags diag.Diagnostics
	at, answered := path.Root("ask_source_mode_on_launch"), template.AskSourceModeOnLaunch
	configured := !plan.AskSourceModeOnLaunch.IsNull() && !plan.AskSourceModeOnLaunch.IsUnknown()
	switch {
	case configured && answered == nil:
		diags.AddAttributeError(at, "The playbook source prompt is not available",
			"This Stackweaver does not support ask_source_mode_on_launch on a job template, and ignored it. Upgrade Stackweaver, or remove the argument.")
	case sent != nil && answered != nil && *sent != *answered:
		diags.AddAttributeError(at, "The playbook source prompt was not stored as sent",
			fmt.Sprintf("Stackweaver was sent %t and answered with %t. Another client may have changed the template at the same time. Plan again to see what it holds.", *sent, *answered))
	}
	return diags
}
