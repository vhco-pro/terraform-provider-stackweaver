// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// An API without the attribute reads as null, and a configured value is an error there, false included,
// because null and false differ in every later plan.
func TestJobTemplateSourceModeOlderAPI(t *testing.T) {
	older := &stackweaver.AnsibleJobTemplate{ID: "jt1"}
	m, err := modelFromJobTemplate(older, "org", types.DynamicNull())
	if err != nil {
		t.Fatal(err)
	}
	if !m.AskSourceModeOnLaunch.IsNull() {
		t.Errorf("read from an API without the attribute = %s, want null", m.AskSourceModeOnLaunch)
	}
	stored := false
	current := &stackweaver.AnsibleJobTemplate{ID: "jt1", AskSourceModeOnLaunch: &stored}
	for name, tc := range map[string]struct {
		planned  types.Bool
		template *stackweaver.AnsibleJobTemplate
		want     bool
	}{
		"on, older API":       {types.BoolValue(true), older, true},
		"off, older API":      {types.BoolValue(false), older, true},
		"left out, older API": {types.BoolUnknown(), older, false},
		"null, older API":     {types.BoolNull(), older, false},
		"off, current API":    {types.BoolValue(false), current, false},
	} {
		plan := modelStackweaverAnsibleJobTemplate{AskSourceModeOnLaunch: tc.planned}
		if got := jobTemplateSourceModeIgnored(plan, tc.template).HasError(); got != tc.want {
			t.Errorf("%s: error = %v, want %v", name, got, tc.want)
		}
	}
}
