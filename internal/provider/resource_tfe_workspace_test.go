// Copyright IBM Corp. 2018, 2025
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tfe "github.com/hashicorp/go-tfe"
	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccTFEWorkspace_basic(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	orgName := fmt.Sprintf("tst-terraform-%d", rInt)
	workspaceName := "workspace-test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", workspaceName),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "My favorite workspace!"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "allow_destroy_plan", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "true"),
					testCheckResourceAttrUnlessEnterprise("tfe_workspace.foobar", "auto_apply_run_trigger", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "speculative_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "assessments_enabled", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "structured_run_output_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "fav"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.1", "test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "resource_count", "0"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "html_url", fmt.Sprintf("https://%s/app/%s/workspaces/%s", os.Getenv("TFE_HOSTNAME"), orgName, workspaceName)),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_defaultOrg(t *testing.T) {
	defaultOrgName, rInt := setupDefaultOrganization(t)
	workspace := tfe.Workspace{}

	providers := muxedProvidersWithDefaultOrganization(defaultOrgName)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: providers,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_defaultOrgExplicit(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "organization", defaultOrgName),
				),
			},
			// Migrate to provider config
			{
				Config: testAccTFEWorkspace_defaultOrg(),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "organization", defaultOrgName),
				),
			},
		},
	})
}

func TestAccTFEWorkspaceProviderDefaultOrgChanged(t *testing.T) {
	// Tests the situation when the provider default organization changes but the
	// config does not change.
	workspace := &tfe.Workspace{}
	defaultOrgName, rInt := setupDefaultOrganization(t)
	providers := muxedProvidersWithDefaultOrganization(defaultOrgName)

	client, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}

	anotherOrg, cleanup := createOrganization(t, client, tfe.OrganizationCreateOptions{
		Name:  tfe.String(fmt.Sprintf("another-organization-%d", rInt)),
		Email: tfe.String(fmt.Sprintf("%s@tfe.local", randomString(t))),
	})
	t.Cleanup(cleanup)

	providersWithAnotherOrg := muxedProvidersWithDefaultOrganization(anotherOrg.Name)

	resource.Test(t, resource.TestCase{
		CheckDestroy: testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				ProtoV6ProviderFactories: providers,
				Config:                   testAccTFEWorkspace_defaultOrg(),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "organization", defaultOrgName),
				),
			},
			{
				ProtoV6ProviderFactories: providersWithAnotherOrg,
				Config:                   testAccTFEWorkspace_defaultOrg(),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "organization", anotherOrg.Name),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_basicReadProjectId(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttrPair("tfe_workspace.foobar", "project_id", "tfe_organization.foobar", "default_project_id"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_customProject(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_orgProjectWorkspace(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttrPair("tfe_workspace.foobar", "project_id", "tfe_project.foobar", "id"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_HTMLURL(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	// When name is changed, the html_url should be updated as well
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_HTMLURL(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttrPair("tfe_workspace.foobar", "html_url", "tfe_project.foobar", "description"),
					testAccCheckTFEWorkspaceHTMLURLHasSuffix("tfe_workspace.foobar", "workspace-test"),
				),
			},
			{
				Config: testAccTFEWorkspace_HTMLURLRenamed(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "name", "workspace-test-renamed"),
					resource.TestCheckResourceAttrPair("tfe_workspace.foobar", "html_url", "tfe_project.foobar", "description"),
					testAccCheckTFEWorkspaceHTMLURLHasSuffix("tfe_workspace.foobar", "workspace-test-renamed"),
				),
			},
		},
	})
}

func TestTagValidation(t *testing.T) {
	testCases := []struct {
		tag   string
		valid bool
	}{
		{"hello-world", true},
		{"-helloworld", false},
		{"H1", false},
		{"h1", true},
		{"1h", true},
		{"1H", false},
		{"aStater", false},
		{"new_Cap", false},
		{"new_cap-laugh", true},
	}

	for _, c := range testCases {
		if validTagName(c.tag) != c.valid {
			explain := "an invalid"
			if c.valid {
				explain = "a valid"
			}
			t.Errorf("expected %q to be %s tag", c.tag, explain)
		}
	}
}

func TestAccTFEWorkspace_panic(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config:             testAccTFEWorkspace_basic(rInt),
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					testAccCheckTFEWorkspacePanic("tfe_workspace.foobar"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_monorepo(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_monorepo(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceMonorepoAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-monorepo"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.0", "/modules"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.1", "/shared"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", "/db"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_renamed(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("tst-terraform-%d", rInt)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "My favorite workspace!"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "allow_destroy_plan", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
				),
			},
			{
				PreConfig: testAccCheckTFEWorkspaceRename(orgName),
				Config:    testAccTFEWorkspace_renamed(rInt),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "renamed-out-of-band"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "My favorite workspace!"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "allow_destroy_plan", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_update(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "allow_destroy_plan", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "true"),
					testCheckResourceAttrUnlessEnterprise("tfe_workspace.foobar", "auto_apply_run_trigger", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_update(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributesUpdated(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-updated"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "allow_destroy_plan", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "false"),
					testCheckResourceAttrUnlessEnterprise("tfe_workspace.foobar", "auto_apply_run_trigger", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "terraform_version", "0.11.1"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.0", "/modules"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.1", "/shared"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", "terraform/test"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateWorkingDirectory(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_updateAddWorkingDirectory(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributesUpdatedAddWorkingDirectory(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-updated"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", "terraform/test"),
				),
			},
			{
				Config: testAccTFEWorkspace_updateRemoveWorkingDirectory(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributesUpdatedRemoveWorkingDirectory(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-updated"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateProject(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_orgProjectWorkspace(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttrPair("tfe_workspace.foobar", "project_id", "tfe_project.foobar", "id"),
				),
			},
			{
				Config: testAccTFEWorkspace_orgProjectWorkspaceOtherProject(rInt),
				Check:  resource.TestCheckResourceAttrPair("tfe_workspace.foobar", "project_id", "tfe_project.new_project", "id"),
			},
		},
	})
}

func TestAccTFEWorkspace_updateFileTriggers(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "true"),
				),
			},

			{
				Config: testAccTFEWorkspace_basicFileTriggersOff(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "false"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateTriggerPrefixes(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_triggerPrefixes(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.0", "/modules"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.1", "/shared"),
				),
			},

			{
				Config: testAccTFEWorkspace_updateEmptyTriggerPrefixes(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_overwriteTriggerPatternsWithPrefixes(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_triggerPatterns(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
				),
			},
			{
				Config: testAccTFEWorkspace_triggerPrefixes(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.0", "/modules"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.1", "/shared"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.#", "0"),
				),
			},
			{
				Config: testAccTFEWorkspace_updateEmptyTriggerPrefixes(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.#", "0"),
				),
			},
		},
	})
}

// This test suite contains large number of tests in order to build confidence
// in the fix for https://github.com/hashicorp/terraform-provider-tfe/issues/552
// TODO: remove or trim once the fix is battle tested
func TestAccTFEWorkspace_permutation_test_suite(t *testing.T) {
	t.Run("file triggers enabled is false", func(t *testing.T) {
		t.Run("and trigger prefixes are set and empty", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							false, "",
							true, `["/pattern1", "/pattern2"]`,
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "2"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							true, "[]",
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
				},
			})
		})
		t.Run("and trigger prefixes are populated", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							false, "",
							true, `["/pattern1", "/pattern2"]`,
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "2"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							true, `["/prefix1"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.0", "/prefix1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
				},
			})
		})
		t.Run("and trigger patterns are set and empty", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							true, `["omar"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							false, "",
							true, "[]",
						),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
				},
			})
		})
		t.Run("and trigger patterns are populated", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							true, `["prefix"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							false, "",
							true, `["pattern"]`,
						),
						ExpectError: regexp.MustCompile(`'trigger_patterns' cannot be populated when 'file_triggers_enabled' is set to false.`),
					},
				},
			})
		})
	})

	t.Run("file triggers enabled is true", func(t *testing.T) {
		t.Run("and trigger prefixes are set and empty", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							false, "",
							true, `["/pattern1", "/pattern2"]`,
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "2"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							true, "[]",
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
				},
			})
		})
		t.Run("and trigger prefixes are populated", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							false, "",
							true, `["/pattern1", "/pattern2"]`,
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "2"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							true, `["/prefix1"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.0", "/prefix1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
				},
			})
		})
		t.Run("and trigger patterns are set and empty", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							true, `["/prefix1", "/prefix2"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "2"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							false, "",
							true, `["/patterns1", "/patterns2", "/patterns3"]`,
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "3"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.0", "/patterns1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.1", "/patterns2"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.2", "/patterns3"),
						),
					},
				},
			})
		})
		t.Run("and trigger patterns are populated", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							true, `["prefix"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							false, "",
							true, `["pattern-x/**/*", "**/pattern-y/*", "pattern-z"]`,
						),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "3"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.0", "pattern-x/**/*"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.1", "**/pattern-y/*"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.2", "pattern-z"),
						),
					},
				},
			})
		})
		t.Run("and both trigger prefixes and patterns are populated", func(t *testing.T) {
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							true, `["prefix"]`,
							true, `["pattern"]`,
						),
						ExpectError: regexp.MustCompile(`Conflicting configuration`),
					},
				},
			})
		})
		t.Run("and both trigger prefixes and patterns are empty", func(t *testing.T) {
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							true, "[]",
							true, "[]",
						),
						ExpectError: regexp.MustCompile(`Conflicting configuration`),
					},
				},
			})
		})

		t.Run("change trigger prefixes to trigger patterns and vice-versa", func(t *testing.T) {
			workspace := &tfe.Workspace{}
			rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccMuxedProviders,
				CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, false,
							true, `["/prefix1", "/prefix2"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "2"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							false, true,
							false, "",
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							false, "",
							true, `["/pattern1", "/pattern2"]`,
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "2"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							true, `["/prefix1", "/prefix2", "another_one"]`,
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "3"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							true, `["/prefix1"]`,
							false, "[]",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "1"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
					{
						Config: testAccTFEWorkspace_triggersConfigurationGenerator(
							rInt,
							true, true,
							true, "[]",
							false, "",
						),
						Check: resource.ComposeTestCheckFunc(
							testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
							resource.TestCheckResourceAttr(
								"tfe_workspace.foobar", "trigger_patterns.#", "0"),
						),
					},
				},
			})
		})
	})
}

func testAccTFEWorkspace_triggersConfigurationGenerator(
	rInt int,
	fileTriggersEnabledPresent bool,
	fileTriggersEnabledValue bool,
	triggerPrefixesPresent bool,
	triggerPrefixesValue string,
	triggerPatternsPresent bool,
	triggerPatternsValue string,
) string {
	result := fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d-ff-on"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
 name                  = "workspace"
 organization          = tfe_organization.foobar.id
`, rInt)

	if fileTriggersEnabledPresent {
		result += fmt.Sprintf(`
file_triggers_enabled = %v
	`, fileTriggersEnabledValue)
	}
	if triggerPrefixesPresent {
		result += fmt.Sprintf(`
trigger_prefixes = %s
	`, triggerPrefixesValue)
	}
	if triggerPatternsPresent {
		result += fmt.Sprintf(`
trigger_patterns = %s
	`, triggerPatternsValue)
	}
	result += "}"
	return result
}

func TestAccTFEWorkspace_updateTriggerPatterns(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			// Create trigger prefixes first so we can verify they are being removed if we introduce trigger patterns
			{
				Config: testAccTFEWorkspace_triggerPrefixes(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "2"),
				),
			},
			// Overwrite prefixes with patterns
			{
				Config: testAccTFEWorkspace_triggerPatterns(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.0", "/modules/**/*"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.1", "/**/networking/*"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
				),
			},
			// Second update
			{
				Config: testAccTFEWorkspace_updateTriggerPatterns(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.#", "3"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.0", "/**/networking/*"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.1", "/another_module/*/test/*"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_patterns.2", "/**/resources/**/*"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "trigger_prefixes.#", "0"),
				),
			},
			{
				Config: testAccTFEWorkspace_updateEmptyTriggerPatterns(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "trigger_patterns.#", "0"),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "trigger_prefixes.#", "0"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_patternsAndPrefixesConflicting(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccTFEWorkspace_prefixesAndPatternsConflicting(rInt),
				ExpectError: regexp.MustCompile(`Conflicting configuration`),
			},
		},
	})
}

func TestAccTFEWorkspace_tagBindings(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicTagBindings(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.%", "3"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.keyA", "valueA"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.keyB", "valueB"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.keyC", "valueC"),
				),
			},
			{
				Config: testAccTFEWorkspace_basicTagBindingsRemoveOne(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.%", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.keyA", "valueA"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.keyB", "valueB"),
				),
			},
			{
				Config: testAccTFEWorkspace_basicTagBindingsRemoveAll(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.%", "0"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_changeTags(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				// create with 2 legacy tags and 3 tag bindings
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "fav"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.1", "test"),
				),
			},
			{
				// remove 1
				Config: testAccTFEWorkspace_basicRemoveTag(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "1"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "prod"),
				),
			},
			{
				// add 1
				Config: testAccTFEWorkspace_basicChangeTags(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "fav"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.1", "prod"),
				),
			},
			{
				// remove 1 again
				Config: testAccTFEWorkspace_basicRemoveTag(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "1"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "prod"),
				),
			},
			{
				// change unrelated attr
				Config: testAccTFEWorkspace_basicRemoveTagAlt(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "1"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "prod"),
				),
			},
			{
				// remove 1, add 2
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "fav"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.1", "test"),
				),
			},
			{
				// remove all
				Config: testAccTFEWorkspace_basicNoTags(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "0"),
				),
			},
			{
				// add 2
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "2"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.0", "fav"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.1", "test"),
				),
			},
			{
				// bad tags
				Config:      testAccTFEWorkspace_basicBadTag(rInt),
				ExpectError: regexp.MustCompile(`"-Hello" is not a valid tag name.`),
			},
			{
				Config: testAccTFEWorkspace_ignoreAdditional(rInt),
			},
			{
				PreConfig: func() {
					newTags := tfe.WorkspaceAddTagsOptions{Tags: []*tfe.Tag{{Name: "unmanaged"}}}
					err := tfeClient.Workspaces.AddTags(context.Background(), workspace.ID, newTags)
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccTFEWorkspace_ignoreAdditional(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tag_names.#", "2"),
					resource.TestCheckTypeSetElemAttr(
						"tfe_workspace.foobar", "tag_names.*", "foo"),
					resource.TestCheckTypeSetElemAttr(
						"tfe_workspace.foobar", "tag_names.*", "bar"),
					func(state *terraform.State) error {
						r, err := tfeClient.Workspaces.ListTags(context.Background(), workspace.ID, &tfe.WorkspaceTagListOptions{})
						if err != nil {
							return err
						}
						if len(r.Items) != 3 {
							return fmt.Errorf("expected 3 tags, got %d", len(r.Items))
						}
						for _, tag := range r.Items {
							if tag.Name == "unmanaged" {
								return nil
							}
						}
						return fmt.Errorf("unmanaged tag not found on workspace")
					},
				),
			},
		},
	})
}

func TestAccTFEWorkspace_effectiveTags(t *testing.T) {
	skipUnlessBeta(t)
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_effectiveTags(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists(
						"tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "tags.%", "1"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "effective_tags.%", "3"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "effective_tags.keyA", "valueA"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "effective_tags.keyB", "override"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "effective_tags.keyC", "valueC"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateSpeculative(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "speculative_enabled", "true"),
				),
			},

			{
				Config: testAccTFEWorkspace_basicSpeculativeOff(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "speculative_enabled", "false"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_structuredRunOutputDisabled(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "structured_run_output_enabled", "true"),
				),
			},

			{
				Config: testAccTFEWorkspace_updateStructuredRunOutput(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "structured_run_output_enabled", "false"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateVCSRepo(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccGithubPreCheck(t)
		},
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicForceDeleteEnabled(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_updateAddVCSRepo(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceUpdatedAddVCSRepoAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-add-vcs-repo"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", ""),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.tags_regex", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_updateUpdateVCSRepoBranch(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceUpdatedUpdateVCSRepoBranchAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-branch"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
				),
			},
			{
				Config: testAccTFEWorkspace_updateRemoveVCSRepo(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceUpdatedRemoveVCSRepoAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-remove-vcs-repo"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.#", "0"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateGitHubAppRepo(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccGithubPreCheck(t)
			testAccGHAInstallationPreCheck(t)
		},
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicForceDeleteEnabled(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "auto_apply", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "queue_all_runs", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "working_directory", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_updateAddGitHubAppRepo(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceUpdatedAddVCSRepoAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-add-vcs-repo"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", ""),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.tags_regex", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_updateUpdateGitHubAppRepoBranch(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceUpdatedUpdateVCSRepoBranchAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-branch"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
				),
			},
			{
				Config: testAccTFEWorkspace_updateRemoveVCSRepo(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceUpdatedRemoveVCSRepoAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-remove-vcs-repo"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.#", "0"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateVCSRepoTagsRegex(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccGithubPreCheck(t)
		},
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_updateUpdateVCSRepoTagsRegex(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-tags-regex"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.tags_regex", `\d+.\d+.\d+`),
				),
			},
			{
				Config: testAccTFEWorkspace_updateRemoveVCSRepoTagsRegex(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-tags-regex"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.tags_regex", ""),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateVCSRepoChangeTagRegexToTriggerPattern(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccGithubPreCheck(t)
		},
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_updateUpdateVCSRepoTagsRegex(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-tags-regex"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.tags_regex", `\d+.\d+.\d+`),
				),
			},
			{
				Config: testAccTFEWorkspace_updateToTriggerPatternsFromTagsRegex(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-tags-regex"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.tags_regex", ""),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateRemoveVCSRepoWithTagsRegex(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccGithubPreCheck(t)
		},
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_updateUpdateVCSRepoTagsRegex(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-tags-regex"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.tags_regex", `\d+.\d+.\d+`),
				),
			},
			{
				Config: testAccTFEWorkspace_updateRemoveVCSBlockFromTagsRegex(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-tags-regex"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "file_triggers_enabled", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.#", "0"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_sshKey(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
				),
			},

			{
				Config: testAccTFEWorkspace_sshKey(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributesSSHKey(workspace),
					resource.TestCheckResourceAttrSet(
						"tfe_workspace.foobar", "ssh_key_id"),
				),
			},

			{
				Config: testAccTFEWorkspace_noSSHKey(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_import(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
			},

			{
				ResourceName:            "tfe_workspace.foobar",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_delete"},
			},
			{
				ResourceName:            "tfe_workspace.foobar",
				ImportState:             true,
				ImportStateId:           fmt.Sprintf("tst-terraform-%d/workspace-test", rInt),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_delete"},
			},
		},
	})
}

func TestAccTFEWorkspace_importVCSBranch(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			testAccGithubPreCheck(t)
		},
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_updateUpdateVCSRepoBranch(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceUpdatedUpdateVCSRepoBranchAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "description", "workspace-test-update-vcs-repo-branch"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.identifier", envGithubWorkspaceIdentifier),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.branch", envGithubWorkspaceBranch),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "vcs_repo.0.ingress_submodules", "false"),
				),
			},

			{
				ResourceName:            "tfe_workspace.foobar",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_delete"},
			},
		},
	})
}

func TestAccTFEWorkspace_importProject(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_orgProjectWorkspace(rInt),
			},
			{
				ResourceName:            "tfe_workspace.foobar",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_delete"},
			},
		},
	})
}

func TestAccTFEWorkspace_importByIdentity(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspaceImportConfig(rInt),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity("tfe_workspace.foobar", map[string]knownvalue.Check{
						"id":       knownvalue.NotNull(),
						"hostname": knownvalue.StringExact(os.Getenv("TFE_HOSTNAME")),
					}),
				},
			},
			{
				ResourceName:            "tfe_workspace.foobar",
				ImportState:             true,
				ImportStateKind:         resource.ImportBlockWithResourceIdentity,
				ImportStateVerifyIgnore: []string{"force_delete", "remote_state_consumer_ids"},
			},
		},
	})
}

func TestAccTFEWorkspace_operationsAndExecutionModeInteroperability(t *testing.T) {
	skipIfEnterprise(t)

	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}

	org, orgCleanup := createBusinessOrganization(t, tfeClient)
	t.Cleanup(orgCleanup)

	workspace := &tfe.Workspace{}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_operationsTrue(org.Name),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "execution_mode", "remote"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "agent_pool_id", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_executionModeLocal(org.Name),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "execution_mode", "local"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "agent_pool_id", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_operationsFalse(org.Name),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "false"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "execution_mode", "local"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "agent_pool_id", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_executionModeRemote(org.Name),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "execution_mode", "remote"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "agent_pool_id", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_executionModeAgent(org.Name),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "operations", "true"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "execution_mode", "agent"),
					resource.TestCheckResourceAttrSet(
						"tfe_workspace.foobar", "agent_pool_id"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_globalRemoteState(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_globalRemoteStateFalse(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "global_remote_state", "false"),
				),
			},
			{
				Config: testAccTFEWorkspace_globalRemoteStateTrue(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "global_remote_state", "true"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_alterRemoteStateConsumers(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "global_remote_state", "true"),
				),
			},
			{
				Config: testAccTFEWorkspace_OneRemoteStateConsumer(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "global_remote_state", "false"),
					testAccCheckTFEWorkspaceHasRemoteConsumers("tfe_workspace.foobar", []string{"tfe_workspace.foobar_one"}),
				),
			},
			{
				Config: testAccTFEWorkspace_TwoRemoteStateConsumers(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "global_remote_state", "false"),
					testAccCheckTFEWorkspaceHasRemoteConsumers("tfe_workspace.foobar", []string{"tfe_workspace.foobar_one", "tfe_workspace.foobar_two"}),
				),
			},
			{
				Config: testAccTFEWorkspace_OneRemoteStateConsumer(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "global_remote_state", "false"),
					testAccCheckTFEWorkspaceHasRemoteConsumers("tfe_workspace.foobar", []string{"tfe_workspace.foobar_one"}),
				),
			},
			{
				Config: testAccTFEWorkspace_globalRemoteStateTrue(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "global_remote_state", "true"),
					testAccCheckTFEWorkspaceHasRemoteConsumers("tfe_workspace.foobar", []string{}),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_createWithRemoteStateConsumers(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_TwoRemoteStateConsumers(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "global_remote_state", "false"),
					testAccCheckTFEWorkspaceHasRemoteConsumers("tfe_workspace.foobar", []string{"tfe_workspace.foobar_one", "tfe_workspace.foobar_two"}),
				),
			},
		},
	})
}

// Test pagination works for remote state consumers. Adding over 100 consumers should result in a
// subsequent empty plan if pagination works correctly. The client fetches the maximum results per
// page (100) by default.
func TestAccTFEWorkspace_paginatedRemoteStateConsumers(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_OverAPageOfRemoteStateConsumers(rInt),
				Check:  resource.TestCheckResourceAttr("tfe_workspace.foobar", "remote_state_consumer_ids.#", "105"),
			},
		},
	})
}

func TestAccTFEWorkspace_delete_forceDeleteSettingDisabled(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
				),
			},
			{
				PreConfig: func() {
					_, err := tfeClient.Workspaces.Lock(ctx, workspace.ID, tfe.WorkspaceLockOptions{})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config:      testAccTFEWorkspace_basicDeleted(rInt),
				ExpectError: regexp.MustCompile(`.*Workspace is currently locked.`),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
				),
			},
			{
				PreConfig: func() {
					_, err := tfeClient.Workspaces.Unlock(ctx, workspace.ID)
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccTFEWorkspace_basicDeleted(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceDestroy,
				),
			},
		},
	})
}

func TestAccTFEWorkspace_delete_forceDeleteSettingEnabled(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicForceDeleteEnabled(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
				),
			},
			{
				PreConfig: func() {
					_, err := tfeClient.Workspaces.Lock(ctx, workspace.ID, tfe.WorkspaceLockOptions{})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccTFEWorkspace_basicDeleted(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceDestroy,
				),
			},
		},
	})
}

func TestTFEWorkspace_delete_withoutCanForceDeletePermission(t *testing.T) {
	// This test checks that workspace deletion works as expected when communicating with TFE servers which do not send
	// the CanForceDelete workspace permission. To simulate this we use the mock workspaces client and call the
	// workspace resource delete function directly, rather than use the usual resource.

	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	orgName := fmt.Sprintf("test-organization-%d", rInt)

	client := testTfeClient(t, testClientOptions{defaultOrganization: orgName})
	config := ConfiguredClient{Client: client}
	workspace, err := client.Workspaces.Create(ctx, orgName, tfe.WorkspaceCreateOptions{
		Name: tfe.String(fmt.Sprintf("test-workspace-%d", rInt)),
	})
	if err != nil {
		t.Fatalf("unexpected err creating mock workspace %v", err)
	}
	workspace.Permissions.CanForceDelete = nil
	workspace.ResourceCount = 2

	rd := resourceTFEWorkspace().TestResourceData()
	rd.SetId(workspace.ID)
	err = rd.Set("force_delete", false)
	if err != nil {
		t.Fatalf("unexpected err creating configuration state %v", err)
	}

	err = resourceTFEWorkspaceDelete(rd, config)
	if err == nil {
		t.Fatalf("Expected an error deleting workspace with CanForceDelete=nil, force_delete=false, and %v resources", workspace.ResourceCount)
	}

	workspace.ResourceCount = 0

	err = resourceTFEWorkspaceDelete(rd, config)
	if err == nil {
		t.Fatalf("Expected an error deleting workspace with CanForceDelete=nil and force_delete=false")
	}
	expectedErrSubstring := "This version of Terraform Enterprise does not support workspace safe-delete. Workspaces must be force deleted by setting force_delete=true"
	if !strings.Contains(err.Error(), expectedErrSubstring) {
		t.Fatalf("Expected error contains %s but got %s", expectedErrSubstring, err.Error())
	}

	// now attempt with force_delete=true and confirm that it successfully removes the workspace
	err = rd.Set("force_delete", true)
	if err != nil {
		t.Fatalf("Unexpected err creating configuration state %v", err)
	}

	err = resourceTFEWorkspaceDelete(rd, config)
	if err != nil {
		t.Fatalf("Unexpected err deleting mock workspace %v", err)
	}

	workspace, err = client.Workspaces.ReadByID(ctx, workspace.ID)
	if !errors.Is(err, tfe.ErrResourceNotFound) {
		t.Fatalf("Expected workspace %s to have been deleted", workspace.ID)
	}
}

func testAccCheckTFEWorkspaceHTMLURLHasSuffix(resourceName, suffix string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("not found: %s", resourceName)
		}

		url := rs.Primary.Attributes["html_url"]
		if !strings.HasSuffix(url, suffix) {
			return fmt.Errorf("expected %q to have suffix %q", url, suffix)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceExists(n string, workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No instance ID is set")
		}

		// Get the workspace
		w, err := testAccConfiguredClient.Client.Workspaces.ReadByID(ctx, rs.Primary.ID)
		if err != nil {
			return err
		}

		*workspace = *w

		return nil
	}
}

// As of 4/20/2020 there is a bug that will cause the provider to panic
// if a workspace is deleted outside of terraform. This case is handled
// by the data_workspace but not resource_workspace.
//
// This test demonstrates the bug.
//
// panic: runtime error: invalid memory address or nil pointer dereference
// resource_tfe_workspace.go:208 resourceTFEWorkspaceRead(...)
func testAccCheckTFEWorkspacePanic(n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		// Grab the resource out of the state and delete it from HCP Terraform and Terraform Enterprise directly.
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		err := testAccConfiguredClient.Client.Workspaces.DeleteByID(ctx, rs.Primary.ID)
		if err != nil {
			return fmt.Errorf("Could not delete %s: %w", n, err)
		}

		// Read the workspace again using the lower level resource reader
		// which will trigger the panic
		rd := &schema.ResourceData{}
		rd.SetId(rs.Primary.ID)

		err = resourceTFEWorkspaceRead(rd, *testAccConfiguredClient)
		if err != nil && !errors.Is(err, tfe.ErrResourceNotFound) {
			return fmt.Errorf("Could not re-read resource directly: %w", err)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceHasRemoteConsumers(ws string, wsConsumers []string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rsWorkspace, ok := s.RootModule().Resources[ws]
		if !ok {
			return fmt.Errorf("Not found: %s", ws)
		}
		numConsumersStr := rsWorkspace.Primary.Attributes["remote_state_consumer_ids.#"]
		numConsumers, _ := strconv.Atoi(numConsumersStr)

		remoteConsumerMap := map[string]struct{}{}
		for i := 0; i < numConsumers; i++ {
			consumer := rsWorkspace.Primary.Attributes[fmt.Sprintf("remote_state_consumer_ids.%d", i)]
			remoteConsumerMap[consumer] = struct{}{}
		}

		for _, consumer := range wsConsumers {
			remoteConsumer, ok := s.RootModule().Resources[consumer]
			if !ok {
				return fmt.Errorf("Not found: %s", consumer)
			}
			consumerID := remoteConsumer.Primary.Attributes["id"]
			if _, hasConsumer := remoteConsumerMap[consumerID]; !hasConsumer {
				return fmt.Errorf("The Workspace %s does not appear to be a remote state consumer for %s", rsWorkspace.Primary.ID, consumerID)
			}
		}

		return nil
	}
}

// Helper that checks the actual workspace attribute values in the remote
// service (as opposed to just checking the terraform resource state). This
// makes hardcoded assumptions about the attribute values in the configuration,
// so it can only be used with configs that match those assumptions.
func testAccCheckTFEWorkspaceAttributes(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Name != "workspace-test" {
			return fmt.Errorf("Bad name: %s", workspace.Name)
		}

		if workspace.AutoApply != true {
			return fmt.Errorf("Bad auto apply: %t", workspace.AutoApply)
		}

		if workspace.Operations != true {
			return fmt.Errorf("Bad operations: %t", workspace.Operations)
		}

		if workspace.ExecutionMode != "remote" {
			return fmt.Errorf("Bad execution mode: %s", workspace.ExecutionMode)
		}

		if workspace.QueueAllRuns != true {
			return fmt.Errorf("Bad queue all runs: %t", workspace.QueueAllRuns)
		}

		if workspace.SSHKey != nil {
			return fmt.Errorf("Bad SSH key: %v", workspace.SSHKey)
		}

		if workspace.WorkingDirectory != "" {
			return fmt.Errorf("Bad working directory: %s", workspace.WorkingDirectory)
		}

		if len(workspace.TriggerPrefixes) != 0 {
			return fmt.Errorf("Bad trigger prefixes: %s", workspace.TriggerPrefixes)
		}

		if workspace.ResourceCount > 0 {
			return fmt.Errorf("Bad resource count: %d", workspace.ResourceCount)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceMonorepoAttributes(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Name != "workspace-monorepo" {
			return fmt.Errorf("Bad name: %s", workspace.Name)
		}

		if workspace.FileTriggersEnabled != true {
			return fmt.Errorf("Bad file triggers enabled: %t", workspace.FileTriggersEnabled)
		}

		triggerPrefixes := []string{"/modules", "/shared"}
		if len(workspace.TriggerPrefixes) != len(triggerPrefixes) {
			return fmt.Errorf("Bad trigger prefixes length: %d", len(workspace.TriggerPrefixes))
		}
		for i := range triggerPrefixes {
			if workspace.TriggerPrefixes[i] != triggerPrefixes[i] {
				return fmt.Errorf("Bad trigger prefixes %v", workspace.TriggerPrefixes)
			}
		}

		if workspace.WorkingDirectory != "/db" {
			return fmt.Errorf("Bad working directory: %s", workspace.WorkingDirectory)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceRename(orgName string) func() {
	return func() {
		w, err := testAccConfiguredClient.Client.Workspaces.Update(
			context.Background(),
			orgName,
			"workspace-test",
			tfe.WorkspaceUpdateOptions{Name: tfe.String("renamed-out-of-band")},
		)
		if err != nil {
			log.Fatalf("Could not rename the workspace out of band: %v", err)
		}

		if w.Name != "renamed-out-of-band" {
			log.Fatalf("Failed to rename the workspace out of band: %v", err)
		}
	}
}

func testAccCheckTFEWorkspaceAttributesUpdated(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Name != "workspace-updated" {
			return fmt.Errorf("Bad name: %s", workspace.Name)
		}

		if workspace.AutoApply != false {
			return fmt.Errorf("Bad auto apply: %t", workspace.AutoApply)
		}

		if workspace.Operations != false {
			return fmt.Errorf("Bad operations: %t", workspace.Operations)
		}

		if workspace.ExecutionMode != "local" {
			return fmt.Errorf("Bad execution mode: %s", workspace.ExecutionMode)
		}

		if workspace.QueueAllRuns != false {
			return fmt.Errorf("Bad queue all runs: %t", workspace.QueueAllRuns)
		}

		if workspace.TerraformVersion != "0.11.1" {
			return fmt.Errorf("Bad Terraform version: %s", workspace.TerraformVersion)
		}

		if workspace.WorkingDirectory != "terraform/test" {
			return fmt.Errorf("Bad working directory: %s", workspace.WorkingDirectory)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceAttributesUpdatedAddWorkingDirectory(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Name != "workspace-updated" {
			return fmt.Errorf("Bad name: %s", workspace.Name)
		}

		if workspace.WorkingDirectory != "terraform/test" {
			return fmt.Errorf("Today Bad working directory: %s", workspace.WorkingDirectory)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceAttributesUpdatedRemoveWorkingDirectory(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Name != "workspace-updated" {
			return fmt.Errorf("Bad name: %s", workspace.Name)
		}

		if workspace.WorkingDirectory != "" {
			return fmt.Errorf("Today Bad working directory: %s", workspace.WorkingDirectory)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceAttributesSSHKey(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.SSHKey == nil {
			return fmt.Errorf("Bad SSH key: %v", workspace.SSHKey)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceUpdatedAddVCSRepoAttributes(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Description != "workspace-test-add-vcs-repo" {
			return fmt.Errorf("Bad description: %s", workspace.Name)
		}

		if workspace.VCSRepo == nil {
			return fmt.Errorf("Bad VCS repo: %v", workspace.VCSRepo)
		}

		if workspace.VCSRepo.Branch != "" {
			return fmt.Errorf("Bad VCS repo branch: %v", workspace.VCSRepo.Branch)
		}

		if workspace.VCSRepo.Identifier != envGithubWorkspaceIdentifier {
			return fmt.Errorf("Bad VCS repo identifier: %v", workspace.VCSRepo.Identifier)
		}

		if workspace.VCSRepo.IngressSubmodules != false {
			return fmt.Errorf("Bad VCS repo ingress submodules: %v", workspace.VCSRepo.IngressSubmodules)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceUpdatedUpdateVCSRepoBranchAttributes(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Description != "workspace-test-update-vcs-repo-branch" {
			return fmt.Errorf("Bad description: %s", workspace.Name)
		}

		if workspace.VCSRepo == nil {
			return fmt.Errorf("Bad VCS repo: %v", workspace.VCSRepo)
		}

		if workspace.VCSRepo.Branch != envGithubWorkspaceBranch {
			return fmt.Errorf("Bad VCS repo branch: %v", workspace.VCSRepo.Branch)
		}

		if workspace.VCSRepo.Identifier != envGithubWorkspaceIdentifier {
			return fmt.Errorf("Bad VCS repo identifier: %v", workspace.VCSRepo.Identifier)
		}

		if workspace.VCSRepo.IngressSubmodules != false {
			return fmt.Errorf("Bad VCS repo ingress submodules: %v", workspace.VCSRepo.IngressSubmodules)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceUpdatedRemoveVCSRepoAttributes(
	workspace *tfe.Workspace) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if workspace.Description != "workspace-test-remove-vcs-repo" {
			return fmt.Errorf("Bad description: %s", workspace.Name)
		}

		if workspace.VCSRepo != nil {
			return fmt.Errorf("Bad VCS repo: %v", workspace.VCSRepo)
		}

		return nil
	}
}

func testAccCheckTFEWorkspaceDestroy(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "tfe_workspace" {
			continue
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No instance ID is set")
		}

		_, err := testAccConfiguredClient.Client.Workspaces.ReadByID(ctx, rs.Primary.ID)
		if err == nil {
			return fmt.Errorf("Workspace %s still exists", rs.Primary.ID)
		}
	}

	return nil
}

func TestAccTFEWorkspace_basicAssessmentsEnabled(t *testing.T) {
	skipIfEnterprise(t)

	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					testAccCheckTFEWorkspaceAttributes(workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-test"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "assessments_enabled", "false"),
				),
			},
			{
				Config: testAccTFEWorkspace_updateAssessmentsEnabled(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "name", "workspace-updated"),
					resource.TestCheckResourceAttr(
						"tfe_workspace.foobar", "assessments_enabled", "true"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_createWithAutoDestroyAt(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyAt(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", "2100-01-01T00:00:00Z"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateWithAutoDestroyAt(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", ""),
				),
			},
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyAt(rInt),
				Check:  resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", "2100-01-01T00:00:00Z"),
			},
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check:  resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", ""),
			},
		},
	})
}

func TestAccTFEWorkspace_createWithAutoDestroyDuration(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyDuration(rInt, "1d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", "1d"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateWithAutoDestroyDuration(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyDuration(rInt, "1d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", "1d"),
				),
			},
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyAt(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", ""),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", "2100-01-01T00:00:00Z"),
				),
			},
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyDuration(rInt, "1d"),
				Check:  resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", "1d"),
			},
			{
				Config: testAccTFEWorkspace_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", ""),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", ""),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_validationAutoDestroyDuration(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	values := []string{"d", "1w", "1d1", "123456h"}
	steps := []resource.TestStep{}
	for _, value := range values {
		steps = append(steps, resource.TestStep{
			Config:      testAccTFEWorkspace_basicWithAutoDestroyDuration(rInt, value),
			ExpectError: regexp.MustCompile("must be 1-4 digits followed by d or h"),
		})
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps:                    steps,
	})
}

func TestAccTFEWorkspace_createWithAutoDestroyDurationInProject(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyDurationInProject(rInt, "1d", "3d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", "3d"),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "inherits_project_auto_destroy", "false"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateWithAutoDestroyDurationInProject(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyDurationInProject(rInt, "1d", "3d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", "3d"),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "inherits_project_auto_destroy", "false"),
				),
			},
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyDurationInProject(rInt, "2d", "5d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", "5d"),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "inherits_project_auto_destroy", "false"),
				),
			},
			{
				Config: testAccTFEWorkspace_basicInProject(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_activity_duration", ""),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "inherits_project_auto_destroy", "true"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_createWithAutoDestroyAtInProject(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyAtInProject(rInt, "1d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", "2100-01-01T00:00:00Z"),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "inherits_project_auto_destroy", "false"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_updateWithAutoDestroyAtInProject(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithAutoDestroyAtInProject(rInt, "1d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", "2100-01-01T00:00:00Z"),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "inherits_project_auto_destroy", "false"),
				),
			},
			{
				Config: testAccTFEWorkspace_basicInProject(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", &tfe.Workspace{}),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "auto_destroy_at", ""),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "inherits_project_auto_destroy", "true"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_createWithSourceURL(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccTFEWorkspace_basicWithSourceURL(rInt),
				ExpectError: regexp.MustCompile(`Missing required argument`),
			},
		},
	})
}

func TestAccTFEWorkspace_createWithSourceName(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccTFEWorkspace_basicWithSourceName(rInt),
				ExpectError: regexp.MustCompile(`Missing required argument`),
			},
		},
	})
}

func TestAccTFEWorkspace_createWithSourceURLAndName(t *testing.T) {
	workspace := &tfe.Workspace{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspace_basicWithSourceURLAndName(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEWorkspaceExists("tfe_workspace.foobar", workspace),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "source_url", "https://example.com"),
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "source_name", "Example Source"),
				),
			},
		},
	})
}

func TestAccTFEWorkspace_HYOKEnabled(t *testing.T) {
	skipUnlessHYOKEnabled(t)

	tfeClient, err := getClientUsingEnv()
	if err != nil {
		t.Fatal(err)
	}

	org, orgCleanup := createPremiumOrganization(t, tfeClient)
	t.Cleanup(orgCleanup)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEWorkspaceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEWorkspaceConfig(org.Name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tfe_workspace.foobar", "organization", org.Name),
					resource.TestCheckResourceAttrSet("tfe_workspace.foobar", "hyok_enabled"),
				),
			},
		},
	})
}

func testAccTFEWorkspace_basic(rInt int) string {
	// Only test auto-apply-run-trigger outside enterprise... once the feature
	// flag is removed, just put it in the normal config.
	var aart string
	if !enterpriseEnabled() {
		aart = "auto_apply_run_trigger = true\n"
	}

	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  %s
}`, rInt, aart)
}

func testAccTFEWorkspace_basicTagBindings(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  tags = {
	  keyA = "valueA"
	  keyB = "valueB"
	  keyC = "valueC"
  }
}`, rInt)
}

func testAccTFEWorkspace_basicTagBindingsRemoveOne(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  tags = {
	  keyA = "valueA"
	  keyB = "valueB"
  }
}`, rInt)
}

func testAccTFEWorkspace_basicTagBindingsRemoveAll(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  tags = {}
}`, rInt)
}

func testAccTFEWorkspace_HTMLURL(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  name = "testproject"
  organization = tfe_organization.foobar.id
	description = tfe_workspace.foobar.html_url
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
}`, rInt)
}

func testAccTFEWorkspace_HTMLURLRenamed(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  name = "testproject"
  organization = tfe_organization.foobar.id
	description = tfe_workspace.foobar.html_url
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test-renamed"
  organization       = tfe_organization.foobar.id
}`, rInt)
}

func testAccTFEWorkspace_defaultOrg() string {
	return `
resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
}`
}

func testAccTFEWorkspace_defaultOrgExplicit(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
	organization       = "tst-default-org-%d"
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
}`, rInt)
}

func testAccTFEWorkspace_orgProjectWorkspace(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  name = "testproject"
  organization = tfe_organization.foobar.id
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  project_id		 = tfe_project.foobar.id
}`, rInt)
}

func testAccTFEWorkspace_orgProjectWorkspaceOtherProject(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  name = "testproject"
  organization = tfe_organization.foobar.id
}

resource "tfe_project" "new_project" {
  name = "testproject2"
  organization = tfe_organization.foobar.id
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  project_id		 = tfe_project.new_project.id
}`, rInt)
}

func testAccTFEWorkspace_basicChangeTags(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  auto_apply         = true
  tag_names          = ["fav", "prod"]
}`, rInt)
}

func testAccTFEWorkspace_basicNoTags(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  auto_apply         = true
  tag_names          = []
}`, rInt)
}

func testAccTFEWorkspace_ignoreAdditional(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}
resource "tfe_workspace" "foobar" {
  name                        = "workspace-test"
  organization                = tfe_organization.foobar.id
  auto_apply                  = true
  tag_names                   = ["foo", "bar"]
  ignore_additional_tag_names = true
}`, rInt)
}

func testAccTFEWorkspace_basicBadTag(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  auto_apply         = true
  tag_names          = ["-Hello"]
}`, rInt)
}

func testAccTFEWorkspace_basicRemoveTag(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  auto_apply         = true
  tag_names          = ["prod"]
}`, rInt)
}

func testAccTFEWorkspace_basicRemoveTagAlt(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  auto_apply         = false
  tag_names          = ["prod"]
}`, rInt)
}

func testAccTFEWorkspace_basicFileTriggersOff(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace-test"
  organization          = tfe_organization.foobar.id
  auto_apply            = true
  file_triggers_enabled = false
}`, rInt)
}

func testAccTFEWorkspace_basicDeleted(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}`, rInt)
}

func testAccTFEWorkspace_basicForceDeleteEnabled(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  force_delete       = true
}`, rInt)
}

func testAccTFEWorkspace_basicWithAutoDestroyAt(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                          = "workspace-test"
  organization                  = tfe_organization.foobar.id
  auto_apply                    = true
  file_triggers_enabled         = false
  auto_destroy_at               = "2100-01-01T00:00:00Z"
}`, rInt)
}

func testAccTFEWorkspace_basicWithAutoDestroyAtInProject(rInt int, projectDuration string) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "new_project" {
  name = "testproject"
  organization = tfe_organization.foobar.id
  auto_destroy_activity_duration = "%s"
}

resource "tfe_workspace" "foobar" {
  name                           = "workspace-test"
  organization                   = tfe_organization.foobar.id
  project_id		             = tfe_project.new_project.id
  auto_apply                     = true
  auto_destroy_at                = "2100-01-01T00:00:00Z"
}`, rInt, projectDuration)
}

func testAccTFEWorkspace_basicWithAutoDestroyDuration(rInt int, value string) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                           = "workspace-test"
  organization                   = tfe_organization.foobar.id
  auto_apply                     = true
  file_triggers_enabled          = false
  auto_destroy_activity_duration = "%s"
}`, rInt, value)
}

func testAccTFEWorkspace_basicWithAutoDestroyDurationInProject(rInt int, projectDuration string, workspaceDuration string) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "new_project" {
  name = "testproject"
  organization = tfe_organization.foobar.id
  auto_destroy_activity_duration = "%s"
}

resource "tfe_workspace" "foobar" {
  name                           = "workspace-test"
  organization                   = tfe_organization.foobar.id
  project_id		             = tfe_project.new_project.id
  auto_apply                     = true
  auto_destroy_activity_duration = "%s"
}`, rInt, projectDuration, workspaceDuration)
}

func testAccTFEWorkspace_basicInProject(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "new_project" {
  name = "testproject"
  organization = tfe_organization.foobar.id
}

resource "tfe_workspace" "foobar" {
  name                           = "workspace-test"
  project_id		             = tfe_project.new_project.id
  organization                   = tfe_organization.foobar.id
  auto_apply                     = true
}`, rInt)
}

func testAccTFEWorkspace_operationsTrue(organization string) string {
	return fmt.Sprintf(`
resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  organization = "%s"
  operations = true
}`, organization)
}

func testAccTFEWorkspace_operationsFalse(organization string) string {
	return fmt.Sprintf(`
resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  organization = "%s"
  operations = false
}`, organization)
}

func testAccTFEWorkspace_executionModeRemote(organization string) string {
	return fmt.Sprintf(`
resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  organization = "%s"
  execution_mode = "remote"
}`, organization)
}

func testAccTFEWorkspace_executionModeLocal(organization string) string {
	return fmt.Sprintf(`
resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  organization = "%s"
  execution_mode = "local"
}`, organization)
}

func testAccTFEWorkspace_executionModeAgent(organization string) string {
	return fmt.Sprintf(`
resource "tfe_agent_pool" "foobar" {
  name = "agent-pool-test"
  organization = "%s"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  organization = "%s"
  execution_mode = "agent"
  agent_pool_id = tfe_agent_pool.foobar.id
}`, organization, organization)
}

func testAccTFEWorkspace_basicSpeculativeOff(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace-test"
  organization          = tfe_organization.foobar.id
  auto_apply            = true
  speculative_enabled = false
}`, rInt)
}

func testAccTFEWorkspace_monorepo(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace-monorepo"
  organization          = tfe_organization.foobar.id
  file_triggers_enabled = true
  trigger_prefixes      = ["/modules", "/shared"]
  working_directory     = "/db"
}`, rInt)
}

func testAccTFEWorkspace_renamed(rInt int) string {
	// Only test auto-apply-run-trigger outside enterprise... once the feature
	// flag is removed, just put it in the normal config.
	var aart string
	if !enterpriseEnabled() {
		aart = "auto_apply_run_trigger = true\n"
	}

	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "renamed-out-of-band"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  %s
}`, rInt, aart)
}

func testAccTFEWorkspace_update(rInt int) string {
	// Only test auto-apply-run-trigger outside enterprise... once the feature
	// flag is removed, just put it in the normal config.
	var aart string
	if !enterpriseEnabled() {
		aart = "auto_apply_run_trigger = false\n"
	}

	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace-updated"
  organization          = tfe_organization.foobar.id
  allow_destroy_plan    = true
  auto_apply            = false
  file_triggers_enabled = true
  queue_all_runs        = false
  terraform_version     = "0.11.1"
  trigger_prefixes      = ["/modules", "/shared"]
  working_directory     = "terraform/test"
  operations            = false
  %s
}`, rInt, aart)
}

func testAccTFEWorkspace_updateAssessmentsEnabled(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace-updated"
  organization          = tfe_organization.foobar.id
  description           = "My favorite workspace!"
  assessments_enabled   = true
  allow_destroy_plan    = false
  auto_apply            = true
  tag_names             = ["fav", "test"]
  terraform_version     = "0.15.4"
}`, rInt)
}

func testAccTFEWorkspace_updateAddWorkingDirectory(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace-updated"
  organization          = tfe_organization.foobar.id
  auto_apply            = false
  working_directory     = "terraform/test"
}`, rInt)
}

func testAccTFEWorkspace_updateRemoveWorkingDirectory(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace-updated"
  organization          = tfe_organization.foobar.id
  auto_apply            = false
}`, rInt)
}

func testAccTFEWorkspace_sshKey(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_ssh_key" "foobar" {
  name         = "ssh-key-test"
  organization = tfe_organization.foobar.id
  key          = "SSH-KEY-CONTENT"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  organization = tfe_organization.foobar.id
  auto_apply   = true
  ssh_key_id   = tfe_ssh_key.foobar.id
}`, rInt)
}

func testAccTFEWorkspace_noSSHKey(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_ssh_key" "foobar" {
  name         = "ssh-key-test"
  organization = tfe_organization.foobar.id
  key          = "SSH-KEY-CONTENT"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  organization = tfe_organization.foobar.id
  auto_apply   = true
}`, rInt)
}

func testAccTFEWorkspace_triggerPrefixes(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d-ff-on"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace"
  organization          = tfe_organization.foobar.id
  trigger_prefixes      = ["/modules", "/shared"]
}`, rInt)
}

func testAccTFEWorkspace_updateEmptyTriggerPrefixes(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d-ff-on"
  email = "admin@company.com"
}
resource "tfe_workspace" "foobar" {
  name                  = "workspace-test"
  organization          = tfe_organization.foobar.id
  auto_apply            = true
  trigger_prefixes      = []
}`, rInt)
}

func testAccTFEWorkspace_triggerPatterns(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d-ff-on"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace"
  organization          = tfe_organization.foobar.id
  trigger_patterns      = ["/modules/**/*", "/**/networking/*"]
}`, rInt)
}

func testAccTFEWorkspace_updateTriggerPatterns(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d-ff-on"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                  = "workspace"
  organization          = tfe_organization.foobar.id
  trigger_patterns      = ["/**/networking/*", "/another_module/*/test/*", "/**/resources/**/*"]
}`, rInt)
}

func testAccTFEWorkspace_updateEmptyTriggerPatterns(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d-ff-on"
  email = "admin@company.com"
}
resource "tfe_workspace" "foobar" {
  name                  = "workspace-test"
  organization          = tfe_organization.foobar.id
  auto_apply            = true
  trigger_patterns      = []
}`, rInt)
}

func testAccTFEWorkspace_prefixesAndPatternsConflicting(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d-ff-on"
  email = "admin@company.com"
}
resource "tfe_workspace" "foobar" {
  name                  = "workspace-test"
  organization          = tfe_organization.foobar.id
  trigger_prefixes      = []
  trigger_patterns      = []
}`, rInt)
}

func testAccTFEWorkspace_updateAddVCSRepo(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_oauth_client" "test" {
  organization     = tfe_organization.foobar.id
  api_url          = "https://api.github.com"
  http_url         = "https://github.com"
  oauth_token      = "%s"
  service_provider = "github"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  description  = "workspace-test-add-vcs-repo"
  organization = tfe_organization.foobar.id
  auto_apply   = true
  force_delete = true
  vcs_repo {
    identifier     = "%s"
    oauth_token_id = tfe_oauth_client.test.oauth_token_id
  }
}
`,
		rInt,
		envGithubToken,
		envGithubWorkspaceIdentifier,
	)
}

func testAccTFEWorkspace_updateAddGitHubAppRepo(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  description  = "workspace-test-add-vcs-repo"
  organization = tfe_organization.foobar.id
  auto_apply   = true
  force_delete = true
  vcs_repo {
    identifier     = "%s"
    github_app_installation_id = "%s"
  }
}
`,
		rInt,
		envGithubWorkspaceIdentifier,
		envGithubAppInstallationID,
	)
}

func testAccTFEWorkspace_updateUpdateVCSRepoBranch(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_oauth_client" "test" {
  organization     = tfe_organization.foobar.id
  api_url          = "https://api.github.com"
  http_url         = "https://github.com"
  oauth_token      = "%s"
  service_provider = "github"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  description  = "workspace-test-update-vcs-repo-branch"
  organization = tfe_organization.foobar.id
  auto_apply   = true
  force_delete = true
  vcs_repo {
    identifier     = "%s"
    oauth_token_id = tfe_oauth_client.test.oauth_token_id
    branch         = "%s"
  }
}
`,
		rInt,
		envGithubToken,
		envGithubWorkspaceIdentifier,
		envGithubWorkspaceBranch,
	)
}

func testAccTFEWorkspace_updateUpdateGitHubAppRepoBranch(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  description  = "workspace-test-update-vcs-repo-branch"
  organization = tfe_organization.foobar.id
  auto_apply   = true
  force_delete = true
  vcs_repo {
    identifier     = "%s"
    github_app_installation_id = "%s"
    branch         = "%s"
  }
}
`,
		rInt,
		envGithubWorkspaceIdentifier,
		envGithubAppInstallationID,
		envGithubWorkspaceBranch,
	)
}

func testAccTFEWorkspace_updateRemoveVCSRepo(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name         = "workspace-test"
  description  = "workspace-test-remove-vcs-repo"
  organization = tfe_organization.foobar.id
  auto_apply   = true
  force_delete = true
}
`, rInt)
}

func testAccTFEWorkspace_updateUpdateVCSRepoTagsRegex(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-tf-%d-git-tag-ff-on"
  email = "admin@company.com"
}

resource "tfe_oauth_client" "test" {
  organization     = tfe_organization.foobar.id
  api_url          = "https://api.github.com"
  http_url         = "https://github.com"
  oauth_token      = "%s"
  service_provider = "github"
}

resource "tfe_workspace" "foobar" {
  name         			= "workspace-test"
  description  			= "workspace-test-update-vcs-repo-tags-regex"
  organization 			= tfe_organization.foobar.id
  auto_apply   			= true
  force_delete          = true
  file_triggers_enabled = false
  vcs_repo {
    identifier     = "%s"
    oauth_token_id = tfe_oauth_client.test.oauth_token_id
    branch         = "%s"
	  tags_regex     = "\\d+.\\d+.\\d+"
  }
}
`,
		rInt,
		envGithubToken,
		envGithubWorkspaceIdentifier,
		envGithubWorkspaceBranch,
	)
}

func testAccTFEWorkspace_updateRemoveVCSRepoTagsRegex(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-tf-%d-git-tag-ff-on"
  email = "admin@company.com"
}

resource "tfe_oauth_client" "test" {
  organization     = tfe_organization.foobar.id
  api_url          = "https://api.github.com"
  http_url         = "https://github.com"
  oauth_token      = "%s"
  service_provider = "github"
}

resource "tfe_workspace" "foobar" {
  name         			= "workspace-test"
  description  			= "workspace-test-update-vcs-repo-tags-regex"
  organization 			= tfe_organization.foobar.id
  auto_apply   			= true
  force_delete          = true
  file_triggers_enabled = false
  vcs_repo {
    identifier     = "%s"
    oauth_token_id = tfe_oauth_client.test.oauth_token_id
    branch         = "%s"
	  tags_regex     = ""
  }
}
`,
		rInt,
		envGithubToken,
		envGithubWorkspaceIdentifier,
		envGithubWorkspaceBranch,
	)
}

func testAccTFEWorkspace_updateToTriggerPatternsFromTagsRegex(rInt int) string {
	return fmt.Sprintf(`
	resource "tfe_organization" "foobar" {
		name  = "tst-tf-%d-git-tag-ff-on"
		email = "admin@company.com"
	}

	resource "tfe_oauth_client" "test" {
		organization     = tfe_organization.foobar.id
		api_url          = "https://api.github.com"
		http_url         = "https://github.com"
		oauth_token      = "%s"
		service_provider = "github"
	}

	resource "tfe_workspace" "foobar" {
		name         			= "workspace-test"
		description  			= "workspace-test-update-vcs-repo-tags-regex"
		organization 			= tfe_organization.foobar.id
		auto_apply   			= true
        force_delete            = true
		file_triggers_enabled   = true
		trigger_patterns        = ["foo/**/*"]
		vcs_repo {
			identifier     = "%s"
			oauth_token_id = tfe_oauth_client.test.oauth_token_id
			branch         = "%s"
		}
	}
	`,
		rInt,
		envGithubToken,
		envGithubWorkspaceIdentifier,
		envGithubWorkspaceBranch,
	)
}

func testAccTFEWorkspace_updateRemoveVCSBlockFromTagsRegex(rInt int) string {
	return fmt.Sprintf(`
	resource "tfe_organization" "foobar" {
		name  = "tst-tf-%d-git-tag-ff-on"
		email = "admin@company.com"
	}

	resource "tfe_oauth_client" "test" {
		organization     = tfe_organization.foobar.id
		api_url          = "https://api.github.com"
		http_url         = "https://github.com"
		oauth_token      = "%s"
		service_provider = "github"
	}

	resource "tfe_workspace" "foobar" {
		name         			= "workspace-test"
		description  			= "workspace-test-update-vcs-repo-tags-regex"
		organization 			= tfe_organization.foobar.id
		auto_apply   			= true
    	force_delete            = true
		file_triggers_enabled   = true
		trigger_patterns        = ["foo/**/*"]
	}
	`,
		rInt,
		envGithubToken,
	)
}

func testAccTFEWorkspace_globalRemoteStateFalse(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                = "workspace-test"
  organization        = tfe_organization.foobar.id
  description         = "My favorite workspace!"
  allow_destroy_plan  = false
  auto_apply          = true
  global_remote_state = false
}`, rInt)
}

func testAccTFEWorkspace_globalRemoteStateTrue(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                = "workspace-test"
  organization        = tfe_organization.foobar.id
  description         = "My favorite workspace!"
  allow_destroy_plan  = false
  auto_apply          = true
  global_remote_state = true
	remote_state_consumer_ids = []
}`, rInt)
}

func testAccTFEWorkspace_TwoRemoteStateConsumers(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  allow_destroy_plan = false
  auto_apply = true
  global_remote_state = false
  remote_state_consumer_ids = [tfe_workspace.foobar_one.id, tfe_workspace.foobar_two.id]
}

resource "tfe_workspace" "foobar_one" {
  name               = "workspace-test-1"
  organization       = tfe_organization.foobar.id
}

resource "tfe_workspace" "foobar_two" {
  name               = "workspace-test-2"
  organization       = tfe_organization.foobar.id
}`, rInt)
}

func testAccTFEWorkspace_OneRemoteStateConsumer(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  allow_destroy_plan = false
  auto_apply = true
  global_remote_state = false
  remote_state_consumer_ids = [tfe_workspace.foobar_one.id]
}

resource "tfe_workspace" "foobar_one" {
  name               = "workspace-test-1"
  organization       = tfe_organization.foobar.id
}

resource "tfe_workspace" "foobar_two" {
  name               = "workspace-test-2"
  organization       = tfe_organization.foobar.id
}`, rInt)
}

func testAccTFEWorkspace_OverAPageOfRemoteStateConsumers(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  allow_destroy_plan = false
  auto_apply = true
  global_remote_state = false
  remote_state_consumer_ids = tfe_workspace.state_consumers[*].id
}

resource "tfe_workspace" "state_consumers" {
  count = 105

  name               = "remote-state-consumer-${count.index}"
  organization       = tfe_organization.foobar.id
}`, rInt)
}

func testAccTFEWorkspace_updateStructuredRunOutput(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name                          = "workspace-test"
  organization                  = tfe_organization.foobar.id
  auto_apply                    = true
  structured_run_output_enabled = false
}`, rInt)
}

func testAccTFEWorkspace_basicWithSourceURL(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}
resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  source_url         = "https://example.com"
}`, rInt)
}

func testAccTFEWorkspace_basicWithSourceName(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}
resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  source_name        = "Example Source"
}`, rInt)
}

func testAccTFEWorkspace_basicWithSourceURLAndName(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}
resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  tag_names          = ["fav", "test"]
  source_url         = "https://example.com"
  source_name        = "Example Source"
}`, rInt)
}

func testAccTFEWorkspace_effectiveTags(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  name = "project-test"
  organization = tfe_organization.foobar.id
  tags = {
	  keyA = "valueA"
	  keyB = "valueB"
	  keyC = "valueC"
  }
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  project_id         = tfe_project.foobar.id
  tags               = {
	  keyB = "override"
  }
}`, rInt)
}

func testAccTFEWorkspaceConfig(orgName string) string {
	return fmt.Sprintf(`
resource "tfe_workspace" "foobar" {
  organization = "%s"
  name         = "tfe-provider-test-workspace-hyok-enabled"
}
`, orgName)
}

func testAccTFEWorkspaceImportConfig(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_workspace" "foobar" {
  name               = "workspace-test"
  organization       = tfe_organization.foobar.id
  description        = "My favorite workspace!"
  allow_destroy_plan = false
  auto_apply         = true
  force_delete       = false
  remote_state_consumer_ids = []
  tag_names          = ["fav", "test"]
}`, rInt)
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native workspace settings
// ---------------------------------------------------------------------------

// workspaceNativeTestKeys are the native workspace settings.
var workspaceNativeTestKeys = []string{"run_timeout", "run_image_id", "identity_binding_id"}

// workspaceNativeTestConfig returns the configuration of workspace network in organization acme
// with settings.
func workspaceNativeTestConfig(settings map[string]any) map[string]any {
	return levelMerge(map[string]any{"name": "network", "organization": "acme", "description": "network workspace"}, settings)
}

// workspaceNativeTestAll sets every native setting.
func workspaceNativeTestAll() map[string]any {
	return map[string]any{"run_timeout": 3600, "run_image_id": "ri-tofu-1", "identity_binding_id": "ib-1"}
}

// workspaceNativeTestCreate creates workspace network with every native setting and returns its
// state, forgetting the requests the create sent.
func workspaceNativeTestCreate(t *testing.T, api *levelAPI, meta ConfiguredClient) *sdkterraform.InstanceState {
	t.Helper()
	state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, nil, workspaceNativeTestConfig(workspaceNativeTestAll()))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	return state
}

func TestWorkspaceNativeSchema(t *testing.T) {
	r := resourceTFEWorkspace()
	for _, k := range workspaceNativeTestKeys {
		a, ok := r.Schema[k]
		if !ok {
			t.Errorf("attribute %s is missing", k)
			continue
		}
		if !a.Optional || !a.Computed || a.Required || a.Default != nil || a.DefaultFunc != nil || a.ForceNew {
			t.Errorf("attribute %s must be Optional and Computed with no default and not ForceNew", k)
		}
		if k != "run_timeout" && (a.ValidateFunc != nil || a.ValidateDiagFunc != nil) {
			t.Errorf("attribute %s has a validator; only the run timeout's range is checked at plan time", k)
		}
	}
	if r.CreateContext == nil {
		t.Error("the workspace create must be a CreateContext, so it can return a warning")
	}
	if a, ok := r.Schema["run_timeout"]; ok {
		if a.ValidateFunc == nil {
			t.Fatal("run_timeout has no range validator")
		}
		for v, valid := range map[int]bool{-1: false, 0: true, 86400: true, 86401: false} {
			if _, errs := a.ValidateFunc(v, "run_timeout"); (len(errs) == 0) != valid {
				t.Errorf("run_timeout = %d: valid %v, errors %v", v, valid, errs)
			}
		}
	}
}

func TestWorkspaceNativeCreateSendsConfigured(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, nil, workspaceNativeTestConfig(workspaceNativeTestAll()))
	if diags.HasError() {
		t.Fatal(diags)
	}
	native := levelWrites(api.take(), false)
	want := `{"data":{"attributes":{"identity-binding-id":"ib-1","run-image-id":"ri-tofu-1","run-timeout":3600},"type":"workspaces"}}`
	if len(native) != 1 || native[0].method != http.MethodPatch || native[0].path != "/api/v2/workspaces/ws-1" || native[0].body != want {
		t.Fatalf("native writes = %+v\nwant one PATCH /api/v2/workspaces/ws-1 %s", native, want)
	}
	for k, v := range map[string]string{"run_timeout": "3600", "run_image_id": "ri-tofu-1", "identity_binding_id": "ib-1"} {
		if state.Attributes[k] != v {
			t.Errorf("state %s = %q, want %q", k, state.Attributes[k], v)
		}
	}

	// None configured: no native PATCH, and a new workspace's values, run-timeout omitted by the
	// API, read as 0 and "".
	api2 := &levelAPI{}
	meta2 := startLevelAPI(t, api2)
	state, diags = levelSDKApply(t, resourceTFEWorkspace(), meta2, nil, workspaceNativeTestConfig(nil))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api2.take(), false); len(native) != 0 {
		t.Fatalf("a create without native settings sent %+v", native)
	}
	for k, v := range map[string]string{"run_timeout": "0", "run_image_id": "", "identity_binding_id": ""} {
		if state.Attributes[k] != v {
			t.Errorf("new workspace state %s = %q, want %q", k, state.Attributes[k], v)
		}
	}
}

// TestWorkspaceRunTimeoutZeroWhenOmitted: the API omits a run-timeout of 0; the read takes the
// absent value as 0, so a configured 0 applies and then plans no change.
func TestWorkspaceRunTimeoutZeroWhenOmitted(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := workspaceNativeTestCreate(t, api, meta)

	settings := workspaceNativeTestAll()
	settings["run_timeout"] = 0
	state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, state, workspaceNativeTestConfig(settings))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api.take(), false); len(native) != 1 || native[0].body != `{"data":{"attributes":{"run-timeout":0},"type":"workspaces"}}` {
		t.Fatalf("native writes = %+v, want one PATCH of run-timeout 0", native)
	}
	if state.Attributes["run_timeout"] != "0" {
		t.Errorf("state run_timeout = %q, want 0", state.Attributes["run_timeout"])
	}
	if d, _, _ := levelSDKPlan(t, resourceTFEWorkspace(), meta, state, workspaceNativeTestConfig(settings)); d != nil {
		t.Errorf("run_timeout = 0 plans %v after apply", d.Attributes)
	}
}

// TestWorkspaceConfiguredEmptyPlansUpdate: a configured "" over a set run image or binding plans
// an in-place update known after apply, and the update sends the "" from the raw configuration
// (D-04).
func TestWorkspaceConfiguredEmptyPlansUpdate(t *testing.T) {
	for key, wire := range map[string]string{"run_image_id": "run-image-id", "identity_binding_id": "identity-binding-id"} {
		t.Run(key, func(t *testing.T) {
			api := &levelAPI{}
			meta := startLevelAPI(t, api)
			state := workspaceNativeTestCreate(t, api, meta)
			settings := workspaceNativeTestAll()
			settings[key] = ""
			config := workspaceNativeTestConfig(settings)

			planDiff, _, _ := levelSDKPlan(t, resourceTFEWorkspace(), meta, state, config)
			if planDiff == nil || planDiff.Attributes[key] == nil {
				t.Fatalf("a configured \"\" over %q planned no change of %s", state.Attributes[key], key)
			}
			if a := planDiff.Attributes[key]; !a.NewComputed || a.RequiresNew {
				t.Errorf("%s plans %+v, want an in-place update known after apply", key, a)
			}

			state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, state, config)
			if diags.HasError() {
				t.Fatal(diags)
			}
			want := fmt.Sprintf(`{"data":{"attributes":{%q:""},"type":"workspaces"}}`, wire)
			if native := levelWrites(api.take(), false); len(native) != 1 || native[0].body != want {
				t.Fatalf("native writes = %+v\nwant one PATCH %s", native, want)
			}
			if api.workspaceNative[wire] != nil || state.Attributes[key] != "" {
				t.Errorf("the API reads %v and state %q, want null and \"\"", api.workspaceNative[wire], state.Attributes[key])
			}
		})
	}
}

func TestWorkspaceNativeRemovalPlansNothing(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := workspaceNativeTestCreate(t, api, meta)
	if d, _, _ := levelSDKPlan(t, resourceTFEWorkspace(), meta, state, workspaceNativeTestConfig(nil)); d != nil {
		t.Fatalf("removing the native settings from the configuration planned %v", d.Attributes)
	}
}

// TestWorkspaceCreateNativeRefusedWarns: a refused native PATCH after a workspace create is a
// warning with the values read back, never an error, and the next plan shows the setting as an
// in-place update (D-03).
func TestWorkspaceCreateNativeRefusedWarns(t *testing.T) {
	const sentence = `identity binding "deploy" belongs to another pool than the one the job runs on`
	api := &levelAPI{refuseStatus: http.StatusUnprocessableEntity, refuseDetail: sentence}
	meta := startLevelAPI(t, api)
	config := workspaceNativeTestConfig(map[string]any{"identity_binding_id": "ib-other"})

	state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, nil, config)
	if diags.HasError() {
		t.Fatalf("a refused native PATCH after create returned an error, which taints the workspace: %v", diags)
	}
	if len(diags) != 1 || diags[0].Severity != sdkdiag.Warning {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary + " " + diags[0].Detail
	for _, s := range []string{"identity_binding_id", sentence} {
		if !strings.Contains(msg, s) {
			t.Errorf("warning %q does not name %q", msg, s)
		}
	}
	if state == nil || state.ID != "ws-1" || state.Attributes["identity_binding_id"] != "" || state.Attributes["description"] != "network workspace" {
		t.Fatalf("state = %+v, want the created workspace with the read-back identity_binding_id \"\"", state)
	}

	d, _, _ := levelSDKPlan(t, resourceTFEWorkspace(), meta, state, config)
	if d == nil || d.Attributes["identity_binding_id"] == nil || d.RequiresNew() {
		t.Fatalf("the next plan = %+v, want an in-place update of identity_binding_id", d)
	}

	// On update a refused native PATCH is an error.
	_, diags = levelSDKApply(t, resourceTFEWorkspace(), meta, state, config)
	if !diags.HasError() || !strings.Contains(fmt.Sprint(diags), sentence) {
		t.Fatalf("a refused native PATCH on update gave %v, want an error with the API sentence", diags)
	}
}

// --- acceptance tests ---

func workspaceAccPath(id string) string { return "/workspaces/" + id }

func TestAccStackweaverWorkspace_nativeSettings(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_workspace.test"
	org := testAccOrganization()
	workspaceName := testAccName("lvl-ws")
	imageA, imageB := levelAccRunImage(t, org, "tofu"), levelAccRunImage(t, org, "tofu")
	// A workspace's identity binding must be one its agent pool offers.
	pool := levelAccAgentPool(t, org)
	bindingA, bindingB := levelAccBinding(t, pool), levelAccBinding(t, pool)

	config := func(settings string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace" "test" {
  name           = %q
  organization   = %q
  execution_mode = "agent"
  agent_pool_id  = %q
  %s
}
`, workspaceName, org, pool, settings)
	}
	settings := func(timeout int, image, binding string) string {
		return fmt.Sprintf(`
  run_timeout         = %d
  run_image_id        = %q
  identity_binding_id = %q
`, timeout, image, binding)
	}
	apiB := map[string]any{"run-timeout": 7200, "run-image-id": imageB, "identity-binding-id": bindingB}
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(settings(3600, imageA, bindingA)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "run_timeout", "3600"),
					resource.TestCheckResourceAttr(name, "run_image_id", imageA),
					resource.TestCheckResourceAttr(name, "identity_binding_id", bindingA),
					levelAccCheckAPI(t, name, workspaceAccPath, map[string]any{
						"run-timeout": 3600, "run-image-id": imageA, "identity-binding-id": bindingA,
					}),
				),
			},
			{
				Config:           config(settings(7200, imageB, bindingB)),
				ConfigPlanChecks: update,
				Check:            levelAccCheckAPI(t, name, workspaceAccPath, apiB),
			},
			{
				ResourceName:            name,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_delete"},
			},
			{
				// Removing them from the configuration plans no change and leaves the API values.
				Config: config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: levelAccCheckAPI(t, name, workspaceAccPath, apiB),
			},
			{
				// The reset values: the API omits run-timeout at 0, which reads back as 0, and
				// reads null for the cleared ids.
				Config:           config(settings(0, "", "")),
				ConfigPlanChecks: update,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "run_timeout", "0"),
					resource.TestCheckResourceAttr(name, "run_image_id", ""),
					resource.TestCheckResourceAttr(name, "identity_binding_id", ""),
					levelAccCheckAPI(t, name, workspaceAccPath, map[string]any{
						"run-timeout": nil, "run-image-id": nil, "identity-binding-id": nil,
					}),
				),
			},
			{
				// run_timeout = 0 plans no change once the API omits it.
				Config: config(settings(0, "", "")),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestAccStackweaverTFEConfig_noNativeDrift: native settings set through the API on an
// organization, project and workspace survive a tfe_* configuration that names none of them.
func TestAccStackweaverTFEConfig_noNativeDrift(t *testing.T) {
	levelAccPreCheck(t)
	org := levelAccOrganization(t)
	image := levelAccRunImage(t, org, "tofu")
	pool := levelAccAgentPool(t, org)
	binding := levelAccBinding(t, pool)
	projectName, workspaceName := testAccName("lvl-prj"), testAccName("lvl-ws")
	project := testAccCreate(t, "/organizations/"+org+"/projects", "projects",
		map[string]any{"name": projectName}, nil, "/projects/%s")
	workspace := testAccCreate(t, "/organizations/"+org+"/workspaces", "workspaces",
		map[string]any{"name": workspaceName},
		map[string]any{"project": map[string]any{"data": map[string]any{"type": "projects", "id": project}}},
		"/workspaces/%s")

	orgSettings := map[string]any{
		"default-terraform-version": "1.9.0", "run-timeout": 3600, "tofu-run-image-id": image,
		"identity-binding-id": binding, "cache-size-limit": 1048576, "ansible-job-retention-days": 30,
		"ansible-adhoc-modules": "ping", "allow-stored-vcs-credentials-on-agent-pools": true,
	}
	projectSettings := map[string]any{
		"tofu-version": "1.10.0", "run-timeout": 1800, "tofu-run-image-id": image, "identity-binding-id": binding,
	}
	workspaceSettings := map[string]any{"run-timeout": 900, "run-image-id": image}
	patch := func(path, jsonapiType string, attrs map[string]any) {
		testAccAPI(t, http.MethodPatch, path, map[string]any{"data": map[string]any{"type": jsonapiType, "attributes": attrs}})
	}
	patch("/organizations/"+org, "organizations", orgSettings)
	patch("/projects/"+project, "projects", projectSettings)
	patch("/workspaces/"+workspace, "workspaces", workspaceSettings)

	config := fmt.Sprintf(`
import {
  provider = stackweaver
  to       = tfe_organization.test
  id       = %[1]q
}

import {
  provider = stackweaver
  to       = tfe_project.test
  id       = %[3]q
}

import {
  provider = stackweaver
  to       = tfe_workspace.test
  id       = %[5]q
}

resource "tfe_organization" "test" {
  provider = stackweaver
  name     = %[1]q
  email    = %[2]q
}

resource "tfe_project" "test" {
  provider     = stackweaver
  name         = %[4]q
  organization = tfe_organization.test.name
}

resource "tfe_workspace" "test" {
  provider     = stackweaver
  name         = %[6]q
  organization = tfe_organization.test.name
  project_id   = tfe_project.test.id
}
`, org, levelAccEmail, project, projectName, workspace, workspaceName)

	unchanged := func(*terraform.State) error {
		for _, c := range []struct {
			path string
			want map[string]any
		}{
			{"/organizations/" + org, orgSettings},
			{"/projects/" + project, projectSettings},
			{"/workspaces/" + workspace, workspaceSettings},
		} {
			doc := testAccAPI(t, http.MethodGet, c.path, nil)
			for k, v := range c.want {
				if got := levelAccValue(testAccAttribute(doc, k)); got != levelAccValue(v) {
					return fmt.Errorf("%s: the API reads %s = %s, want %s", c.path, k, got, levelAccValue(v))
				}
			}
		}
		return nil
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config, Check: unchanged},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: unchanged,
			},
		},
	})
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------

// TestWorkspacePoolAndBindingMoveTogether pins the one-request move: an update that changes a
// workspace's agent pool and its identity binding together sends one native PATCH carrying the
// execution mode, the pool and the binding before the go-tfe update, so the workspace never runs
// with a binding its pool does not offer and never falls back. The go-tfe update keeps the bytes
// captured before this change (testdata/workspace_gotfe_pool_move.golden), and no second native
// PATCH repeats the binding.
func TestWorkspacePoolAndBindingMoveTogether(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-a", "identity_binding_id": "ib-a",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	_, diags = levelSDKApply(t, r, meta, state, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	var writes []levelRequest
	for _, q := range reqs {
		if q.method != http.MethodGet {
			writes = append(writes, q)
		}
	}
	const move = `{"data":{"attributes":{"agent-pool-id":"apool-b","execution-mode":"agent","identity-binding-id":"ib-b"},"type":"workspaces"}}`
	if len(writes) == 0 || writes[0].goTFE || writes[0].path != "/api/v2/workspaces/ws-1" || writes[0].body != move {
		t.Fatalf("first write = %+v\nwant the native move PATCH %s", writes, move)
	}
	if native := levelWrites(reqs, false); len(native) != 1 {
		t.Errorf("native writes = %+v, want only the move PATCH", native)
	}
	levelCheckGolden(t, "workspace_gotfe_pool_move.golden", levelFormatWrites(levelWrites(reqs, true)))
}

// TestWorkspaceMoveThenUpdateFailure pins R-11 F-03: when the native move commits and the go-tfe
// update after it fails (a pool policy changed between the two requests), the error says the pool
// and binding were already moved, the saved state holds what Stackweaver has, and a refresh and a
// retry converge: the retry plans an in-place update without a replacement, sends no second move,
// and succeeds.
func TestWorkspaceMoveThenUpdateFailure(t *testing.T) {
	ctx := context.Background()
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-a", "identity_binding_id": "ib-a",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	const refusal = "Workspace is not allowed to use this agent pool"
	moved := workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b", "description": "moved",
	})
	api.mu.Lock()
	api.failWorkspaceUpdate = refusal
	api.mu.Unlock()
	failed, diags := levelSDKApply(t, r, meta, state, moved)
	if !diags.HasError() {
		t.Fatal("the failed go-tfe update returned no error")
	}
	var msgs []string
	for _, d := range diags {
		msgs = append(msgs, d.Summary+" "+d.Detail)
	}
	msg := strings.Join(msgs, "\n")
	for _, want := range []string{refusal, "already moved", "apool-b", "ib-b"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not name %q", msg, want)
		}
	}
	if failed == nil || failed.ID != "ws-1" || failed.Attributes["agent_pool_id"] != "apool-b" || failed.Attributes["identity_binding_id"] != "ib-b" {
		t.Fatalf("saved state = %+v, want ws-1 with the pool and binding Stackweaver holds (apool-b, ib-b)", failed)
	}
	if failed.Attributes["description"] != "network workspace" {
		t.Errorf("saved description = %q, want the server's unchanged value", failed.Attributes["description"])
	}

	// A refresh reads the same, and the retry, with the policy fixed, updates in place.
	refreshed, diags := r.RefreshWithoutUpgrade(ctx, failed, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if refreshed.Attributes["agent_pool_id"] != "apool-b" || refreshed.Attributes["identity_binding_id"] != "ib-b" {
		t.Fatalf("refreshed state = %+v, want apool-b and ib-b", refreshed.Attributes)
	}
	api.mu.Lock()
	api.failWorkspaceUpdate = ""
	api.mu.Unlock()
	api.take()
	plan, _, _ := levelSDKPlan(t, r, meta, refreshed, moved)
	if plan == nil || plan.RequiresNew() {
		t.Fatalf("retry plan = %+v, want an in-place update", plan)
	}
	retried, diags := levelSDKApply(t, r, meta, refreshed, moved)
	if diags.HasError() {
		t.Fatalf("retry: %v", diags)
	}
	if retried.Attributes["description"] != "moved" || retried.Attributes["agent_pool_id"] != "apool-b" {
		t.Errorf("state after the retry = %+v", retried.Attributes)
	}
	if native := levelWrites(api.take(), false); len(native) != 0 {
		t.Errorf("the retry sent native writes %+v, want none: the move already applied", native)
	}
}

// TestWorkspaceMoveThenVCSDetachFailure pins R-12 F-03: a refused VCS detach after the committed
// move names the move, and the saved state holds what Stackweaver has once it is read back.
func TestWorkspaceMoveThenVCSDetachFailure(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-a", "identity_binding_id": "ib-a",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	// The workspace has a VCS connection, which the configuration below removes. The test
	// harness cannot configure nested blocks, so the connection is put on the server and in state.
	api.mu.Lock()
	api.workspaceTFE["vcs-repo"] = map[string]any{"identifier": "acme/network", "oauth-token-id": "ot-1", "branch": "", "ingress-submodules": false, "tags-regex": ""}
	api.mu.Unlock()
	state, diags = r.RefreshWithoutUpgrade(context.Background(), state, meta)
	if diags.HasError() || state.Attributes["vcs_repo.#"] != "1" {
		t.Fatalf("the workspace has no VCS connection in state: %v %v", diags, state.Attributes)
	}
	api.take()
	const refusal = "the VCS connection cannot be removed while a run is queued"
	api.mu.Lock()
	api.failVCSDetach = refusal
	api.mu.Unlock()
	failed, diags := levelSDKApply(t, r, meta, state, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b",
	}))
	if !diags.HasError() {
		t.Fatal("the refused VCS detach returned no error")
	}
	msg := workspaceDiagText(diags)
	for _, want := range []string{refusal, "already moved", "apool-b", "ib-b", "the state holds what Stackweaver has"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
	if failed == nil || failed.Attributes["agent_pool_id"] != "apool-b" || failed.Attributes["identity_binding_id"] != "ib-b" || failed.Attributes["vcs_repo.#"] != "1" {
		t.Fatalf("saved state = %+v, want apool-b, ib-b and the VCS connection Stackweaver still has", failed)
	}
}

// TestWorkspaceMoveThenReadBackFailure pins R-12 F-03: when the update after the committed move
// fails and the read-back fails too, the error does not claim the state matches Stackweaver; it
// names the move and asks for a refresh before a retry, and the saved state keeps no planned value
// that was not applied.
func TestWorkspaceMoveThenReadBackFailure(t *testing.T) {
	ctx := context.Background()
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-a", "identity_binding_id": "ib-a",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	moved := workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b", "description": "moved",
	})
	api.mu.Lock()
	api.failWorkspaceUpdate, api.failWorkspaceRead = "Workspace is excluded from this agent pool", true
	api.mu.Unlock()
	failed, diags := levelSDKApply(t, r, meta, state, moved)
	if !diags.HasError() {
		t.Fatal("the failed update returned no error")
	}
	msg := workspaceDiagText(diags)
	for _, want := range []string{"Workspace is excluded from this agent pool", "already moved", "apool-b", "ib-b", "the API is restarting", "refresh"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
	if strings.Contains(msg, "the state holds what Stackweaver has") {
		t.Errorf("error %q claims a state it could not read", msg)
	}
	if failed == nil || failed.Attributes["description"] == "moved" {
		t.Fatalf("saved state = %+v, want no unapplied planned value", failed)
	}

	// A refresh with the API back reads the moved pool and binding, and the retry converges.
	api.mu.Lock()
	api.failWorkspaceUpdate, api.failWorkspaceRead = "", false
	api.mu.Unlock()
	refreshed, diags := r.RefreshWithoutUpgrade(ctx, failed, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if refreshed.Attributes["agent_pool_id"] != "apool-b" || refreshed.Attributes["identity_binding_id"] != "ib-b" {
		t.Fatalf("refreshed state = %+v, want apool-b and ib-b", refreshed.Attributes)
	}
	api.take()
	retried, diags := levelSDKApply(t, r, meta, refreshed, moved)
	if diags.HasError() {
		t.Fatalf("retry: %v", diags)
	}
	if retried.Attributes["description"] != "moved" {
		t.Errorf("state after the retry = %+v", retried.Attributes)
	}
	if native := levelWrites(api.take(), false); len(native) != 0 {
		t.Errorf("the retry sent native writes %+v, want none", native)
	}
}

// workspaceDiagText joins the summaries and details of diags.
func workspaceDiagText(diags sdkdiag.Diagnostics) string {
	var msgs []string
	for _, d := range diags {
		msgs = append(msgs, d.Summary+" "+d.Detail)
	}
	return strings.Join(msgs, "\n")
}

// TestWorkspaceMoveLostResponseThenReadBackFailure pins R-13 F-03: the move commits but its response
// is lost, so its outcome is unknown, and the read-back fails too. The error asks for a refresh
// before a retry and claims nothing about the state, the saved state keeps the prior values, and a
// refresh and retry with the API back converge.
func TestWorkspaceMoveLostResponseThenReadBackFailure(t *testing.T) {
	ctx := context.Background()
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-a", "identity_binding_id": "ib-a",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	moved := workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b", "description": "moved",
	})
	api.mu.Lock()
	api.dropNativeWorkspaceResponse, api.failWorkspaceRead = true, true
	api.mu.Unlock()
	failed, diags := levelSDKApply(t, r, meta, state, moved)
	if !diags.HasError() {
		t.Fatal("the lost move response returned no error")
	}
	msg := workspaceDiagText(diags)
	for _, want := range []string{"apool-b", "ib-b", "may have", "the API is restarting", "refresh"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
	if strings.Contains(msg, "the state holds what Stackweaver has") {
		t.Errorf("error %q claims a state it could not read", msg)
	}
	if failed == nil || failed.Attributes["agent_pool_id"] != "apool-a" || failed.Attributes["identity_binding_id"] != "ib-a" || failed.Attributes["description"] == "moved" {
		t.Fatalf("saved state = %+v, want the prior values and no unapplied planned value", failed)
	}

	api.mu.Lock()
	api.failWorkspaceRead = false
	api.mu.Unlock()
	refreshed, diags := r.RefreshWithoutUpgrade(ctx, failed, meta)
	if diags.HasError() {
		t.Fatalf("refresh: %v", diags)
	}
	if refreshed.Attributes["agent_pool_id"] != "apool-b" || refreshed.Attributes["identity_binding_id"] != "ib-b" {
		t.Fatalf("refreshed state = %+v, want the committed apool-b and ib-b", refreshed.Attributes)
	}
	api.take()
	retried, diags := levelSDKApply(t, r, meta, refreshed, moved)
	if diags.HasError() {
		t.Fatalf("retry: %v", diags)
	}
	if retried.Attributes["description"] != "moved" {
		t.Errorf("state after the retry = %+v", retried.Attributes)
	}
	if native := levelWrites(api.take(), false); len(native) != 0 {
		t.Errorf("the retry sent native writes %+v, want none", native)
	}
}

// TestWorkspaceMoveRecoveryKeepsUnconfirmedValues pins R-14 F-01: a recovery after a failed move or
// a failure after it saves the prior state with only the values the read-back confirms. A planned
// value the read does not set, such as force_delete changing from false to true in the same plan,
// stays at its prior value, so a later destroy takes the safe path and sends no force delete.
func TestWorkspaceMoveRecoveryKeepsUnconfirmedValues(t *testing.T) {
	for _, c := range []struct {
		name   string
		breakI func(*levelAPI)
	}{
		{"refused move", func(a *levelAPI) {
			a.refuseStatus, a.refuseDetail = http.StatusUnprocessableEntity, "identity binding not offered by the pool"
		}},
		{"update refused after the move", func(a *levelAPI) {
			a.failWorkspaceUpdate = "Workspace is not allowed to use this agent pool"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			api := &levelAPI{}
			meta := startLevelAPI(t, api)
			r := resourceTFEWorkspace()
			state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
				"execution_mode": "agent", "agent_pool_id": "apool-a", "identity_binding_id": "ib-a", "force_delete": false,
			}))
			if diags.HasError() {
				t.Fatal(diags)
			}
			api.take()
			api.mu.Lock()
			c.breakI(api)
			api.mu.Unlock()
			failed, diags := levelSDKApply(t, r, meta, state, workspaceNativeTestConfig(map[string]any{
				"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b", "force_delete": true,
			}))
			if !diags.HasError() {
				t.Fatal("the failed update returned no error")
			}
			if failed == nil || failed.Attributes["force_delete"] != "false" {
				t.Fatalf("saved force_delete = %q, want the prior false: the read never confirms it", failed.Attributes["force_delete"])
			}

			// A destroy from that state takes the safe path: no force DELETE is sent.
			// The caller may force delete, so only force_delete decides between the paths.
			api.mu.Lock()
			api.refuseStatus, api.failWorkspaceUpdate = 0, ""
			api.workspaceTFE["permissions"] = map[string]any{"can-force-delete": true}
			api.mu.Unlock()
			api.take()
			_ = resourceTFEWorkspaceDelete(r.Data(failed), meta)
			safe := false
			for _, q := range api.take() {
				if q.method == http.MethodDelete && q.path == "/api/v2/workspaces/ws-1" {
					t.Fatalf("the destroy force-deleted the workspace")
				}
				safe = safe || (q.method == http.MethodPost && q.path == "/api/v2/workspaces/ws-1/actions/safe-delete")
			}
			if !safe {
				t.Error("the destroy did not take the safe-delete path")
			}
		})
	}
}

// TestWorkspaceMoveFromStoredRemote pins R-15 F-01: a workspace whose stored mode is remote (it may
// run on a customer pool through inherited defaults) moves with execution_mode = "agent" set in the
// same apply: the one native PATCH carries the mode, the pool and the binding before the go-tfe
// update, whose bytes are kept in testdata/workspace_gotfe_mode_move.golden.
func TestWorkspaceMoveFromStoredRemote(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{"execution_mode": "remote"}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	_, diags = levelSDKApply(t, r, meta, state, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	var writes []levelRequest
	for _, q := range reqs {
		if q.method != http.MethodGet {
			writes = append(writes, q)
		}
	}
	const move = `{"data":{"attributes":{"agent-pool-id":"apool-b","execution-mode":"agent","identity-binding-id":"ib-b"},"type":"workspaces"}}`
	if len(writes) == 0 || writes[0].goTFE || writes[0].body != move {
		t.Fatalf("first write = %+v\nwant the native move PATCH %s", writes, move)
	}
	if native := levelWrites(reqs, false); len(native) != 1 {
		t.Errorf("native writes = %+v, want only the move PATCH", native)
	}
	levelCheckGolden(t, "workspace_gotfe_mode_move.golden", levelFormatWrites(levelWrites(reqs, true)))
}

// TestWorkspaceRemoteClearsCustomerBinding pins #58: moving an agent workspace to remote while
// clearing its customer identity binding sends the mode and the binding reset in one native PATCH
// before the go-tfe update. Sent apart, Stackweaver refuses the go-tfe mode change while the
// customer binding, which needs its pool, is still selected.
func TestWorkspaceRemoteClearsCustomerBinding(t *testing.T) {
	api := &levelAPI{bindingPools: map[string]string{"ib-a": "apool-a"}}
	meta := startLevelAPI(t, api)
	r := resourceTFEWorkspace()
	state, diags := levelSDKApply(t, r, meta, nil, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-a", "identity_binding_id": "ib-a",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()

	state, diags = levelSDKApply(t, r, meta, state, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "remote", "identity_binding_id": "",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	var writes []levelRequest
	for _, q := range reqs {
		if q.method != http.MethodGet {
			writes = append(writes, q)
		}
	}
	const move = `{"data":{"attributes":{"execution-mode":"remote","identity-binding-id":""},"type":"workspaces"}}`
	if len(writes) == 0 || writes[0].goTFE || writes[0].body != move {
		t.Fatalf("first write = %+v\nwant the native move PATCH %s", writes, move)
	}
	if native := levelWrites(reqs, false); len(native) != 1 {
		t.Errorf("native writes = %+v, want only the move PATCH", native)
	}
	if got := state.Attributes["execution_mode"]; got != "remote" {
		t.Errorf("execution_mode = %q, want remote", got)
	}
	if got := state.Attributes["identity_binding_id"]; got != "" {
		t.Errorf("identity_binding_id = %q, want none", got)
	}
}

// TestWorkspaceCreateWithOwnBindingUnderAnotherPoolsBinding pins #59: a workspace created on pool B
// with its own pool B binding, under a project that selects a pool A binding, is refused by the
// go-tfe create, which carries no binding. The provider then sends go-tfe's create of a workspace
// that inherits its execution, which Stackweaver accepts with the project's pool and binding, and
// one native PATCH carrying the configured mode, pool and binding, which Stackweaver checks
// together. The workspace ends with the configured pool and binding.
func TestWorkspaceCreateWithOwnBindingUnderAnotherPoolsBinding(t *testing.T) {
	api := &levelAPI{bindingPools: map[string]string{"ib-a": "apool-a", "ib-b": "apool-b"}, projectPool: "apool-a"}
	meta := startLevelAPI(t, api)
	api.projectNative = levelMerge(levelNewProjectNative(), map[string]any{"identity-binding-id": "ib-a"})
	state, diags := levelSDKApply(t, resourceTFEWorkspace(), meta, nil, workspaceNativeTestConfig(map[string]any{
		"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b",
	}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	reqs := api.take()
	var creates []levelRequest
	for _, q := range reqs {
		if q.method == http.MethodPost {
			creates = append(creates, q)
		}
	}
	if len(creates) != 2 || !strings.Contains(creates[0].body, `"execution-mode":"agent"`) || strings.Contains(creates[1].body, `"execution-mode":"`) ||
		strings.Contains(creates[1].body, `"agent-pool-id"`) {
		t.Fatalf("creates = %+v\nwant the stock create, then the create of a workspace that inherits its execution", creates)
	}
	const move = `{"data":{"attributes":{"agent-pool-id":"apool-b","execution-mode":"agent","identity-binding-id":"ib-b"},"type":"workspaces"}}`
	if native := levelWrites(reqs, false); len(native) != 1 || native[0].body != move {
		t.Errorf("native writes = %+v\nwant one PATCH %s", native, move)
	}
	for k, want := range map[string]string{"execution_mode": "agent", "agent_pool_id": "apool-b", "identity_binding_id": "ib-b"} {
		if got := state.Attributes[k]; got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}
