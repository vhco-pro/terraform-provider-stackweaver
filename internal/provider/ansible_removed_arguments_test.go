// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

// keptWhenRemoved are the optional arguments of the Ansible resources that keep their value when they
// leave the configuration, each with the reason. Every other optional and computed argument needs a
// default: without one Terraform plans the prior value, so removing the argument changes nothing.
var keptWhenRemoved = map[string]map[string]string{
	"stackweaver_ansible_credential": {
		"project_id":        "a removed argument leaves the credential where it is, so deleting a line widens nothing",
		"organization_wide": "a removed argument leaves the credential where it is, so deleting a line moves nothing",
	},
	"stackweaver_ansible_host": {
		"description": hostGroupKept, "hostname": hostGroupKept,
		"enabled": hostGroupKept, "variables": hostGroupKept,
	},
	"stackweaver_ansible_group": {"description": hostGroupKept, "variables": hostGroupKept},
	"stackweaver_ansible_inventory": {
		"project_id":        "assigned by Stackweaver and immutable",
		"type":              "immutable",
		"vcs_connection_id": "the API has no way to detach an inventory's connection",
		"vcs_branch":        branchKept,
	},
	"stackweaver_ansible_playbook": {"vcs_branch": branchKept},
	"stackweaver_ansible_inventory_source": {
		"hostname_var":         "Stackweaver chooses the address by source type, and a default would move existing hosts to another address (#104)",
		"group_by_instance_id": sourceGroupingKept, "group_by_region": sourceGroupingKept,
		"group_by_availability_zone": sourceGroupingKept, "group_by_tag": sourceGroupingKept,
		"instance_filters": "Stackweaver keeps existing filters when Terraform omits them",
	},
	"stackweaver_ansible_job": {"extra_vars": "a launch is a record: a default would relaunch existing jobs"},
	"stackweaver_ansible_job_template": {
		"project_id":              "assigned by Stackweaver and immutable",
		"retention_days":          "left out, the provider never writes it (ansible-resources-api-parity, R-18 F-01)",
		"ask_variables_on_launch": launchPromptKept, "ask_limit_on_launch": launchPromptKept,
		"ask_tags_on_launch": launchPromptKept, "ask_skip_tags_on_launch": launchPromptKept,
		"ask_source_mode_on_launch": "left out, it keeps the value Stackweaver holds, as the other launch prompts do",
	},
	"stackweaver_ansible_job_template_variable": {
		"description": "the API ignores an empty description on an update, so it cannot be cleared",
		"sensitive":   "a default of false would show a secret value when the argument is removed",
	},
	"stackweaver_ansible_schedule": {"description": "documented: left out, the provider does not manage it"},
}

// resetByPlan are the optional arguments without a schema default whose removal the resource plans itself,
// each with the reason a schema default does not serve. TestScheduleMisfireGracePlan proves the plan.
var resetByPlan = map[string]map[string]string{
	"stackweaver_ansible_schedule": {
		"misfire_grace": "a schema default would plan a change on every run against an API that does not return the attribute",
	},
}

const sourceGroupingKept = "Stackweaver keeps existing grouping when Terraform omits it"

const branchKept = "the platform stores the repository's default branch, and the provider cannot tell that name from a chosen one"

const hostGroupKept = "hosts and groups are shared with inventory syncs, and the registry page documents that an argument left out is left alone"

const launchPromptKept = "the Stackweaver upgrade turns the flags on for existing templates, and a default would turn them off (#105)"

// TestAnsibleRemovedArgumentsHaveDefaults pins the rule for every Ansible resource, and that each
// exception still names an argument that needs one.
func TestAnsibleRemovedArgumentsHaveDefaults(t *testing.T) {
	for name, factory := range map[string]func() resource.Resource{
		"stackweaver_ansible_credential":            NewAnsibleCredentialResource,
		"stackweaver_ansible_group":                 NewAnsibleGroupResource,
		"stackweaver_ansible_host":                  NewAnsibleHostResource,
		"stackweaver_ansible_inventory":             NewAnsibleInventoryResource,
		"stackweaver_ansible_inventory_source":      NewAnsibleInventorySourceResource,
		"stackweaver_ansible_job":                   NewAnsibleJobResource,
		"stackweaver_ansible_job_template":          NewAnsibleJobTemplateResource,
		"stackweaver_ansible_job_template_variable": NewAnsibleJobTemplateVariableResource,
		"stackweaver_ansible_notification_template": NewAnsibleNotificationTemplateResource,
		"stackweaver_ansible_playbook":              NewAnsiblePlaybookResource,
		"stackweaver_ansible_schedule":              NewAnsibleScheduleResource,
	} {
		t.Run(name, func(t *testing.T) {
			var resp resource.SchemaResponse
			factory().Schema(context.Background(), resource.SchemaRequest{}, &resp)
			kept := keptWhenRemoved[name]
			for argument, attribute := range resp.Schema.Attributes {
				needsDefault := attribute.IsOptional() && attribute.IsComputed() && !hasDefault(attribute)
				_, listed := kept[argument]
				_, planned := resetByPlan[name][argument]
				if needsDefault && !listed && !planned {
					t.Errorf("%s is optional and computed without a default, so removing it from the configuration changes nothing", argument)
				}
				if listed && !needsDefault {
					t.Errorf("%s is listed in keptWhenRemoved but has a default now", argument)
				}
			}
			for argument := range kept {
				if _, ok := resp.Schema.Attributes[argument]; !ok {
					t.Errorf("keptWhenRemoved names %s, which the resource does not have", argument)
				}
			}
		})
	}
}

// hasDefault reports whether a schema attribute has a Default, which every attribute type of the
// framework declares as a field of its own interface type.
func hasDefault(a schema.Attribute) bool {
	f := reflect.ValueOf(a).FieldByName("Default")
	return f.IsValid() && !f.IsNil()
}
