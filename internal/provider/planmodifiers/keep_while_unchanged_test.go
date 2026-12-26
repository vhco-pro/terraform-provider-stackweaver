// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package planmodifiers

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestKeepStateWhileUnchanged(t *testing.T) {
	s := schema.Schema{Attributes: map[string]schema.Attribute{
		"repository": schema.StringAttribute{Optional: true},
		"branch":     schema.StringAttribute{Optional: true, Computed: true},
	}}
	typ := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"repository": tftypes.String, "branch": tftypes.String}}
	object := func(repository, branch any) tftypes.Value {
		return tftypes.NewValue(typ, map[string]tftypes.Value{
			"repository": tftypes.NewValue(tftypes.String, repository),
			"branch":     tftypes.NewValue(tftypes.String, branch),
		})
	}
	stored := object("acme/plays", "develop")
	for name, tc := range map[string]struct {
		config            types.String
		state             tftypes.Value
		plannedRepository any
		want              types.String
	}{
		"a new object leaves it to the platform":      {types.StringNull(), tftypes.NewValue(typ, nil), "acme/plays", types.StringUnknown()},
		"the same repository keeps the stored branch": {types.StringNull(), stored, "acme/plays", types.StringValue("develop")},
		"another repository reads it again":           {types.StringNull(), stored, "acme/other", types.StringUnknown()},
		"a repository known at apply reads it again":  {types.StringNull(), stored, tftypes.UnknownValue, types.StringUnknown()},
		"a configured branch is kept":                 {types.StringValue("main"), stored, "acme/other", types.StringValue("main")},
	} {
		t.Run(name, func(t *testing.T) {
			plan := tc.config
			if plan.IsNull() {
				plan = types.StringUnknown()
			}
			state := tfsdk.State{Schema: s, Raw: tc.state}
			stateValue := types.StringNull()
			if !tc.state.IsNull() {
				stateValue = types.StringValue("develop")
			}
			resp := &planmodifier.StringResponse{PlanValue: plan}
			KeepStateWhileUnchanged("repository").PlanModifyString(t.Context(), planmodifier.StringRequest{
				ConfigValue: tc.config, PlanValue: plan, State: state, StateValue: stateValue,
				Plan: tfsdk.Plan{Schema: s, Raw: object(tc.plannedRepository, tftypes.UnknownValue)},
			}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if !resp.PlanValue.Equal(tc.want) {
				t.Errorf("planned %s, want %s", resp.PlanValue, tc.want)
			}
		})
	}
}
