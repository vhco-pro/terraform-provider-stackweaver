<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_credential_type
tfe_alias: n/a
kind: data-source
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

**Native data source - no TFE equivalent.** Reads a credential type by name within an organization.

## Client approach

`native-client`. `AnsibleCredentialTypesService.List` in `internal/stackweaver/ansible_credential_type.go`,
every page.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Required | - | - | no | organization name |
| `name` | string | Required | - | - | no | the type's name |
| `id` | string | Computed | - | - | no | |
| `description` | string | Computed | - | - | no | |
| `inputs` | string | Computed | - | - | no | a JSON object, as `jsonencode` writes it |
| `injectors` | string | Computed | - | - | no | the same |
| `credential_count` | number | Computed | - | - | no | how many credentials use the type |

## Acceptance

Read beside the resource in `TestAccStackweaverAnsibleCredentialType_basic`.
