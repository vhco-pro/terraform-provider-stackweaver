<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_pull_secret
tfe_alias: n/a
kind: resource
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/pull_secret.go)
---
# stackweaver_pull_secret

**Native resource - no TFE equivalent.** A pull Secret is Stackweaver's record of the Kubernetes
registry Secret a customer agent pool's jobs pull their run images with. Stackweaver's launcher either
creates that Secret from a registry credential of the organization, or refers to a Secret declared
elsewhere (`reference = true`). The resource manages the record; the provider never manages the
Kubernetes Secret itself.
Registered as `stackweaver_pull_secret` only (no `tfe_` alias).

## Client approach

`native-client`. Served by `PullSecretsService` in `internal/stackweaver/pull_secret.go` (List,
Create, Read, Update, Delete), a framework resource in
`internal/provider/resource_stackweaver_pull_secret.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | server id |
| `agent_pool_id` | string | Required | yes | - | no | the route's pool id; a canonical lowercase UUID (plan-time), as the API returns it; read from the `agent-pool` relationship |
| `name` | string | Required | no | - | no | name in Stackweaver |
| `secret_name` | string | Required | no | - | no | Kubernetes Secret name |
| `registry` | string | Required | no | - | no | registry host |
| `registry_credential_id` | string | Optional | no | - | no | non-empty when set (plan-time); a canonical lowercase UUID (plan-time), as the API returns it; required at plan unless `reference = true`, the API's rule ("a pull Secret Stackweaver creates needs registry-credential-id..."), so a removal applies only with `reference = true`; null stays null; removal sends `""`; a Secret declared outside Stackweaver refuses it (409) |
| `reference` | bool | Optional+Computed | no | `false` | no | removal sends `false` |
| `declared_externally` | bool | Computed | - | - | no | |
| `external_manager` | string | Computed | - | - | no | `""` reads as null |
| `object_present` | bool | Computed | - | - | no | nullable; null until the launcher reports |

## Wire contract

- **Create:** `POST /agent-pools/:id/pull-secrets` with `name`, `secret-name`, `registry`,
  `registry-credential-id?`, `reference`.
- **Read:** `GET /pull-secrets/:id`. 404 removes the resource from state.
- **Trimmed values:** the API trims `name`, `secret-name` and `registry`; a configured value that is
  empty or starts or ends with whitespace fails at plan.
- **Update:** `PATCH /pull-secrets/:id` with only the changed attributes; a removed
  `registry_credential_id` is sent as `""`, a removed `reference` as `false`.
- **Delete:** `DELETE /pull-secrets/:id`; a 404 counts as deleted. It removes the Stackweaver
  record only: a Kubernetes Secret the launcher created stays in the cluster for the operator to
  remove, as a reference-mode one always does (`PullSecretRepository.Delete` in
  `core/repository/pull_secret.go:55-58` at `70610744d`). A record declared outside Stackweaver
  that is not a reference refuses the delete with 409 "the pull Secret is declared outside
  Stackweaver (<manager>); remove it there, or reference it instead" (`pull_secrets.go:321-333`).
- **JSON:API type:** `pull-secrets`. The API's sentences reach the diagnostic unchanged, among them
  "a pull Secret Stackweaver creates needs registry-credential-id, a registry credential; set
  reference to use a Secret declared elsewhere" (422) and the 409 refusing a change to a Secret
  declared outside Stackweaver.
- **Import:** by id; `agent_pool_id` comes from the `agent-pool` relationship.

## Acceptance criteria (these ARE the test)

1. With a registry credential created through the API, `apply` creates a Secret using it; the
   attributes round-trip and a re-`plan` shows no drift.
2. Changing `registry` applies in place; `ImportStateVerify` with the Secret id passes.
3. A `reference = true` Secret without a credential applies.
4. `destroy` removes the Stackweaver pull Secret record: `GET /pull-secrets/:id` answers 404. A
   Kubernetes Secret the launcher created is not managed by the provider and stays in the cluster for
   the operator to remove (see Delete above).

## Runtime criterion

The pool's launcher creates or uses the Kubernetes Secret and its jobs pull their run images with
it. The provider's tests prove the configuration; the runtime effect belongs to the launcher.

## Docs + example

- Provider docs page: `website/docs/r/pull_secret.html.markdown`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent.
