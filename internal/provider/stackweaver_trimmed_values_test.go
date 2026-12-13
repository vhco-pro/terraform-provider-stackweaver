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
