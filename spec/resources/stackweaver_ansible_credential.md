<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_credential
tfe_alias: n/a
kind: resource
family: ansible
origin: native
backing_api: implemented
client_approach: native-client
status: spec'd
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/ansible_credential.go)
---
# stackweaver_ansible_credential

**Native resource - no TFE equivalent.** Manages an Ansible credential: a named, typed secret bundle
scoped to an organization (optionally narrowed to a project) that job templates, jobs, and inventory
sources attach for host access, vault decryption, or cloud-inventory auth, and that launchers use to
pull run images (`registry`). Supported types: `ssh`, `vault`, `machine-ssh`, `aws`, `azure`, `gcp`,
`vmware`, `registry`. Stackweaver stores all secret material AES-256-GCM encrypted at rest, and
credential CRUD responses never return it. Terraform keeps each sensitive value in state except
`ssh_passphrase`, and an authorized launcher can receive a `registry` credential's password to pull run images (see the secret
pattern below).
Model: `core/models/ansible_credential.go` (`AnsibleCredential`).

## Client approach

`native-client`. Not in `go-tfe`; served by a new `internal/stackweaver` `AnsibleCredentials` service
(List/Create/Read/Update/Delete) calling the Stackweaver Ansible API over HTTP. The endpoint uses a
**JSON:API-shaped envelope** (`{"data":{"type","attributes","relationships"}}`) with **kebab-case**
attribute keys and a `project` relationship - see the handler in
`backend/internal/api/v2/handlers/ansible/credentials.go`. The native client marshals that envelope
(confirm exact keys against the handler at implement time).

## Secret pattern (CRITICAL)

Every secret field on the model is tagged `json:"-"` (`SSHPrivateKey`, `SSHPassphrase`, `Password`,
`VaultPassword`, `BecomePassword`, `AWSAccessKeyID`, `AWSSecretAccessKey`, `AzureClientSecret`,
`GCPServiceAccount`). These are **accepted on write and never returned in credential CRUD responses**. The API instead
surfaces five presence booleans - `has-ssh-private-key`, `has-ssh-passphrase`, `has-password`,
`has-vault-password`, `has-become-password` - and nothing for the AWS/Azure/GCP secrets.

Provider consequences:

- Model each secret as an **`Optional`, `Sensitive`** attribute. Terraform state stores the value the
  practitioner wrote; Stackweaver stores its own copy encrypted (`AnsibleCredential` in
  `core/models/ansible_credential.go`, written by the credential handlers in
  `backend/internal/api/v2/handlers/ansible/credentials.go`). Credential reads never return it, so
  the Read never overwrites the state value; an authorized launcher receives a `registry`
  credential's password to pull run images.
- **Do not reconcile secret values from Read** - there is no wire value to compare against, so the
  provider must not mark the attribute changed just because the API omits it. Track presence via the
  `has_*` computed booleans only.
- `ssh_passphrase` is the exception: it is in no plan and no state. Create sends it. An update sends it with
  a changed `ssh_private_key` (an empty value when the new key has none, since the stored one would not open
  it) and when `ssh_passphrase_version` changes, and never otherwise. `UpgradeState` takes it out of schema
  version 0 state, because Terraform refuses every plan while state holds a value for such an attribute.
- `become_password` is removable: an update sends `""` when state holds one and the plan has none. One that is
  not in state (an import, the UI) stays, since the provider cannot see it.
- Rotating any other secret is a normal in-place update (send the new value); clearing/keeping is
  configuration-driven, since the API gives no way to observe the old value.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string (uuid) | Computed | - | - | no | server-assigned |
| `organization` | string | Required | yes | - | no | org name in the create path; `(organization, name)` unique |
| `project_id` | string (uuid) | Optional+Computed | no | server: the `default` project | no | the one project the credential serves; null when `organization_wide`; updatable in place; left out, it stays |
| `organization_wide` | bool | Optional+Computed | no | `false` | no | `true` sends `relationships.project.data: null`; conflicts with `project_id`; left out, it stays |
| `name` | string | Required | no | - | no | unique within the org |
| `description` | string | Optional+Computed | no | `""` | no | |
| `credential_type` | string | Required | yes | - | no | `ssh`\|`vault`\|`machine-ssh`\|`aws`\|`azure`\|`gcp`\|`vmware`\|`registry`\|`custom`; not in the update request → immutable. No provider-side validator: the API's 400 "Invalid credential type" reaches the diagnostic. A `registry` credential holds a container registry `username` and a password or token in the sensitive `password`; authorized launchers receive it to pull run images, and it never reaches a job |
| `username` | string | Optional+Computed | no | `""` | no | readable |
| `azure_tenant_id` | string | Optional+Computed | no | `""` | no | readable (not a secret) |
| `azure_client_id` | string | Optional+Computed | no | `""` | no | readable (not a secret) |
| `azure_subscription_id` | string | Optional+Computed | no | `""` | no | readable (not a secret); a job receives it as `AZURE_SUBSCRIPTION_ID` and `ARM_SUBSCRIPTION_ID` when set; the API refuses a value that is not a UUID or a credential of another type |
| `ssh_port` | int | Optional | no | - | no | 1 to 65535; `ssh` and `machine-ssh` only; the API's `null` reads as null |
| `ssh_become_user` | string | Optional | no | - | no | not empty; `ssh` and `machine-ssh` only; the API's `""` reads as null |
| `become_method` | string | Optional | no | - | no | one of the API's eleven methods; `ssh` and `machine-ssh` only; the API's `""` reads as null |
| `vault_id` | string | Optional | yes | - | no | 1 to 100 printable ASCII characters without `@`, `;` or a space at either end (plan-time, the API's own rule); `vault` only, refused before a plan on another type; the label of the vault, readable (not a secret); the API refuses to change it, and its `""` reads as null; a template counts an unlabelled vault as `default` |
| `ssh_private_key` | string | Optional | no | - | **yes** | sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it |
| `ssh_passphrase` | string | Optional, write-only | no | - | **yes** | in no plan and no state (Terraform and OpenTofu 1.11 or later); Stackweaver stores it encrypted; `ssh` and `machine-ssh` only |
| `ssh_passphrase_version` | int | Optional | no | - | no | not sent to the API; a change sends `ssh_passphrase` again |
| `password` | string | Optional | no | - | **yes** | sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it; an authorized launcher receives a `registry` credential's password through `GET /api/v2/runner/images/:id/pull-credential` (`GetPullCredential` in `backend/internal/api/v2/handlers/runner_agent_images.go` at `70610744d`) |
| `vault_password` | string | Optional | no | - | **yes** | sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it |
| `become_password` | string | Optional | no | - | **yes** | removing it removes the stored one; sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it |
| `aws_access_key_id` | string | Optional | no | - | **yes** | sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it; no `has_*` presence attribute |
| `aws_secret_access_key` | string | Optional | no | - | **yes** | sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it; no `has_*` presence attribute |
| `azure_client_secret` | string | Optional | no | - | **yes** | sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it; no `has_*` presence attribute |
| `gcp_service_account` | string | Optional | no | - | **yes** | sensitive; kept in Terraform state; Stackweaver stores it encrypted and credential reads never return it; no `has_*` presence attribute |
| `has_ssh_private_key` | bool | Computed | - | - | no | presence readback |
| `credential_type_id` | string | Optional | yes | - | no | the `credential-type` relationship; required by `custom` and refused on any other type |
| `inputs` | map(string) | Optional | no | - | no | values of the fields that are not secret, by field ID; `true` and `false` for a boolean field; an update sends those that changed, and the default or null for one that was removed |
| `secret_inputs` | map(string) | Optional, write-only | no | - | **yes** | in no plan and no state; sent on create and when `secret_inputs_version` changes, with null for each secret field left out |
| `secret_inputs_version` | int | Optional | no | - | no | not sent to the API |
| `has_ssh_passphrase` | bool | Computed | - | - | no | presence readback |
| `has_password` | bool | Computed | - | - | no | presence readback |
| `has_vault_password` | bool | Computed | - | - | no | presence readback |
| `has_become_password` | bool | Computed | - | - | no | presence readback |

Each default is set in the schema, so an argument that is omitted or null plans as its default. Removing
an argument from the configuration therefore resets it. `project_id` and `organization_wide` have no
default and stay as they are. `ssh_port`, `ssh_become_user` and `become_method` are not computed: left out they
are null, and removing one clears it.

## Wire contract

- **Create:** `POST /organizations/:name/ansible/credentials` - attributes: `name`, `description?`,
  `credential-type` (one of the eight types in the schema), `username?`, the nine secret attributes (`ssh-private-key`,
  `ssh-passphrase`, `password`, `vault-password`, `become-password`, `aws-access-key-id`,
  `aws-secret-access-key`, `azure-client-secret`, `gcp-service-account`), `azure-tenant-id?`,
  `azure-client-id?`, `azure-subscription-id?`, `ssh-port?`, `ssh-become-user?`, `become-method?`, `vault-id?`; optional `relationships.project.data.id`. →
  `201`, `type: ansible-credentials`.
- **Read:** `GET /ansible/credentials/:id` - returns readable attrs + `has_*` booleans only; **no
  secret values**.
- **Update:** `PATCH /ansible/credentials/:id` - name/description/username/secrets,
  the connection settings, the key and the passphrase only when they change (`0` and `""` clear a setting, and `""` the become password),
  `azure-tenant-id`, `azure-client-id`, `azure-subscription-id` and the `project` relationship in
  place. Create leaves `azure-subscription-id` out when it is empty; every update sends it, and an
  empty value clears it. `credential-type` is **not** accepted by the update handler → ForceNew. The API
  answers `422` to a changed `vault-id` → ForceNew, and an update never sends it.
- **Delete:** `DELETE /ansible/credentials/:id` → `204`; returns **`409`** if the credential is still
  referenced by a job template, job, or inventory source.
- **JSON:API type:** `ansible-credentials`. Response `relationships` always includes `organization`;
  `project` is always there too, with `data: null` for an organization-wide credential. An earlier
  Stackweaver version leaves it out: `organization_wide = true` then fails after the write, and the state
  records the credential as serving one project. Secret attributes are
  accepted on write and never returned in credential CRUD responses; the launcher pull-credential
  route returns a `registry` credential's password to an authorized launcher.

## Acceptance criteria (these ARE the test)

Concrete, testable. The `implement` pipeline generates the fixture assertions from these.

1. `apply` of `{organization, name, credential_type = "ssh", username, ssh_private_key}` creates the
   credential; `id`, `name`, `credential_type`, `username` round-trip into state.
2. Re-`plan` after apply shows **no drift** - the secret, kept from state, the computed `has_*` and
   omitted connection settings must not produce a perpetual diff.
3. `ssh_private_key` (and every other secret attribute except `ssh_passphrase`) is kept in Terraform state as a sensitive value and
   never appears in the Read response, and `has_ssh_private_key` reads `true` after it was set.
4. Rotating `ssh_private_key` (new value) applies in place; changing `credential_type` or
   `organization` forces recreate.
5. `project_id` can be set/changed in place without recreate, and so can `organization_wide`. A write sends the
   project relationship only when the scope changes.
6. Removing either argument plans no change. A replacement in the same organization that names no project is
   refused at plan when the old credential served another project than `default`, or the whole organization
   (unless `organization_wide = false`). Terraform plans the new object once more at apply without the prior
   scope, so the provider cannot carry the scope over itself.
7. `destroy` removes it; a subsequent `GET /ansible/credentials/:id` returns 404; attempting to
   `destroy` a credential still attached to a job template / inventory source surfaces the `409`.

8. `ssh_port`, `ssh_become_user` and `become_method` are set, changed, removed and read back; `ssh_passphrase`
   is in neither a saved plan nor state, is sent with a new key and when `ssh_passphrase_version` is raised;
   and state written by an earlier provider upgrades without a planned change.
9. Removing `become_password` removes the stored one (`has_become_password` reads `false`), and one that was
   never in state survives an update (`TestAccStackweaverAnsibleCredential_becomePasswordRemoved`).
10. A credential of any other type is created, planned without a change and edited in place without a connection
    setting being sent, and reads the three as null (`TestAccStackweaverAnsibleCredential_otherTypes`).

9. `vault_id` on a `vault` credential is stored, read back after a refresh and an import, and plans no change
   afterwards; changing or removing it plans a replacement, whose scope is planned as for a changed
   `credential_type`; on another type it is refused before a plan.

10. A `custom` credential is written with the `inputs-version` of the type it was checked with, so the API
    refuses it with 409 when the type changed since. A value of a secret field in `inputs`, and a value in
    `secret_inputs` for a field that is not secret, are refused before anything is sent. A field that
    `inputs` leaves out shows in state only when it holds something else than its default; an import
    reads every value and no secret (`TestAccStackweaverAnsibleCredential_custom`, which also searches the
    state file for the secrets).

## Runtime criterion

The credential has real runtime effect: it is decrypted and injected when a job template / job / a
matching inventory source runs (SSH key for host access, vault password for `--vault-id`, AWS/Azure/GCP
secret for a dynamic-inventory sync). Verified: create an `ssh` credential, attach it to a job template
(or a `custom`/cloud inventory source), launch/dry-run, and assert the run authenticates with the
supplied secret. Config-with-real-effect, not dead CRUD.

## Docs + example

- Provider docs page: `docs/resources/ansible_credential.md` - document the type matrix, which secret
  attribute applies to which `credential_type`, and the secret behavior (values are kept in state and never read
  back; use `has_*` to confirm presence).
- Example: `examples/resources/stackweaver_ansible_credential/resource.tf` - a minimal `ssh`
  credential feeding `var.ssh_private_key`, plus a commented `aws` variant.

## Divergences from upstream / TFE

Native resource - no TFE equivalent. **This resource is the intended home for the parked
`tfe_ssh_key`**: a thin TFE-compatible face over the `ssh` credential type can be layered on later
(later scope, not part of this spec). A known gap in the current API: the AWS/Azure/GCP/`azure-
client-secret`/`gcp-service-account` secrets have **no `has_*` presence echo**, so their presence
cannot be observed from Read (rely on state only).
