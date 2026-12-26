// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// workflowJobTestDoc is a run of three steps: an approval, a job that was given one value and refused
// one, and a step as an older API answers it.
const workflowJobTestDoc = `{"data":{"id":"run-1","type":"ansible-workflow-jobs","attributes":{"name":"release #1","status":"successful"},"relationships":{"workflow":{"data":{"id":"wf-1","type":"ansible-workflows"}}}},
"included":[
{"id":"s-1","type":"ansible-workflow-node-jobs","attributes":{"identifier":"approve","node-type":"approval","status":"successful","received-artifact-names":[],"withheld-artifact-names":[],"omitted-artifact-count":0},"relationships":{}},
{"id":"s-2","type":"ansible-workflow-node-jobs","attributes":{"identifier":"deploy","node-type":"job_template","status":"successful","received-artifact-names":["build_id"],"withheld-artifact-names":[{"name":"region","reason":"launch-rule"}],"omitted-artifact-count":12},"relationships":{"job":{"data":{"id":"job-2","type":"ansible-jobs"}}}},
{"id":"s-3","type":"ansible-workflow-node-jobs","attributes":{"identifier":"older","node-type":"job_template","status":"pending"},"relationships":{}},
{"id":"u-1","type":"users","attributes":{}}]}`

func TestAnsibleWorkflowJobDataSourceRead(t *testing.T) {
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) { return 200, workflowJobTestDoc })
	st, diags := platformDataSourceRead(t, NewAnsibleWorkflowJobDataSource(), c, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, "run-1"),
	})
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/ansible/workflow-jobs/run-1" {
		t.Fatalf("requests = %v", got)
	}
	steps := path.Root("node_jobs")
	for _, want := range []struct {
		at    path.Path
		value string
	}{
		{path.Root("id"), "run-1"},
		{path.Root("workflow_id"), "wf-1"},
		{path.Root("name"), "release #1"},
		{path.Root("status"), "successful"},
		{steps.AtListIndex(0).AtName("identifier"), "approve"},
		{steps.AtListIndex(1).AtName("id"), "s-2"},
		{steps.AtListIndex(1).AtName("node_type"), "job_template"},
		{steps.AtListIndex(1).AtName("status"), "successful"},
		{steps.AtListIndex(1).AtName("job_id"), "job-2"},
		{steps.AtListIndex(1).AtName("received_artifact_names").AtListIndex(0), "build_id"},
		{steps.AtListIndex(1).AtName("withheld_artifact_names").AtListIndex(0).AtName("name"), "region"},
		{steps.AtListIndex(1).AtName("withheld_artifact_names").AtListIndex(0).AtName("reason"), "launch-rule"},
	} {
		if v := platformStateValue[types.String](t, st, want.at); v.ValueString() != want.value {
			t.Errorf("%s = %s, want %q", want.at, v, want.value)
		}
	}
	if v := platformStateValue[types.List](t, st, steps); len(v.Elements()) != 3 {
		t.Errorf("node_jobs has %d steps, want 3", len(v.Elements()))
	}
	if v := platformStateValue[types.String](t, st, steps.AtListIndex(0).AtName("job_id")); !v.IsNull() {
		t.Errorf("the job of an approval = %s, want null", v)
	}
	for i, want := range []types.Int64{types.Int64Value(0), types.Int64Value(12), types.Int64Null()} {
		if v := platformStateValue[types.Int64](t, st, steps.AtListIndex(i).AtName("omitted_artifact_count")); !v.Equal(want) {
			t.Errorf("omitted_artifact_count of step %d = %s, want %s", i, v, want)
		}
	}
	for _, name := range []string{"received_artifact_names", "withheld_artifact_names"} {
		if v := platformStateValue[types.List](t, st, steps.AtListIndex(0).AtName(name)); v.IsNull() || len(v.Elements()) != 0 {
			t.Errorf("%s of a step that was handed nothing = %s, want an empty list", name, v)
		}
		if v := platformStateValue[types.List](t, st, steps.AtListIndex(2).AtName(name)); !v.IsNull() {
			t.Errorf("%s from an API without it = %s, want null", name, v)
		}
	}
}

func TestAnsibleWorkflowJobDataSourceMissingRun(t *testing.T) {
	c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 404, `{"errors":[{"status":"404","title":"Not Found","detail":"Workflow job not found"}]}`
	})
	_, diags := platformDataSourceRead(t, NewAnsibleWorkflowJobDataSource(), c, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, "run-1"),
	})
	if !diags.HasError() {
		t.Fatal("a missing run reads without an error")
	}
}
