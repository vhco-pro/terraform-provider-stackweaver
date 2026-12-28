// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// removedArguments is one resource of testAccRemovedArgumentsConfig: the arguments the first step
// sets, the values they then have, and the values they return to once removed.
type removedArguments struct {
	address, arguments string
	set, removed       map[string]knownvalue.Check
}

func testAccRemovedArgumentsConfig(name string, arguments map[string]string) string {
	return fmt.Sprintf(`
resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[2]q
}
resource "stackweaver_agent_pool" "pool" {
  organization = %[1]q
  name         = %[2]q
}
resource "stackweaver_ansible_playbook" "t" {
  project_id = stackweaver_project.p.id
  name       = %[2]q
  %[3]s
}
resource "stackweaver_ansible_inventory" "t" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[2]q
  %[4]s
}
resource "stackweaver_ansible_inventory" "dynamic" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = "%[2]s-dynamic"
  type         = "dynamic"
}
resource "stackweaver_ansible_inventory" "constructed" {
  organization        = %[1]q
  project_id          = stackweaver_project.p.id
  name                = "%[2]s-constructed"
  type                = "constructed"
  input_inventory_ids = [stackweaver_ansible_inventory.t.id]
  %[9]s
}
resource "stackweaver_ansible_inventory_source" "t" {
  inventory_id = stackweaver_ansible_inventory.dynamic.id
  name         = %[2]q
  source_type  = "aws"
  %[5]s
}
resource "stackweaver_ansible_job_template" "t" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  playbook_id  = stackweaver_ansible_playbook.t.id
  inventory_id = stackweaver_ansible_inventory.t.id
  name         = %[2]q
  %[6]s
}
resource "stackweaver_ansible_job_template_variable" "t" {
  job_template_id = stackweaver_ansible_job_template.t.id
  key             = "k"
  value           = "v"
  %[7]s
}
resource "stackweaver_ansible_notification_template" "t" {
  name = %[2]q
  type = "webhook"
  %[8]s
}
`, testAccOrganization(), name, arguments["playbook"], arguments["inventory"], arguments["inventory_source"],
		arguments["job_template"], arguments["job_template_variable"], arguments["notification_template"],
		arguments["constructed_inventory"])
}

func testAccRemovedArgumentsCases() map[string]removedArguments {
	str, num, yes, no := knownvalue.StringExact, knownvalue.Int64Exact, knownvalue.Bool(true), knownvalue.Bool(false)
	return map[string]removedArguments{
		"playbook": {
			address: "stackweaver_ansible_playbook.t",
			// A new playbook takes a repository only together with its connection.
			arguments: fmt.Sprintf(`
  vcs_connection_id = %q`, os.Getenv("STACKWEAVER_ACC_VCS_CONNECTION_ID")) + `
  description    = "set"
  vcs_repository = "acme/plays"
  vcs_branch     = "dev"
  playbook_path  = "plays/web.yml"
  source_mode    = "fresh"`,
			set: map[string]knownvalue.Check{"description": str("set"), "vcs_repository": str("acme/plays"),
				"vcs_branch": str("dev"), "playbook_path": str("plays/web.yml"), "source_mode": str("fresh")},
			removed: map[string]knownvalue.Check{"description": str(""), "vcs_repository": str(""),
				"vcs_branch": str("dev"), "playbook_path": str("site.yml"), "source_mode": str("cached")},
		},
		"inventory": {
			address: "stackweaver_ansible_inventory.t",
			arguments: `
  description               = "set"
  source                    = "plugin: constructed"
  vcs_repository            = "acme/hosts"
  vcs_branch                = "dev"
  inventory_path            = "hosts.yml"
  variables                 = { region = "eu", retries = 3 }`,
			set: map[string]knownvalue.Check{"description": str("set"), "source": str("plugin: constructed"),
				"vcs_repository": str("acme/hosts"), "vcs_branch": str("dev"), "inventory_path": str("hosts.yml"),
				"variables": knownvalue.ObjectExact(map[string]knownvalue.Check{"region": str("eu"), "retries": num(3)})},
			removed: map[string]knownvalue.Check{"description": str(""), "source": str(""),
				"vcs_repository": str(""), "vcs_branch": str("dev"), "inventory_path": str(""),
				"variables": knownvalue.ObjectExact(map[string]knownvalue.Check{})},
		},
		"constructed_inventory": {
			address: "stackweaver_ansible_inventory.constructed",
			arguments: `
  source_vars               = "strict: false"
  constructed_limit         = "web"
  constructed_cache_timeout = 60`,
			set:     map[string]knownvalue.Check{"source_vars": str("strict: false"), "constructed_limit": str("web"), "constructed_cache_timeout": num(60)},
			removed: map[string]knownvalue.Check{"source_vars": str(""), "constructed_limit": str(""), "constructed_cache_timeout": num(0)},
		},
		"inventory_source": {
			address: "stackweaver_ansible_inventory_source.t",
			arguments: `
  description                = "set"
  config                     = jsonencode({ regions = ["eu-west-1"] })
  update_on_launch           = false
  update_cache_timeout       = 60
  overwrite                  = true
  overwrite_vars             = true
  verbosity                  = 2
  group_by_instance_id       = true
  group_by_region            = false
  group_by_availability_zone = true
  group_by_tag               = "Environment"
  hostname_var               = "private_ip"
  enabled                    = false`,
			set: map[string]knownvalue.Check{"description": str("set"), "config": str(`{"regions":["eu-west-1"]}`),
				"update_on_launch": no, "update_cache_timeout": num(60), "overwrite": yes, "overwrite_vars": yes,
				"verbosity": num(2), "group_by_instance_id": yes, "group_by_region": no, "group_by_availability_zone": yes,
				"group_by_tag": str("Environment"), "hostname_var": str("private_ip"), "instance_filters": str(""), "enabled": no},
			removed: map[string]knownvalue.Check{"description": str(""), "config": str("{}"),
				"update_on_launch": yes, "update_cache_timeout": num(0), "overwrite": no, "overwrite_vars": no,
				"verbosity": num(0), "group_by_instance_id": yes, "group_by_region": no, "group_by_availability_zone": yes,
				"group_by_tag": str("Environment"), "hostname_var": str("private_ip"), "instance_filters": str(""), "enabled": yes},
		},
		"job_template": {
			address: "stackweaver_ansible_job_template.t",
			arguments: `
  agent_pool_id      = stackweaver_agent_pool.pool.id
  description        = "set"
  limit              = "web"
  tags               = "deploy"
  skip_tags          = "slow"
  verbosity          = 2
  forks              = 10
  become_enabled     = true
  diff_mode          = true
  enabled            = false
  timeout_seconds    = 60
  allow_simultaneous = true
  job_slice_count    = 2
  schedule_enabled   = true
  schedule_cron      = "0 3 * * *"
  allow_callbacks    = true
  launch_on_webhook  = true
  extra_vars         = { release = "1.2.3" }`,
			set: map[string]knownvalue.Check{"agent_pool_id": knownvalue.NotNull(), "description": str("set"), "limit": str("web"),
				"tags": str("deploy"), "skip_tags": str("slow"), "verbosity": num(2), "forks": num(10), "become_enabled": yes,
				"diff_mode": yes, "enabled": no, "timeout_seconds": num(60), "allow_simultaneous": yes, "job_slice_count": num(2),
				"schedule_enabled": yes, "schedule_cron": str("0 3 * * *"), "allow_callbacks": yes, "launch_on_webhook": yes,
				"extra_vars": knownvalue.ObjectExact(map[string]knownvalue.Check{"release": str("1.2.3")})},
			removed: map[string]knownvalue.Check{"agent_pool_id": knownvalue.Null(), "description": str(""), "limit": str(""),
				"tags": str(""), "skip_tags": str(""), "verbosity": num(0), "forks": num(5), "become_enabled": no,
				"diff_mode": no, "enabled": yes, "timeout_seconds": num(0), "allow_simultaneous": no, "job_slice_count": num(1),
				"schedule_enabled": no, "schedule_cron": str(""), "allow_callbacks": no, "launch_on_webhook": no,
				"extra_vars": knownvalue.ObjectExact(map[string]knownvalue.Check{})},
		},
		"job_template_variable": {
			address: "stackweaver_ansible_job_template_variable.t",
			arguments: `
  category = "terraform"
  hcl      = true`,
			set:     map[string]knownvalue.Check{"category": str("terraform"), "hcl": yes},
			removed: map[string]knownvalue.Check{"category": str("env"), "hcl": no},
		},
		"notification_template": {
			address: "stackweaver_ansible_notification_template.t",
			arguments: `
  description = "set"
  config      = jsonencode({ url = "https://hooks.example.com/x" })`,
			set:     map[string]knownvalue.Check{"description": str("set"), "config": str(`{"url":"https://hooks.example.com/x"}`)},
			removed: map[string]knownvalue.Check{"description": str(""), "config": str("{}")},
		},
	}
}

// TestAccStackweaverAnsible_removedArguments sets every optional argument that has a default, then
// removes them: each returns to the value Stackweaver gives a new object. The refresh and plan after
// each step fail the test when the API did not store what the state says. One case per resource, so
// each shows its own result.
func TestAccStackweaverAnsible_removedArguments(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	for resourceName, tc := range testAccRemovedArgumentsCases() {
		t.Run(resourceName, func(t *testing.T) {
			name := testAccName("removed")
			checks := func(want map[string]knownvalue.Check) []statecheck.StateCheck {
				var out []statecheck.StateCheck
				for argument, value := range want {
					out = append(out, statecheck.ExpectKnownValue(tc.address, tfjsonpath.New(argument), value))
				}
				return out
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Steps: []resource.TestStep{
					{Config: testAccRemovedArgumentsConfig(name, map[string]string{resourceName: tc.arguments}), ConfigStateChecks: checks(tc.set)},
					{Config: testAccRemovedArgumentsConfig(name, nil), ConfigStateChecks: checks(tc.removed)},
				},
			})
		})
	}
}

// TestAccStackweaverAnsible_unrelatedEditKeepsDefaults changes only a description on resources that
// leave everything else out. The omitted arguments were unknown in that plan, and the update sent
// them as "", which the API stored: a playbook lost its path and branch, a source its hostname_var.
func TestAccStackweaverAnsible_unrelatedEditKeepsDefaults(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("edit")
	step := func(description string) resource.TestStep {
		argument := fmt.Sprintf("description = %q", description)
		return resource.TestStep{
			Config: testAccRemovedArgumentsConfig(name, map[string]string{"playbook": argument, "inventory_source": argument}),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("stackweaver_ansible_playbook.t", tfjsonpath.New("playbook_path"), knownvalue.StringExact("site.yml")),
				statecheck.ExpectKnownValue("stackweaver_ansible_playbook.t", tfjsonpath.New("vcs_branch"), knownvalue.StringExact("main")),
				statecheck.ExpectKnownValue("stackweaver_ansible_inventory_source.t", tfjsonpath.New("hostname_var"), knownvalue.StringExact("auto")),
			},
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps:                    []resource.TestStep{step("one"), step("two")},
	})
}

// TestAccStackweaverAnsibleJobTemplateVariable_staysSensitive removes sensitive in the same apply as
// an unrelated change. The variable stays sensitive, so Stackweaver never answers its value.
func TestAccStackweaverAnsibleJobTemplateVariable_staysSensitive(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("sensitive")
	address := "stackweaver_ansible_job_template_variable.t"
	step := func(arguments string) resource.TestStep {
		return resource.TestStep{
			Config: testAccRemovedArgumentsConfig(name, map[string]string{"job_template_variable": arguments}),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(address, tfjsonpath.New("sensitive"), knownvalue.Bool(true)),
			},
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			step(`sensitive = true`),
			step(`category = "terraform"`),
		},
	})
}

// TestAccStackweaverAnsibleNotificationTemplate_removedSecret removes secret: Stackweaver no longer
// holds one. Reads never return the secret, so the API's has-secret flag is the only witness.
func TestAccStackweaverAnsibleNotificationTemplate_removedSecret(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	name := testAccName("secret")
	var id string
	step := func(argument string, want bool) resource.TestStep {
		return resource.TestStep{
			Config: fmt.Sprintf(`
resource "stackweaver_ansible_notification_template" "t" {
  name   = %q
  type   = "webhook"
  config = jsonencode({ url = "https://hooks.example.com/x" })
  %s
}
`, name, argument),
			Check: func(s *terraform.State) error {
				id = s.RootModule().Resources["stackweaver_ansible_notification_template.t"].Primary.ID
				doc := testAccAPI(t, "GET", "/organizations/"+testAccOrganization()+"/ansible/notification-templates", nil)
				list, _ := doc["data"].([]any)
				for _, item := range list {
					o, _ := item.(map[string]any)
					if attrs, _ := o["attributes"].(map[string]any); o["id"] == id {
						if attrs["has-secret"] != want {
							return fmt.Errorf("has-secret = %v, want %t", attrs["has-secret"], want)
						}
						return nil
					}
				}
				return fmt.Errorf("notification template %s is not listed", id)
			},
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			step(`secret = "tf-acc-not-a-secret"`, true),
			step("", false),
			{
				// A secret that state does not know, as an earlier provider's removal left behind.
				PreConfig: func() {
					testAccAPI(t, "PATCH", "/ansible/notification-templates/"+id, map[string]any{"data": map[string]any{
						"type": "ansible-notification-templates", "attributes": map[string]any{"secret": "left-behind"},
					}})
				},
				Config: step("", false).Config,
				Check:  step("", false).Check,
			},
		},
	})
}

// TestAccStackweaverAnsibleJobTemplateVariable_replacementAfterUpgrade moves a sensitive variable that
// provider 0.10.2 created to another job template, without the sensitive argument and without a refresh.
// It proves that Terraform hands the private state of a replacement's first plan call to the second.
func TestAccStackweaverAnsibleJobTemplateVariable_replacementAfterUpgrade(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	name := testAccName("move")
	config := func(template, sensitive string) string {
		return testAccRemovedArgumentsConfig(name, nil) + fmt.Sprintf(`
resource "stackweaver_ansible_job_template" "second" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  playbook_id  = stackweaver_ansible_playbook.t.id
  inventory_id = stackweaver_ansible_inventory.t.id
  name         = "%[2]s-second"
}
resource "stackweaver_ansible_job_template_variable" "moved" {
  job_template_id = stackweaver_ansible_job_template.%[3]s.id
  key             = "moved"
  value           = "v"
  %[4]s
}
`, testAccOrganization(), name, template, sensitive)
	}
	resource.Test(t, resource.TestCase{
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}, Apply: resource.ApplyOptions{AllowDeferral: false}},
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: "0.10.2"}},
				Config:            config("t", "sensitive = true"),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config("second", ""),
				ExpectError:              regexp.MustCompile("Set sensitive to replace this variable"),
			},
			{
				ProtoV6ProviderFactories: testAccStackweaverProviders(),
				Config:                   config("second", "sensitive = true"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("stackweaver_ansible_job_template_variable.moved", tfjsonpath.New("sensitive"), knownvalue.Bool(true)),
				},
			},
		},
	})
}
