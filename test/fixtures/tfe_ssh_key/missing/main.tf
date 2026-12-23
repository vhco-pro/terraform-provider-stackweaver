# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
#
# Data source criterion 3: a name no key carries fails the read.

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

data "stackweaver_ssh_key" "missing" {
  name = "pv-ssh-missing-${var.run_id}"
}
