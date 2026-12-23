<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_git_credential
tfe_alias: n/a
kind: data-source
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

**Native data source - no TFE equivalent.** Reads a Git credential by name within an organization.
No token or private key is ever read.

## Client approach

`native-client`. `GitCredentialsService.List` in `internal/stackweaver/git_credential.go`;
`findGitCredential` in `internal/provider/data_source_stackweaver_git_credential.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Required | - | - | no | organization name |
| `name` | string | Required | - | - | no | the credential's name |
| `id` | string | Computed | - | - | no | |
| `kind` | string | Computed | - | - | no | |
| `host` | string | Computed | - | - | no | `""` reads as null |
| `path_prefix` | string | Computed | - | - | no | `""` reads as null |
| `username` | string | Computed | - | - | no | `""` reads as null |
| `known_hosts` | string | Computed | - | - | no | `""` reads as null |
| `global` | bool | Computed | - | - | no | |
| `vcs_connection_id` | string | Computed | - | - | no | null without a connection |
| `workspace_ids` | set(string) | Computed | - | - | no | empty set without grants |
| `project_ids` | set(string) | Computed | - | - | no | empty set without grants |
| `secret_set` | bool | Computed | - | - | no | |

## Wire contract

- **By name:** every page of `GET /organizations/:name/git-credentials` at `page[size]=100`, filtered
  by name, which is unique per organization. No match is "organization %q has no Git credential named
  %q".
- **JSON:API type:** `git-credentials`.

## Acceptance criteria (these ARE the test)

1. Lookup by name returns the resource's attributes and grants, and `secret_set`.

## Runtime criterion

Read-only lookup with no runtime effect.

## Docs + example

- Provider docs page: `website/docs/d/git_credential.html.markdown`.
- Example: `examples/data-sources/stackweaver_git_credential/data-source.tf`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
