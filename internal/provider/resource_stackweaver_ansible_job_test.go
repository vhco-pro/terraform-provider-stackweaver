// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func platformAnsibleJobTestSchema(t *testing.T) schema.Schema {
	t.Helper()
	var resp resource.SchemaResponse
	NewAnsibleJobResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	if diags := resp.Schema.ValidateImplementation(context.Background()); diags.HasError() {
		t.Fatalf("schema fails ValidateImplementation: %v", diags)
	}
	return resp.Schema
}

func TestPlatformAnsibleJobPlacementSchema(t *testing.T) {
	s := platformAnsibleJobTestSchema(t)
	if _, ok := s.Attributes["queue_reason"]; ok {
		t.Error("the job has a top-level queue_reason; it exists only inside placement")
	}
	p, ok := s.Attributes["placement"].(schema.SingleNestedAttribute)
	if !ok {
		t.Fatal("placement is not a single nested attribute")
	}
	if !p.Computed || p.Optional || p.Required {
		t.Error("placement is not computed only")
	}
	for _, k := range []string{"attempt", "driver", "placement_id", "image", "image_digest", "image_level", "identity_binding_id", "node", "queue_reason", "queue_cap", "queue_in_flight", "queue_position"} {
		if _, ok := p.Attributes[k]; !ok {
			t.Errorf("placement has no %q", k)
		}
	}
}

// platformAnsibleJobTestRead reads the job j-1 from an API answering with placement, from a prior
// state holding the launch inputs.
func platformAnsibleJobTestRead(t *testing.T, placement string) tfsdk.State {
	t.Helper()
	return platformAnsibleJobTestReadWith(t, placement, "")
}

func TestPlatformAnsibleJobPlacement(t *testing.T) {
	st := platformAnsibleJobTestRead(t, workItemTestPlacementNulls)
	p := path.Root("placement")
	if v := platformStateValue[types.String](t, st, p.AtName("driver")); v.ValueString() != "container" {
		t.Errorf("placement.driver = %s", v)
	}
	if v := platformStateValue[types.String](t, st, p.AtName("image_digest")); v.ValueString() != "sha256:aa" {
		t.Errorf("placement.image_digest = %s", v)
	}
	if v := platformStateValue[types.String](t, st, p.AtName("identity_binding_id")); !v.IsNull() {
		t.Errorf("placement.identity_binding_id = %s, want null", v)
	}
	for _, name := range []string{"queue_cap", "queue_in_flight", "queue_position"} {
		if v := platformStateValue[types.Int64](t, st, p.AtName(name)); !v.IsNull() {
			t.Errorf("placement.%s = %s, want null", name, v)
		}
	}
	if v := platformStateValue[types.String](t, st, path.Root("status")); v.ValueString() != "successful" {
		t.Errorf("status = %s", v)
	}
	if v := platformStateValue[types.String](t, st, path.Root("source_commit")); v.ValueString() != "abc123" {
		t.Errorf("source_commit = %s, want abc123", v)
	}

	st = platformAnsibleJobTestRead(t, workItemTestPlacementQueued)
	if v := platformStateValue[types.String](t, st, p.AtName("queue_reason")); v.ValueString() != "hosted_capacity_cap" {
		t.Errorf("placement.queue_reason = %s", v)
	}
	if v := platformStateValue[types.Int64](t, st, p.AtName("queue_cap")); v.IsNull() || v.ValueInt64() != 0 {
		t.Errorf("placement.queue_cap = %s, want 0 (unlimited)", v)
	}
}

// TestAccStackweaverAnsibleJob_placement proves the job half of AC-06 on a slot with a launcher: a
// job launched from a template over a VCS playbook (STACKWEAVER_ACC_VCS_CONNECTION_ID,
// STACKWEAVER_ACC_VCS_REPOSITORY holding ping.yml) records its placement with a driver, matching
// the API.
func TestAccStackweaverAnsibleJob_placement(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION", "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, conn, repo := v[0], v[1], v[2]
	name := testAccName("job-placement")
	addr := "stackweaver_ansible_job.test"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[4]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[4]q
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[4]q
}

resource "stackweaver_ansible_job_template" "jt" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  playbook_id  = stackweaver_ansible_playbook.pb.id
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[4]q
}

resource "stackweaver_ansible_job" "test" {
  job_template_id = stackweaver_ansible_job_template.jt.id
}
`, org, conn, repo, name),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrSet(addr, "placement.driver"),
					tfresource.TestCheckNoResourceAttr(addr, "queue_reason"),
					func(s *terraform.State) error {
						rs, ok := s.RootModule().Resources[addr]
						if !ok {
							return fmt.Errorf("%s not in state", addr)
						}
						out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/jobs/"+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
						if err != nil {
							return fmt.Errorf("reading job %s: %w", rs.Primary.ID, err)
						}
						if status != http.StatusOK {
							return fmt.Errorf("reading job %s: status %d: %v", rs.Primary.ID, status, out)
						}
						placement, _ := testAccAttribute(out, "placement").(map[string]any)
						driver, _ := placement["driver"].(string)
						return tfresource.TestCheckResourceAttr(addr, "placement.driver", driver)(s)
					},
				),
			},
		},
	})
}

// TestPlatformAnsibleJobWaitingFor pins what a job waits for as an API reports it, and that an API which
// does not report it reads as an empty list.
func TestPlatformAnsibleJobWaitingFor(t *testing.T) {
	r := &resourceStackweaverAnsibleJob{}
	for name, tc := range map[string]struct {
		job  stackweaver.AnsibleJob
		want []string
	}{
		"held":         {stackweaver.AnsibleJob{WaitingFor: []string{"inventory-refresh", "template-job"}}, []string{"inventory-refresh", "template-job"}},
		"not held":     {stackweaver.AnsibleJob{WaitingFor: []string{}}, []string{}},
		"not reported": {stackweaver.AnsibleJob{}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			m, diags := r.stateFromJob(&tc.job, modelStackweaverAnsibleJob{})
			if diags.HasError() {
				t.Fatal(diags)
			}
			got := []string{}
			if diags := m.WaitingFor.ElementsAs(t.Context(), &got, false); diags.HasError() || m.WaitingFor.IsNull() || !slices.Equal(got, tc.want) {
				t.Errorf("waiting_for = %v (%v), want %v", m.WaitingFor, diags, tc.want)
			}
		})
	}
}

// TestAccStackweaverAnsibleJob_waitingFor proves waiting_for on a pool that has no launcher: a job that
// is not waited for records ["launcher"], and an empty list once it was canceled.
func TestAccStackweaverAnsibleJob_waitingFor(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org, name, addr := testAccOrganization(), testAccName("job-waiting"), "stackweaver_ansible_job.test"
	pool := testAccCreate(t, "/organizations/"+org+"/agent-pools", "agent-pools", map[string]any{"name": name}, nil, "/agent-pools/%s")
	config := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id    = stackweaver_project.p.id
  name          = %[2]q
  playbook_path = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[2]q
}

resource "stackweaver_ansible_job_template" "jt" {
  organization  = %[1]q
  project_id    = stackweaver_project.p.id
  playbook_id   = stackweaver_ansible_playbook.pb.id
  inventory_id  = stackweaver_ansible_inventory.inv.id
  name          = %[2]q
  agent_pool_id = %[3]q
}

resource "stackweaver_ansible_job" "test" {
  job_template_id     = stackweaver_ansible_job_template.jt.id
  wait_for_completion = false
}
`, org, name, pool)
	var id string
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "waiting_for.#", "1"),
					tfresource.TestCheckResourceAttr(addr, "waiting_for.0", "launcher"),
					func(s *terraform.State) error {
						id = s.RootModule().Resources[addr].Primary.ID
						return nil
					},
				),
			},
			{
				PreConfig: func() { testAccAPI(t, http.MethodPost, "/ansible/jobs/"+id+"/actions/cancel", nil) },
				Config:    config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "status", "canceled"),
					tfresource.TestCheckResourceAttr(addr, "waiting_for.#", "0"),
				),
			},
		},
	})
}

// platformAnsibleJobTestReadWith reads a job whose attributes also hold extra, JSON members with a
// leading comma.
func platformAnsibleJobTestReadWith(t *testing.T, placement, extra string) tfsdk.State {
	t.Helper()
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 200, `{"data":{"id":"j-1","type":"ansible-jobs","attributes":{"status":"successful","extra-vars":{},"started-at":"2026-12-01T10:00:00Z","finished-at":"2026-12-01T10:01:00Z","exit-code":0,"hosts-ok":1,"hosts-changed":0,"hosts-failed":0,"hosts-unreachable":0,"source-commit":"abc123","placement":` + placement + extra + `},"relationships":{"template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`
	})
	r, ok := NewAnsibleJobResource().(*resourceStackweaverAnsibleJob)
	if !ok {
		t.Fatal("NewAnsibleJobResource does not return *resourceStackweaverAnsibleJob")
	}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
	s := platformAnsibleJobTestSchema(t)
	prior := platformAdminTestValue(t, s, map[string]tftypes.Value{
		"id":                  tftypes.NewValue(tftypes.String, "j-1"),
		"job_template_id":     tftypes.NewValue(tftypes.String, "jt-1"),
		"wait_for_completion": tftypes.NewValue(tftypes.Bool, true),
	})
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: s, Raw: prior}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: prior}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/ansible/jobs/j-1" {
		t.Fatalf("requests = %v", got)
	}
	return resp.State
}

// A job's time limit, where it was set and whether it stopped the job are read from the job.
func TestPlatformAnsibleJobTimeLimit(t *testing.T) {
	st := platformAnsibleJobTestReadWith(t, workItemTestPlacementNulls, `,"timeout-seconds":60,"timeout-level":"job-template","timed-out":true,"timeout-phase":"play"`)
	if v := platformStateValue[types.Int64](t, st, path.Root("timeout_seconds")); v.ValueInt64() != 60 {
		t.Errorf("timeout_seconds = %s, want 60", v)
	}
	if v := platformStateValue[types.String](t, st, path.Root("timeout_level")); v.ValueString() != "job-template" {
		t.Errorf("timeout_level = %s, want job-template", v)
	}
	if v := platformStateValue[types.Bool](t, st, path.Root("timed_out")); !v.ValueBool() {
		t.Errorf("timed_out = %s, want true", v)
	}
	if v := platformStateValue[types.String](t, st, path.Root("timeout_phase")); v.ValueString() != "play" {
		t.Errorf("timeout_phase = %s, want play", v)
	}

	st = platformAnsibleJobTestReadWith(t, workItemTestPlacementNulls, `,"timeout-seconds":60,"timeout-level":"job-template","timed-out":false,"timeout-phase":""`)
	if v := platformStateValue[types.Bool](t, st, path.Root("timed_out")); v.IsNull() || v.ValueBool() {
		t.Errorf("timed_out = %s, want false", v)
	}
	if v := platformStateValue[types.String](t, st, path.Root("timeout_phase")); !v.IsNull() {
		t.Errorf("timeout_phase = %s, want null for a job the limit did not stop", v)
	}
}

// An API without the members leaves them null: "not timed out" would be a guess.
func TestPlatformAnsibleJobTimeLimitOlderAPI(t *testing.T) {
	st := platformAnsibleJobTestRead(t, workItemTestPlacementNulls)
	if v := platformStateValue[types.Int64](t, st, path.Root("timeout_seconds")); !v.IsNull() {
		t.Errorf("timeout_seconds = %s, want null", v)
	}
	if v := platformStateValue[types.Bool](t, st, path.Root("timed_out")); !v.IsNull() {
		t.Errorf("timed_out = %s, want null", v)
	}
	for _, name := range []string{"timeout_level", "timeout_phase"} {
		if v := platformStateValue[types.String](t, st, path.Root(name)); !v.IsNull() {
			t.Errorf("%s = %s, want null", name, v)
		}
	}
}

// TestAccStackweaverAnsibleJob_timeLimit reads one job while it runs and again after its limit
// stopped it, on a slot with a launcher. The repository of STACKWEAVER_ACC_VCS_REPOSITORY holds
// ansible-examples/playbooks/stream-check.yml, which pauses for stream_delay seconds: 300 here, over
// a limit of 60.
func TestAccStackweaverAnsibleJob_timeLimit(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION", "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, conn, repo := v[0], v[1], v[2]
	name := testAccName("job-limit")
	addr := "stackweaver_ansible_job.test"

	var jobID string
	// waitFor returns once the API reports the job in one of the statuses.
	waitFor := func(statuses ...string) func() {
		return func() {
			deadline := time.Now().Add(4 * time.Minute)
			var last any
			for time.Now().Before(deadline) {
				out, code, err := testAccAPIRaw(http.MethodGet, "/ansible/jobs/"+jobID, nil, os.Getenv("TFE_TOKEN"))
				if err == nil && code == http.StatusOK {
					last = testAccAttribute(out, "status")
					if status, ok := last.(string); ok && slices.Contains(statuses, status) {
						return
					}
				}
				time.Sleep(time.Second)
			}
			t.Fatalf("job %s is %v after four minutes, want one of %v", jobID, last, statuses)
		}
	}
	limit := func(checks ...tfresource.TestCheckFunc) tfresource.TestCheckFunc {
		return tfresource.ComposeAggregateTestCheckFunc(append(checks,
			tfresource.TestCheckResourceAttrPtr(addr, "id", &jobID),
			tfresource.TestCheckResourceAttr(addr, "timeout_seconds", "60"),
			tfresource.TestCheckResourceAttr(addr, "timeout_level", "job-template"),
		)...)
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[4]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[4]q
  vcs_connection_id = %[2]q
  vcs_repository    = %[3]q
  playbook_path     = "ansible-examples/playbooks/stream-check.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[4]q
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "limit-fixture-started"
  variables    = { ansible_connection = "local" }
}

resource "stackweaver_ansible_job_template" "jt" {
  organization    = %[1]q
  project_id      = stackweaver_project.p.id
  playbook_id     = stackweaver_ansible_playbook.pb.id
  inventory_id    = stackweaver_ansible_inventory.inv.id
  name            = %[4]q
  timeout_seconds = 60

  ask_variables_on_launch = true
}

resource "stackweaver_ansible_job" "test" {
  job_template_id     = stackweaver_ansible_job_template.jt.id
  extra_vars          = jsonencode({ stream_delay = 300 })
  wait_for_completion = false
  depends_on          = [stackweaver_ansible_host.h]
}
`, org, conn, repo, name),
				Check: func(s *terraform.State) error {
					rs, ok := s.RootModule().Resources[addr]
					if !ok {
						return fmt.Errorf("%s not in state", addr)
					}
					jobID = rs.Primary.ID
					return nil
				},
			},
			{
				PreConfig:    waitFor("running"),
				RefreshState: true,
				Check: limit(
					tfresource.TestCheckResourceAttr(addr, "status", "running"),
					tfresource.TestCheckResourceAttr(addr, "timed_out", "false"),
					tfresource.TestCheckNoResourceAttr(addr, "timeout_phase"),
				),
			},
			{
				PreConfig:    waitFor("successful", "failed", "canceled", "error"),
				RefreshState: true,
				Check: limit(
					tfresource.TestCheckResourceAttr(addr, "status", "failed"),
					tfresource.TestCheckResourceAttr(addr, "timed_out", "true"),
					tfresource.TestCheckResourceAttr(addr, "timeout_phase", "job"),
				),
			},
		},
	})
}
