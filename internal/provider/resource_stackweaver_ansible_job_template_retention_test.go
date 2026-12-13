// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestRetentionRequestValues pins R-18 F-01 and R-19 F-01: retention_days is Optional and Computed.
// Left out of the configuration, an update sends nothing, whatever the plan carries; -1 is the
// explicit way to inherit: an update sends -1, the API's clear value, and a create omits it, so no
// override is stored; 0 and positive values are sent as they are.
func TestRetentionRequestValues(t *testing.T) {
	if got := retentionForCreate(types.Int64Value(-1)); got != nil {
		t.Errorf("create with -1: sends %d, want nothing (no override stored)", *got)
	}
	if got := retentionForCreate(types.Int64Value(0)); got == nil || *got != 0 {
		t.Errorf("create with 0: %v, want 0", got)
	}
	if got := retentionForCreate(types.Int64Unknown()); got != nil {
		t.Errorf("create with retention omitted: sends %d, want nothing", *got)
	}
	if got := retentionForUpdate(types.Int64Value(-1), types.Int64Value(-1)); got == nil || *got != -1 {
		t.Errorf("update with -1: %v, want -1, the API's clear value", got)
	}
	if got := retentionForUpdate(types.Int64Value(0), types.Int64Value(0)); got == nil || *got != 0 {
		t.Errorf("update with 0 configured: %v, want 0", got)
	}
	if got := retentionForUpdate(types.Int64Null(), types.Int64Value(30)); got != nil {
		t.Errorf("update with retention left out of the configuration and 30 planned: sends %d, want nothing (R-19 F-01)", *got)
	}
	if got := retentionForUpdate(types.Int64Null(), types.Int64Unknown()); got != nil {
		t.Errorf("update with retention left out: sends %d, want nothing", *got)
	}
}

// TestRetentionStateValue pins how state reads the API: -1 configured stays -1 while the API holds no
// override; any value the API holds is read as it is.
func TestRetentionStateValue(t *testing.T) {
	if got := retentionState(types.Int64Value(-1), types.Int64Null()); got.ValueInt64() != -1 {
		t.Errorf("-1 with no override: %v, want -1", got)
	}
	if got := retentionState(types.Int64Value(-1), types.Int64Value(30)); got.ValueInt64() != 30 {
		t.Errorf("-1 with an override set elsewhere: %v, want the API's 30 (drift)", got)
	}
	if got := retentionState(types.Int64Null(), types.Int64Value(0)); got.ValueInt64() != 0 {
		t.Errorf("omitted with a server 0: %v, want 0", got)
	}
}

// TestRetentionRefusal pins the plan-time rule: 0 and more, or -1, pass; another negative value is
// refused with what the API does with it.
func TestRetentionRefusal(t *testing.T) {
	for _, ok := range []types.Int64{types.Int64Value(-1), types.Int64Value(0), types.Int64Value(90), types.Int64Null(), types.Int64Unknown()} {
		if msg := retentionError(ok); msg != "" {
			t.Errorf("%v: %q, want no error", ok, msg)
		}
	}
	msg := retentionError(types.Int64Value(-5))
	for _, want := range []string{"-1 to inherit", "0 keeps jobs forever", "clearing the override"} {
		if !strings.Contains(msg, want) {
			t.Errorf("-5: %q does not say %q", msg, want)
		}
	}
}
