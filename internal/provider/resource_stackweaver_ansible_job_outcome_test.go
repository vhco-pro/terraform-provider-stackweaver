// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// jobOutcomeAPI launches j-1 and answers each read of it with the next of answers, the last one again
// when they run out. An answer is a status, or an HTTP code.
type jobOutcomeAPI struct {
	mu       sync.Mutex
	answers  []any
	slices   int
	launches int
	reads    int
	// launchCode answers the launch with this HTTP code instead of a job.
	launchCode int
	// gateway leaves the error document out, as an answer from a gateway does.
	gateway bool
	// dropLaunch closes the connection instead of answering the launch.
	dropLaunch bool
	// onRead is called during each read with its number.
	onRead func(n int)
}

func (a *jobOutcomeAPI) readCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reads
}

// next is the answer to a request with method, which it counts.
func (a *jobOutcomeAPI) next(method string) any {
	if method == http.MethodPost {
		a.launches++
		switch {
		case a.dropLaunch:
			panic(http.ErrAbortHandler)
		case a.launchCode != 0:
			return a.launchCode
		}
		return "pending"
	}
	a.reads++
	if a.onRead != nil {
		a.onRead(a.reads)
	}
	answer := a.answers[0]
	if len(a.answers) > 1 {
		a.answers = a.answers[1:]
	}
	return answer
}

func (a *jobOutcomeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	answer := a.next(r.Method)
	if code, ok := answer.(int); ok {
		w.WriteHeader(code)
		if a.gateway {
			_, _ = w.Write([]byte("<html>no route</html>"))
			return
		}
		_, _ = fmt.Fprintf(w, `{"errors":[{"status":"%d","title":"%s"}]}`, code, http.StatusText(code))
		return
	}
	_, _ = fmt.Fprintf(w, `{"data":{"id":"j-1","type":"ansible-jobs","attributes":{"status":%q,"error-message":"unreachable: web-1","slice-count":%d,"extra-vars":{},"placement":{}},"relationships":{"template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`, answer, a.slices)
}

// jobOutcomeResource is the job resource over api, polling fast.
func jobOutcomeResource(t *testing.T, api *jobOutcomeAPI) *resourceStackweaverAnsibleJob {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return &resourceStackweaverAnsibleJob{config: ConfiguredClient{Stackweaver: c}, pollInterval: time.Millisecond, pollErrorLimit: 200 * time.Millisecond}
}

func jobOutcomeValue(t *testing.T, values map[string]any) tftypes.Value {
	t.Helper()
	obj, ok := platformAnsibleJobTestSchema(t).Type().TerraformType(context.Background()).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	out := map[string]tftypes.Value{}
	for name, typ := range obj.AttributeTypes {
		out[name] = tftypes.NewValue(typ, values[name])
	}
	return tftypes.NewValue(obj, out)
}

func jobOutcomeCreate(t *testing.T, ctx context.Context, r *resourceStackweaverAnsibleJob, wait bool) (*resource.CreateResponse, modelStackweaverAnsibleJob) {
	t.Helper()
	s := platformAnsibleJobTestSchema(t)
	unknown := map[string]any{"job_template_id": "jt-1", "wait_for_completion": wait}
	for _, name := range []string{"id", "extra_vars", "check_mode", "status", "started_at", "finished_at", "exit_code", "hosts_ok", "hosts_changed", "hosts_failed", "hosts_unreachable", "source_commit", "callback_address", "timeout_seconds", "timeout_level", "timed_out", "timeout_phase", "launch_type", "workflow_job_id", "placement"} {
		unknown[name] = tftypes.UnknownValue
	}
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: s, Raw: jobOutcomeValue(t, unknown)}}, resp)
	var m modelStackweaverAnsibleJob
	if !resp.State.Raw.IsNull() {
		if diags := resp.State.Get(context.Background(), &m); diags.HasError() {
			t.Fatalf("state: %v", diags)
		}
	}
	return resp, m
}

// A job that did not succeed fails the apply, and state keeps the job.
func TestAnsibleJobCreateReportsOutcome(t *testing.T) {
	for _, status := range []string{"successful", "failed", "error", "canceled"} {
		t.Run(status, func(t *testing.T) {
			resp, m := jobOutcomeCreate(t, t.Context(), jobOutcomeResource(t, &jobOutcomeAPI{answers: []any{"running", status}}), true)
			if m.ID.ValueString() != "j-1" || m.Status.ValueString() != status {
				t.Errorf("state = %s %s, want j-1 %s", m.ID, m.Status, status)
			}
			if resp.Diagnostics.HasError() != (status != "successful") {
				t.Fatalf("diagnostics = %v", resp.Diagnostics)
			}
			if text := fmt.Sprint(resp.Diagnostics); status != "successful" && (!strings.Contains(text, "j-1") || !strings.Contains(text, status) || !strings.Contains(text, "unreachable: web-1")) {
				t.Errorf("error = %s, want the job, its status and Stackweaver's message", text)
			}
		})
	}
}

// Without the wait, the job's outcome is not known and not reported.
func TestAnsibleJobCreateWithoutWait(t *testing.T) {
	resp, m := jobOutcomeCreate(t, t.Context(), jobOutcomeResource(t, &jobOutcomeAPI{answers: []any{"failed"}}), false)
	if resp.Diagnostics.HasError() || m.Status.ValueString() != "pending" {
		t.Fatalf("create = %v, status %s; want no error and pending", resp.Diagnostics, m.Status)
	}
}

// Reads that fail for a while do not end the wait: the error would taint the resource, and the next
// apply would launch a second job beside the running one.
func TestAnsibleJobWaitSurvivesReadErrors(t *testing.T) {
	api := &jobOutcomeAPI{answers: []any{"running", 500, 404, 500, "running", "successful"}}
	resp, m := jobOutcomeCreate(t, t.Context(), jobOutcomeResource(t, api), true)
	if resp.Diagnostics.HasError() || m.Status.ValueString() != "successful" || api.launches != 1 {
		t.Fatalf("create = %v, status %s, %d launches; want one successful job", resp.Diagnostics, m.Status, api.launches)
	}
}

// A wait that ends without an outcome keeps the job in state and says how to keep it.
func TestAnsibleJobWaitKeepsJob(t *testing.T) {
	for name, tc := range map[string]struct {
		answers []any
		// interruptAt cancels the apply during this read; 0 never does.
		interruptAt int
		minReads    int
	}{
		"reads keep failing": {[]any{"running", 500}, 0, 5},
		"interrupted":        {[]any{"running"}, 3, 3},
	} {
		t.Run(name, func(t *testing.T) {
			// The deadline only keeps a wait that never ends from hanging the test.
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			api := &jobOutcomeAPI{answers: tc.answers}
			api.onRead = func(n int) {
				if n == tc.interruptAt {
					cancel()
				}
			}
			resp, m := jobOutcomeCreate(t, ctx, jobOutcomeResource(t, api), true)
			if reads := api.readCount(); reads < tc.minReads {
				t.Errorf("the wait ended after %d reads, want at least %d", reads, tc.minReads)
			}
			if m.ID.ValueString() != "j-1" || m.Status.ValueString() != "running" || !resp.State.Raw.IsFullyKnown() {
				t.Fatalf("state = %s, want job j-1 with its last known status and no unknown value", resp.State.Raw)
			}
			if text := fmt.Sprint(resp.Diagnostics); !resp.Diagnostics.HasError() || !strings.Contains(text, "terraform untaint") {
				t.Errorf("diagnostics = %s, want an error naming terraform untaint", text)
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Error("the test's deadline ended the wait, not the wait's own limit or the interruption")
			}
		})
	}
}

// The failure window starts at the first failed read, not at the last good one.
func TestAnsibleJobWaitCountsFromFirstFailure(t *testing.T) {
	r := jobOutcomeResource(t, &jobOutcomeAPI{answers: []any{"running", 500, "successful"}})
	r.pollInterval, r.pollErrorLimit = 30*time.Millisecond, 10*time.Millisecond
	if resp, m := jobOutcomeCreate(t, t.Context(), r, true); resp.Diagnostics.HasError() || m.Status.ValueString() != "successful" {
		t.Fatalf("create = %v, status %s; want one failed read survived", resp.Diagnostics, m.Status)
	}
}

// A launch whose answer was lost may still have started the job, and the error says so. A refused one
// did not.
func TestAnsibleJobLaunchError(t *testing.T) {
	for name, tc := range map[string]struct {
		api    *jobOutcomeAPI
		mayRun bool
	}{
		"server error": {&jobOutcomeAPI{launchCode: 500}, true},
		"no answer":    {&jobOutcomeAPI{dropLaunch: true}, true},
		"refused":      {&jobOutcomeAPI{launchCode: 422}, false},
		"no template":  {&jobOutcomeAPI{launchCode: 404}, false},
		"gateway 404":  {&jobOutcomeAPI{launchCode: 404, gateway: true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			resp, m := jobOutcomeCreate(t, t.Context(), jobOutcomeResource(t, tc.api), true)
			if !resp.Diagnostics.HasError() || !m.ID.IsNull() {
				t.Fatalf("create = %v, state %+v; want an error and no job", resp.Diagnostics, m)
			}
			if got := strings.Contains(fmt.Sprint(resp.Diagnostics), "may have been launched"); got != tc.mayRun {
				t.Errorf("diagnostics = %v, want the possible launch named %t", resp.Diagnostics, tc.mayRun)
			}
		})
	}
}

// A refresh of a job launched without the wait records how it ended and does not fail.
func TestAnsibleJobRefreshWithoutWait(t *testing.T) {
	r := jobOutcomeResource(t, &jobOutcomeAPI{answers: []any{"failed"}})
	created, _ := jobOutcomeCreate(t, t.Context(), r, false)
	resp := &resource.ReadResponse{State: created.State}
	r.Read(t.Context(), resource.ReadRequest{State: created.State}, resp)
	var m modelStackweaverAnsibleJob
	resp.Diagnostics.Append(resp.State.Get(t.Context(), &m)...)
	if resp.Diagnostics.HasError() || m.Status.ValueString() != "failed" {
		t.Fatalf("read = %v, status %s; want failed recorded without an error", resp.Diagnostics, m.Status)
	}
}

// A sliced template launches several jobs and answers with the first.
func TestAnsibleJobWarnsAboutSlices(t *testing.T) {
	for slices, want := range map[int]int{0: 0, 1: 0, 3: 1} {
		resp, _ := jobOutcomeCreate(t, t.Context(), jobOutcomeResource(t, &jobOutcomeAPI{answers: []any{"successful"}, slices: slices}), true)
		if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != want {
			t.Errorf("%d slices: %v, want %d warnings", slices, resp.Diagnostics, want)
		}
	}
}

// A job Stackweaver no longer holds, removed by retention or with its template, stays in state: a
// removed resource would be launched again by the next apply. An import of an unknown job is an error.
func TestAnsibleJobReadMissingJob(t *testing.T) {
	s := platformAnsibleJobTestSchema(t)
	for name, tc := range map[string]struct {
		prior   map[string]any
		wantErr bool
	}{
		"recorded job": {map[string]any{"id": "j-1", "job_template_id": "jt-1", "status": "successful", "wait_for_completion": true}, false},
		"import":       {map[string]any{"id": "j-1"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			state := tfsdk.State{Schema: s, Raw: jobOutcomeValue(t, tc.prior)}
			resp := &resource.ReadResponse{State: state}
			jobOutcomeResource(t, &jobOutcomeAPI{answers: []any{404}}).Read(t.Context(), resource.ReadRequest{State: state}, resp)
			if resp.Diagnostics.HasError() != tc.wantErr || resp.State.Raw.IsNull() || !resp.State.Raw.Equal(state.Raw) {
				t.Fatalf("read = %v, state kept %t; want an error %t and the state unchanged", resp.Diagnostics, resp.State.Raw.Equal(state.Raw), tc.wantErr)
			}
		})
	}
}
