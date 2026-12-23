# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
#
# Resource criteria 3 and 8: under the tfe_ssh_key alias, a key sent through the write-only key_wo
# leaves no key in state.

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

provider "stackweaver" {
  organization = var.organization
}

resource "tfe_ssh_key" "test" {
  provider = stackweaver

  name           = "pv-ssh-wo-${var.run_id}"
  key_wo         = file(var.key_path)
  key_wo_version = 1
}

output "id" {
  value = tfe_ssh_key.test.id
}
