// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// runStep is what one read of the run answers.
type runStep struct {
	status        tfe.RunStatus
	hasChanges    bool
	isConfirmable bool
}

// fakeRunAPI answers the requests tfe_workspace_run makes. The run advances one step per read and
// stays on the last one. As the real API does, it refuses to confirm a run that is not confirmable.
// confirmRace makes the server start the apply just before the confirm arrives, which refuses it.
type fakeRunAPI struct {
	mu              sync.Mutex
	steps           []runStep
	afterConfirm    []runStep
	created         map[string]any
	allowEmptyApply bool
	confirmRace     bool
	step            int
	confirms        int
	refusedConfirms int
}

func (f *fakeRunAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	w.Header().Set("Content-Type", tfe.ContentTypeJSONAPI)
	switch path := strings.TrimPrefix(r.URL.Path, "/api/v2"); {
	case path == "/ping":
		w.WriteHeader(http.StatusNoContent)
	case path == "/workspaces/ws-1":
		fmt.Fprint(w, `{"data":{"id":"ws-1","type":"workspaces","attributes":{"name":"app"},"relationships":{"organization":{"data":{"id":"org","type":"organizations"}}}}}`)
	case r.Method == http.MethodPost && path == "/runs":
		var body struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.created = body.Data.Attributes
		f.allowEmptyApply, _ = f.created["allow-empty-apply"].(bool)
		w.WriteHeader(http.StatusCreated)
		f.writeRun(w, runStep{status: tfe.RunPending})
	case path == "/runs/run-1/task-stages":
		fmt.Fprint(w, `{"data":[],"meta":{"pagination":{"current-page":1,"total-pages":1}}}`)
	case r.Method == http.MethodPost && path == "/runs/run-1/actions/apply":
		if f.confirmRace {
			f.step++
		}
		if f.step == 0 || !f.steps[f.step-1].isConfirmable {
			f.refusedConfirms++
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"errors":[{"status":"409","title":"transition not allowed"}]}`)
			return
		}
		f.confirms++
		f.steps, f.step = f.afterConfirm, 0
		w.WriteHeader(http.StatusAccepted)
	case path == "/runs/run-1":
		if f.step < len(f.steps) {
			f.step++
		}
		f.writeRun(w, f.steps[f.step-1])
	default:
		// Queue positions, which the provider only logs.
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"errors":[{"status":"404","title":"not found"}]}`)
	}
}

func (f *fakeRunAPI) writeRun(w http.ResponseWriter, s runStep) {
	fmt.Fprintf(w, `{"data":{"id":"run-1","type":"runs","attributes":{"status":%q,"has-changes":%t,"allow-empty-apply":%t,"actions":{"is-confirmable":%t}},"relationships":{"workspace":{"data":{"id":"ws-1","type":"workspaces"}}}}}`,
		s.status, s.hasChanges, f.allowEmptyApply, s.isConfirmable)
}

func createFakeWorkspaceRun(t *testing.T, api *fakeRunAPI, apply map[string]any) (*schema.ResourceData, error) {
	t.Helper()

	oldMin, oldMax := backoffMin, backoffMax
	backoffMin, backoffMax = 1, 1
	t.Cleanup(func() { backoffMin, backoffMax = oldMin, oldMax })

	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	client, err := tfe.NewClient(&tfe.Config{Address: server.URL, Token: "not-a-token"})
	if err != nil {
		t.Fatalf("creating tfe client: %v", err)
	}

	d := schema.TestResourceDataRaw(t, resourceTFEWorkspaceRun().Schema, map[string]any{
		"workspace_id": "ws-1",
		"apply":        []any{apply},
	})
	return d, resourceTFEWorkspaceRunCreate(d, ConfiguredClient{Client: client})
}

func TestWorkspaceRunAllowEmptyApplyRequest(t *testing.T) {
	tests := map[string]struct {
		apply map[string]any
		want  any // nil means the attribute is absent from the request
	}{
		"unset": {map[string]any{"manual_confirm": false, "wait_for_run": false}, nil},
		"false": {map[string]any{"manual_confirm": false, "wait_for_run": false, "allow_empty_apply": false}, nil},
		"true":  {map[string]any{"manual_confirm": false, "wait_for_run": false, "allow_empty_apply": true}, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			api := &fakeRunAPI{}
			d, err := createFakeWorkspaceRun(t, api, tc.apply)
			if err != nil {
				t.Fatalf("creating the run: %v", err)
			}
			if d.Id() != "run-1" {
				t.Errorf("id = %q, want run-1", d.Id())
			}
			if got := api.created["allow-empty-apply"]; got != tc.want {
				t.Errorf("allow-empty-apply sent as %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWorkspaceRunAllowEmptyApplyWait(t *testing.T) {
	planning := runStep{status: tfe.RunPlanning}
	applied := runStep{status: tfe.RunApplied}

	tests := map[string]struct {
		allowEmptyApply bool
		manualConfirm   bool
		steps           []runStep
		afterConfirm    []runStep
		confirmRace     bool
		wantConfirms    int
		wantRefused     int
		wantErr         string
	}{
		"empty plan seen planned, then applied by the server": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunPlanned}, {status: tfe.RunApplyQueued}, {status: tfe.RunApplying}, applied},
		},
		"empty apply the server holds back is confirmed": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunPlanned}, {status: tfe.RunPlanned, isConfirmable: true}},
			afterConfirm:    []runStep{{status: tfe.RunApplying}, applied},
			wantConfirms:    1,
		},
		"empty apply the server starts before the confirm": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunPlanned}, {status: tfe.RunPlanned, isConfirmable: true}, {status: tfe.RunApplying}, applied},
			confirmRace:     true,
			wantRefused:     1,
		},
		"held back empty apply waits for the manual confirm": {
			allowEmptyApply: true,
			manualConfirm:   true,
			steps:           []runStep{planning, {status: tfe.RunPlanned, isConfirmable: true}, {status: tfe.RunPlanned, isConfirmable: true}, {status: tfe.RunConfirmed}, applied},
		},
		"empty apply the server ends without applying": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunPlanned}, {status: tfe.RunPlannedAndFinished}},
		},
		"empty apply waits for a pre-apply task stage": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunPreApplyRunning}, {status: tfe.RunPreApplyCompleted}, {status: tfe.RunApplying}, applied},
		},
		"empty plan first seen applying": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunApplying}, applied},
		},
		"empty plan first seen applied": {
			allowEmptyApply: true,
			steps:           []runStep{planning, applied},
		},
		"empty plan applies without the manual confirm": {
			allowEmptyApply: true,
			manualConfirm:   true,
			steps:           []runStep{planning, {status: tfe.RunPlanned}, {status: tfe.RunConfirmed}, applied},
		},
		"empty apply that errors before it applies is reported": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunPlanned}, {status: tfe.RunErrored}},
			wantErr:         "run errored",
		},
		"empty apply that errors is reported": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunApplying}, {status: tfe.RunErrored}},
			wantErr:         "run errored during apply",
		},
		"plan with changes is confirmed by the provider": {
			allowEmptyApply: true,
			steps:           []runStep{planning, {status: tfe.RunPlanned, hasChanges: true, isConfirmable: true}},
			afterConfirm:    []runStep{{status: tfe.RunApplying, hasChanges: true}, {status: tfe.RunApplied, hasChanges: true}},
			wantConfirms:    1,
		},
		"without the setting an empty plan finishes without an apply": {
			steps: []runStep{planning, {status: tfe.RunPlannedAndFinished}},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			api := &fakeRunAPI{steps: tc.steps, afterConfirm: tc.afterConfirm, confirmRace: tc.confirmRace}
			d, err := createFakeWorkspaceRun(t, api, map[string]any{
				"manual_confirm":    tc.manualConfirm,
				"retry":             false,
				"allow_empty_apply": tc.allowEmptyApply,
			})
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("creating the run: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			case tc.wantErr == "" && d.Id() != "run-1":
				t.Errorf("id = %q, want run-1", d.Id())
			}
			if api.confirms != tc.wantConfirms || api.refusedConfirms != tc.wantRefused {
				t.Errorf("confirms = %d (refused %d), want %d (refused %d)", api.confirms, api.refusedConfirms, tc.wantConfirms, tc.wantRefused)
			}
		})
	}
}

func TestWorkspaceRunAllowEmptyApplyIsApplyOnly(t *testing.T) {
	s := resourceTFEWorkspaceRun().Schema
	if _, ok := s["apply"].Elem.(*schema.Resource).Schema["allow_empty_apply"]; !ok {
		t.Error("the apply block has no allow_empty_apply")
	}
	if _, ok := s["destroy"].Elem.(*schema.Resource).Schema["allow_empty_apply"]; ok {
		t.Error("the destroy block has allow_empty_apply")
	}
}
