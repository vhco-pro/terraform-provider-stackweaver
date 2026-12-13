<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_agent_pool_jit_token
tfe_alias: n/a
kind: ephemeral-resource
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + backend/internal/api/v2/handlers/agent_pools.go)
---
# stackweaver_agent_pool_jit_token

**Native ephemeral resource - no TFE equivalent.** Mints a just-in-time launcher registration token
for an agent pool. The token registers one launcher once (the single-job launcher an operator starts
per job) and expires after its lifetime. Registered as `stackweaver_agent_pool_jit_token` only (no
`tfe_` alias).

## Client approach

`native-client`. `RunnerSettingsService.CreateJITToken` in `internal/stackweaver/runner_settings.go`;
the ephemeral resource is `internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token.go`,
following the framework pattern of the existing ephemeral agent token.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `agent_pool_id` | string | Required | - | - | no | |
| `expires_in` | int | Optional | - | API default (600 seconds) | no | plan-time `Between(1, 3600)` |
| `token` | string | Computed | - | - | yes | |
| `expires_at` | string | Computed | - | - | no | RFC 3339 |

## Wire contract

- **Open:** `POST /agent-pools/:id/jit-token` with
  `{"data":{"attributes":{"expires-in":N},"type":"agent-jit-tokens"}}` when `expires_in` is set, and
  no body otherwise. The response document (type `agent-jit-tokens`) carries `token` and
  `expires-at`. Each open mints a new token; nothing is stored in state.
- **Authorization**, by credential type (`JITToken`, `authorizeQueueDepth` and `jitOwner` in
  `backend/internal/api/v2/handlers/agent_pools.go`, `registrationKeyVerdict` in `runner_agent.go`,
  at `70610744d`): a user's credential (session or unrestricted API key) needs permission to manage
  the organization's agent pools ("You do not have permission to manage agent pools"); a scoped
  organization API key needs `runner:register` on the pool's organization and an owner who may manage
  its agent pools ("the owner of this key may not manage the organization's agent pools, ..."); an
  agent token must belong to the pool, and the user it belongs to must also manage the organization's
  agent pools; a just-in-time token cannot mint another ("a just-in-time token cannot mint another").
  The API's 403 sentence reaches the diagnostic unchanged.

## Acceptance criteria (these ARE the test)

1. `expires_in` accepts 1 and 3600 and refuses 0 and 3601 at plan; `token` is sensitive.
2. A `terraform_data` provisioner receives the token through an ephemeral reference and starts
   `stackweaver-launcher --single` with it; the launcher registers and appears in the
   organization's runners.
3. A second launcher started with the same token is refused.
4. `terraform show -json` holds no `stackweaver_agent_pool_jit_token` entry and does not contain the
   token value.

## Runtime criterion

A launcher registers with the pool once with the token. Proven by acceptance criteria 2 and 3.

## Docs + example

- Provider docs page: `website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown`.

## Divergences from upstream / TFE

Native ephemeral resource - no TFE equivalent.
