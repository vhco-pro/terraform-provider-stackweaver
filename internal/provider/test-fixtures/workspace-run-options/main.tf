# Copyright (c) VH & Co BV.
# SPDX-License-Identifier: MPL-2.0

variable "example" {
  type    = string
  default = "default"
}

resource "terraform_data" "target" {
  input = var.example
}

resource "terraform_data" "other" {
  input = "outside the target"
}

output "example" {
  value = terraform_data.target.output
}
