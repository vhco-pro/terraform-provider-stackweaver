// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const prepWorkspaceID = "ws-8f3c2a1b9d4e5f60"

func newPreparationTestService(t *testing.T, handler func(r *http.Request, body string) (int, string)) (*WorkspacePreparationService, *[]string) {
	t.Helper()
	var reqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		reqs = append(reqs, r.Method+" "+r.URL.Path+" "+string(raw))
		status, resp := handler(r, string(raw))
		w.Header().Set("Content-Type", "application/vnd.api+json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return NewWorkspacePreparationService(c), &reqs
}

func preparationDocument(attrs string) string {
	return `{"data":{"id":"` + prepWorkspaceID + `","type":"workspace-preparation","attributes":` + attrs + `}}`
}

func TestWorkspacePreparationRead(t *testing.T) {
	svc, reqs := newPreparationTestService(t, func(*http.Request, string) (int, string) {
		return http.StatusOK, preparationDocument(`{"tool":"cdk-terrain","directory":"infra","command":"","run-image-id":"","resolved-command":"npx cdktn synth","resolved-image":"node:22","language":"typescript"}`)
	})
	got, err := svc.Read(context.Background(), prepWorkspaceID)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := WorkspacePreparation{
		ID: prepWorkspaceID, Tool: "cdk-terrain", Directory: "infra",
		ResolvedCommand: "npx cdktn synth", ResolvedImage: "node:22", Language: "typescript",
	}
	if *got != want {
		t.Fatalf("got %+v, want %+v", *got, want)
	}
	if len(*reqs) != 1 || !strings.HasPrefix((*reqs)[0], "GET /api/v2/workspaces/"+prepWorkspaceID+"/preparation ") {
		t.Fatalf("requests = %v", *reqs)
	}
}

func TestWorkspacePreparationReadNotFound(t *testing.T) {
	svc, _ := newPreparationTestService(t, func(*http.Request, string) (int, string) {
		return http.StatusNotFound, `{"errors":[{"status":"404","title":"Not Found","detail":"Workspace not found"}]}`
	})
	if _, err := svc.Read(context.Background(), prepWorkspaceID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// Update sends every argument, and a missing run image is a null, which the API reads as a clear.
func TestWorkspacePreparationUpdateSendsEveryArgument(t *testing.T) {
	image := "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
	for name, tc := range map[string]struct {
		opts      WorkspacePreparationOptions
		wantImage any
	}{
		"with a run image":    {WorkspacePreparationOptions{Tool: "custom", Directory: "infra", Command: "make synth", RunImageID: &image}, image},
		"without a run image": {WorkspacePreparationOptions{Tool: "cdk-terrain", Directory: "", Command: ""}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			svc, reqs := newPreparationTestService(t, func(*http.Request, string) (int, string) {
				return http.StatusOK, preparationDocument(`{"tool":"` + tc.opts.Tool + `"}`)
			})
			if _, err := svc.Update(context.Background(), prepWorkspaceID, tc.opts); err != nil {
				t.Fatalf("Update: %v", err)
			}
			method, rest, _ := strings.Cut((*reqs)[0], " ")
			path, body, _ := strings.Cut(rest, " ")
			if method != http.MethodPatch || path != "/api/v2/workspaces/"+prepWorkspaceID+"/preparation" {
				t.Fatalf("request = %q", (*reqs)[0])
			}
			var doc struct {
				Data struct {
					ID         string         `json:"id"`
					Type       string         `json:"type"`
					Attributes map[string]any `json:"attributes"`
				} `json:"data"`
			}
			if err := json.Unmarshal([]byte(body), &doc); err != nil {
				t.Fatalf("body: %v", err)
			}
			if doc.Data.Type != "workspace-preparation" || doc.Data.ID != prepWorkspaceID {
				t.Fatalf("data = %+v", doc.Data)
			}
			a := doc.Data.Attributes
			if len(a) != 4 || a["tool"] != tc.opts.Tool || a["directory"] != tc.opts.Directory || a["command"] != tc.opts.Command {
				t.Fatalf("attributes = %v", a)
			}
			v, present := a["run-image-id"]
			if !present || v != tc.wantImage {
				t.Fatalf("run-image-id = %v (present %v), want %v", v, present, tc.wantImage)
			}
		})
	}
}

func TestWorkspacePreparationClearSendsAnEmptyTool(t *testing.T) {
	svc, reqs := newPreparationTestService(t, func(*http.Request, string) (int, string) {
		return http.StatusOK, preparationDocument(`{"tool":"","directory":"","command":"","run-image-id":""}`)
	})
	if err := svc.Clear(context.Background(), prepWorkspaceID); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	_, rest, _ := strings.Cut((*reqs)[0], " ")
	_, body, _ := strings.Cut(rest, " ")
	if !strings.Contains(body, `"attributes":{"tool":""}`) {
		t.Fatalf("body = %s", body)
	}
}

func TestWorkspacePreparationRefusalKeepsTheReason(t *testing.T) {
	svc, _ := newPreparationTestService(t, func(*http.Request, string) (int, string) {
		return http.StatusUnprocessableEntity, `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"the tool custom needs a command and an image of your own"}]}`
	})
	_, err := svc.Update(context.Background(), prepWorkspaceID, WorkspacePreparationOptions{Tool: "custom"})
	if err == nil || !strings.Contains(err.Error(), "needs a command and an image of your own") {
		t.Fatalf("err = %v", err)
	}
}

func TestWorkspacePreparationRequiresAWorkspace(t *testing.T) {
	svc, _ := newPreparationTestService(t, func(*http.Request, string) (int, string) { return http.StatusOK, "{}" })
	if _, err := svc.Read(context.Background(), ""); err == nil {
		t.Fatal("Read accepted an empty workspace ID")
	}
	if _, err := svc.Update(context.Background(), "", WorkspacePreparationOptions{Tool: "cdk-terrain"}); err == nil {
		t.Fatal("Update accepted an empty workspace ID")
	}
}
