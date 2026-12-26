// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// What a job's play published is read as the API answers it, with every digit of a large number.
func TestPlatformAnsibleJobArtifacts(t *testing.T) {
	for name, tc := range map[string]struct {
		members         string
		artifacts       types.String
		hidden, dropped types.Bool
	}{
		"published": {
			`,"artifacts":{"build": 12345678901234567890, "tags": ["a"]},"artifacts-hidden":false,"artifacts-dropped":false`,
			types.StringValue(`{"build":12345678901234567890,"tags":["a"]}`), types.BoolValue(false), types.BoolValue(false),
		},
		"nothing": {
			`,"artifacts":{},"artifacts-hidden":false,"artifacts-dropped":false`,
			types.StringValue(`{}`), types.BoolValue(false), types.BoolValue(false),
		},
		"hidden": {
			`,"artifacts":{},"artifacts-hidden":true,"artifacts-dropped":false`,
			types.StringValue(`{}`), types.BoolValue(true), types.BoolValue(false),
		},
		"dropped": {
			`,"artifacts":{},"artifacts-hidden":false,"artifacts-dropped":true`,
			types.StringValue(`{}`), types.BoolValue(false), types.BoolValue(true),
		},
		// "published nothing" would be a guess.
		"an API without the members": {``, types.StringNull(), types.BoolNull(), types.BoolNull()},
	} {
		t.Run(name, func(t *testing.T) {
			st := platformAnsibleJobTestReadWith(t, workItemTestPlacementNulls, tc.members, "")
			if v := platformStateValue[types.String](t, st, path.Root("artifacts")); !v.Equal(tc.artifacts) {
				t.Errorf("artifacts = %s, want %s", v, tc.artifacts)
			}
			if v := platformStateValue[types.Bool](t, st, path.Root("artifacts_hidden")); !v.Equal(tc.hidden) {
				t.Errorf("artifacts_hidden = %s, want %s", v, tc.hidden)
			}
			if v := platformStateValue[types.Bool](t, st, path.Root("artifacts_dropped")); !v.Equal(tc.dropped) {
				t.Errorf("artifacts_dropped = %s, want %s", v, tc.dropped)
			}
		})
	}
}
