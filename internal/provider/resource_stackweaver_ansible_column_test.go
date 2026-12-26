// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testAccRequestLog is a TLS reverse proxy in front of the acceptance API that records every request's
// method, path and JSON:API attributes, so a test can see exactly what the provider sent. Configure the
// provider with hostname = proxy and ssl_skip_verify = true.
type testAccRequestLog struct {
	mu       sync.Mutex
	proxy    string
	requests []testAccRequest
}

type testAccRequest struct {
	method, path string
	attributes   map[string]any
}

func testAccNewRequestLog(t *testing.T) *testAccRequestLog {
	t.Helper()
	target, err := url.Parse("https://" + os.Getenv("TFE_HOSTNAME"))
	if err != nil {
		t.Fatal(err)
	}
	log := &testAccRequestLog{}
	rp := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var in struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &in)
		log.mu.Lock()
		log.requests = append(log.requests, testAccRequest{r.Method, r.URL.Path, in.Data.Attributes})
		log.mu.Unlock()
		r.Host = target.Host
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	log.proxy = strings.TrimPrefix(srv.URL, "https://")
	return log
}

// matching returns the recorded requests whose method is method and whose path has suffix.
func (l *testAccRequestLog) matching(method, suffix string) []testAccRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []testAccRequest
	for _, r := range l.requests {
		if r.method == method && strings.HasSuffix(r.path, suffix) {
			out = append(out, r)
		}
	}
	return out
}

func (l *testAccRequestLog) reset() {
	l.mu.Lock()
	l.requests = nil
	l.mu.Unlock()
}

// testAccColumnConfig is a job template with a configured retention_days, its inventory and a
// job_template schedule on it, through the proxy. description and enabled vary per step.
func testAccColumnConfig(log *testAccRequestLog, org, name, connection, repository, description, enabled string) string {
	return fmt.Sprintf(`
provider "stackweaver" {
  hostname        = %[1]q
  ssl_skip_verify = true
  organization    = %[2]q
}

resource "stackweaver_project" "p" {
  organization = %[2]q
  name         = %[3]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[3]q
  vcs_connection_id = %[4]q
  vcs_repository    = %[5]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[2]q
  project_id   = stackweaver_project.p.id
  name         = %[3]q
  description  = %[6]q
  source       = "plugin: constructed"
}

resource "stackweaver_ansible_job_template" "jt" {
  organization   = %[2]q
  project_id     = stackweaver_project.p.id
  playbook_id    = stackweaver_ansible_playbook.pb.id
  inventory_id   = stackweaver_ansible_inventory.inv.id
  name           = %[3]q
  description    = %[6]q
  limit          = "web"
  retention_days = 30
}

resource "stackweaver_ansible_schedule" "s" {
  name            = %[3]q
  description     = %[6]q
  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id
  cron_expression = "0 3 * * *"
  enabled         = %[7]s
}
`, log.proxy, org, name, connection, repository, description, enabled)
}

// testAccColumnWriter is a PreApply plan check that changes, through the API, one attribute of each
// object the saved plan leaves alone, as another writer would: the job template's limit, the
// inventory's source and the schedule's cron expression. It records the schedule's next run after its
// edit.
type testAccColumnWriter struct{ nextRun *string }

func (c testAccColumnWriter) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	ids := map[string]string{}
	for _, rc := range req.Plan.ResourceChanges {
		before, _ := rc.Change.Before.(map[string]any)
		ids[rc.Address], _ = before["id"].(string)
	}
	token := os.Getenv("TFE_TOKEN")
	for _, w := range []struct{ path, typ, key, value string }{
		{"/ansible/job-templates/" + ids["stackweaver_ansible_job_template.jt"], "ansible-job-templates", "limit", "db"},
		{"/ansible/inventories/" + ids["stackweaver_ansible_inventory.inv"], "ansible-inventories", "source", "plugin: changed elsewhere"},
		{"/ansible/schedules/" + ids["stackweaver_ansible_schedule.s"], "schedules", "cron-expression", "0 5 * * *"},
	} {
		out, status, err := testAccAPIRaw(http.MethodPatch, w.path, map[string]any{
			"data": map[string]any{"type": w.typ, "attributes": map[string]any{w.key: w.value}},
		}, token)
		if err != nil {
			resp.Error = fmt.Errorf("another writer changing %s: %w", w.key, err)
			return
		}
		if status != http.StatusOK {
			resp.Error = fmt.Errorf("another writer changing %s: status %d", w.key, status)
			return
		}
		if w.typ == "schedules" {
			*c.nextRun, _ = testAccAttribute(out, "next-run-at").(string)
		}
	}
}

// TestAccStackweaverAnsibleColumnScoped_savedPlan proves AC-14's saved-plan cases for #63 and #83: a plan
// that changes only description, applied after another writer changed the job template's limit, the
// inventory's source and the schedule's cron expression, succeeds; every PATCH carries only description
// (no configured, unchanged retention_days, limit, source or cron expression); Stackweaver keeps the
// other writer's values and the schedule's cursor; and the next plan shows them as drift.
func TestAccStackweaverAnsibleColumnScoped_savedPlan(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, name := testAccOrganization(), testAccName("col-saved")
	log := testAccNewRequestLog(t)
	var nextRun string
	addrs := []string{"stackweaver_ansible_job_template.jt", "stackweaver_ansible_inventory.inv", "stackweaver_ansible_schedule.s"}
	var drift []plancheck.PlanCheck
	for _, a := range addrs {
		drift = append(drift, plancheck.ExpectResourceAction(a, plancheck.ResourceActionUpdate))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: testAccColumnConfig(log, org, name, vcs[0], vcs[1], "first", "true")},
			{
				PreConfig: log.reset,
				Config:    testAccColumnConfig(log, org, name, vcs[0], vcs[1], "second", "true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{testAccColumnWriter{&nextRun}},
					PostApplyPostRefresh: drift,
				},
				ExpectNonEmptyPlan: true,
				Check: func(s *terraform.State) error {
					for _, suffix := range []string{"/ansible/job-templates/", "/ansible/inventories/", "/ansible/schedules/"} {
						var patches []testAccRequest
						for _, r := range log.matching(http.MethodPatch, "") {
							if strings.Contains(r.path, suffix) {
								patches = append(patches, r)
							}
						}
						if len(patches) != 1 {
							return fmt.Errorf("PATCH requests to %s = %d, want 1: %v", suffix, len(patches), patches)
						}
						if len(patches[0].attributes) != 1 || patches[0].attributes["description"] != "second" {
							return fmt.Errorf("PATCH %s sent %v, want only description", patches[0].path, patches[0].attributes)
						}
					}
					token := os.Getenv("TFE_TOKEN")
					for addr, want := range map[string][2]string{
						"stackweaver_ansible_job_template.jt": {"/ansible/job-templates/", "limit=db"},
						"stackweaver_ansible_inventory.inv":   {"/ansible/inventories/", "source=plugin: changed elsewhere"},
						"stackweaver_ansible_schedule.s":      {"/ansible/schedules/", "cron-expression=0 5 * * *"},
					} {
						out, status, err := testAccAPIRaw(http.MethodGet, want[0]+s.RootModule().Resources[addr].Primary.ID, nil, token)
						if err != nil || status != http.StatusOK {
							return fmt.Errorf("reading %s: status %d: %w", addr, status, err)
						}
						k, v, _ := strings.Cut(want[1], "=")
						if got := testAccAttribute(out, k); got != v {
							return fmt.Errorf("%s %s = %v, want the other writer's %q", addr, k, got, v)
						}
						if addr == "stackweaver_ansible_schedule.s" {
							if got := testAccAttribute(out, "next-run-at"); got != nextRun {
								return fmt.Errorf("schedule next-run-at = %v, want the other writer's cursor %q", got, nextRun)
							}
						}
					}
					return nil
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleColumnScoped_enabled proves AC-14's #60 case: enabled = false creates the
// schedule disabled in its one create request, with no disable action, and a later enabled = true
// enables it through the action.
func TestAccStackweaverAnsibleColumnScoped_enabled(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, name := testAccOrganization(), testAccName("col-enabled")
	log := testAccNewRequestLog(t)
	status := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			out, code, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+s.RootModule().Resources["stackweaver_ansible_schedule.s"].Primary.ID, nil, os.Getenv("TFE_TOKEN"))
			if err != nil || code != http.StatusOK {
				return fmt.Errorf("reading the schedule: status %d: %w", code, err)
			}
			if got := testAccAttribute(out, "status"); got != want {
				return fmt.Errorf("schedule status = %v, want %s", got, want)
			}
			return nil
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: testAccColumnConfig(log, org, name, vcs[0], vcs[1], "d", "false"),
				Check: resource.ComposeTestCheckFunc(status("disabled"), func(*terraform.State) error {
					creates := log.matching(http.MethodPost, "/ansible/schedules")
					if len(creates) != 1 || creates[0].attributes["status"] != "disabled" {
						return fmt.Errorf("schedule creates = %v, want one carrying status disabled", creates)
					}
					if acts := log.matching(http.MethodPost, "/actions/disable"); len(acts) != 0 {
						return fmt.Errorf("a disable action was sent: %v", acts)
					}
					return nil
				}),
			},
			{
				PreConfig: log.reset,
				Config:    testAccColumnConfig(log, org, name, vcs[0], vcs[1], "d", "true"),
				Check: resource.ComposeTestCheckFunc(status("enabled"), func(*terraform.State) error {
					if acts := log.matching(http.MethodPost, "/actions/enable"); len(acts) != 1 {
						return fmt.Errorf("enable actions = %v, want one", acts)
					}
					return nil
				}),
			},
		},
	})
}

// TestAccStackweaverAnsibleColumnScoped_syncSchedulable proves AC-14's #82 cases: the inventory resource
// and data source read sync_schedulable, an inventory_sync schedule is created on an eligible inventory,
// and a plan that would replace it with one on an inventory that is not schedulable fails at plan while
// the old schedule still exists. Eligibility needs an applied file sync, which this test writes into its
// own inventory's row in the slot database.
func TestAccStackweaverAnsibleColumnScoped_syncSchedulable(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, name := testAccOrganization(), testAccName("col-sync")
	config := func(schedule bool, target string) string {
		c := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization      = %[1]q
  name              = "%[2]s-a"
  type              = "vcs"
  vcs_connection_id = %[3]q
  vcs_repository    = %[4]q
  inventory_path    = "hosts.yml"
}

resource "stackweaver_ansible_inventory" "b" {
  organization      = %[1]q
  name              = "%[2]s-b"
  type              = "vcs"
  vcs_connection_id = %[3]q
  vcs_repository    = %[4]q
}

data "stackweaver_ansible_inventory" "a" {
  id = stackweaver_ansible_inventory.a.id
}

data "stackweaver_ansible_inventory" "b" {
  id = stackweaver_ansible_inventory.b.id
}
`, org, name, vcs[0], vcs[1])
		if schedule {
			c += fmt.Sprintf(`
resource "stackweaver_ansible_schedule" "s" {
  name            = %[1]q
  type            = "inventory_sync"
  inventory_id    = stackweaver_ansible_inventory.%[2]s.id
  cron_expression = "0 1 * * *"
}
`, name, target)
		}
		return c
	}
	var scheduleID string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(false, ""),
				Check: func(s *terraform.State) error {
					a := s.RootModule().Resources["stackweaver_ansible_inventory.a"].Primary.ID
					if !regexpUUID.MatchString(a) {
						return fmt.Errorf("inventory id %q is not a UUID", a)
					}
					testAccSlotSQL(t, `UPDATE ansible_inventories SET last_sync_sequence = 1, applied_sync_sequence = 1 WHERE id = '`+a+`'`)
					return nil
				},
			},
			{
				Config: config(true, "a"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.stackweaver_ansible_inventory.a", "sync_schedulable", "true"),
					resource.TestCheckResourceAttr("data.stackweaver_ansible_inventory.b", "sync_schedulable", "false"),
					resource.TestCheckResourceAttr("stackweaver_ansible_inventory.a", "sync_schedulable", "true"),
					resource.TestCheckResourceAttr("stackweaver_ansible_inventory.b", "sync_schedulable", "false"),
					func(s *terraform.State) error {
						scheduleID = s.RootModule().Resources["stackweaver_ansible_schedule.s"].Primary.ID
						return nil
					},
				),
			},
			{
				Config:      config(true, "b"),
				PlanOnly:    true,
				ExpectError: regexpWS(`cannot be the target of an inventory_sync schedule`),
			},
			{
				Config: config(true, "a"),
				Check: func(s *terraform.State) error {
					if got := s.RootModule().Resources["stackweaver_ansible_schedule.s"].Primary.ID; got != scheduleID {
						return fmt.Errorf("schedule id %s, want the old %s kept", got, scheduleID)
					}
					if _, status, err := testAccAPIRaw(http.MethodGet, "/ansible/schedules/"+scheduleID, nil, os.Getenv("TFE_TOKEN")); err != nil || status != http.StatusOK {
						return fmt.Errorf("reading the old schedule: status %d: %w", status, err)
					}
					return nil
				},
			},
		},
	})
}

var regexpUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// regexpWS matches phrase however Terraform wraps its lines.
func regexpWS(phrase string) *regexp.Regexp {
	return regexp.MustCompile(strings.Join(strings.Fields(regexp.QuoteMeta(phrase)), `\s+`))
}
