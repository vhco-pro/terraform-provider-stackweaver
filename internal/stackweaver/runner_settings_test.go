// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"net/http"
	"testing"
)

// Stackweaver 5.193.0 adds agent-pool-name, a plain string, beside the settings of a job template;
// a setting itself may also gain members, such as the name of its pool.
func TestReadEffectiveSettingsSkipsPlainMembers(t *testing.T) {
	const body = `{"data":{"id":"jt-1","type":"effective-settings","attributes":{
		"agent-pool-id":{"value":"pool-1","level":"job_template","name":"build pool"},
		"run-timeout":{"value":7200,"level":"deployment"},
		"identity-binding-id":{"value":null,"level":null},
		"run-image-id":null,
		"agent-pool-name":"build pool"}}}`
	svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply { return platformTestReply{http.StatusOK, body} })
	got, err := NewRunnerSettingsService(svc.client).ReadEffectiveSettings(t.Context(), "/ansible/job-templates/jt-1")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"agent-pool-id":       {`"pool-1"`, "job_template"},
		"run-timeout":         {"7200", "deployment"},
		"identity-binding-id": {"null", ""},
	}
	if len(got) != len(want) {
		t.Errorf("settings = %v, want only %v", got, want)
	}
	for name, w := range want {
		if s := got[name]; string(s.Value) != w[0] || s.Level != w[1] {
			t.Errorf("%s = %s from %q, want %s from %q", name, s.Value, s.Level, w[0], w[1])
		}
	}

	// A malformed setting is still an error, not a missing one.
	svc, _ = newPlatformTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{http.StatusOK, `{"data":{"id":"jt-1","type":"effective-settings","attributes":{"run-timeout":{"value":1,"level":7}}}}`}
	})
	if _, err := NewRunnerSettingsService(svc.client).ReadEffectiveSettings(t.Context(), "/ansible/job-templates/jt-1"); err == nil {
		t.Error("a setting with a numeric level was accepted")
	}
}
