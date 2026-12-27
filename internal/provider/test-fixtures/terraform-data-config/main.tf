# Copyright (c) VH & Co BV.
# SPDX-License-Identifier: MPL-2.0

# One resource that needs no provider download, so the first plan of it has changes.
resource "terraform_data" "this" {
  input = "acceptance"
}
