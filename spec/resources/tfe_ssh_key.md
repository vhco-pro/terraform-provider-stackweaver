<!-- Copyright (c) HashiCorp, Inc. (upstream schema) / VH & Co BV (Stackweaver spec). SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ssh_key
tfe_alias: tfe_ssh_key
kind: resource
family: vcs
origin: forked
backing_api: implemented
client_approach: go-tfe-clean
status: implemented
upstream_file: internal/provider/resource_tfe_ssh_key.go
go_tfe_type: SSHKey
compat_doc: docs/internal/tfe-compatibility/README.md (SSH Keys)
---
# stackweaver_ssh_key

Manages an organization SSH key: a named private key that workspaces use to fetch private Git module
sources. On Stackweaver an SSH key is an organization Git credential of the `ssh-key` kind (the records
`stackweaver_git_credential` also manages), and TFE's `ssh-keys` API is served over those records, so a
key created here can be assigned to a workspace through `tfe_workspace.ssh_key_id`.

## Client approach

`go-tfe-clean`. The upstream resource (plugin framework, `internal/provider/resource_tfe_ssh_key.go`)
drives `go-tfe`'s `SSHKeys.Create/Read/Update/Delete` and the stock `SSHKey` JSON:API shape
(`ssh-keys`, attributes `name` and the write-only `value`). Stackweaver answers that shape unchanged, so
no wrapper. Workspace assignment stays in the forked `tfe_workspace` (`Workspaces.AssignSSHKey` and
`UnassignSSHKey`), which needs no change.

Two provider-side Stackweaver deltas, neither of which changes the wire:

- `ImportState` (upstream has none): the import ID is the key's id, or `<ORGANIZATION>/<KEY ID>` for a
  key outside the provider's organization.
- `ModifyPlan` calls `modifyPlanForDefaultOrganizationChange`, as the sibling framework resources do.
  Without it, any change to a key that takes the provider's organization plans `organization` as
  unknown, and its `RequiresReplace` turns a rename into a replacement.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | `ssh-keys` id (`sshkey-...`) |
| `name` | string | Required | no | - | no | updated in place |
| `organization` | string | Optional+Computed | yes | provider organization | no | |
| `key` | string | Optional | no | - | **yes** | the private key text; kept in state as configured, never read back; conflicts with `key_wo`; one of `key` or `key_wo` is required |
| `key_wo` | string | Optional (write-only) | no | - | **yes** | the private key, never written to state; requires `key_wo_version` |
| `key_wo_version` | int64 | Optional | yes | - | no | changing it recreates the key with the new `key_wo` |

## Wire contract

- **Create:** `SSHKeys.Create(org, SSHKeyCreateOptions{Name, Value})` → `POST /organizations/:org/ssh-keys`.
  `value` must parse as a private key without a passphrase; anything else is refused with 422. The
  response carries only `name`.
- **Read:** `SSHKeys.Read(id)` → `GET /ssh-keys/:id`; `List` → `GET /organizations/:org/ssh-keys`.
- **Update:** `SSHKeys.Update(id, SSHKeyUpdateOptions{Name})` → `PATCH /ssh-keys/:id` (name only; the
  resource never resends the key).
- **Delete:** `SSHKeys.Delete(id)` → `DELETE /ssh-keys/:id`.
- **Assignment (via `tfe_workspace`):** `PATCH /workspaces/:id/relationships/ssh-key` with
  `data.attributes.id` assigns and `null` unassigns; it needs workspace admin plus manage VCS settings.
  The workspace payload carries `relationships.ssh-key` only while a key is assigned.
- **JSON:API type:** `ssh-keys`. `value` is write-only and never returned.

## Acceptance criteria (these ARE the test)

Fixture: `test/fixtures/tfe_ssh_key/run.sh`, check IDs `R<n>`.

1. `apply` with a freshly generated ed25519 private key creates the key; `id` is set, `organization` is
   the provider's, and the API reads it back by id with the configured `name` and lists it in the
   organization.
2. Re-`plan` after apply shows **no drift**.
3. The key is never read back: the API response attributes are exactly `name`; state holds `key` exactly
   as configured, as upstream does, and nothing else derived from it (`key_wo` and `key_wo_version` are
   null). With `key_wo` and `key_wo_version` set instead, state holds no key and the private key appears
   nowhere in the state file.
4. Changing `name` is an **in-place update**: the id is unchanged, the API reads the new name, and a
   re-`plan` shows no drift.
5. Import by id reads `id`, `name` and `organization`, with no `key` in state. The first plan after the
   import is an in-place update, never a replacement (it only writes the configured `key` to state), and
   after applying it a re-`plan` shows no drift. Import by `<organization>/<id>` reads the same key.
6. Setting `tfe_workspace.ssh_key_id` to the key's id is an in-place workspace update; `ssh_key_id`
   round-trips into state, the workspace payload's `relationships.ssh-key` names the key (it was absent
   before), and a re-`plan` shows no drift.
7. Removing `ssh_key_id` is an in-place workspace update; `ssh_key_id` is empty in state, the workspace
   payload drops `relationships.ssh-key`, the key itself still exists, and a re-`plan` shows no drift.
8. The same resource under the `tfe_ssh_key` name applies, re-plans clean and is gone after `destroy`
   (404).
9. `destroy` removes the key; `GET /ssh-keys/:id` returns 404 and the organization no longer lists it.
10. A `key` that is not a private key (the upstream acceptance tests' placeholder `SSH-KEY-CONTENT`)
    fails the apply; the API refuses that value with 422, and nothing is created.

## Runtime criterion

An assigned key is the workspace's SSH key: the workspace payload names it in `relationships.ssh-key`
(fixture check `RT`). Serving the key to `tofu init` for a private Git module over SSH is the Stackweaver
API's behavior, proven by its private Git module credentials feature against a worktree slot, not by this
provider fixture.

## Docs + example

- Provider docs page: `website/docs/r/ssh_key.html.markdown` - `name`, `organization`, `key` or `key_wo`
  with `key_wo_version`, computed `id`, import by id or `<organization>/<id>`, that the key must be an
  unencrypted private key, and its example: a key read with `file()` and assigned to a workspace
  through `ssh_key_id`.
- Example: in the docs page; like the other forked resources, no `examples/` directory.

## Divergences from upstream / TFE

- **Value validation.** Stackweaver refuses a value that does not parse as a private key without a
  passphrase (422); TFE stores any text. The upstream `TestAccTFESSHKey*` tests send the placeholder
  `SSH-KEY-CONTENT` and therefore fail against Stackweaver; they stay in the tree as the backport net,
  and this spec's fixture is the gate.
- **Changing `key` does not rotate the key** (kept from upstream and TFE): the update API takes only
  `name`, so the change reaches state only. Rotation is `key_wo` with a raised `key_wo_version`, which
  replaces the key; the docs page says so.
- **Import** is a Stackweaver extra; upstream cannot import an SSH key.
- **Rename in place** with the provider's default organization works here; upstream plans a replacement
  in that case (see Client approach).
- A key created through this API has no host or known hosts of its own, so Stackweaver serves it only for
  the pinned public Git hosts. Host-limited keys are managed with `stackweaver_git_credential`.
