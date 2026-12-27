---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_credential_type"
subcategory: "Ansible"
description: |-
  Manages an Ansible credential type of an organization.
---

# stackweaver_ansible_credential_type

Manages a custom Ansible credential type: the fields a credential of the type has, and how their
values reach a job, as environment variables, extra variables and files. The two documents have the
format of AWX, so the inputs and injectors of an AWX credential type can be used as they are.

This is a native Stackweaver resource with no Terraform Enterprise equivalent. It needs Stackweaver 5.191.0 or
later.

## Example Usage

```hcl
resource "stackweaver_ansible_credential_type" "monitoring" {
  organization = "my-org-name"
  name         = "Monitoring"

  inputs = jsonencode({
    fields = [
      { id = "url", label = "URL", type = "string" },
      { id = "token", label = "API token", type = "string", secret = true },
      { id = "ca", label = "CA certificate", type = "string", multiline = true },
    ]
    required = ["url", "token"]
  })

  injectors = jsonencode({
    env        = { MONITORING_TOKEN = "{{ token }}", MONITORING_CA_FILE = "{{ tower.filename }}" }
    extra_vars = { monitoring_url = "{{ url }}" }
    file       = { template = "{{ ca }}" }
  })
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization. Changing this forces a new resource.
* `name` - (Required) Name of the credential type, unique within the organization.
* `description` - (Optional) Description of the credential type.
* `inputs` - (Optional) The fields of a credential, as a JSON object with the members `fields` and
  `required`. Everyone who may read the type can read it, so a secret field has no `default` and no
  `choices`. While a credential uses the type, a change of the inputs is refused.
* `injectors` - (Optional) How the values reach a job, as a JSON object with the members `env`,
  `extra_vars` and `file`. The values are Jinja templates, which only the job renders. A type cannot
  set a variable that belongs to the platform or that decides which code a program runs. A change
  counts for the jobs that start after it.

## Attributes Reference

* `id` - The ID of the credential type, for `credential_type_id` of a
  `stackweaver_ansible_credential`.

## Import

Credential types can be imported with the organization and the ID:

```shell
terraform import stackweaver_ansible_credential_type.monitoring my-org-name/<CREDENTIAL TYPE ID>
```
