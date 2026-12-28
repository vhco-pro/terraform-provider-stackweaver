---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_registry_provider_versions"
subcategory: "Registry"
description: |-
  Lists the published versions of a provider in the private registry.
---

# Data Source: stackweaver_registry_provider_versions

Lists the published versions of a provider in an organization's private registry, with each version's stored size in bytes. Needs the Stackweaver release after 5.192.0.

Only members of the organization can read it. This is a native Stackweaver data source with no `terraform-provider-tfe` equivalent.

## Example Usage

```hcl
data "stackweaver_registry_provider_versions" "this" {
  organization = "my-org"
  name         = "example"
}

output "version_sizes" {
  value = { for v in data.stackweaver_registry_provider_versions.this.versions : v.version => v.size_bytes }
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Name of the provider.
* `organization` - (Optional) Name of the organization. Defaults to the provider's organization.
* `registry_name` - (Optional) Whether the provider is `private` or `public`. Defaults to `private`.
* `namespace` - (Optional) Namespace of the provider. Required when `registry_name` is `public`. Omit when `registry_name` is `private`, where it defaults to the organization.

## Attributes Reference

The following attributes are exported:

* `id` - Composite identifier `<organization>/<registry_name>/<namespace>/<name>`.
* `versions` - List of published versions. Each element contains:
  * `id` - Version identifier.
  * `version` - Semantic version string.
  * `key_id` - GPG key ID that signed the version.
  * `protocols` - Terraform plugin protocol versions supported by the release.
  * `shasums_uploaded` - Whether the `SHA256SUMS` file is uploaded.
  * `shasums_sig_uploaded` - Whether the `SHA256SUMS` signature is uploaded.
  * `size_bytes` - Stored size of the version's binaries and checksum files, in bytes. Null when the server does not report it.
  * `created_at` - When the version was created.
  * `updated_at` - When the version was last updated.
