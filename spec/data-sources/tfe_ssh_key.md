<!-- Copyright (c) HashiCorp, Inc. (upstream schema) / VH & Co BV (Stackweaver spec). SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ssh_key
tfe_alias: tfe_ssh_key
kind: data-source
family: vcs
origin: forked
backing_api: implemented
client_approach: go-tfe-clean
status: implemented
upstream_file: internal/provider/data_source_ssh_key.go
go_tfe_type: SSHKey
compat_doc: docs/internal/tfe-compatibility/README.md (SSH Keys data source row)
---
# stackweaver_ssh_key

Finds an organization SSH key by name and exposes its id, for example to set
`tfe_workspace.ssh_key_id` on a key managed elsewhere. It never reads the private key.

## Client approach

`go-tfe-clean`. The upstream SDKv2 data source (`internal/provider/data_source_ssh_key.go`) pages
through `SSHKeys.List` and matches on `name`. Stackweaver's `GET /organizations/:org/ssh-keys` returns
the stock `ssh-keys` list with TFE pagination, so no wrapper and no delta.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | the matching key's id |
| `name` | string | Required | - | - | no | exact match |
| `organization` | string | Optional | - | provider organization | no | |

## Wire contract

- **Read:** `SSHKeys.List(org, SSHKeyListOptions{PageNumber})` → `GET /organizations/:org/ssh-keys`,
  following `pagination.next-page` until a name matches.
- **JSON:API type:** `ssh-keys`; each item carries only `name`.

## Acceptance criteria (these ARE the test)

Fixture: `test/fixtures/tfe_ssh_key/run.sh`, check IDs `D<n>`.

1. With `name` set to a key the fixture created, the data source's `id` equals that key's id.
2. The `tfe_ssh_key` data source reads the same id.
3. A name no key in the organization carries fails the read with
   `could not find SSH key <organization>/<name>`.

## Runtime criterion

`CRUD-only`: a read-only lookup with no runtime effect of its own.

## Docs + example

- Provider docs page: `website/docs/d/ssh_key.html.markdown` - `name`, `organization`, computed `id`,
  and its example: find a key by name and assign it to a workspace.
- Example: in the docs page; like the other forked data sources, no `examples/` directory.

## Divergences from upstream / TFE

None.
