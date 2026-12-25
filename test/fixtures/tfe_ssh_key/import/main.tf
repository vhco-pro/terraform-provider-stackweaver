# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
#
# Resource criterion 5: importing the key the main fixture created, by its id, reads its id, name
# and organization, and the first plan only writes the configured key into state in place.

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

variable "key_path" {
  type = string
}

variable "name" {
  type = string
}

provider "stackweaver" {
  organization = var.organization
}

resource "stackweaver_ssh_key" "imported" {
  name = var.name
  key  = file(var.key_path)
}
