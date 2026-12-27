---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_run_placement"
subcategory: "Platform"
description: |-
  Reads where a run was placed.
---

# Data Source: stackweaver_run_placement

Use this data source to read where a run's latest attempt was placed: the driver, image and node, and
the hosted pool's queue state while the run waits. It also reads which providers the run used. This is a native Stackweaver data source with no
`terraform-provider-tfe` equivalent.

## Example Usage

```hcl
data "stackweaver_run_placement" "latest" {
  run_id = "run-0123456789abcdef"
}

output "driver" {
  value = data.stackweaver_run_placement.latest.driver
}
```

## Argument Reference

* `run_id` - (Required) ID of the run.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The run's ID.
* `attempt` - Attempt number of the placement.
* `driver` - Driver that placed the run: in-process, container or Kubernetes.
* `placement_id` - ID the driver gave the placed executor.
* `image` - Image the run ran in.
* `image_digest` - Digest of that image.
* `image_level` - Level the image setting came from.
* `identity_binding_id` - Identity binding the run ran with. Null when none applies.
* `node` - Node the run ran on.
* `queue_reason` - Why a run waiting on a hosted pool has not started, empty otherwise.
* `queue_cap` - The hosted pool's concurrency cap, `0` for unlimited. Null off a hosted pool.
* `queue_in_flight` - Work in flight on the hosted pool. Null off a hosted pool.
* `queue_position` - Place in the hosted pool's queue, `1` for the next to start. Null off a hosted
  pool or when the run is not waiting.
* `provider_lock` - Which providers the run used, held against the committed lock file. Null for a run without a record,
  such as one whose plan has not started, and when the Stackweaver server does not keep one.
  * `mode` - Provider lock mode of the run: `update` or `readonly`.
  * `level` - Level that decided the mode: `deployment`, `organization`, `project` or `workspace`.
  * `lock_file_sha256` - SHA-256 of the committed `.terraform.lock.hcl`. Null when there is none.
  * `lock_file_present` - Whether the configuration has a lock file. Null when Stackweaver could not tell.
  * `plan` and `apply` - What each phase reported. Null until it has.
    * `covered` - Whether the committed lock file records every provider version of the phase. Null when not known.
    * `providers` - List of the providers, each with `source_address`, `version`, `hashes`, `installed`,
      `configured_source` (`cache`, `mirror`, `registry` or `unknown`) and `in_committed_lock`.
