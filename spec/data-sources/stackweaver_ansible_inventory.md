<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_inventory
tfe_alias: n/a
kind: data-source
family: ansible
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec and the Stackweaver feature "Column-scoped Ansible updates, group cycles and disabled schedule create", D8 and D9)
---
# stackweaver_ansible_inventory

**Native data source - no TFE equivalent.** Reads one Ansible inventory by id, including
`sync_schedulable`: whether an `inventory_sync` schedule may target it. A configuration can check it
before it creates such a schedule ([provider #82](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/82)).

## Client approach

`native-client`. `AnsibleInventoriesService.Read` (`internal/stackweaver/ansible_inventory.go`),
`GET /api/v2/ansible/inventories/:id`. The read is scoped to the caller's organization, as for the
inventory resource.

## Schema

| Attribute | Type | Mode | Notes |
| --- | --- | --- | --- |
| `id` | string | Required | inventory id |
| `name` | string | Computed | `name` |
| `description` | string | Computed | `description` |
| `type` | string | Computed | `inventory-type`: static, dynamic, vcs or constructed |
| `project_id` | string | Computed | the `project` relationship: the inventory's project; null for an inventory without one and on a Stackweaver API that does not report it |
| `sync_schedulable` | bool | Computed | `sync-schedulable`: true exactly when an `inventory_sync` schedule may target the inventory (a VCS inventory with a connection, repository and path whose file sync has applied once); null on a Stackweaver API that does not report it |

## Acceptance criteria

1. Reading an inventory by id returns its name, type and `sync_schedulable` as the API reports them
   (`TestAnsibleInventorySyncSchedulable`, `TestAccStackweaverAnsibleColumnScoped_syncSchedulable`).
2. An unknown id fails with "no Ansible inventory has id".
3. `project_id` is the inventory's project, null without one or when the API does not report it
   (`TestAnsibleInventoryDataSourceProject`, #84).
