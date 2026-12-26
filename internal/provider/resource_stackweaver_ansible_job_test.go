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
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 200, `{"data":{"id":"j-1","type":"ansible-jobs","attributes":{"status":"successful","extra-vars":{},"started-at":"2026-12-01T10:00:00Z","finished-at":"2026-12-01T10:01:00Z","exit-code":0,"hosts-ok":1,"hosts-changed":0,"hosts-failed":0,"hosts-unreachable":0,"source-commit":"abc123","placement":` + placement + `},"relationships":{"template":{"data":{"id":"jt-1","type":"ansible-job-templates"}}}}}`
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
