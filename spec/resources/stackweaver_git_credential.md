<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_git_credential
tfe_alias: n/a
kind: resource
family: vcs
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + Stackweaver's private Git module credentials feature document)
---
# stackweaver_git_credential

**Native resource - no TFE equivalent.** A Git credential is what Stackweaver's OpenTofu runs fetch
private Git module sources with: a GitHub App connection that mints a token per repository
(`github-app`), a stored HTTPS token (`https-token`) or a stored SSH private key (`ssh-key`). It is
granted to the whole organization (`global`), to projects or to workspaces. The forked `tfe_ssh_key`
works on the same records through the TFE `ssh-keys` routes.
Registered as `stackweaver_git_credential` only (no `tfe_` alias).

## Client approach

`native-client`. Served by `GitCredentialsService` in `internal/stackweaver/git_credential.go`
(List, Create, Read, Update, Delete and the grant writes), a framework resource in
`internal/provider/resource_stackweaver_git_credential.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | server id (`gitcred-...`, or `sshkey-...` for `ssh-key`) |
| `organization` | string | Required | yes | - | no | organization name; read from the `organization` relationship, so import needs only the id |
| `name` | string | Required | no | - | no | unique per organization; trimmed value (plan-time) |
| `kind` | string | Required | yes | - | no | `github-app`, `https-token` or `ssh-key` |
| `host` | string | Optional+Computed | no | kind's | no | lower-case host with optional port (plan-time); required for `https-token`; only `github.com` for `github-app`, planned when unset; unset for `ssh-key` serves any pinned host; removal sends `""` |
| `path_prefix` | string | Optional | no | - | no | whole path segments; no surrounding slash or whitespace (plan-time); `ssh-key` needs `host` with it; removal sends `""` |
| `username` | string | Optional+Computed | no | `git` for `https-token` | no | `https-token` only |
| `token` | string | Optional | no | - | yes | `https-token` only and required for it; write-only: never read back, state keeps the configured value; sent on create and when the configured value changes; removal from the configuration sends nothing |
| `private_key` | string | Optional | no | - | yes | `ssh-key` only and required for it; write-only like `token`; unencrypted OpenSSH or PEM |
| `known_hosts` | string | Optional | no | - | no | `ssh-key` only; OpenSSH `known_hosts` lines; removal sends `""` |
| `global` | bool | Optional+Computed | no | `false` | no | granted to every workspace of the organization |
| `vcs_connection_id` | string | Optional | no | - | no | `github-app` only and required for it; canonical lowercase UUID (plan-time); removal sends a null relationship |
| `workspace_ids` | set(string) | Optional | no | - | no | authoritative workspace grants |
| `project_ids` | set(string) | Optional | no | - | no | authoritative project grants; canonical lowercase UUIDs (plan-time) |
| `secret_set` | bool | Computed | - | - | no | whether a token or private key is stored |

The kind rules (which attributes a kind needs or refuses) are checked at plan when the kind is known,
with the API's wording.

## Wire contract

- **Create:** `POST /organizations/:name/git-credentials` with every configured attribute and, when
  set, the `vcs-connection`, `workspaces` and `projects` relationships, in one request.
- **Read:** `GET /git-credentials/:id`. 404 removes the resource from state. The response never
  carries `token` or `private-key`.
- **Update:** `PATCH /git-credentials/:id` with only the changed attributes (no request when nothing
  changed); `PATCH` ignores grant relationships. Then the grant diff, in this order: `POST` and
  `DELETE /git-credentials/:id/relationships/workspaces`, `POST` and `DELETE
  .../relationships/projects`, each with `{"data":[{"type":"workspaces","id":"ws-..."}]}` (projects:
  type `projects`, id the project UUID), and only when the list is not empty. Then a `GET` for the
  state.
- **Delete:** `DELETE /git-credentials/:id`; a 404 counts as deleted.
- **Errors:** a 422's detail `data.attributes.<field>: ...` (or `data.relationships.vcs-connection:
  ...`) is reported on the matching attribute, unchanged.
- **JSON:API type:** `git-credentials`.
- **Import:** by id; `organization` comes from the `organization` relationship; `token` and
  `private_key` import as null.

## Acceptance criteria (these ARE the test)

1. An `https-token` credential with a workspace and a project grant applies; the API reports
   `secret-set` and returns no token; a rename, token rotation, `global` change and moved grants apply
   in place; `ImportStateVerify` passes ignoring `token`; the data source finds it by name; removing
   every grant revokes it through the API.
2. An `ssh-key` credential with a pinned host key and a workspace grant applies; a key rotation that
   also clears `host` applies in place; `ImportStateVerify` passes ignoring `private_key`.
3. A `github-app` credential on the GitHub App connection `STACKWEAVER_ACC_VCS_CONNECTION_ID` applies
   with host `github.com` and no stored secret; a path prefix change applies in place;
   `ImportStateVerify` passes.
4. `destroy` removes every credential: `GET /git-credentials/:id` answers 404.

Unit tests against a fake of the routes (`resource_stackweaver_git_credential_test.go`) cover create,
read, update with grant diffing, a no-op update, import and delete for each kind, removals, kind rules
and the attribute a 422 names.

## Runtime criterion

A run in a granted workspace fetches a private module with the credential. That belongs to
Stackweaver's executor and broker; the provider's tests prove the configuration.

## Docs + example

- Provider docs page: `website/docs/r/git_credential.html.markdown`.
- Example: `examples/resources/stackweaver_git_credential/resource.tf`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent. The TFE surface over the same records is the forked
`tfe_ssh_key` and `tfe_workspace.ssh_key_id`.
