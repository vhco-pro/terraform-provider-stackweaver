provider "stackweaver" {
  hostname     = "stackweaver.example.com"
  token        = var.stackweaver_token
  organization = "my-org"
}

# A daily job-template schedule. The target id must match `type`; exactly one of
# job_template_id / inventory_source_id / playbook_id / workflow_id / inventory_id may be set.
resource "stackweaver_ansible_schedule" "nightly" {
  name            = "nightly-deploy"
  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.deploy.id

  cron_expression = "0 2 * * *"
  timezone        = "America/New_York"

  # Skip the run when the scheduler reaches it more than 30 minutes late; 0 runs it however late.
  misfire_grace = 1800

  extra_vars = {
    environment = "staging"
  }
  limit = "web"
}

# An hourly sync of an inventory source that stops at the end of 2027. The dates update in place,
# and removing one clears it.
resource "stackweaver_ansible_schedule" "aws_hourly" {
  name                = "aws-production-hourly"
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.aws.id

  cron_expression = "0 * * * *"
  end_date_time   = "2027-12-31T00:00:00Z"
}
