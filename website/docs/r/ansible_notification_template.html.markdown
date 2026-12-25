---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_notification_template"
subcategory: "Ansible"
description: |-
  Manages an org-scoped Ansible notification template (channel).
---

# stackweaver_ansible_notification_template

Provides an Ansible notification template - an org-scoped notification channel (AWX-style) that can be
attached to job templates and workflows through a `stackweaver_ansible_notification_attachment`. The
delivery channel is a `webhook`, `email`, or `teams` channel; channel-specific non-secret settings live in
`config`, and the single sensitive value (webhook basic-auth password / SMTP password) is the sensitive
`secret`, which Terraform keeps in state and notification template reads never return.

This is a native Stackweaver resource with no `terraform-provider-tfe` equivalent. The organization is
taken from the provider configuration; it is not an argument on this resource.

## Example Usage

Basic usage - a webhook notification template:

```hcl
provider "stackweaver" {
  hostname     = "stackweaver.example.com"
  token        = var.stackweaver_token
  organization = "my-org"
}

resource "stackweaver_ansible_notification_template" "webhook" {
  name = "ops-webhook"
  type = "webhook"

  config = jsonencode({
    url    = "https://hooks.example.com/ansible"
    method = "POST"
    headers = {
      "X-Source" = "stackweaver"
    }
    username        = "ci"
    skip_tls_verify = false
  })

  # Sensitive: kept in Terraform state, never returned by the API.
  secret = var.webhook_password
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Name of the notification template, unique within the organization.
* `type` - (Required) Delivery channel: `webhook`, `email`, or `teams`. Determines the expected `config`
  keys. Changing this forces a new template.
* `description` - (Optional) A human-readable description of the template.
* `config` - (Optional, Sensitive) Channel-specific settings as a JSON object string (use `jsonencode`).
  Write a number with more digits than a 64-bit float holds as a string: the plan refuses one that
  would be rounded.
  The expected keys depend on `type`:
    * `webhook` - `url`, `method`, `headers` (map), `username`, `skip_tls_verify` (the password goes in
      `secret`).
    * `email` - `host`, `port`, `username`, `from`, `to` (list), `use_tls` (the SMTP password goes in
      `secret`).
    * `teams` - `url`.
* `secret` - (Optional, Sensitive) The channel's single sensitive value (webhook basic-auth password /
  SMTP password). Terraform keeps it in state; Stackweaver stores it encrypted, and notification template
  reads never return it, so a refresh keeps the value from state and Terraform does not report drift on it.
  Removing the argument deletes the stored value. If Stackweaver holds a secret that Terraform does not
  know, for example after an import, the next plan replaces it with yours or deletes it.
  Stackweaver asks for the secret again when the channel's address, username or TLS settings change, and the
  provider then sends the configured one. If you manage the secret in Stackweaver instead, with `secret` in
  `ignore_changes`, make such a change in Stackweaver too.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The notification template ID.

## Import

Stackweaver has no GET-by-id endpoint for notification templates: the resource `Read` resolves the
template by listing the organization's templates and filtering client-side by `id`. A template deleted
out-of-band disappears from the list and is dropped from state on the next refresh. Import by ID still
works, but note that the `secret` cannot be recovered on import and must be re-supplied in
configuration.

Ansible notification templates can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_notification_template.webhook 3f1a9c2e-8b7d-4e6a-9f10-2c5d7e8a1b34
```
