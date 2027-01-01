---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_platform_settings"
subcategory: "Platform"
description: |-
  Reads the platform settings: the organization creation policy and the deployment settings.
---

# Data Source: stackweaver_platform_settings

Use this data source to read the platform settings: who may create organizations, and the settings
the operator configures for the whole installation, such as the allowed image registries, default
limits and the mirrors jobs use. The deployment settings are read-only through the API. This is a
native Stackweaver data source with no `terraform-provider-tfe` equivalent.

Mirror secrets never reach the state. A Galaxy server token and the extra CA certificates appear only
as whether they are set, and proxy URLs carry no user information.

## Example Usage

```hcl
data "stackweaver_platform_settings" "this" {}

output "run_timeout" {
  value = data.stackweaver_platform_settings.this.deployment.run_timeout_default
}

output "uses_mirror" {
  value = data.stackweaver_platform_settings.this.deployment.mirror != null
}
```

## Argument Reference

This data source does not require any arguments.

## Attributes Reference

The following attributes are exported:

* `id` - Always `platform-settings`.
* `organization_creation` - Who may create organizations: `everyone` or `platform-admins`.
* `deployment` - The deployment settings, documented below.

The `deployment` block contains:

* `images_allowed_registries` - Registries job images may come from.
* `hosted_default_max_concurrent_jobs` - Default concurrency cap of an organization's hosted
  capacity, `0` for unlimited.
* `provider_lock_mode_default` - Provider lock mode of a workspace when its organization, its project and itself set none: `update` or `readonly`. Null when the Stackweaver server does not report it.
* `run_timeout_default` - Default run timeout in seconds.
* `sync_timeout` - Timeout of a sync in seconds.
* `job_log_max_bytes` - Largest job log kept, in bytes.
* `cache_size_limit` - Size limit of the cache, in bytes.
* `registry_storage_limit` - Default registry storage limit of an organization when it sets none, in bytes. Needs Stackweaver 5.193.0 or later; null when the server does not report it.
* `registry_max_concurrent_publishes` - Maximum registry publishes one API replica handles at once. Needs Stackweaver 5.193.0 or later; null when the server does not report it.
* `registry_max_concurrent_publishes_per_organization` - Maximum registry publishes of one organization one API replica handles at once. Needs Stackweaver 5.193.0 or later; null when the server does not report it.
* `storage_quota` - Default storage quota of an organization that sets none, in bytes. `0` means the installation has no default quota. The operator sets it with the `STORAGE_QUOTA` environment variable of the API. Needs Stackweaver 5.207.0 or later; null when the server does not report it.
* `runner_rate_limit` - Request budget of a launcher on the runner control plane, with `rps` and
  `burst`.
* `job_rate_limit` - Request budget of a job on the runner control plane, with `rps` and `burst`.
* `mirror` - Mirrors and proxies jobs use, documented below. Null when the deployment configures
  none, so jobs use the public upstreams.

The `mirror` block contains:

* `tofu_releases_url` - Mirror of the OpenTofu releases.
* `tofu_version_index_url` - Mirror of the OpenTofu version index.
* `provider_network_mirror` - Provider network mirror.
* `galaxy_servers` - Galaxy servers, in order. Each element contains `name`, `url` and `has_token`,
  whether the server has a token.
* `pip_index_url` - Python package index.
* `pip_trusted_host` - Trusted host of the Python package index.
* `http_proxy` - HTTP proxy of jobs.
* `https_proxy` - HTTPS proxy of jobs.
* `no_proxy` - Hosts jobs reach without the proxy.
* `has_ca_certificates` - Whether jobs trust extra CA certificates.
