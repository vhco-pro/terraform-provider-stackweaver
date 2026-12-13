// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import "testing"

// TestRunnerFixtureMissingFails pins R-17 F-04: in an enabled acceptance run (TF_ACC set), a runner
// test whose fixture is missing fails, so a run cannot pass without exercising a criterion; other
// acceptance tests, and any test without TF_ACC, still skip.
func TestRunnerFixtureMissingFails(t *testing.T) {
	for _, c := range []struct {
		acc, runner bool
		want        fixtureAction
	}{
		{true, true, fixtureFail},
		{true, false, fixtureSkip},
		{false, true, fixtureSkip},
		{false, false, fixtureSkip},
	} {
		if got := missingFixtureAction(c.acc, c.runner); got != c.want {
			t.Errorf("TF_ACC set %v, runner test %v: %v, want %v", c.acc, c.runner, got, c.want)
		}
	}
}
