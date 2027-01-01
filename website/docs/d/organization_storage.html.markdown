---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_organization_storage"
subcategory: "Platform"
description: |-
  Reads how much an organization stores and the storage quota in effect.
---

# Data Source: stackweaver_organization_storage

Use this data source to read how much an organization stores, split into six kinds, and the storage
quota in effect. This is a native Stackweaver data source with no `terraform-provider-tfe`
equivalent. It is read-only and has no import.

This data source needs Stackweaver 5.207.0 or later. Against an older API, reading it fails with a
404 error.

The figures are those of the last measurement. Stackweaver measures every organization every hour,
and a run or configuration version counts from a day after it ends.

## Who may read it

Any member of the organization may read it with a user token. An organization token may also read it.
Team and project tokens are refused.

## Example Usage

```hcl
data "stackweaver_organization_storage" "this" {
  organization = "my-org"
}

check "storage_quota" {
  assert {
    condition     = !data.stackweaver_organization_storage.this.over_quota
    error_message = "The organization is at or over its storage quota."
  }
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Optional) Name of the organization. Defaults to the provider's organization.

## Attributes Reference

In addition to the argument above, the following attributes are exported:

* `id` - The organization's name.
* `state_bytes` - Bytes of state versions.
* `configuration_bytes` - Bytes of configuration versions.
* `logs_bytes` - Bytes of the logs of runs.
* `artifacts_bytes` - Bytes of plan files, other run files and published playbook snapshots.
* `cache_bytes` - Bytes of the organization's cache.
* `registry_bytes` - Bytes of modules and providers in the private registry, including files awaiting
  removal.
* `total_bytes` - Sum of the six kinds, in bytes.
* `measured_at` - Time of the last measurement, in RFC 3339 and UTC. Null before the first
  measurement.
* `complete` - Whether the last measurement knew the size of everything it counted. The figures are
  too low while this is `false`.
* `unsized_count` - Number of stored items whose size is not known yet and which the figures leave
  out.
* `storage_quota` - Storage quota in effect, in bytes. Null when there is none.
* `storage_quota_level` - Where the quota in effect comes from: `organization`, `deployment` or
  `none`.
* `over_quota` - Whether the organization is at or over its quota. The API then refuses new
  configuration versions and registry publishes.
* `cache_size_limit` - Size limit of the organization's cache, in bytes. Null when the API reports
  none.
* `registry_storage_limit` - Registry storage limit in effect, in bytes.

To set an organization's quota, use
[`stackweaver_admin_organization_settings`](../r/admin_organization_settings.html).
