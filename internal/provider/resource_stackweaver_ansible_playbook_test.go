// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAnsiblePlaybookReadSnapshotCommit reads a playbook whose published snapshot carries its
// commit subject and author and is current, and finds all three in state, computed only.
func TestAnsiblePlaybookReadSnapshotCommit(t *testing.T) {
	c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
		return 200, `{"data":{"id":"pb-1","type":"ansible-playbooks","attributes":{"name":"pb","cached-commit":"abc123","cached-commit-subject":"Add ping play","cached-commit-author":"Ada Lovelace","snapshot-current":true},"relationships":{"project":{"data":{"id":"prj-1","type":"projects"}}}}}`
	})
	r, ok := NewAnsiblePlaybookResource().(*resourceStackweaverAnsiblePlaybook)
	if !ok {
		t.Fatal("NewAnsiblePlaybookResource does not return *resourceStackweaverAnsiblePlaybook")
	}
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
	var sresp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sresp)
	if diags := sresp.Schema.ValidateImplementation(context.Background()); diags.HasError() {
		t.Fatalf("schema fails ValidateImplementation: %v", diags)
	}
	for _, name := range []string{"cached_commit_subject", "cached_commit_author", "snapshot_current"} {
		a, ok := sresp.Schema.Attributes[name]
		if !ok {
			t.Fatalf("schema has no %q", name)
		}
		if !a.IsComputed() || a.IsOptional() || a.IsRequired() {
			t.Errorf("%s is not computed only", name)
		}
	}
	if _, ok := sresp.Schema.Attributes["snapshot_current"].(schema.BoolAttribute); !ok {
		t.Error("snapshot_current is not a bool")
	}

	prior := platformAdminTestValue(t, sresp.Schema, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, "pb-1"),
	})
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: prior}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: sresp.Schema, Raw: prior}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	if got := api.seen(); len(got) != 1 || got[0] != "GET /api/v2/ansible/playbooks/pb-1" {
		t.Fatalf("requests = %v", got)
	}
	if v := platformStateValue[types.String](t, resp.State, path.Root("cached_commit_subject")); v.ValueString() != "Add ping play" {
		t.Errorf("cached_commit_subject = %s", v)
	}
	if v := platformStateValue[types.String](t, resp.State, path.Root("cached_commit_author")); v.ValueString() != "Ada Lovelace" {
		t.Errorf("cached_commit_author = %s", v)
	}
	if v := platformStateValue[types.Bool](t, resp.State, path.Root("snapshot_current")); !v.ValueBool() {
		t.Errorf("snapshot_current = %s, want true", v)
	}
}

// TestAccStackweaverAnsiblePlaybook_snapshotCommit launches a job from a template over a VCS
// playbook (STACKWEAVER_ACC_VCS_CONNECTION_ID, STACKWEAVER_ACC_VCS_REPOSITORY holding ping.yml) on a
// slot with a launcher. The job's source_commit matches the API; after a refresh the playbook's
// snapshot commit subject, author and snapshot_current match the API, and its cached commit is the
// one the job ran.
func TestAccStackweaverAnsiblePlaybook_snapshotCommit(t *testing.T) {
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION", "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, conn, repo := v[0], v[1], v[2]
	name := testAccName("pb-commit")
	config := fmt.Sprintf(`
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

resource "stackweaver_ansible_job" "job" {
  job_template_id = stackweaver_ansible_job_template.jt.id
}
`, org, conn, repo, name)
	pb, job := "stackweaver_ansible_playbook.pb", "stackweaver_ansible_job.job"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrSet(job, "source_commit"),
					testAccMatchesAPI(job, "/ansible/jobs/", "source_commit", "source-commit"),
				),
			},
			{
				// The same configuration refreshes the playbook after its snapshot was captured.
				Config: config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(pb, "snapshot_current", "true"),
					tfresource.TestCheckResourceAttrSet(pb, "cached_commit_subject"),
					tfresource.TestCheckResourceAttrSet(pb, "cached_commit_author"),
					tfresource.TestCheckResourceAttrPair(pb, "cached_commit", job, "source_commit"),
					testAccMatchesAPI(pb, "/ansible/playbooks/", "cached_commit_subject", "cached-commit-subject"),
					testAccMatchesAPI(pb, "/ansible/playbooks/", "cached_commit_author", "cached-commit-author"),
					testAccMatchesAPI(pb, "/ansible/playbooks/", "snapshot_current", "snapshot-current"),
				),
			},
		},
	})
}

// testAccMatchesAPI checks that the state attribute of addr equals the API attribute of the
// resource it reads at prefix plus its id.
func testAccMatchesAPI(addr, prefix, attr, apiAttr string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not in state", addr)
		}
		out, status, err := testAccAPIRaw(http.MethodGet, prefix+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
		if err != nil {
			return fmt.Errorf("reading %s: %w", rs.Primary.ID, err)
		}
		if status != http.StatusOK {
			return fmt.Errorf("reading %s: status %d: %v", rs.Primary.ID, status, out)
		}
		return tfresource.TestCheckResourceAttr(addr, attr, fmt.Sprint(testAccAttribute(out, apiAttr)))(s)
	}
}

// TestBranchForUpdate pins that a configured branch is sent with a new repository also when it did not
// change, and that one left to the default is not.
func TestBranchForUpdate(t *testing.T) {
	str, unknown := types.StringValue, types.StringUnknown()
	for _, tc := range []struct {
		name                                         string
		plan, state, planRepository, stateRepository types.String
		want                                         string
	}{
		{"nothing changes", str("main"), str("main"), str("org/a"), str("org/a"), ""},
		{"the branch changes", str("next"), str("main"), str("org/a"), str("org/a"), "next"},
		{"the repository changes", str("main"), str("main"), str("org/b"), str("org/a"), "main"},
		{"the repository changes and the branch is left out", unknown, str("main"), str("org/b"), str("org/a"), ""},
	} {
		got := branchForUpdate(tc.plan, tc.state, tc.planRepository, tc.stateRepository)
		if (got == nil) != (tc.want == "") || (got != nil && *got != tc.want) {
			t.Errorf("%s: sends %v, want %q", tc.name, got, tc.want)
		}
	}
}
