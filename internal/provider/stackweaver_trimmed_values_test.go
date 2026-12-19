// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestTrimmedValuesRefusedAtPlan pins R-8 F-01: every attribute the API trims refuses a value with
// leading or trailing whitespace at plan, so the read-back always equals the configuration and a
// whitespace-only digest can never reach the API and clear a pin.
func TestTrimmedValuesRefusedAtPlan(t *testing.T) {
	ctx := context.Background()
	cases := map[resource.Resource][]string{
		NewIdentityBindingResource(): {"name", "service_account"},
		NewPullSecretResource():      {"name", "secret_name", "registry"},
		NewRunImageResource():        {"name", "image", "digest"},
		NewGitCredentialResource():   {"organization", "name", "username"},
	}
	for r, attrs := range cases {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		for _, name := range attrs {
			a, ok := resp.Schema.Attributes[name].(schema.StringAttribute)
			if !ok {
				t.Fatalf("%T has no string attribute %s", r, name)
			}
			check := func(v string) bool {
				for _, val := range a.Validators {
					var out validator.StringResponse
					val.ValidateString(ctx, validator.StringRequest{Path: path.Root(name), ConfigValue: types.StringValue(v)}, &out)
					if out.Diagnostics.HasError() {
						return false
					}
				}
				return true
			}
			for _, bad := range []string{"", " ", " x", "x ", "\tx", "x\n", "\u00a0", "x\u00a0", "\u2003x", "\u3000"} {
				if check(bad) {
					t.Errorf("%T %s accepts %q", r, name, bad)
				}
			}
			for _, good := range []string{"x", "a b", "sha256:0123", "a\u00a0b"} {
				if !check(good) {
					t.Errorf("%T %s refuses %q", r, name, good)
				}
			}
		}
	}
}

// TestCanonicalIDsRefusedAtPlan pins R-10 F-04: the API parses these ids as UUIDs and returns them in
// canonical lowercase form, so another spelling of a valid UUID would read back different from the
// configuration (and replace a binding or pull Secret on every plan); it fails at plan instead.
func TestCanonicalIDsRefusedAtPlan(t *testing.T) {
	ctx := context.Background()
	cases := map[resource.Resource][]string{
		NewIdentityBindingResource(): {"agent_pool_id"},
		NewPullSecretResource():      {"agent_pool_id", "registry_credential_id"},
		NewRunImageResource():        {"registry_credential_id"},
		NewGitCredentialResource():   {"vcs_connection_id"},
	}
	const canonical = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
	for r, attrs := range cases {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		for _, name := range attrs {
			a, ok := resp.Schema.Attributes[name].(schema.StringAttribute)
			if !ok {
				t.Fatalf("%T has no string attribute %s", r, name)
			}
			check := func(v string) bool {
				for _, val := range a.Validators {
					var out validator.StringResponse
					val.ValidateString(ctx, validator.StringRequest{Path: path.Root(name), ConfigValue: types.StringValue(v)}, &out)
					if out.Diagnostics.HasError() {
						return false
					}
				}
				return true
			}
			for _, bad := range []string{"0B5C7A2E-3F4D-4E1A-9C8B-7D6E5F4A3B2C", "{" + canonical + "}", "urn:uuid:" + canonical, "0b5c7a2e3f4d4e1a9c8b7d6e5f4a3b2c", "not-a-uuid", ""} {
				if check(bad) {
					t.Errorf("%T %s accepts %q", r, name, bad)
				}
			}
			if !check(canonical) {
				t.Errorf("%T %s refuses the canonical %q", r, name, canonical)
			}
		}
	}
}
