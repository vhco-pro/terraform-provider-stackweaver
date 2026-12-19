# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
#
# Acceptance fixture for stackweaver_ssh_key and its data source (spec/resources/tfe_ssh_key.md,
# spec/data-sources/tfe_ssh_key.md). Driven by ./run.sh, which generates an ed25519 key into its
# temp directory and passes its path as var.key_path.

terraform {
  required_providers {
    stackweaver = {
      source = "vhco-pro/stackweaver"
    }
  }
}

variable "organization" {
  type = string
}

variable "run_id" {
  type = string
}

variable "key_path" {
  type = string
}

variable "name" {
  type = string
}

# Resource criteria 6 and 7: assign the key to the workspace, then unassign it.
variable "assign" {
  type    = bool
  default = false
}

provider "stackweaver" {
  organization = var.organization
}

# Resource criteria 1 to 4.
resource "stackweaver_ssh_key" "test" {
  name = var.name
  key  = file(var.key_path)
}

resource "stackweaver_workspace" "test" {
  name       = "pv-ssh-${var.run_id}"
  ssh_key_id = var.assign ? stackweaver_ssh_key.test.id : ""
}

# Data source criteria 1 and 2: both names find the key by name.
data "stackweaver_ssh_key" "test" {
  name = stackweaver_ssh_key.test.name
}

data "tfe_ssh_key" "test" {
  provider = stackweaver
  name     = stackweaver_ssh_key.test.name
}

output "id" {
  value = stackweaver_ssh_key.test.id
}

output "organization" {
  value = stackweaver_ssh_key.test.organization
}

output "workspace_id" {
  value = stackweaver_workspace.test.id
}

output "workspace_ssh_key_id" {
  value = stackweaver_workspace.test.ssh_key_id
}

output "ds_id" {
  value = data.stackweaver_ssh_key.test.id
}

output "ds_alias_id" {
  value = data.tfe_ssh_key.test.id
}
