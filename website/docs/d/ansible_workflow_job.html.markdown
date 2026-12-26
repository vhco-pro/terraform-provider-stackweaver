---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_workflow_job"
subcategory: "Ansible"
description: |-
  Reads one run of an Ansible workflow with its steps.
---

# Data Source: stackweaver_ansible_workflow_job

Use this data source to read one run of an Ansible workflow: its status, its steps, and which values
published by earlier nodes each step was given. This is a native Stackweaver data source with no
`terraform-provider-tfe` equivalent.

## Example Usage

```hcl
data "stackweaver_ansible_workflow_job" "release" {
  id = "9a4c1e7b-3d6f-4a2e-8b5c-0f1d2e3a4b56"
}

output "passed_values" {
  value = {
    for step in data.stackweaver_ansible_workflow_job.release.node_jobs :
    step.identifier => step.received_artifact_names
  }
}
```

## Argument Reference

* `id` - (Required) ID of the workflow run.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `workflow_id` - ID of the workflow.
* `name` - Name of the run.
* `status` - `pending`, `running`, `successful`, `failed` or `canceled`.
* `node_jobs` - The run's steps, one for each node of the workflow:
  * `id` - ID of the step.
  * `identifier` - Identifier of the workflow node.
  * `node_type` - `job_template`, `inventory_sync` or `approval`.
  * `status` - Status of the step.
  * `job_id` - ID of the Ansible job the step launched. Null when it launched none.
  * `received_artifact_names` - Names of the values published by earlier nodes that the step's job was given.
  * `withheld_artifact_names` - The published values the step's job was not given:
    * `name` - Name of the value.
    * `reason` - Why it was not passed: `other-project`, `not-prompted`, `launch-rule` or `too-large`.
  * `omitted_artifact_count` - How many more values the step's job was not given. `withheld_artifact_names` lists
    at most 100 names.

A value the play marked as not to be logged is in neither list and is not counted. The lists and the count are null on a
Stackweaver that does not report them.
