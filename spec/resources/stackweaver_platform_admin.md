<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_platform_admin
tfe_alias: n/a
kind: resource
family: platform
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec and plan/features/platform-discovery.md)
---
# stackweaver_platform_admin

**Native resource - no TFE equivalent.** Grants a user the platform administrator role by email and
revokes it on destroy. The platform administrator sits above the organization and manages the whole
installation. An administrator the deployment declares (`STACKWEAVER_PLATFORM_ADMINS`, or the
bootstrap administrator) cannot be managed. Registered only as `stackweaver_platform_admin`.

## Client approach

`native-client`. `PlatformService` in `internal/stackweaver/platform.go`: `LookupAdminUser`,
`ReadAdmin`, `GrantAdmin`, `RevokeAdmin`. Admin routes go through `Client.platformAdminDo`, which keeps a 404's
detail: a 404 without detail is the API's refusal of a caller without the role and becomes
`ErrPlatformAdminTokenRequired`; a 404 with detail is an administrator's answer and is reported as
the API's error.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `email` | string | Required | when it is another user's | - | no | one full address, validated at plan; `ModifyPlan` replaces the resource unless the new address is the managed user's own; a plan modifier keeps the prior value when the configured one matches it case-insensitively, so letter case never plans a replacement |
| `id` | string | Computed | - | - | no | the user's id |
| `user_id` | string | Computed | - | - | no | the user's id |
| `declared` | bool | Computed | - | - | no | true only when the deployment started declaring a managed user |

## Wire contract

- **Lookup:** `GET /admin/users?q=<email>` (case-insensitive match; one full address or 400).
- **Plan:** when `email` is known, `ModifyPlan` looks the user up on create: a declared user and an
  unknown user are plan errors; a token without the role fails at plan with the missing-token error.
  When `email` is unknown at plan time, create performs the same checks. A different address on
  an existing resource gets the same check at plan, before the managed user's role is revoked, and its
  error names that user's address in state. The managed user's own new address updates in place. An
  email unknown at plan is refused on an existing resource, because it could be that address, which
  needs no replacement. Terraform plans a replacement a second time without the prior state. The first
  call hands the managed user's id over in private state, and the second refuses a replacement for the same
  user while that user has the role: a destroy that runs first could revoke the role of the token in use.
- **Create:** lookup, refuse a declared user and any user but the one the plan named in `user_id`, then `POST /admin/users/:id/actions/grant_admin`; 400
  "User is already an administrator." counts as success.
- **Read:** by `user_id`, found in `GET /admin/users?filter[admin]=true`, every page. The
  listing pages by offset and can miss a user while it changes, so a user it lacks counts as gone only
  when the listing holds fewer users than a page (100), or when a lookup of the address in state answers
  the same user without the role. Otherwise the read fails and keeps the resource. A changed
  address is written to `email`; a different letter case is not. After an import, which knows only the
  address, the user is looked up by it. A vanished user or a former administrator is removed from
  state; a managed user who became declared stays with `declared = true` and a warning.
- **Delete:** `POST /admin/users/:id/actions/revoke_admin`; 400 "User is not an administrator." counts
  as success; 422 for a declared administrator removes the resource from state with a warning. A user
  whom the same provider run granted the role keeps it, with a warning and no request: the revoke is then
  the old half of a tainted resource replaced with `create_before_destroy`, which the plan cannot tell from
  a new resource. Not handled: an apply that stops between the two halves, halves that use different
  provider configurations, and a tainted resource replaced destroy-first with that user's own token. The
  user then loses the role until an apply with a token that still has it.
- **Import:** by email.
- **JSON:API type:** `users`, attributes `email`, `username`, `is-admin`, `platform-admin-declared`.
- **Token:** a user token minted with the platform administrator checkbox. Every other caller gets a
  bare 404 "Not Found" with no detail on every admin route.

## Acceptance criteria (these ARE the test)

1. With a platform administrator token, apply grants the second user the role, read through the API.
2. Re-plan with the email upper-cased shows no change.
3. Import by email round-trips.
4. Destroy revokes the role, read through the API.
5. A declared administrator's email fails at plan with an error saying the deployment declares them.
6. A token of a user who is not a platform administrator fails at plan with the missing-token error.
7. Unit tests: create on an existing administrator succeeds; delete on a non-administrator succeeds;
   a declared user fails at plan and, with an email unknown at plan time, at create; a detail-less 404
   maps to the missing-token error; a 422 on delete removes with a warning; a now-declared user is kept
   with `declared = true`; a user whose address changed is kept with the new address, whoever has the
   old one, and a former administrator is removed even when another administrator has the address; a
   replacement with an unknown address fails at plan.

## Runtime criterion

The granted user can act as a platform administrator; destroy takes the role away
(`TestAccStackweaverPlatformAdmin_basic` reads `is-admin` through the API after apply and destroy).

## Docs + example

- Provider docs page: `website/docs/r/platform_admin.html.markdown`.
- Example: a `stackweaver_platform_admin` with `email`, under a provider configured with a platform
  administrator token.

## Divergences from upstream / TFE

Native resource - no TFE equivalent. Minting the platform administrator token is interactive only and
out of scope.
