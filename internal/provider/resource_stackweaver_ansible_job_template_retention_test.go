// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestRetentionForUpdate pins R-16 F-04: an update sends the configured retention; removing it from
// the configuration sends -1, the API's clear value, so the template inherits again; nothing is sent
// when it was and stays unset. A configured negative value is refused.
func TestRetentionForUpdate(t *testing.T) {
	if got := retentionForUpdate(types.Int64Value(7), types.Int64Null()); got == nil || *got != 7 {
		t.Errorf("configured 7: %v", got)
	}
	if got := retentionForUpdate(types.Int64Null(), types.Int64Value(30)); got == nil || *got != -1 {
		t.Errorf("removed: %v, want -1", got)
	}
	if got := retentionForUpdate(types.Int64Null(), types.Int64Null()); got != nil {
		t.Errorf("never set: %d, want nil", *got)
	}
	if msg := retentionError(types.Int64Value(-1)); !strings.Contains(msg, "set retention_days = 0") || !strings.Contains(msg, "can delete old jobs") {
		t.Errorf("retention_days = -1: %q, want a refusal", msg)
	}
	for _, ok := range []types.Int64{types.Int64Value(0), types.Int64Value(90), types.Int64Null(), types.Int64Unknown()} {
		if msg := retentionError(ok); msg != "" {
			t.Errorf("%v: %q, want no error", ok, msg)
		}
	}
}
