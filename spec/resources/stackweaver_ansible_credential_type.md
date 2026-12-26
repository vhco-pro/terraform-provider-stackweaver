<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_credential_type
tfe_alias: n/a
kind: resource
family: ansible
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + Stackweaver's custom credential types feature document)
---
# stackweaver_ansible_credential_type

**Native resource - no TFE equivalent.** A credential type an organization defines, in the format of
AWX. It holds no secret.

## Client approach

`native-client`. `AnsibleCredentialTypesService` in `internal/stackweaver/ansible_credential_type.go`:
`POST /organizations/:name/ansible/credential-types`, and `GET`, `PATCH` and `DELETE
/ansible/credential-types/:id`, with the type `ansible-credential-types`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | |
| `organization` | string | Required | yes | - | no | organization name |
| `name` | string | Required | - | - | no | 1 to 255 characters |
| `description` | string | Optional+Computed | - | `""` | no | |
| `inputs` | string | Optional+Computed | - | `{}` | no | a JSON object; refused with 409 while a credential uses the type |
| `injectors` | string | Optional+Computed | - | `{}` | no | a JSON object |

State keeps the spelling of a document while the API holds the same JSON. An update sends a document only
when its JSON changed, so another spelling of the inputs of a type in use is no change. Import by
`<organization>/<id>`.

## Acceptance

`TestAccStackweaverAnsibleCredentialType_basic`: create, an empty plan, import, the API's refusal, update,
destroy, and the data source beside it.
