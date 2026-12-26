// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// artifactTemplates creates a job template for each step of the workflow-artifacts.yml fixture of the
// Stackweaver repository and returns their IDs by step. The playbook of
// STACKWEAVER_ACC_WORKFLOW_ARTIFACTS_PLAYBOOK_ID holds it, and its hosts are the local one. A slot with a
// launcher runs the jobs.
func artifactTemplates(t *testing.T, name string, steps ...string) map[string]string {
	t.Helper()
	v := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION", "STACKWEAVER_ACC_WORKFLOW_ARTIFACTS_PLAYBOOK_ID")
	org, playbook := v[0], v[1]

	inventory := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "ansible-inventories",
		map[string]any{"name": name, "inventory-type": "static"}, nil, "/ansible/inventories/%s")
	testAccAPI(t, http.MethodPost, "/ansible/inventories/"+inventory+"/hosts", map[string]any{"data": map[string]any{
		"type":       "ansible-inventory-hosts",
		"attributes": map[string]any{"name": "localhost", "variables": map[string]any{"ansible_connection": "local"}},
	}})
	templates := map[string]string{}
	for _, step := range steps {
		templates[step] = testAccCreate(t, "/organizations/"+org+"/ansible/job-templates", "ansible-job-templates",
			map[string]any{"name": name + "-" + step, "extra-vars": map[string]any{"step": step}, "ask-variables-on-launch": true},
			map[string]any{
				"playbook":  testAccRelationship("ansible-playbooks", playbook),
				"inventory": testAccRelationship("ansible-inventories", inventory),
			}, "/ansible/job-templates/%s")
	}
	return templates
}

func testAccRelationship(jsonapiType, id string) map[string]any {
	return map[string]any{"data": map[string]any{"type": jsonapiType, "id": id}}
}

// TestAccStackweaverAnsibleJob_artifacts reads the job of a play that published two values, one a number
// above 2^53 that keeps every digit, and the job of one that published with the marker.
func TestAccStackweaverAnsibleJob_artifacts(t *testing.T) {
	templates := artifactTemplates(t, testAccName("artifacts"), "publish-value", "publish-secret")
	value, secret := "stackweaver_ansible_job.value", "stackweaver_ansible_job.secret"
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf(`
resource "stackweaver_ansible_job" "value" {
  job_template_id = %q
}

resource "stackweaver_ansible_job" "secret" {
  job_template_id = %q
}
`, templates["publish-value"], templates["publish-secret"]),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr(value, "artifacts", `{"build_id":"e2e-4711","build_number":9007199254740993}`),
				tfresource.TestCheckResourceAttr(value, "artifacts_hidden", "false"),
				tfresource.TestCheckResourceAttr(value, "artifacts_dropped", "false"),
				tfresource.TestCheckResourceAttr(secret, "artifacts", `{}`),
				tfresource.TestCheckResourceAttr(secret, "artifacts_hidden", "true"),
				tfresource.TestCheckResourceAttr(secret, "artifacts_dropped", "false"),
			),
		}},
	})
}

// TestAccStackweaverAnsibleWorkflowJobDataSource_artifactNames reads a run in which the second node's
// job was given the values the first one's published. The workflow has no resource, so the test builds and
// launches it through the API.
func TestAccStackweaverAnsibleWorkflowJobDataSource_artifactNames(t *testing.T) {
	name := testAccName("artifact-names")
	templates := artifactTemplates(t, name, "publish-value", "print")
	playbook := testAccAPI(t, http.MethodGet, "/ansible/playbooks/"+os.Getenv("STACKWEAVER_ACC_WORKFLOW_ARTIFACTS_PLAYBOOK_ID"), nil)
	project := testAccRelationshipID(playbook, "project")

	workflow := testAccCreate(t, "/organizations/"+testAccOrganization()+"/ansible/workflows", "ansible-workflows",
		map[string]any{"name": name}, map[string]any{"project": testAccRelationship("projects", project)}, "/ansible/workflows/%s")
	node := func(step string) string {
		return testAccDataString(testAccAPI(t, http.MethodPost, "/ansible/workflows/"+workflow+"/nodes", map[string]any{"data": map[string]any{
			"type":          "ansible-workflow-nodes",
			"attributes":    map[string]any{"node-type": "job_template", "identifier": step},
			"relationships": map[string]any{"job-template": testAccRelationship("ansible-job-templates", templates[step])},
		}}), "id")
	}
	testAccAPI(t, http.MethodPost, "/ansible/workflows/"+workflow+"/edges", map[string]any{"data": map[string]any{
		"type":       "ansible-workflow-edges",
		"attributes": map[string]any{"condition": "on_success"},
		"relationships": map[string]any{
			"source-node": testAccRelationship("ansible-workflow-nodes", node("publish-value")),
			"target-node": testAccRelationship("ansible-workflow-nodes", node("print")),
		},
	}})
	run := testAccDataString(testAccAPI(t, http.MethodPost, "/ansible/workflows/"+workflow+"/launch", nil), "id")

	var status any
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
		status = testAccAttribute(testAccAPI(t, http.MethodGet, "/ansible/workflow-jobs/"+run, nil), "status")
		if status != "pending" && status != "running" {
			break
		}
	}
	if status != "successful" {
		t.Fatalf("the workflow run is %v, want successful", status)
	}

	steps := "data.stackweaver_ansible_workflow_job.run"
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf("data \"stackweaver_ansible_workflow_job\" \"run\" {\n  id = %q\n}\n", run),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr(steps, "status", "successful"),
				tfresource.TestCheckResourceAttr(steps, "workflow_id", workflow),
				tfresource.TestCheckResourceAttr(steps, "node_jobs.#", "2"),
				tfresource.TestCheckTypeSetElemNestedAttrs(steps, "node_jobs.*", map[string]string{
					"identifier": "publish-value", "received_artifact_names.#": "0", "withheld_artifact_names.#": "0", "omitted_artifact_count": "0",
				}),
				tfresource.TestCheckTypeSetElemNestedAttrs(steps, "node_jobs.*", map[string]string{
					"identifier": "print", "received_artifact_names.#": "2", "received_artifact_names.0": "build_id", "received_artifact_names.1": "build_number", "withheld_artifact_names.#": "0", "omitted_artifact_count": "0",
				}),
			),
		}},
	})
}
