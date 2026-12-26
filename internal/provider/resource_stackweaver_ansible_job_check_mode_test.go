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
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// check_mode is the job's own check-mode, and false on an API that does not report it.
func TestPlatformAnsibleJobCheckMode(t *testing.T) {
	for name, tc := range map[string]struct {
		attribute string
		want      bool
	}{
		"launched in check mode": {`,"check-mode":true`, true},
		"launched without it":    {`,"check-mode":false`, false},
		"an API without it":      {``, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return 200, `{"data":{"id":"j-1","type":"ansible-jobs","attributes":{"status":"successful","job-type":"adhoc","placement":` + workItemTestPlacementNulls + tc.attribute + `}}}`
			})
			r, ok := NewAnsibleJobResource().(*resourceStackweaverAnsibleJob)
			if !ok {
				t.Fatal("NewAnsibleJobResource does not return *resourceStackweaverAnsibleJob")
			}
			r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c}}, &resource.ConfigureResponse{})
			s := platformAnsibleJobTestSchema(t)
			// An import knows only the ID.
			prior := tfsdk.State{Schema: s, Raw: platformAdminTestValue(t, s, map[string]tftypes.Value{
				"id": tftypes.NewValue(tftypes.String, "j-1"),
			})}
			resp := &resource.ReadResponse{State: prior}
			r.Read(context.Background(), resource.ReadRequest{State: prior}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("read: %v", resp.Diagnostics)
			}
			if v := platformStateValue[types.Bool](t, resp.State, path.Root("check_mode")); v.IsNull() || v.ValueBool() != tc.want {
				t.Errorf("check_mode = %s, want %t", v, tc.want)
			}
		})
	}
}

// TestAccStackweaverAnsibleJob_checkMode reads two Run Command jobs, one launched in check mode and
// one not. Run Command is an action without a resource, so the test launches both through the API
// and imports them. The jobs need not run, so it needs no launcher.
func TestAccStackweaverAnsibleJob_checkMode(t *testing.T) {
	org := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0]
	name := testAccName("job-check-mode")

	project := testAccCreate(t, "/organizations/"+org+"/projects", "projects", map[string]any{"name": name}, nil, "/projects/%s")
	inventory := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": name, "inventory-type": "static"},
		map[string]any{"project": map[string]any{"data": map[string]any{"type": "projects", "id": project}}},
		"/ansible/inventories/%s")

	launch := func(attributes map[string]any) string {
		attributes["module"] = "ping"
		attributes["project-id"] = project
		id := testAccCreate(t, "/ansible/inventories/"+inventory+"/actions/run-command", "adhoc-commands", attributes, nil, "/ansible/jobs/%s")
		// Runs before the deletion. A job that has finished refuses it, which does not matter.
		t.Cleanup(func() {
			_, _, _ = testAccAPIRaw(http.MethodPost, "/ansible/jobs/"+id+"/actions/cancel", nil, os.Getenv("TFE_TOKEN"))
		})
		return id
	}
	jobs := map[string]string{
		launch(map[string]any{"check-mode": true}): "true",
		launch(map[string]any{}):                   "false",
	}

	var steps []tfresource.TestStep
	for id, want := range jobs {
		steps = append(steps, tfresource.TestStep{
			Config: `
resource "stackweaver_ansible_job" "test" {
  job_template_id = "an ad hoc job has none"
}
`,
			ResourceName:  "stackweaver_ansible_job.test",
			ImportState:   true,
			ImportStateId: id,
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				if len(states) != 1 {
					return fmt.Errorf("imported %d resources, want 1", len(states))
				}
				if got := states[0].Attributes["check_mode"]; got != want {
					return fmt.Errorf("check_mode of job %s = %q, want %s", id, got, want)
				}
				return nil
			},
		})
	}
	tfresource.Test(t, tfresource.TestCase{ProtoV6ProviderFactories: testAccStackweaverProviders(), Steps: steps})
}
