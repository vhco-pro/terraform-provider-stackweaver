# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
#
# Resource criterion 10: a value that is not a private key (the upstream acceptance tests'
# placeholder) is refused with 422 and creates nothing.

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

provider "stackweaver" {
  organization = var.organization
}

resource "stackweaver_ssh_key" "refused" {
  name = "pv-ssh-refused-${var.run_id}"
  key  = "SSH-KEY-CONTENT"
}
