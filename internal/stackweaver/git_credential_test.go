// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

const gitCredentialDoc = `{"data":{"id":"sshkey-1","type":"git-credentials","attributes":{
  "name":"modules","kind":"ssh-key","host":"git.example.com","path-prefix":"acme","username":"",
  "known-hosts":"git.example.com ssh-ed25519 AAAA\n","global":true,"secret-set":true,
  "created-at":"2026-12-19T10:00:00Z","updated-at":"2026-12-19T10:00:00Z"},
  "relationships":{"organization":{"data":{"type":"organizations","id":"acme"}},"vcs-connection":{"data":null},
  "workspaces":{"data":[{"type":"workspaces","id":"ws-1"}]},"projects":{"data":[{"type":"projects","id":"p-1"}]}}}}`

// rawCaptureServer records each request's method, path and raw body and answers with response.
type rawCaptureServer struct {
	mu       sync.Mutex
	requests []rawRequest
	response string
}

type rawRequest struct {
	method, path string
	body         string
}

func (s *rawCaptureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, rawRequest{r.Method, r.URL.Path, string(b)})
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	_, _ = io.WriteString(w, s.response)
}

func (s *rawCaptureServer) last(t *testing.T) rawRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) == 0 {
		t.Fatal("no request was sent")
	}
	return s.requests[len(s.requests)-1]
}

// canonical re-encodes a JSON document so key order does not matter.
func canonical(t *testing.T, doc string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("decoding %q: %v", doc, err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func TestGitCredentialWire(t *testing.T) {
	cs := &rawCaptureServer{response: gitCredentialDoc}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewGitCredentialsService(c)
	ctx := context.Background()

	g, err := svc.Create(ctx, "acme", GitCredentialOptions{
		Name: sp("modules"), Kind: sp(GitCredentialKindHTTPSToken), Host: sp("git.example.com"), Token: sp("s3cret"),
		VCSConnectionID: nil, WorkspaceIDs: []string{"ws-1"}, ProjectIDs: []string{"p-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := cs.last(t)
	want := `{"data":{"type":"git-credentials","attributes":{"name":"modules","kind":"https-token","host":"git.example.com","token":"s3cret"},
	  "relationships":{"workspaces":{"data":[{"type":"workspaces","id":"ws-1"}]},"projects":{"data":[{"type":"projects","id":"p-1"}]}}}}`
	if req.method != http.MethodPost || req.path != "/api/v2/organizations/acme/git-credentials" || canonical(t, req.body) != canonical(t, want) {
		t.Errorf("create sent %s %s %s", req.method, req.path, req.body)
	}
	if g.ID != "sshkey-1" || g.Organization != "acme" || g.Kind != GitCredentialKindSSHKey || !g.Global || !g.SecretSet ||
		g.VCSConnectionID != "" || len(g.WorkspaceIDs) != 1 || g.WorkspaceIDs[0] != "ws-1" || len(g.ProjectIDs) != 1 || g.PathPrefix != "acme" {
		t.Errorf("decoded = %+v", g)
	}

	// An update never sends grants, and an empty connection id sends a null relationship.
	if _, err := svc.Update(ctx, "sshkey-1", GitCredentialOptions{Host: sp(""), VCSConnectionID: sp(""), WorkspaceIDs: []string{"ws-2"}}); err != nil {
		t.Fatal(err)
	}
	req = cs.last(t)
	want = `{"data":{"type":"git-credentials","attributes":{"host":""},"relationships":{"vcs-connection":{"data":null}}}}`
	if req.method != http.MethodPatch || req.path != "/api/v2/git-credentials/sshkey-1" || canonical(t, req.body) != canonical(t, want) {
		t.Errorf("update sent %s %s %s", req.method, req.path, req.body)
	}
	if _, err := svc.Update(ctx, "sshkey-1", GitCredentialOptions{VCSConnectionID: sp("c-1")}); err != nil {
		t.Fatal(err)
	}
	want = `{"data":{"type":"git-credentials","attributes":{},"relationships":{"vcs-connection":{"data":{"type":"vcs-connections","id":"c-1"}}}}}`
	if got := cs.last(t).body; canonical(t, got) != canonical(t, want) {
		t.Errorf("connection update sent %s", got)
	}

	// Grant writes carry resource identifiers; an empty list sends nothing.
	n := len(cs.requests)
	if err := svc.GrantProjects(ctx, "sshkey-1", nil); err != nil || len(cs.requests) != n {
		t.Errorf("an empty grant sent a request (%v)", err)
	}
	if err := svc.RevokeWorkspaces(ctx, "sshkey-1", []string{"ws-1", "ws-2"}); err != nil {
		t.Fatal(err)
	}
	req = cs.last(t)
	want = `{"data":[{"type":"workspaces","id":"ws-1"},{"type":"workspaces","id":"ws-2"}]}`
	if req.method != http.MethodDelete || req.path != "/api/v2/git-credentials/sshkey-1/relationships/workspaces" || canonical(t, req.body) != canonical(t, want) {
		t.Errorf("revoke sent %s %s %s", req.method, req.path, req.body)
	}
	if err := svc.GrantProjects(ctx, "sshkey-1", []string{"p-2"}); err != nil {
		t.Fatal(err)
	}
	if req = cs.last(t); req.method != http.MethodPost || req.path != "/api/v2/git-credentials/sshkey-1/relationships/projects" {
		t.Errorf("grant sent %s %s", req.method, req.path)
	}
}

func TestGitCredentialList(t *testing.T) {
	cs := &rawCaptureServer{response: `{"data":[` + gitCredentialListItem + `],"meta":{"pagination":{"current-page":1,"next-page":null,"total-pages":1}}}`}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	list, err := NewGitCredentialsService(c).List(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "app" || list[0].VCSConnectionID != "c-1" || list[0].SecretSet {
		t.Errorf("list = %+v", list)
	}
	if req := cs.last(t); req.path != "/api/v2/organizations/acme/git-credentials" {
		t.Errorf("list path = %s", req.path)
	}
}

const gitCredentialListItem = `{"id":"gitcred-2","type":"git-credentials","attributes":{"name":"app","kind":"github-app",
  "host":"github.com","path-prefix":"","username":"","known-hosts":"","global":false,"secret-set":false},
  "relationships":{"organization":{"data":{"type":"organizations","id":"acme"}},
  "vcs-connection":{"data":{"type":"vcs-connections","id":"c-1"}},"workspaces":{"data":[]},"projects":{"data":[]}}}`
