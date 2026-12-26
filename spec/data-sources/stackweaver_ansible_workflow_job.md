<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_workflow_job
tfe_alias: n/a
kind: data-source
family: ansible
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec)
---
# stackweaver_ansible_workflow_job

**Native data source - no TFE equivalent.** Reads one run of an Ansible workflow with its steps. Launching,
canceling and relaunching a run are actions, so there is no resource.

## Client approach

`native-client`. `AnsibleWorkflowJobsService.Read` in `internal/stackweaver/ansible_workflow_job.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string (uuid) | Required | - | - | no | the workflow run |
| `workflow_id`, `name`, `status` | string | Computed | - | - | no | |
| `node_jobs` | list(object) | Computed | - | - | no | the steps in the API's order |
| `node_jobs[].id`, `identifier`, `node_type`, `status` | string | Computed | - | - | no | |
| `node_jobs[].job_id` | string | Computed | - | - | no | null for a step that launched no job |
| `node_jobs[].received_artifact_names` | list(string) | Computed | - | - | no | from `received-artifact-names`; null from an API without it |
| `node_jobs[].withheld_artifact_names` | list(object) | Computed | - | - | no | from `withheld-artifact-names`, each with `name` and `reason`; null from an API without it |
| `node_jobs[].omitted_artifact_count` | number | Computed | - | - | no | from `omitted-artifact-count`: the refused values no entry of `withheld_artifact_names` stands for, 0 when there are none; null, and not 0, when the API does not report it |

## Wire contract

- **Read:** `GET /ansible/workflow-jobs/:id`, JSON:API type `ansible-workflow-jobs`. The steps are the
  `included` resources of type `ansible-workflow-node-jobs`; a step's job is its `job` relationship.

## Acceptance criteria (these ARE the test)

1. In a run whose first node's play publishes a value, the second node's `received_artifact_names` holds its
   name (`TestAccStackweaverAnsibleWorkflowJobDataSource_artifactNames`).
2. Unit tests: every attribute mapped; an empty list stays empty and an absent one null, and an absent count is null and not 0; a missing run is an
   error.

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/ansible_workflow_job.html.markdown`.
- Example: `examples/data-sources/stackweaver_ansible_workflow_job/data-source.tf`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
