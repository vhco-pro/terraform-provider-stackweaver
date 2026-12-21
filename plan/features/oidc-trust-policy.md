---
status: draft
status_description: "R-3 clean at b5479ea; waiting for the owner's acceptance."
issue: null
goal: "An organization owner can create, change, import and delete the organization's OIDC trust policies with the provider, and any configuration can read a policy's settings by name, matching the Stackweaver API."
covers:
  - internal/stackweaver/oidc_trust_policy.go
  - internal/stackweaver/oidc_trust_policy_test.go
  - internal/provider/resource_stackweaver_oidc_trust_policy.go
  - internal/provider/resource_stackweaver_oidc_trust_policy_test.go
  - internal/provider/data_source_stackweaver_oidc_trust_policy.go
  - internal/provider/data_source_stackweaver_oidc_trust_policy_test.go
  - internal/provider/provider_next.go
  - spec/resources/stackweaver_oidc_trust_policy.md
  - spec/data-sources/stackweaver_oidc_trust_policy.md
  - spec/README.md
  - website/docs/r/oidc_trust_policy.html.markdown
  - website/docs/d/oidc_trust_policy.html.markdown
  - examples/resources/stackweaver_oidc_trust_policy/resource.tf
---

# Plan: OIDC trust policies in the provider

Adds `stackweaver_oidc_trust_policy` as a resource and a data source, the provider surface of
Stackweaver's CI OIDC login feature.

## Context

### Owner summary

Stackweaver's CI OIDC login lets a pipeline on GitHub Actions, GitLab CI, Azure DevOps or another
OIDC issuer exchange its own identity token for a short-lived Stackweaver API token. Which
pipelines may do that, and as which team, is decided by trust policies that the organization's
owners configure. The Stackweaver feature names a provider resource and data source as part of its
scope, and the API rule there is that every setting an organization holds has an API, a UI and a
provider surface.

This feature adds both. The resource manages one policy: its name, description, kind (github,
gitlab, azure-devops or generic), issuer URL, audience, an optional static key set, the claim
conditions, the two confirmation switches (wildcards, privileged team), the team its tokens act
as, the token lifetime and whether it is enabled. The kind cannot change after create, so changing
it replaces the policy. The audience is fixed by the API for every kind except generic; the
provider adds no plan-time rule for it, so a configuration that repeats the fixed value is
accepted and a different one gets the API's refusal at apply. A policy needs at least one condition, which the provider checks at plan; the API refuses at apply a policy that does not pin its kind's identity claim to one value. The policy's service account is read-only. Import takes the policy ID alone,
because the API returns the organization's name with every read.

The data source finds a policy by organization and name, so a configuration that writes pipeline
settings can read its audience and issuer without hard-coding them.

Only organization owners can write policies; any member can read them. The provider passes the
API's refusals through unchanged, including its 422 details that start with the attribute name.
Changing anything but the name or description revokes the policy's live tokens, as the API does;
the resource page says so.

Planned proof: unit tests on the request documents, the schema and the plan checks, and acceptance
tests against a Stackweaver worktree slot running the CI OIDC login branch: create, update,
import, data source read and destroy, with a generic policy and a static key set so the API needs
no issuer on the network. None has run yet. Acceptance authorizes the tasks and the implementation
on a feature branch; the merge stays separate and waits for the Stackweaver API to merge first.

### Background

Stackweaver's API (michielvha/stackweaver branch `feat/ci-oidc-login` at `b637e05bf`) serves the
JSON:API type `oidc-trust-policies` on five routes: list and create under
`/organizations/:name/oidc-trust-policies`, and read, update and delete under
`/oidc-trust-policies/:id` (`backend/internal/api/v2/routes/routes.go:1087-1091`). The attributes
are `name`, `description`, `kind`, `issuer-url`, `audience`, `static-jwks` (string or null),
`conditions` (a list of `{claim, values}`), `allow-wildcards`, `allow-privileged-team`,
`token-lifetime`, `enabled`, `created-at` and `updated-at`; the relationships are `organization`,
`team` and `service-account` (`backend/internal/api/v2/handlers/oidc_trust_policies.go:53-74`). The
organization relationship carries the organization's name, not its UUID (`:125`), unlike run
images, whose import needs `<organization>/<id>` for that reason
(`internal/provider/resource_stackweaver_run_image.go:280-300`).

A create needs a `team` relationship (`oidc_trust_policies.go:336-343`); `enabled` defaults to true
when omitted (`:346-349`); a token lifetime of 0 becomes 3600 seconds
(`backend/internal/services/oidctrust/service.go:239-241`), and the allowed range is 300 to 43200
(`backend/internal/services/oidctrust/policy.go:23-27`, `:142-143`). The update document has no
`kind`, so a kind cannot change (`oidc_trust_policies.go:381-399`); it leaves an absent attribute
unchanged, clears `static-jwks` on null or an empty string (`:426-433`) and changes the team through
the relationship (`:439-450`). For github and gitlab the audience is the organization audience,
for azure-devops it is `api://AzureADTokenExchange`, and a generic policy takes any audience up to
512 characters, defaulting to the organization audience (`policy.go:171-187`,
`service.go:179-195`). A validation error answers 422 with code `invalid-attribute` and a detail
`<attribute>: <reason>` (`oidc_trust_policies.go:516-520`, `policy.go:40`). Writes need an
organization owner and answer 403 otherwise; a caller outside the organization gets 404
(`oidc_trust_policies.go:194-222`). The static key set is stored as sent
(`service.go:90-92`), and a create checks that it parses and holds only public keys
(`backend/internal/services/oidctrust/keys.go:259-277`, `service.go:200-201`).

The provider already has the pattern: a native client service per type under
`internal/stackweaver/` (`internal/stackweaver/run_image.go`), a framework resource and data source
(`internal/provider/resource_stackweaver_run_image.go`,
`internal/provider/data_source_stackweaver_run_image.go`) registered in `provider_next.go:179` and
`:243`, and the client's `APIError` that prints the API's detail
(`internal/stackweaver/client.go:43-60`).

## Scope

In scope:

- `internal/stackweaver/oidc_trust_policy.go`: list, create, read, update and delete of
  `oidc-trust-policies`, with the team relationship on create and update.
- Resource `stackweaver_oidc_trust_policy` with import by ID.
- Data source `stackweaver_oidc_trust_policy` by organization and name.
- The per-resource specs, `spec/README.md`, the website pages and an example.

Out of scope, by name:

- The token exchange: a pipeline performs it, not Terraform (Stackweaver spec, Provider section).
- Listing and revoking a policy's live tokens: an incident action in the UI and API, with no place
  in state (same section).
- `created-at` and `updated-at`: no configuration uses them, and `updated-at` would change state on
  every apply.
- A `tfe_*` alias: Terraform Enterprise has no such API.

Not handled: removing `audience` from a generic policy's configuration keeps the stored audience,
because the API has no way to reset it to the default other than sending the default value; the
docs say to set it explicitly to change it.

## Design

**Client.** `OIDCTrustPoliciesService` follows `RunImagesService`. `OIDCTrustPolicy` holds every
attribute, `TeamID`, `ServiceAccountID` and `Organization` (the name from the relationship).
`OIDCTrustPolicyOptions` uses pointers so an update sends only what changed; `StaticJWKS` is a
nullable value that tells "not sent", null and a value apart, and `Conditions` is a pointer to a
slice so an update sends the list only when it changed. The team goes in `relationships.team.data` as `teams`. `List`
reads every page.

**Resource schema.**

| Argument | Kind | Notes |
| --- | --- | --- |
| `id` | computed | UUID, `UseStateForUnknown` |
| `organization` | required | `RequiresReplace`; read back from the relationship |
| `name` | required | in place |
| `description` | optional | null and `""` are the same; removal sends `""` |
| `kind` | required | `OneOf(github, gitlab, azure-devops, generic)`, `RequiresReplace` |
| `issuer_url` | required | in place |
| `audience` | optional, computed | `UseStateForUnknown`; the API decides: for a kind other than generic it accepts only the fixed audience |
| `static_jwks` | optional | not sensitive (public keys); removal sends null |
| `conditions` | required list of objects `{claim, values}` | `SizeAtLeast(1)`, because the API refuses a policy without its identity claim pinned (`policy.go:233-235`); sent whole when changed |
| `allow_wildcards` | optional, computed | default false |
| `allow_privileged_team` | optional, computed | default false |
| `team_id` | required | in place through the relationship |
| `token_lifetime` | optional, computed | default 3600; `Between(300, 43200)` |
| `enabled` | optional, computed | default true |
| `service_account_id` | computed | `UseStateForUnknown` |

`conditions` is a list nested attribute because the API keeps the order it is given
(`oidc_trust_policies.go:97-103`), so a list reads back without a diff.

**Refusals.** The provider adds no rule the API does not have, apart from the schema's own
types, `OneOf`, `Between` and `SizeAtLeast`. Every other refusal is the API's: the error shows
the API detail, which starts with the attribute's API name.

**Read and import.** A 404 removes the resource from state. Import takes the ID alone and the read
fills every attribute, including `organization`.

**Data source.** Arguments `organization` (optional, the provider's organization when unset) and
`name` (required); every other attribute above is computed. It lists the organization's policies
and fails with "organization %q has no OIDC trust policy %q" when none matches.

**Docs.** The resource page states that changing anything but `name` or `description` revokes the
policy's live tokens, that only owners can write, and that the API must be a Stackweaver release
with CI OIDC login.

## Acceptance Criteria

- [ ] AC-01: A `stackweaver_oidc_trust_policy` of kind generic with a static key set, a condition and a team is created, and its state holds the API's values, including the computed audience, token lifetime, enabled flag and service account.
- [ ] AC-02: Changing the description and a condition updates the policy in place, and the API reads the new values back.
- [ ] AC-03: `terraform import` with the policy ID alone produces state equal to the managed resource's.
- [ ] AC-04: The `stackweaver_oidc_trust_policy` data source returns a policy's attributes by organization and name.
- [ ] AC-05: Destroy deletes the policy, and the API answers 404 for its ID afterwards.
- [ ] AC-06: Changing `kind` plans a replacement, and a configuration without a condition fails at plan.
- [ ] AC-07: The create and update documents carry only the intended attributes: an update sends only changed ones, a removed static key set sends null, a changed condition list is sent whole, and the team goes in the team relationship.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01, AC-02, AC-03, AC-05 | Acceptance `TestAccStackweaverOIDCTrustPolicy_basic` on a worktree slot running Stackweaver `feat/ci-oidc-login`: a throwaway organization and team created by the test's setup through the API and deleted after; create with a generic policy, an RSA public JWK and one condition; update the description and the condition values; `ImportStateVerify` by ID; `CheckDestroy` reads 404 through the client. |
| AC-04 | Acceptance `TestAccStackweaverOIDCTrustPolicyDataSource_basic` on the same slot: reads the policy created in the same configuration by name and compares its attributes with the resource. |
| AC-06 | Unit `TestOIDCTrustPolicyResourceSchema` asserts `kind` has `RequiresReplace` and `conditions` is required with `SizeAtLeast(1)`; a `resource.UnitTest` step with an empty `conditions` list expects a plan error matching `(?s)conditions.*at\s+least\s+1`. Must pass: `Attribute conditions list must contain at least 1 elements, got: 0`, and the same message wrapped after "at". Must fail: `The argument "conditions" is required, but no definition was found.`, and the API detail `conditions: a generic policy must pin sub to exactly one value`. |
| AC-07 | Unit `TestOIDCTrustPolicyDocuments` in `internal/stackweaver` and `internal/provider` compares the marshalled create and update documents with expected JSON for each case. |

## Tasks

None yet. `/vh-adlc-tasks` fills this section after acceptance.

## Open Questions

None.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-21 | R-1 | spec | `40f71be` | claude-opus-5-5 | procedural | 3 findings: 1 blocking, 1 should-fix, 1 nit |
| 2026-12-21 | R-2 | spec | `bebe2a9` | claude-opus-5-5 | procedural | 2 findings: 1 should-fix, 1 nit |
| 2026-12-21 | R-3 | spec | `b5479ea` | claude-opus-5-5 | procedural | NO FINDINGS (scoped re-review) |
| 2026-12-22 | R-3 | spec | `69950ad` | n/a | n/a | accepted by owner |

### R-3

NO FINDINGS

### R-2

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan (AC-06 row)
EVIDENCE: The revision at bebe2a9 adds a free-text pattern to the AC-06 row: "a `resource.UnitTest` step with an empty `conditions` list expects a plan error matching `(?s)conditions.*at\s+least\s+1`". The pinned conventions/feature-documents.md (Test plan) says: "A proof that judges free text with a pattern lists its must-pass and must-fail examples in the row." The row lists neither. This is new in the diff since R-1 at 40f71be, which had no pattern. The pattern itself looks right for the framework's `listvalidator.SizeAtLeast` message ("Attribute conditions list must contain at least 1 elements, got: 0"), and `\s+` allows for Terraform wrapping the line. The examples are still needed so a reviewer can confirm the pattern and so it does not also match an unrelated error.
PROPOSAL: Add the examples to the AC-06 row. Must pass: `Attribute conditions list must contain at least 1 elements, got: 0`, and the same message wrapped after "at". Must fail: `The argument "conditions" is required, but no definition was found.`, and a 422 detail from the API such as `conditions: a generic policy must pin sub to exactly one value`.

FINDING: F-02
KIND: factual
SEVERITY: nit
WHERE: Context (Owner summary, second paragraph)
EVIDENCE: The R-1 F-01 revision makes `conditions` "required list of objects `{claim, values}` | `SizeAtLeast(1)`" (Design, Resource schema) and AC-06 now expects "a configuration without a condition fails at plan". The Owner summary still lists "the claim conditions" with the other managed settings and does not say that at least one is required. It also does not say that the API refuses a policy whose kind's identity claim is not pinned (`policy.go:233-235` at stackweaver 7c7142642, unchanged since b637e05bf). Its only mention of plan checks is "the plan checks" under Planned proof.
PROPOSAL: Add one sentence to the Owner summary: a policy needs at least one condition, the provider checks this at plan, and the API refuses at apply any policy that does not pin the identity claim of its kind.

### R-1

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design (Resource schema table, `conditions` row); Acceptance Criteria AC-07; Test Plan AC-07 row
EVIDENCE: This is raised under the api-parity lens (nullability). The document makes `conditions` "optional" with "removal sends `[]`", and AC-07 asks that "removed conditions send an empty list". At stackweaver `b637e05bf`, `backend/internal/services/oidctrust/policy.go:233-235` refuses every policy, of every kind, that has no condition pinning its identity claim to one value: "a %s policy must pin %s to exactly one value". Create (`service.go:242`) and every update (`service.go:319`) run that rule. The Stackweaver spec agrees: "A policy is refused unless it has a condition on its kind's identity claim" (ci-oidc-login.md, Identity claim by kind). So a configuration without `conditions` passes plan and always fails at apply with a 422. The AC-07 "removed conditions" case encodes a request the API always refuses, and its unit proof passes regardless.
PROPOSAL: Make `conditions` required, with at least one element (`listvalidator.SizeAtLeast(1)`), and remove the "removed conditions send an empty list" case from AC-07 and its Test Plan row. Keep only "a changed list is sent whole".

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Context (Owner summary, "so the provider refuses an `audience` argument on the other kinds at plan instead of letting the API refuse it at apply"); Design (Resource schema `audience` row; Refusals); Test Plan AC-06 row
EVIDENCE: The API does not refuse every audience on non-generic kinds. It accepts the fixed value. `oidc_trust_policies.go:356-360` passes a non-empty audience through ("validated against the fixed audience, so a different value is refused"). `policy.go:173-180` refuses only a value that differs from the organization audience or `api://AzureADTokenExchange`. So the planned validator also refuses `audience = "api://AzureADTokenExchange"` on an azure-devops policy, and the organization audience on github or gitlab, both of which the API accepts. A user copying the documented audience into the configuration would hit a plan error the API would not raise. AC-06's proof ("fails for github, gitlab and azure-devops with it") fixes that stricter behaviour as the expected result.
PROPOSAL: Either correct the Context and Refusals wording to say the provider deliberately refuses a value the API would accept, or let the validator accept the fixed audience for azure-devops and leave github and gitlab to the API. Then align the AC-06 test cases with that choice.

FINDING: F-03
KIND: judgement
SEVERITY: nit
WHERE: Design (Resource schema `audience` row); Test Plan AC-06 row
EVIDENCE: The design says "a config validator refuses it unless `kind` is `generic`". It does not say what happens when `kind` or `audience` is unknown at validation time, for example when it comes from another resource's computed value. The AC-06 cases cover only known values.
PROPOSAL: State that the validator skips when either value is unknown, and add that case to `TestOIDCTrustPolicyAudienceValidator`.
