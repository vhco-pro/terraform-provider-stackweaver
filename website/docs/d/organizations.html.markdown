---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_organizations"
description: |-
  Gets a list of organizations and a map of their IDs.
---

# Data Source: stackweaver_organizations

Gets the organizations the token can see, and a map of their IDs. A user token sees every
organization its user belongs to; an organization-scoped token sees only its own organization. Also
available as `tfe_organizations`; set `provider = stackweaver` on a block that uses the `tfe_` name.

## Example Usage

```terraform
data "stackweaver_organizations" "all" {}
```

## Schema

### Optional

- `admin` (Boolean) Whether to list every organization of the installation through the platform administration API, rather than the organizations the token can see. It needs a user token minted with the platform administrator checkbox.

### Read-Only

- `id` (String) Static identifier for this data source. Do not rely on this value.
- `ids` (Map of String) A map of organization names to their UUIDs.
- `names` (List of String) The names of the organizations.
