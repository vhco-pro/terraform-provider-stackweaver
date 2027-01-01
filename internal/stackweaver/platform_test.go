// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// The documents below follow the Stackweaver handlers: admin_users.go (the admin lookup, list and
// actions), platformadmin.Service.Require (the detail-less 404 every admin route gives a caller
// without the role), platform_settings.go and platform_settings_deployment.go, the
// vcs-connections list (organization_membership_types.go VCSConnectionAttributes), work_items.go
// and placement.go.

// platformTestReply is one answer of the platform test server.
type platformTestReply struct {
	status int
	body   string
}

// platformTestServer answers each request with the reply route returns for it and records the
// method and request URI of every request in order.
type platformTestServer struct {
	mu       sync.Mutex
	requests []string
	route    func(r *http.Request) platformTestReply
}

func (s *platformTestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sent, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(sent))
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	s.mu.Unlock()
	reply := s.route(r)
	w.Header().Set("Content-Type", "application/vnd.api+json")
	w.WriteHeader(reply.status)
	_, _ = io.WriteString(w, reply.body)
}

func (s *platformTestServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

func newPlatformTestService(t *testing.T, route func(r *http.Request) platformTestReply) (*PlatformService, *platformTestServer) {
	t.Helper()
	ts := &platformTestServer{route: route}
	srv := httptest.NewServer(ts)
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{BaseURL: srv.URL, Token: "test-token", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return NewPlatformService(c), ts
}

const platformNoDetail404 = `{"errors":[{"status":"404","title":"Not Found"}]}`

func platformAdminUserDoc(id, email string, admin, declared bool) string {
	return fmt.Sprintf(`{"id":%q,"type":"users","attributes":{"username":%q,"email":%q,"name":"","avatar-url":"","is-admin":%t,"is-suspended":false,"is-site-auditor":false,"is-service-account":false,"platform-admin-declared":%t}}`,
		id, strings.Split(email, "@")[0], email, admin, declared)
}

func platformPageMeta(page, size, total int, next string) string {
	return fmt.Sprintf(`{"pagination":{"current-page":%d,"page-size":%d,"prev-page":null,"next-page":%s,"total-pages":null,"total-count":%d}}`, page, size, next, total)
}

func TestPlatformLookupAdminUser(t *testing.T) {
	svc, ts := newPlatformTestService(t, func(r *http.Request) platformTestReply {
		if r.URL.Query().Get("q") == "ops@example.com" {
			return platformTestReply{200, `{"data":[` + platformAdminUserDoc("u-1", "Ops@Example.com", true, false) + `],"meta":` + platformPageMeta(1, 20, 1, "null") + `}`}
		}
		return platformTestReply{200, `{"data":[],"meta":` + platformPageMeta(1, 20, 0, "null") + `}`}
	})

	u, err := svc.LookupAdminUser(context.Background(), "ops@example.com")
	if err != nil {
		t.Fatalf("LookupAdminUser: %v", err)
	}
	if u == nil || u.ID != "u-1" || u.Email != "Ops@Example.com" || !u.IsAdmin || u.Declared {
		t.Fatalf("user = %+v, want u-1, an administrator, not declared", u)
	}
	if got := ts.seen(); len(got) != 1 || got[0] != "GET /api/v2/admin/users?q=ops%40example.com" {
		t.Fatalf("requests = %v, want one lookup by q", got)
	}

	none, err := svc.LookupAdminUser(context.Background(), "nobody@example.com")
	if err != nil || none != nil {
		t.Fatalf("lookup of an unknown email = %+v, %v, want nil, nil", none, err)
	}
}

func TestPlatformAdminMissingTokenError(t *testing.T) {
	svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{404, platformNoDetail404}
	})
	ctx := context.Background()

	if _, err := svc.LookupAdminUser(ctx, "ops@example.com"); !errors.Is(err, ErrPlatformAdminTokenRequired) {
		t.Errorf("lookup error = %v, want ErrPlatformAdminTokenRequired", err)
	}
	if _, err := svc.ListAdmins(ctx); !errors.Is(err, ErrPlatformAdminTokenRequired) {
		t.Errorf("list error = %v, want ErrPlatformAdminTokenRequired", err)
	}
	if err := svc.GrantAdmin(ctx, "u-1"); !errors.Is(err, ErrPlatformAdminTokenRequired) {
		t.Errorf("grant error = %v, want ErrPlatformAdminTokenRequired", err)
	}
	if err := svc.RevokeAdmin(ctx, "u-1"); !errors.Is(err, ErrPlatformAdminTokenRequired) {
		t.Errorf("revoke error = %v, want ErrPlatformAdminTokenRequired", err)
	}
	if !strings.Contains(ErrPlatformAdminTokenRequired.Error(), "platform administrator") {
		t.Errorf("the missing-token error %q does not say which token is needed", ErrPlatformAdminTokenRequired)
	}
}

func TestPlatformAdminActions(t *testing.T) {
	const unknownUser = `{"errors":[{"status":"404","title":"Not Found","detail":"User not found, or client is not an administrator."}]}`
	svc, ts := newPlatformTestService(t, func(r *http.Request) platformTestReply {
		switch r.URL.Path {
		case "/api/v2/admin/users/u-new/actions/grant_admin":
			return platformTestReply{200, `{"data":` + platformAdminUserDoc("u-new", "new@example.com", true, false) + `}`}
		case "/api/v2/admin/users/u-admin/actions/grant_admin":
			return platformTestReply{400, `{"errors":[{"status":"400","title":"Bad Request","detail":"User is already an administrator."}]}`}
		case "/api/v2/admin/users/u-old/actions/revoke_admin":
			return platformTestReply{200, `{"data":` + platformAdminUserDoc("u-old", "old@example.com", false, false) + `}`}
		case "/api/v2/admin/users/u-plain/actions/revoke_admin":
			return platformTestReply{400, `{"errors":[{"status":"400","title":"Bad Request","detail":"User is not an administrator."}]}`}
		case "/api/v2/admin/users/u-declared/actions/revoke_admin":
			return platformTestReply{422, `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"platform administrator is declared by the deployment configuration (STACKWEAVER_PLATFORM_ADMINS) and cannot be revoked here"}]}`}
		default:
			return platformTestReply{404, unknownUser}
		}
	})
	ctx := context.Background()

	if err := svc.GrantAdmin(ctx, "u-new"); err != nil {
		t.Errorf("grant: %v", err)
	}
	if err := svc.GrantAdmin(ctx, "u-admin"); err != nil {
		t.Errorf("grant on an existing administrator: %v, want success", err)
	}
	if err := svc.RevokeAdmin(ctx, "u-old"); err != nil {
		t.Errorf("revoke: %v", err)
	}
	if err := svc.RevokeAdmin(ctx, "u-admin"); !errors.Is(err, ErrPlatformAdminGranted) {
		t.Errorf("revoke of a user this client granted the role = %v, want ErrPlatformAdminGranted and no request", err)
	}
	if err := svc.RevokeAdmin(ctx, "u-plain"); err != nil {
		t.Errorf("revoke on a non-administrator: %v, want success", err)
	}
	err := svc.RevokeAdmin(ctx, "u-declared")
	if !errors.Is(err, ErrPlatformAdminDeclared) {
		t.Errorf("revoke on a declared administrator = %v, want ErrPlatformAdminDeclared", err)
	}

	err = svc.GrantAdmin(ctx, "u-gone")
	if err == nil || errors.Is(err, ErrPlatformAdminTokenRequired) {
		t.Fatalf("grant on an unknown user = %v, want the administrator's not-found answer", err)
	}
	if !strings.Contains(err.Error(), "User not found, or client is not an administrator.") {
		t.Errorf("grant on an unknown user = %q, want the API's sentence", err)
	}

	want := []string{
		"POST /api/v2/admin/users/u-new/actions/grant_admin",
		"POST /api/v2/admin/users/u-admin/actions/grant_admin",
		"POST /api/v2/admin/users/u-old/actions/revoke_admin",
		"POST /api/v2/admin/users/u-plain/actions/revoke_admin",
		"POST /api/v2/admin/users/u-declared/actions/revoke_admin",
		"POST /api/v2/admin/users/u-gone/actions/grant_admin",
	}
	if got := ts.seen(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPlatformListAdminsEveryPage(t *testing.T) {
	svc, ts := newPlatformTestService(t, func(r *http.Request) platformTestReply {
		if r.URL.Query().Get("filter[admin]") != "true" {
			return platformTestReply{400, `{"errors":[{"status":"400","title":"Bad Request","detail":"set filter[admin]=true or q to one full email address"}]}`}
		}
		if r.URL.Query().Get("page[number]") == "2" {
			return platformTestReply{200, `{"data":[` + platformAdminUserDoc("u-3", "c@example.com", true, false) + `],"meta":` + platformPageMeta(2, 100, 3, "null") + `}`}
		}
		return platformTestReply{200, `{"data":[` + platformAdminUserDoc("u-1", "a@example.com", true, true) + `,` + platformAdminUserDoc("u-2", "b@example.com", true, false) + `],"meta":` + platformPageMeta(1, 100, 3, "2") + `}`}
	})

	admins, err := svc.ListAdmins(context.Background())
	if err != nil {
		t.Fatalf("ListAdmins: %v", err)
	}
	if len(admins) != 3 || admins[0].Email != "a@example.com" || !admins[0].Declared || admins[1].Declared || admins[2].ID != "u-3" {
		t.Fatalf("admins = %+v, want a (declared), b, c", admins)
	}
	want := []string{
		"GET /api/v2/admin/users?filter%5Badmin%5D=true&page%5Bnumber%5D=1&page%5Bsize%5D=100",
		"GET /api/v2/admin/users?filter%5Badmin%5D=true&page%5Bnumber%5D=2&page%5Bsize%5D=100",
	}
	if got := ts.seen(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

func TestPlatformReadAccountDeclared(t *testing.T) {
	svc, ts := newPlatformTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{200, `{"data":{"id":"u-1","type":"users","attributes":{"username":"ops","email":"ops@example.com","is-site-admin":true,"platform-admin-declared":true,"permissions":{"can-create-organizations":true}}}}`}
	})
	declared, err := svc.ReadAccountPlatformAdminDeclared(context.Background())
	if err != nil || !declared {
		t.Fatalf("declared = %t, %v, want true", declared, err)
	}
	if got := ts.seen(); len(got) != 1 || got[0] != "GET /api/v2/account/details" {
		t.Fatalf("requests = %v", got)
	}
}

const platformSettingsNoMirror = `{"data":{"id":"platform","type":"platform-settings","attributes":{
  "organization-creation":"everyone",
  "deployment":{"images-allowed-registries":["ghcr.io"],"hosted-default-max-concurrent-jobs":4,"run-timeout-default":3600,"sync-timeout":600,"job-log-max-bytes":10485760,"cache-size-limit":1073741824,
    "runner-rate-limit":{"rps":20,"burst":40},"job-rate-limit":{"rps":5,"burst":10},"mirror":null}}}}`

const platformSettingsMirror = `{"data":{"id":"platform","type":"platform-settings","attributes":{
  "organization-creation":"admins",
  "deployment":{"images-allowed-registries":[],"hosted-default-max-concurrent-jobs":0,"run-timeout-default":7200,"sync-timeout":300,"job-log-max-bytes":1,"cache-size-limit":2,
    "runner-rate-limit":{"rps":1,"burst":2},"job-rate-limit":{"rps":3,"burst":4},
    "mirror":{"tofu-releases-url":"https://mirror.example/tofu","tofu-version-index-url":"https://mirror.example/index.json","provider-network-mirror":"https://mirror.example/providers/",
      "galaxy-servers":[{"name":"internal","url":"https://galaxy.example/","has-token":true}],
      "pip-index-url":"https://pypi.example/simple","pip-trusted-host":"pypi.example","http-proxy":"","https-proxy":"http://proxy.example:3128","no-proxy":"localhost","has-ca-certificates":true}}}}}`

func TestPlatformReadSettings(t *testing.T) {
	body := platformSettingsNoMirror
	svc, ts := newPlatformTestService(t, func(*http.Request) platformTestReply { return platformTestReply{200, body} })
	ctx := context.Background()

	s, err := svc.ReadSettings(ctx)
	if err != nil {
		t.Fatalf("ReadSettings: %v", err)
	}
	d := s.Deployment
	if s.OrganizationCreation != "everyone" || len(d.ImagesAllowedRegistries) != 1 || d.ImagesAllowedRegistries[0] != "ghcr.io" ||
		d.HostedDefaultMaxConcurrentJobs != 4 || d.RunTimeoutDefault != 3600 || d.SyncTimeout != 600 || d.JobLogMaxBytes != 10485760 ||
		d.CacheSizeLimit != 1073741824 || d.RunnerRateLimit.RPS != 20 || d.RunnerRateLimit.Burst != 40 || d.JobRateLimit.RPS != 5 || d.JobRateLimit.Burst != 10 {
		t.Fatalf("settings = %+v", s)
	}
	if d.Mirror != nil {
		t.Fatalf("mirror = %+v, want nil when the API sends null", d.Mirror)
	}
	if got := ts.seen(); len(got) != 1 || got[0] != "GET /api/v2/platform/settings" {
		t.Fatalf("requests = %v", got)
	}

	body = platformSettingsMirror
	s, err = svc.ReadSettings(ctx)
	if err != nil {
		t.Fatalf("ReadSettings with a mirror: %v", err)
	}
	m := s.Deployment.Mirror
	if m == nil {
		t.Fatal("mirror is nil, want the mirror block")
	}
	if m.TofuReleasesURL != "https://mirror.example/tofu" || m.TofuVersionIndexURL != "https://mirror.example/index.json" ||
		m.ProviderNetworkMirror != "https://mirror.example/providers/" || m.PipIndexURL != "https://pypi.example/simple" ||
		m.PipTrustedHost != "pypi.example" || m.HTTPProxy != "" || m.HTTPSProxy != "http://proxy.example:3128" || m.NoProxy != "localhost" ||
		!m.HasCACertificates || len(m.GalaxyServers) != 1 || m.GalaxyServers[0] != (PlatformGalaxyServer{Name: "internal", URL: "https://galaxy.example/", HasToken: true}) {
		t.Fatalf("mirror = %+v", m)
	}
	if len(s.Deployment.ImagesAllowedRegistries) != 0 {
		t.Fatalf("registries = %v, want empty", s.Deployment.ImagesAllowedRegistries)
	}
}

func TestPlatformListVCSConnections(t *testing.T) {
	svc, ts := newPlatformTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{200, `{"data":[
  {"id":"c-1","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"4242","token_expires_at":null,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}},
  {"id":"c-2","type":"vcs-connections","attributes":{"provider":"gitlab","account_name":"acme","account_type":"group","installation_id":"","token_expires_at":null,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}}
],"meta":{"pagination":{"current-page":1,"page-size":2,"prev-page":null,"next-page":null,"total-pages":1,"total-count":2}}}`}
	})
	conns, err := svc.ListVCSConnections(context.Background(), "my org")
	if err != nil {
		t.Fatalf("ListVCSConnections: %v", err)
	}
	want := []PlatformVCSConnection{
		{ID: "c-1", Provider: "github", AccountName: "Acme", AccountType: "Organization", InstallationID: "4242"},
		{ID: "c-2", Provider: "gitlab", AccountName: "acme", AccountType: "group"},
	}
	if len(conns) != len(want) {
		t.Fatalf("connections = %+v", conns)
	}
	for i := range want {
		if !reflect.DeepEqual(*conns[i], want[i]) {
			t.Errorf("connection %d = %+v, want %+v", i, *conns[i], want[i])
		}
	}
	if got := ts.seen(); len(got) != 1 || got[0] != "GET /api/v2/organizations/my%20org/vcs-connections" {
		t.Fatalf("requests = %v", got)
	}
}

func TestPlatformListVCSConnectionsScope(t *testing.T) {
	const proj1 = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
	yes, no := true, false
	svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{200, `{"data":[
  {"id":"c-1","type":"vcs-connections","attributes":{"provider":"github","account_name":"Acme","account_type":"Organization","installation_id":"1","organization-scoped":false},"relationships":{"allowed-projects":{"data":[{"id":"` + proj1 + `","type":"projects"}],"meta":{"total":1}}}},
  {"id":"c-2","type":"vcs-connections","attributes":{"provider":"github","account_name":"OrgWide","account_type":"Organization","installation_id":"2","organization-scoped":true},"relationships":{"allowed-projects":{"data":[],"meta":{"total":0}}}},
  {"id":"c-3","type":"vcs-connections","attributes":{"provider":"github","account_name":"Legacy","account_type":"Organization","installation_id":"3"}},
  {"id":"c-4","type":"vcs-connections","attributes":{"provider":"github","account_name":"Partial","account_type":"Organization","installation_id":"4","organization-scoped":false},"relationships":{"allowed-projects":{"data":[{"id":"` + proj1 + `","type":"projects"}],"meta":{"total":3}}}}
],"meta":{"pagination":{"current-page":1,"page-size":4,"prev-page":null,"next-page":null,"total-pages":1,"total-count":4}}}`}
	})
	conns, err := svc.ListVCSConnections(context.Background(), "acme")
	if err != nil {
		t.Fatalf("ListVCSConnections: %v", err)
	}
	want := []PlatformVCSConnection{
		{ID: "c-1", Provider: "github", AccountName: "Acme", AccountType: "Organization", InstallationID: "1", OrganizationScoped: &no, ProjectIDs: []string{proj1}},
		{ID: "c-2", Provider: "github", AccountName: "OrgWide", AccountType: "Organization", InstallationID: "2", OrganizationScoped: &yes, ProjectIDs: []string{}},
		{ID: "c-3", Provider: "github", AccountName: "Legacy", AccountType: "Organization", InstallationID: "3", OrganizationScoped: nil, ProjectIDs: nil},
		{ID: "c-4", Provider: "github", AccountName: "Partial", AccountType: "Organization", InstallationID: "4", OrganizationScoped: &no, ProjectIDs: []string{proj1}},
	}
	if len(conns) != len(want) {
		t.Fatalf("got %d connections, want %d", len(conns), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(*conns[i], want[i]) {
			t.Errorf("connection %d = %+v, want %+v", i, *conns[i], want[i])
		}
	}
}

// workItemTestDoc renders one work item as the list sends it (no output).
func workItemTestDoc(id, kind string) string {
	return fmt.Sprintf(`{"id":%q,"type":"work-items","attributes":{"kind":%q,"status":"succeeded","triggered-by":"schedule","image":"ghcr.io/x/ansible:1","image-level":"organization","timeout-seconds":600,"commit":"abc","error-message":"","queued-at":"2026-12-01T10:00:00Z","started-at":"2026-12-01T10:00:01Z","finished-at":"2026-12-01T10:00:09Z","created-at":"2026-12-01T10:00:00Z",
  "placement":{"attempt":1,"driver":"container","placement-id":"ctr-1","image":"ghcr.io/x/ansible:1","image-digest":"sha256:1","image-level":"organization","identity-binding-id":null,"node":"n1","queue-reason":"","queue-cap":null,"queue-in-flight":null,"queue-position":null}},
  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},"inventory":{"data":{"id":"inv-1","type":"ansible-inventories"}}}}`, id, kind)
}

// workItemTestPage renders a list page of the given items, with next as the next-page member.
func workItemTestPage(page int, items []string, next string) string {
	return `{"data":[` + strings.Join(items, ",") + `],"meta":` + platformPageMeta(page, 100, 0, next) + `}`
}

// workItemTestRange returns work items wi-from to wi-to inclusive of the given kind.
func workItemTestRange(from, to int, kind string) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, workItemTestDoc(fmt.Sprintf("wi-%d", i), kind))
	}
	return out
}

func workItemPageNumber(r *http.Request) string { return r.URL.Query().Get("page[number]") }

func TestPlatformListWorkItemsWindow(t *testing.T) {
	ctx := context.Background()

	t.Run("limit 150 reads exactly two pages", func(t *testing.T) {
		svc, ts := newPlatformTestService(t, func(r *http.Request) platformTestReply {
			switch workItemPageNumber(r) {
			case "1":
				return platformTestReply{200, workItemTestPage(1, workItemTestRange(1, 100, "inventory_sync"), "2")}
			case "2":
				return platformTestReply{200, workItemTestPage(2, workItemTestRange(101, 200, "inventory_sync"), "3")}
			default:
				return platformTestReply{200, workItemTestPage(3, workItemTestRange(201, 300, "inventory_sync"), "4")}
			}
		})
		items, err := svc.ListWorkItems(ctx, WorkItemListOptions{Organization: "acme", Limit: 150})
		if err != nil {
			t.Fatalf("ListWorkItems: %v", err)
		}
		if len(items) != 150 || items[0].ID != "wi-1" || items[149].ID != "wi-150" {
			t.Fatalf("got %d items, want wi-1 to wi-150", len(items))
		}
		want := []string{
			"GET /api/v2/organizations/acme/work-items?page%5Bnumber%5D=1&page%5Bsize%5D=100",
			"GET /api/v2/organizations/acme/work-items?page%5Bnumber%5D=2&page%5Bsize%5D=100",
		}
		if got := ts.seen(); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("requests = %v, want %v", got, want)
		}
	})

	t.Run("a rare kind beyond the window is not read", func(t *testing.T) {
		svc, ts := newPlatformTestService(t, func(r *http.Request) platformTestReply {
			if workItemPageNumber(r) == "1" {
				return platformTestReply{200, workItemTestPage(1, workItemTestRange(1, 100, "configuration_snapshot"), "2")}
			}
			return platformTestReply{200, workItemTestPage(2, []string{workItemTestDoc("wi-rare", "inventory_sync")}, "null")}
		})
		items, err := svc.ListWorkItems(ctx, WorkItemListOptions{Organization: "acme", Kind: "inventory_sync", Limit: 100})
		if err != nil {
			t.Fatalf("ListWorkItems: %v", err)
		}
		if len(items) != 0 {
			t.Fatalf("got %d items, want none within the window", len(items))
		}
		if got := ts.seen(); len(got) != 1 {
			t.Fatalf("requests = %v, want only the first page", got)
		}
	})

	t.Run("the kind filter applies within the window", func(t *testing.T) {
		page := append(workItemTestRange(1, 3, "configuration_snapshot"), workItemTestDoc("wi-sync", "inventory_sync"))
		svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply {
			return platformTestReply{200, workItemTestPage(1, page, "null")}
		})
		items, err := svc.ListWorkItems(ctx, WorkItemListOptions{Organization: "acme", Kind: "inventory_sync", Limit: 100})
		if err != nil {
			t.Fatalf("ListWorkItems: %v", err)
		}
		if len(items) != 1 || items[0].ID != "wi-sync" {
			t.Fatalf("items = %+v, want wi-sync only", items)
		}
	})

	t.Run("a repeated item is dropped and the page bound wins", func(t *testing.T) {
		svc, ts := newPlatformTestService(t, func(r *http.Request) platformTestReply {
			switch workItemPageNumber(r) {
			case "1":
				return platformTestReply{200, workItemTestPage(1, workItemTestRange(1, 100, "inventory_sync"), "2")}
			case "2":
				// An item arrived between the reads: page 2 starts with page 1's last item.
				return platformTestReply{200, workItemTestPage(2, workItemTestRange(100, 199, "inventory_sync"), "3")}
			default:
				return platformTestReply{200, workItemTestPage(3, workItemTestRange(200, 299, "inventory_sync"), "null")}
			}
		})
		items, err := svc.ListWorkItems(ctx, WorkItemListOptions{Organization: "acme", Limit: 200})
		if err != nil {
			t.Fatalf("ListWorkItems: %v", err)
		}
		if len(items) != 199 {
			t.Fatalf("got %d items, want 199 unique", len(items))
		}
		seen := map[string]bool{}
		for _, it := range items {
			if seen[it.ID] {
				t.Fatalf("item %s appears twice", it.ID)
			}
			seen[it.ID] = true
		}
		if got := ts.seen(); len(got) != 2 {
			t.Fatalf("requests = %v, want two pages and no third", got)
		}
	})

	t.Run("a short list ends the read", func(t *testing.T) {
		svc, ts := newPlatformTestService(t, func(*http.Request) platformTestReply {
			return platformTestReply{200, workItemTestPage(1, workItemTestRange(1, 3, "inventory_sync"), "null")}
		})
		items, err := svc.ListWorkItems(ctx, WorkItemListOptions{Organization: "acme", Limit: 1000})
		if err != nil || len(items) != 3 {
			t.Fatalf("items = %d, %v, want 3", len(items), err)
		}
		if got := ts.seen(); len(got) != 1 {
			t.Fatalf("requests = %v, want one", got)
		}
	})

	t.Run("the list item has no output and keeps nulls", func(t *testing.T) {
		svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply {
			return platformTestReply{200, workItemTestPage(1, []string{workItemTestDoc("wi-1", "inventory_sync")}, "null")}
		})
		items, err := svc.ListWorkItems(ctx, WorkItemListOptions{Organization: "acme", Limit: 1})
		if err != nil || len(items) != 1 {
			t.Fatalf("items = %v, %v", items, err)
		}
		it := items[0]
		if it.Output != nil {
			t.Errorf("output = %q, want nil from the list", *it.Output)
		}
		if it.OrganizationID != "org-1" || it.InventoryID != "inv-1" || it.RunID != "" || it.AgentPoolID != "" {
			t.Errorf("relationships = %+v", it)
		}
		if it.Placement.QueueCap != nil || it.Placement.IdentityBindingID != nil || it.Placement.Driver != "container" || it.Placement.Attempt != 1 {
			t.Errorf("placement = %+v", it.Placement)
		}
	})
}

func TestPlatformReadWorkItem(t *testing.T) {
	svc, ts := newPlatformTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{200, `{"data":{"id":"wi-9","type":"work-items","attributes":{"kind":"playbook_snapshot","status":"queued","triggered-by":"user","image":"","image-level":"","timeout-seconds":300,"commit":"","error-message":"","output":"collected 3 files","queued-at":null,"started-at":null,"finished-at":null,"created-at":"2026-12-01T10:00:00Z",
  "placement":{"attempt":0,"driver":"","placement-id":"","image":"","image-digest":"","image-level":"","identity-binding-id":"ib-1","node":"","queue-reason":"hosted_capacity_cap","queue-cap":0,"queue-in-flight":2,"queue-position":3}},
  "relationships":{"organization":{"data":{"id":"org-1","type":"organizations"}},"agent-pool":{"data":{"id":"pool-1","type":"agent-pools"}},"playbook":{"data":{"id":"pb-1","type":"ansible-playbooks"}},"inventory-source":{"data":{"id":"src-1","type":"inventory-sources"}},"run":{"data":{"id":"run-1","type":"runs"}}}}}`}
	})
	it, err := svc.ReadWorkItem(context.Background(), "wi-9")
	if err != nil {
		t.Fatalf("ReadWorkItem: %v", err)
	}
	if got := ts.seen(); len(got) != 1 || got[0] != "GET /api/v2/work-items/wi-9" {
		t.Fatalf("requests = %v", got)
	}
	if it.Output == nil || *it.Output != "collected 3 files" {
		t.Errorf("output = %v, want the single read's output", it.Output)
	}
	if it.QueuedAt != nil || it.StartedAt != nil || it.FinishedAt != nil {
		t.Errorf("timestamps = %v %v %v, want nil", it.QueuedAt, it.StartedAt, it.FinishedAt)
	}
	if it.Kind != "playbook_snapshot" || it.Status != "queued" || it.TriggeredBy != "user" || it.TimeoutSeconds != 300 || it.CreatedAt != "2026-12-01T10:00:00Z" {
		t.Errorf("attributes = %+v", it)
	}
	if it.AgentPoolID != "pool-1" || it.PlaybookID != "pb-1" || it.InventorySourceID != "src-1" || it.RunID != "run-1" || it.InventoryID != "" {
		t.Errorf("relationships = %+v", it)
	}
	p := it.Placement
	if p.QueueCap == nil || *p.QueueCap != 0 {
		t.Errorf("queue cap = %v, want a present 0 (unlimited)", p.QueueCap)
	}
	if p.QueueInFlight == nil || *p.QueueInFlight != 2 || p.QueuePosition == nil || *p.QueuePosition != 3 || p.QueueReason != "hosted_capacity_cap" {
		t.Errorf("queue = %+v", p)
	}
	if p.IdentityBindingID == nil || *p.IdentityBindingID != "ib-1" {
		t.Errorf("identity binding = %v", p.IdentityBindingID)
	}
}

func TestPlatformReadRunPlacement(t *testing.T) {
	svc, ts := newPlatformTestService(t, func(*http.Request) platformTestReply {
		return platformTestReply{200, `{"data":{"id":"run-1","type":"placements","attributes":{"attempt":2,"driver":"kubernetes","placement-id":"pod-1","image":"ghcr.io/x/tofu:1","image-digest":"sha256:2","image-level":"workspace","identity-binding-id":null,"node":"node-a","queue-reason":"","queue-cap":null,"queue-in-flight":null,"queue-position":null}}}`}
	})
	p, err := svc.ReadRunPlacement(context.Background(), "run-1")
	if err != nil {
		t.Fatalf("ReadRunPlacement: %v", err)
	}
	if got := ts.seen(); len(got) != 1 || got[0] != "GET /api/v2/runs/run-1/placement" {
		t.Fatalf("requests = %v", got)
	}
	want := PlacementRecord{Attempt: 2, Driver: "kubernetes", PlacementID: "pod-1", Image: "ghcr.io/x/tofu:1", ImageDigest: "sha256:2", ImageLevel: "workspace", Node: "node-a"}
	if *p != want {
		t.Fatalf("placement = %+v, want %+v (nulls kept as nil)", *p, want)
	}
}

func TestPlatformReadSettingsRegistryLimits(t *testing.T) {
	const withRegistry = `{"data":{"id":"platform","type":"platform-settings","attributes":{
  "organization-creation":"everyone",
  "deployment":{"images-allowed-registries":[],"hosted-default-max-concurrent-jobs":4,"run-timeout-default":3600,"sync-timeout":600,"job-log-max-bytes":10485760,"cache-size-limit":1073741824,
    "registry-storage-limit":53687091200,"registry-max-concurrent-publishes":4,"registry-max-concurrent-publishes-per-organization":2,"storage-quota":1099511627776,
    "runner-rate-limit":{"rps":20,"burst":40},"job-rate-limit":{"rps":5,"burst":10},"mirror":null}}}}`

	body := platformSettingsNoMirror
	svc, _ := newPlatformTestService(t, func(*http.Request) platformTestReply { return platformTestReply{200, body} })
	ctx := context.Background()

	s, err := svc.ReadSettings(ctx)
	if err != nil {
		t.Fatalf("ReadSettings without registry limits: %v", err)
	}
	if s.Deployment.RegistryStorageLimit != nil || s.Deployment.RegistryMaxConcurrentPublishes != nil || s.Deployment.RegistryMaxConcurrentPublishesPerOrganization != nil {
		t.Fatalf("older API settings = %+v, want nil registry limit pointers", s.Deployment)
	}

	body = withRegistry
	s, err = svc.ReadSettings(ctx)
	if err != nil {
		t.Fatalf("ReadSettings with registry limits: %v", err)
	}
	if s.Deployment.RegistryStorageLimit == nil || *s.Deployment.RegistryStorageLimit != 53687091200 {
		t.Errorf("RegistryStorageLimit = %v, want 53687091200", s.Deployment.RegistryStorageLimit)
	}
	if s.Deployment.StorageQuota == nil || *s.Deployment.StorageQuota != 1099511627776 {
		t.Errorf("StorageQuota = %v, want 1099511627776", s.Deployment.StorageQuota)
	}
	if s.Deployment.RegistryMaxConcurrentPublishes == nil || *s.Deployment.RegistryMaxConcurrentPublishes != 4 {
		t.Errorf("RegistryMaxConcurrentPublishes = %v, want 4", s.Deployment.RegistryMaxConcurrentPublishes)
	}
	if s.Deployment.RegistryMaxConcurrentPublishesPerOrganization == nil || *s.Deployment.RegistryMaxConcurrentPublishesPerOrganization != 2 {
		t.Errorf("RegistryMaxConcurrentPublishesPerOrganization = %v, want 2", s.Deployment.RegistryMaxConcurrentPublishesPerOrganization)
	}
}

func TestPlatformAdminOrganization(t *testing.T) {
	var sentBody string
	svc, ts := newPlatformTestService(t, func(r *http.Request) platformTestReply {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/organizations/acme":
			return platformTestReply{200, `{"data":{"id":"acme","type":"organizations","attributes":{"name":"acme","registry-storage-limit":107374182400}}}`}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/organizations/older":
			return platformTestReply{200, `{"data":{"id":"older","type":"organizations","attributes":{"name":"older"}}}`}
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/admin/organizations/acme":
			b, _ := io.ReadAll(r.Body)
			sentBody = string(b)
			return platformTestReply{200, `{"data":{"id":"acme","type":"organizations","attributes":{"name":"acme","registry-storage-limit":214748364800}}}`}
		case r.URL.Path == "/api/v2/admin/organizations/missing":
			return platformTestReply{404, `{"errors":[{"status":"404","title":"Not Found","detail":"Organization not found"}]}`}
		case r.URL.Path == "/api/v2/admin/organizations/forbidden":
			return platformTestReply{404, platformNoDetail404}
		case r.URL.Path == "/api/v2/admin/organizations/invalid":
			return platformTestReply{422, `{"errors":[{"status":"422","title":"Unprocessable Entity","detail":"registry-storage-limit must be 0 or greater"}]}`}
		default:
			return platformTestReply{404, platformNoDetail404}
		}
	})
	ctx := context.Background()

	org, err := svc.ReadAdminOrganization(ctx, "acme")
	if err != nil {
		t.Fatalf("ReadAdminOrganization: %v", err)
	}
	if org.Name != "acme" || org.RegistryStorageLimit == nil || *org.RegistryStorageLimit != 107374182400 {
		t.Fatalf("org = %+v", org)
	}

	older, err := svc.ReadAdminOrganization(ctx, "older")
	if err != nil {
		t.Fatalf("ReadAdminOrganization older: %v", err)
	}
	if older.Name != "older" || older.RegistryStorageLimit != nil {
		t.Fatalf("older org = %+v, want nil RegistryStorageLimit", older)
	}

	limit := int64(214748364800)
	updated, err := svc.UpdateAdminOrganization(ctx, "acme", AdminOrganizationUpdateOptions{RegistryStorageLimit: &limit})
	if err != nil {
		t.Fatalf("UpdateAdminOrganization: %v", err)
	}
	if updated.RegistryStorageLimit == nil || *updated.RegistryStorageLimit != 214748364800 {
		t.Fatalf("updated = %+v", updated)
	}
	wantBody := `{"data":{"attributes":{"registry-storage-limit":214748364800},"type":"organizations"}}`
	if sentBody != wantBody {
		t.Errorf("PATCH body = %s, want %s", sentBody, wantBody)
	}

	if _, err := svc.UpdateAdminOrganization(ctx, "acme", AdminOrganizationUpdateOptions{ResetStorageQuota: true}); err != nil {
		t.Fatalf("UpdateAdminOrganization resetting the quota: %v", err)
	}
	if want := `{"data":{"attributes":{"storage-quota":null},"type":"organizations"}}`; sentBody != want {
		t.Errorf("PATCH body = %s, want %s", sentBody, want)
	}

	if _, err := svc.ReadAdminOrganization(ctx, "forbidden"); !errors.Is(err, ErrPlatformAdminTokenRequired) {
		t.Errorf("non-admin read = %v, want ErrPlatformAdminTokenRequired", err)
	}
	if _, err := svc.UpdateAdminOrganization(ctx, "forbidden", AdminOrganizationUpdateOptions{RegistryStorageLimit: &limit}); !errors.Is(err, ErrPlatformAdminTokenRequired) {
		t.Errorf("non-admin update = %v, want ErrPlatformAdminTokenRequired", err)
	}

	_, err = svc.ReadAdminOrganization(ctx, "missing")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound || apiErr.Detail != "Organization not found" {
		t.Errorf("missing org read = %v, want 404 APIError with detail", err)
	}

	_, err = svc.UpdateAdminOrganization(ctx, "invalid", AdminOrganizationUpdateOptions{RegistryStorageLimit: &limit})
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "registry-storage-limit must be 0 or greater") {
		t.Errorf("invalid update = %v, want 422 APIError with detail", err)
	}

	got := ts.seen()
	if len(got) < 3 || got[0] != "GET /api/v2/admin/organizations/acme" || got[2] != "PATCH /api/v2/admin/organizations/acme" {
		t.Errorf("requests = %v", got)
	}
}
