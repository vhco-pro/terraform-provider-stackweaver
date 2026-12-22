// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"reflect"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The update rule for native Ansible resources (#63, #83): an update sends only the attributes whose
// planned value differs from the prior state, a configured attribute equal to state included, so a value
// another writer stored after the plan is never overwritten. After the write, every attribute the plan
// knows keeps its planned value in state and the response supplies only the planned-unknown ones, so the
// apply matches the plan; the next refresh shows a concurrent change as drift.

// changedIntPtr returns a known planned value that differs from state, or nil (not sent).
func changedIntPtr(plan, state types.Int64) *int {
	if plan.IsUnknown() || plan.IsNull() || plan.Equal(state) {
		return nil
	}
	v := int(plan.ValueInt64())
	return &v
}

// changedInt64Ptr returns a known planned value that differs from state, or nil (not sent).
func changedInt64Ptr(plan, state types.Int64) *int64 {
	if plan.IsUnknown() || plan.IsNull() || plan.Equal(state) {
		return nil
	}
	v := plan.ValueInt64()
	return &v
}

// changedBoolPtr returns a known planned value that differs from state, or nil (not sent).
func changedBoolPtr(plan, state types.Bool) *bool {
	if plan.IsUnknown() || plan.IsNull() || plan.Equal(state) {
		return nil
	}
	v := plan.ValueBool()
	return &v
}

// idChanged reports whether a known planned id differs from state; two spellings of one UUID are the
// same id.
func idChanged(plan, state types.String) bool {
	if plan.IsUnknown() || plan.IsNull() != state.IsNull() {
		return !plan.IsUnknown()
	}
	return !strings.EqualFold(plan.ValueString(), state.ValueString())
}

// keepKnownPlanned writes into dst, a pointer to a resource model, every attribute value of plan, the
// same model type, that is known, leaving dst's value (the response's) for a planned-unknown one.
func keepKnownPlanned(dst, plan any) {
	d, p := reflect.ValueOf(dst).Elem(), reflect.ValueOf(plan)
	for i := range p.NumField() {
		v, ok := p.Field(i).Interface().(attr.Value)
		if !ok || v.IsUnknown() {
			continue
		}
		d.Field(i).Set(p.Field(i))
	}
}
