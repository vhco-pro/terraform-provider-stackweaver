---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_credential_type"
subcategory: "Ansible"
description: |-
  Reads an Ansible credential type by name within an organization.
---

# Data Source: stackweaver_ansible_credential_type

Use this data source to read a custom Ansible credential type by its name within an organization. A
credential type holds no secret.

This is a native Stackweaver data source with no Terraform Enterprise equivalent. It needs Stackweaver 5.191.0
or later.

## Example Usage

```hcl
data "stackweaver_ansible_credential_type" "monitoring" {
  organization = "my-org-name"
  name         = "Monitoring"
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization to find the credential type in.
* `name` - (Required) Name of the credential type.

## Attributes Reference

* `id` - The ID of the credential type.
* `description` - The description.
* `inputs` - The fields of a credential, as a JSON object.
* `injectors` - How the values reach a job, as a JSON object.
* `credential_count` - How many credentials use the type. While any does, its inputs cannot change
  and it cannot be deleted.
