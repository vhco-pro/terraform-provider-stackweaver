// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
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
		"hidden, with a payload": {
			`,"artifacts":{"password":"s3cret"},"artifacts-hidden":true,"artifacts-dropped":false`,
			types.StringValue(`{}`), types.BoolValue(true), types.BoolValue(false),
		},
		"hidden, no payload": {
			`,"artifacts-hidden":true,"artifacts-dropped":false`,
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

// Published values are sensitive wherever the provider returns them. The names and the flags are not.
func TestArtifactsAreSensitive(t *testing.T) {
	p := &frameworkProvider{}
	check := func(what, name string, sensitive bool) {
		if want := name == "artifacts"; strings.HasPrefix(name, "artifacts") && sensitive != want {
			t.Errorf("%s.%s: sensitive = %t, want %t", what, name, sensitive, want)
		}
	}
	found := false
	for _, factory := range p.frameworkResources() {
		r := factory()
		var meta resource.MetadataResponse
		r.Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "stackweaver"}, &meta)
		var sr resource.SchemaResponse
		r.Schema(t.Context(), resource.SchemaRequest{}, &sr)
		for name, a := range sr.Schema.Attributes {
			check(meta.TypeName, name, a.IsSensitive())
			found = found || name == "artifacts"
		}
	}
	for _, factory := range p.frameworkDataSources() {
		d := factory()
		var meta datasource.MetadataResponse
		d.Metadata(t.Context(), datasource.MetadataRequest{ProviderTypeName: "stackweaver"}, &meta)
		var sr datasource.SchemaResponse
		d.Schema(t.Context(), datasource.SchemaRequest{}, &sr)
		for name, a := range sr.Schema.Attributes {
			check("data."+meta.TypeName, name, a.IsSensitive())
		}
	}
	if !found {
		t.Error("no resource has artifacts, so the test checks nothing")
	}
}
