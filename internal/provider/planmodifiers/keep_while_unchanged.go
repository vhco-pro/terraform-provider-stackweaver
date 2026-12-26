// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package planmodifiers

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ planmodifier.String = keepStateWhileUnchanged{}

// KeepStateWhileUnchanged plans the stored value of a computed argument the configuration leaves out
// for as long as the root string attribute named other keeps its value. When other changes, the
// argument stays unknown and the platform chooses it again. The attribute has no static default.
func KeepStateWhileUnchanged(other string) planmodifier.String {
	return keepStateWhileUnchanged{other: other}
}

type keepStateWhileUnchanged struct {
	other string
}

func (m keepStateWhileUnchanged) Description(_ context.Context) string {
	return fmt.Sprintf("When left out, keeps its stored value until %s changes.", m.other)
}

func (m keepStateWhileUnchanged) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m keepStateWhileUnchanged) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	// A configured value, an unknown one included, is the user's, and a new object has no stored value.
	if !req.ConfigValue.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var planned, stored types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(m.other), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(m.other), &stored)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if planned.Equal(stored) {
		resp.PlanValue = req.StateValue
		return
	}
	resp.PlanValue = types.StringUnknown()
}
