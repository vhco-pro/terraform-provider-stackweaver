// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// callback_address is the job's own callback-address, empty for a job no callback started and null on an
// API that does not report it.
func TestPlatformAnsibleJobCallbackAddress(t *testing.T) {
	for name, tc := range map[string]struct {
		attribute string
		want      types.String
	}{
		"started by a callback": {`,"callback-address":"192.0.2.7"`, types.StringValue("192.0.2.7")},
		"started otherwise":     {`,"callback-address":""`, types.StringValue("")},
		"an API without it":     {``, types.StringNull()},
	} {
		t.Run(name, func(t *testing.T) {
			st := platformAnsibleJobTestReadWith(t, workItemTestPlacementNulls, tc.attribute, "")
			if v := platformStateValue[types.String](t, st, path.Root("callback_address")); !v.Equal(tc.want) {
				t.Errorf("callback_address = %s, want %s", v, tc.want)
			}
		})
	}
}

// TestAccStackweaverAnsibleJob_callbackAddress imports a job that a provisioning callback started. The
// test is the calling host, so Stackweaver has to see it under a loopback address, as on a slot. The
// template's pool has no launcher and its playbook no repository: the job never runs.
func TestAccStackweaverAnsibleJob_callbackAddress(t *testing.T) {
	org := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0]
	name, loopback := testAccName("job-callback"), []string{"127.0.0.1", "::1"}
	ref := func(kind, id string) map[string]any {
		return map[string]any{"data": map[string]any{"type": kind, "id": id}}
	}

	pool := testAccCreate(t, "/organizations/"+org+"/agent-pools", "agent-pools", map[string]any{"name": name, "organization-scoped": true}, nil, "/agent-pools/%s")
	project := testAccCreate(t, "/organizations/"+org+"/projects", "projects", map[string]any{"name": name}, nil, "/projects/%s")
	inProject := map[string]any{"project": ref("projects", project)}
	playbook := testAccCreate(t, "/organizations/"+org+"/ansible/playbooks", "ansible-playbooks",
		map[string]any{"name": name, "playbook-path": "ping.yml"}, inProject, "/ansible/playbooks/%s")
	inventory := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": name, "inventory-type": "static"}, inProject, "/ansible/inventories/%s")
	for i, address := range loopback {
		testAccCreate(t, "/ansible/inventories/"+inventory+"/hosts", "ansible-inventory-hosts",
			map[string]any{"name": fmt.Sprintf("caller-%d", i), "variables": map[string]any{"ansible_host": address}}, nil, "/ansible/hosts/%s")
	}
	template := testAccCreate(t, "/organizations/"+org+"/ansible/job-templates", "ansible-job-templates", map[string]any{"name": name},
		map[string]any{
			"project": ref("projects", project), "playbook": ref("ansible-playbooks", playbook),
			"inventory": ref("ansible-inventories", inventory), "agent-pool": ref("agent-pools", pool),
		}, "/ansible/job-templates/%s")
	enabled := testAccAPI(t, http.MethodPatch, "/ansible/job-templates/"+template,
		map[string]any{"data": map[string]any{"type": "ansible-job-templates", "attributes": map[string]any{"allow-callbacks": true}}})
	data, _ := enabled["data"].(map[string]any)
	attributes, _ := data["attributes"].(map[string]any)

	answer := testAccAPI(t, http.MethodPost, "/ansible/job-templates/"+template+"/callback", map[string]any{"host_config_key": attributes["host-config-key"]})
	job := testAccDataString(answer, "id")
	t.Cleanup(func() {
		_, _, _ = testAccAPIRaw(http.MethodPost, "/ansible/jobs/"+job+"/actions/cancel", nil, os.Getenv("TFE_TOKEN"))
		_, _, _ = testAccAPIRaw(http.MethodDelete, "/ansible/jobs/"+job, nil, os.Getenv("TFE_TOKEN"))
	})

	tfresource.Test(t, tfresource.TestCase{ProtoV6ProviderFactories: testAccStackweaverProviders(), Steps: []tfresource.TestStep{{
		Config: fmt.Sprintf(`
resource "stackweaver_ansible_job" "test" {
  job_template_id = %q
}
`, template),
		ResourceName:  "stackweaver_ansible_job.test",
		ImportState:   true,
		ImportStateId: job,
		ImportStateCheck: func(states []*terraform.InstanceState) error {
			if len(states) != 1 {
				return fmt.Errorf("imported %d resources, want 1", len(states))
			}
			if got := states[0].Attributes["callback_address"]; !slices.Contains(loopback, got) {
				return fmt.Errorf("callback_address = %q, want one of %v", got, loopback)
			}
			return nil
		},
	}}})
}
