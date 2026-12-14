// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestLevelReferenceRefusesEmpty pins R-7 F-05: the API reads an explicit "" run image or identity
// binding as clearing the selection, and the read stores the unset selection as null, so a
// configured "" would fail the apply after the API accepted it. It fails at plan instead, telling
// the user to remove the argument to inherit.
func TestLevelReferenceRefusesEmpty(t *testing.T) {
	ctx := context.Background()
	cases := map[resource.Resource][]string{
		NewAnsibleJobTemplateResource():     {"run_image_id", "identity_binding_id"},
		NewAnsibleInventorySourceResource(): {"run_image_id", "identity_binding_id"},
		NewAnsibleInventoryResource():       {"identity_binding_id"},
	}
	for r, attrs := range cases {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		for _, name := range attrs {
			a, ok := resp.Schema.Attributes[name].(schema.StringAttribute)
			if !ok {
				t.Fatalf("%T has no string attribute %s", r, name)
			}
			check := func(v string) string {
				var msgs []string
				for _, val := range a.Validators {
					var out validator.StringResponse
					val.ValidateString(ctx, validator.StringRequest{Path: path.Root(name), ConfigValue: types.StringValue(v)}, &out)
					for _, d := range out.Diagnostics.Errors() {
						msgs = append(msgs, d.Detail())
					}
				}
				return strings.Join(msgs, "; ")
			}
			if msg := check(""); !strings.Contains(msg, "remove the argument") {
				t.Errorf("%T %s with \"\": %q, want a refusal telling the user to remove the argument", r, name, msg)
			}
			if msg := check("ri-1"); msg != "" {
				t.Errorf("%T %s refuses an id: %q", r, name, msg)
			}
		}
	}
}

// TestKeepIDSpelling pins R-16 F-02: state keeps the configured spelling of an id when the API
// returns the same UUID in another spelling, and takes the API's value otherwise.
func TestKeepIDSpelling(t *testing.T) {
	const upper, lower = "5C1E0A3E-7D42-4B8F-9A10-000000000001", "5c1e0a3e-7d42-4b8f-9a10-000000000001"
	other := types.StringValue("5c1e0a3e-7d42-4b8f-9a10-000000000002")
	for _, c := range []struct {
		name       string
		prior, api types.String
		want       types.String
	}{
		{"same UUID, configured uppercase", types.StringValue(upper), types.StringValue(lower), types.StringValue(upper)},
		{"different UUID", types.StringValue(upper), other, other},
		{"deleted target", types.StringValue(upper), types.StringNull(), types.StringNull()},
		{"nothing configured", types.StringNull(), types.StringValue(lower), types.StringValue(lower)},
		{"not a UUID", types.StringValue("ABC"), types.StringValue("abc"), types.StringValue("abc")},
	} {
		if got := keepIDSpelling(c.prior, c.api); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
