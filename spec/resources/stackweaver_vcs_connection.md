<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_vcs_connection
tfe_alias: n/a
kind: resource
family: vcs
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + Stackweaver's Generic Git connections feature document)
---
# stackweaver_vcs_connection

**Native resource - no TFE equivalent.** A Generic Git connection: a VCS connection to any Git server over
HTTPS or SSH. GitHub and Azure DevOps connections need a browser, so `vcs_provider` takes `git` only.

This resource does not manage a connection's project scope (`organization_scoped` and `project_ids`);
manage that setting with `stackweaver_vcs_connection_scope`.

## Client approach

`native-client`. `VCSGitConnectionsService` in `internal/stackweaver/vcs_git_connection.go`, a framework
resource in `internal/provider/resource_stackweaver_vcs_connection.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization`, `vcs_provider`, `name`, `url`, `auth_method` | string | Required | yes | - | no | The API cannot update these fields in place. A trailing slash is ignored when comparing URLs. `name` is `account_name` on the wire. |
| `username` | string | Optional+Computed | - | `git` on create with `token` | no | Removing it from the configuration keeps the stored value. To restore the default, set `username = "git"`. |
| `token`, `private_key`, `passphrase` | string | Optional | - | - | write-only | sent on create and when `credential_version` changes |
| `credential_version` | int | Optional | - | - | no | Local. Required when setting `generate_key = false` with a private key on an imported SSH connection. |
| `generate_key` | bool | Optional+Computed | `false` to `true` | `false`; null after an import | no | the API stages a generated key on an update, so changing a known `false` to `true` replaces; setting `true` on an imported connection (null in state) does not replace or generate a key and records `true` locally when nothing else changes |
| `known_hosts` | string | Optional+Computed | - | built-in keys of four hosts | no | compared by marker, type and key |
| `ca_certificate` | string | Optional | - | - | no | The configured bundle keeps its spelling on read when the certificates match. Editing the bundle, including a PEM comment, can trigger a connection test. Removal sends null. |
| `test_repository` | string | Optional | - | - | no | Must remain configured unless `generate_key = true`, even when no remote settings change, and required when updating connection settings with `generate_key = true`. The provider omits it when creating a connection that generates its key; changing it alone runs no connection test. |
| `id`, `public_key`, `verified_at` | string | Computed | - | - | no | `verified_at` is null until a test passed |
| `capabilities` | list(string) | Computed | - | - | no | |

## Wire contract

- **Create:** `POST /organizations/:name/vcs-connections` with `provider` `git`. A failed test answers 422 and stores nothing.
- **Read, update, delete:** `GET`, `PATCH`, `DELETE /vcs-connections/:id`. A `PATCH` carries only what changed and `test-repository`.
- **Import:** `<organization>/<id>`, because the API answers the organization's ID and not its name.

## Acceptance criteria (these ARE the test)

1. A token connection with a private authority is created, used by a workspace with trigger patterns, rotated in place, kept when a
   token is refused, found by the data source and imported, with an empty plan after each apply and no secret in
   state (`TestAccStackweaverVCSConnection_token`).
2. An SSH connection with its own key and pinned host keys; replacement by a generated key; and back in place
   (`TestAccStackweaverVCSConnection_sshKey`). After import, a trailing slash in the address keeps the connection.
   The plan requires a test repository when changing host keys and a credential version when supplying a private key
   with `generate_key = false` after import.
3. A public repository without a credential, and a refused test (`TestAccStackweaverVCSConnection_public`).
4. Unit tests cover configuration errors, equivalent spellings, what each update sends and credential redaction in API errors.

## Runtime criterion

A run captured through the connection is proven by Stackweaver's own E2E spec.

## Docs + example

- Provider docs page: `website/docs/r/vcs_connection.html.markdown`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent.
