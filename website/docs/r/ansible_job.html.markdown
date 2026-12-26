---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_job"
subcategory: "Ansible"
description: |-
  Launches an Ansible job from a job template (a lifecycle trigger).
---

# stackweaver_ansible_job

Launches an Ansible job from a job template. This is a native Stackweaver resource with no
`terraform-provider-tfe` equivalent; it is modeled on `stackweaver_workspace_run`.

~> **Important:** This resource is a **launch trigger, not reconciled configuration.** Creating it has a
**side effect** - it launches a job on Stackweaver and (by default) waits for that job to reach a terminal
status. It records a single point-in-time execution; it does not manage the job's ongoing state. All launch
inputs are `ForceNew`, so changing them **launches a new job** (replacement) rather than editing the
existing one, and a no-op re-plan does **not** re-launch. Destroying the resource removes it from state
without undoing the run - a completed job is immutable history.

While the apply waits, which is the default, a job that ends `failed`, `canceled` or `error` fails the
apply, and the next apply launches a new job. The same happens when the wait ends before the job does,
for example because you interrupt the apply. To keep the launched job in that case, run
`terraform untaint` on the resource before the next apply. The wait has no time limit of its own: a job
that stays pending because no launcher takes it holds the apply until you interrupt it.

If the launch itself fails without an answer from Stackweaver, the job may have started all the same. The
error says so; check the template's jobs before you apply again.

The recorded launch stays in state after Stackweaver removes the job, through retention or with its
template. A launch that Terraform already marked for replacement is still launched again. To launch again
on purpose, use `terraform apply -replace` or change a launch input.

## Example Usage

Launch a job from a template:

```hcl
provider "stackweaver" {
  hostname     = "stackweaver.example.com"
  token        = var.stackweaver_token
  organization = "my-org"
}

resource "stackweaver_ansible_job" "deploy" {
  job_template_id = stackweaver_ansible_job_template.deploy.id

  extra_vars = jsonencode({
    environment = "production"
    version     = "1.4.2"
  })

  wait_for_completion = true
}
```

### Use a value the play published

`artifacts` is sensitive, so Terraform hides it in its output, and an output that uses it must say so too:

```hcl
output "release" {
  value     = jsondecode(stackweaver_ansible_job.deploy.artifacts)["release"]
  sensitive = true
}
```

`terraform output -raw release` prints the value. To show one that is no secret in every plan and apply, wrap
that value alone in `nonsensitive()`:

```hcl
output "release" {
  value = nonsensitive(jsondecode(stackweaver_ansible_job.deploy.artifacts)["release"])
}
```

## Argument Reference

The following arguments are supported:

* `job_template_id` - (Required) Job template to launch from. A new value performs a new launch (forces
  replacement).
* `extra_vars` - (Optional) Extra-vars override as a JSON object string (use `jsonencode`). Changing it
  performs a new launch (forces replacement). Note: on the template-launch endpoint only `extra_vars` is
  honored today; limit/tags/inventory overrides are not yet backed. A variable that differs from the
  template's needs `ask_variables_on_launch = true` on the job template.
* `wait_for_completion` - (Optional) Whether to poll until the job reaches a terminal status. Defaults to
  `true`, and a job that does not succeed then fails the apply. When `false`, apply returns immediately
  with a pending/running status, and a job that fails later does not fail anything. A refresh records its
  final `status`. For a job template with more than
  one slice, only the first job is tracked, and the apply shows a warning.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The launched job's ID.
* `check_mode` - Whether the job was launched with `--check`: a check job, or an imported ad hoc command
  launched in check mode. It says how the job was launched, not what it did on its hosts. `false` on a
  Stackweaver that does not report it.
* `status` - Job status: `successful`, `failed`, `canceled` or `error` after waiting. Without the wait it is
  the status at launch, `pending` or `running`, until a refresh records a later one.
* `started_at` - When the job started (RFC3339).
* `finished_at` - When the job finished (RFC3339).
* `exit_code` - The `ansible-playbook` exit code.
* `hosts_ok` - Number of hosts with ok results.
* `hosts_changed` - Number of hosts with changed results.
* `hosts_failed` - Number of hosts with failed results.
* `hosts_unreachable` - Number of unreachable hosts.
* `source_commit` - Commit of the playbook snapshot the job is bound to. Empty until the job is bound, which
  can be after launch when the job waits for a capture, and for ad hoc jobs. It does not say that the job
  ran: a job canceled or refused before its play started names it too.
* `waiting_for` - What keeps the job from starting: `inventory-refresh`, `playbook-capture`, `template-job`
  (an earlier job of the same template), `template-disabled` or `launcher`. Empty once a launcher has
  claimed the job and after it ended. Useful with `wait_for_completion = false`.
* `artifacts` - What the job's play published with `set_stats` for the whole run, as a JSON object string. Use
  `jsondecode` to read a value. It is `{}` until the job ended, when the play published nothing, when
  `artifacts_hidden` is `true`, and when nothing of it was kept. It is sensitive: Terraform hides it in its
  output. The state still holds it in plain text, so protect the state. To keep a published secret out of both,
  add `_ansible_no_log: true` to the `data` of the `set_stats` task, which makes `artifacts_hidden` `true`. Null
  on a Stackweaver that does not report it, like the next two.
* `artifacts_hidden` - Whether what the play published is not to be logged, because the play marked it so or it
  holds a secret value of the job. Stackweaver can pass it to later nodes of a workflow and never returns it.
* `artifacts_dropped` - Whether the play published data that was not kept, for example because it is too large.
  `artifacts` then holds the part that was kept, if any. The job's output says why.
* `callback_address` - Address of the host whose provisioning callback started the job. Empty for any
  other job, and null when Stackweaver does not say. Such a job is imported: this resource launches its
  own jobs from the template.
* `timeout_seconds` - The job's time limit in seconds, from the moment a launcher starts it. It is
  fixed at launch.
* `timeout_level` - Where the limit was set: `job-template`, `project`, `organization` or
  `deployment`, or `maximum` when the operator's maximum reduced it. Null when Stackweaver does not say.
* `timed_out` - Whether the job was stopped because its time limit ran out. Nothing is rolled back, so
  hosts may be partly changed.
* `timeout_phase` - What had run for the whole time limit when the job was stopped: `job` or `play`. Null
  unless `timed_out` is `true`.
* `launch_type` - How the job was launched: `manual`, `relaunch`, `scheduled`, `workflow`, `webhook` or
  `callback`. A job this resource launches is `manual`. Null before Stackweaver 5.189.0.
* `workflow_job_id` - ID of the workflow run the job belongs to. Null for a job that no workflow
  launched, and before Stackweaver 5.189.0.
* `placement` - Where the job was placed:
  * `attempt` - Attempt number of the placement.
  * `driver` - Driver that placed the work: in-process, container or Kubernetes.
  * `placement_id` - ID the driver gave the placed executor.
  * `image` - Image the work ran in.
  * `image_digest` - Digest of that image.
  * `image_level` - Level the image setting came from.
  * `identity_binding_id` - Identity binding the work ran with. Null when none applies.
  * `node` - Node the work ran on.
  * `queue_reason` - Why waiting work on a hosted pool has not started, empty otherwise.
  * `queue_cap` - The hosted pool's concurrency cap, `0` for unlimited. Null off a hosted pool.
  * `queue_in_flight` - Work in flight on the hosted pool. Null off a hosted pool.
  * `queue_position` - Place in the hosted pool's queue, `1` for the next to start. Null off a
    hosted pool or when the work is not waiting.

## Import

Ansible jobs can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_job.deploy 9a4c1e7b-3d6f-4a2e-8b5c-0f1d2e3a4b56
```
