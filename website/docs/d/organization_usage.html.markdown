---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_organization_usage"
subcategory: "Platform"
description: |-
  Reads one UTC month of execution usage and the present member count for an organization.
---

# Data Source: stackweaver_organization_usage

Use this data source to read one UTC calendar month of usage for an organization: runs, Ansible
jobs, syncs, execution seconds and minutes on hosted and own launchers, and the present member
count. This is a native Stackweaver data source with no `terraform-provider-tfe` equivalent.

This data source needs the Stackweaver release after 5.192.0. Against an older API, reading it
fails with a 404 error.

## Who may read it

Any member of the organization may read it using a user token (or session). An organization token
may also read it when the token has organization-wide read access. Team tokens, project-scoped
tokens, recovery credentials and launcher tokens are refused.

## Example Usage

```hcl
data "stackweaver_organization_usage" "current" {
  organization = "my-org"
}

data "stackweaver_organization_usage" "january" {
  organization = "my-org"
  month        = "2026-01"
}

output "hosted_minutes_this_month" {
  value = data.stackweaver_organization_usage.current.hosted.minutes
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization.
* `month` - (Optional) UTC calendar month in `YYYY-MM` format. When left out, the API returns the
  current UTC month. A month without recorded usage returns zeros, never an error. An invalid value
  is refused by the API with a 422 error.

## Attributes Reference

In addition to the arguments above, the following attributes are exported:

* `id` - The organization's UUID.
* `organization_name` - Name of the organization as reported in the usage summary.
* `month` - The UTC calendar month (`YYYY-MM`) of the summary.
* `member_count` - Present number of members in the organization.
* `hosted` - Monthly usage on hosted launchers, documented below.
* `own` - Monthly usage on the organization's own launchers, documented below.

Both `hosted` and `own` contain the following attributes:

* `runs` - Number of distinct Terraform or OpenTofu runs with at least one execution ending in the
  month.
* `jobs` - Number of distinct Ansible jobs with at least one execution ending in the month.
* `syncs` - Number of distinct sync work items with at least one execution ending in the month.
* `seconds` - Total launcher execution time in seconds for executions ending in the month.
* `minutes` - Total launcher execution time in minutes, calculated by summing the month's seconds
  and rounding up once.
