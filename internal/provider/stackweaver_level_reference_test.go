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
