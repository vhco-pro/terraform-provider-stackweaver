// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

// Workspace pool assignment under the agent pool policy rules (michielvha/stackweaver#1261): a
// remote workspace with a pool fails at plan with the provider's own sentence, and a workspace
// moved from agent to remote reaches the API and reads back no pool.

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestWorkspaceRemoteWithPoolFailsAtPlan(t *testing.T) {
	r := resourceTFEWorkspace()
	config := map[string]any{
		"name": "ws-a", "organization": "acme", "execution_mode": "remote", "agent_pool_id": "apool-1",
	}
	raw := ctyConfigOf(t, r.CoreConfigSchema().ImpliedType(), config)
	meta := ConfiguredClient{Organization: "acme"}
	_, err := r.Diff(context.Background(), &sdkterraform.InstanceState{RawConfig: raw}, sdkterraform.NewResourceConfigRaw(config), meta)
	if err == nil || !strings.Contains(err.Error(), "execution_mode must be set to 'agent' to assign agent_pool_id") {
		t.Fatalf("plan error = %v, want the provider's execution_mode sentence", err)
	}

	// An agent workspace with a pool plans.
	config["execution_mode"] = "agent"
	raw = ctyConfigOf(t, r.CoreConfigSchema().ImpliedType(), config)
	if _, err := r.Diff(context.Background(), &sdkterraform.InstanceState{RawConfig: raw}, sdkterraform.NewResourceConfigRaw(config), meta); err != nil {
		t.Fatalf("an agent workspace with a pool failed to plan: %v", err)
	}
}

// --- acceptance tests ---

func TestAccStackweaverWorkspace_remoteClearsPool(t *testing.T) {
	testAccRunnerPreCheck(t)
	pool := testAccAgentPoolFixture(t)
	wsName := testAccName("ws-pool")
	const name = "stackweaver_workspace.test"
	config := func(mode, poolLine string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace" "test" {
  name           = %q
  organization   = %q
  execution_mode = %q
  %s
}
`, wsName, testAccOrganization(), mode, poolLine)
	}
	poolLine := fmt.Sprintf("agent_pool_id = %q", pool)

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config("agent", poolLine),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(name, "execution_mode", "agent"),
					tfresource.TestCheckResourceAttr(name, "agent_pool_id", pool),
				),
			},
			{
				Config: config("remote", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(name, "execution_mode", "remote"),
					tfresource.TestCheckResourceAttr(name, "agent_pool_id", ""),
					func(s *terraform.State) error {
						id, err := testAccStateID(s, name)
						if err != nil {
							return err
						}
						doc := testAccAPI(t, http.MethodGet, "/workspaces/"+id, nil)
						if got := testAccRelationshipID(doc, "agent-pool"); got != "" {
							return fmt.Errorf("the API still assigns pool %s", got)
						}
						return nil
					},
				),
			},
			{
				Config: config("remote", ""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config:      config("remote", poolLine),
				ExpectError: regexp.MustCompile(`execution_mode must be set to 'agent' to assign agent_pool_id`),
			},
		},
	})
}

// TestAccStackweaverWorkspace_poolOnlyUpdate proves the mode rules on a pool-only update (R-14 F-02):
// the provider checks a pool against execution_mode only when execution_mode is configured, and the
// API checks it against the resulting mode, the stored one when a request omits it. An existing
// agent workspace moves to another pool with the mode left out; a remote workspace given a pool
// with the mode left out is refused with the API's sentence.
func TestAccStackweaverWorkspace_poolOnlyUpdate(t *testing.T) {
	testAccRunnerPreCheck(t)
	poolA, poolB := testAccAgentPoolFixture(t), testAccAgentPoolFixture(t)
	org := testAccOrganization()
	const name = "stackweaver_workspace.test"
	config := func(wsName, lines string) string {
		return fmt.Sprintf(`
resource "stackweaver_workspace" "test" {
  name         = %q
  organization = %q
  %s
}
`, wsName, org, lines)
	}

	t.Run("agent", func(t *testing.T) {
		wsName := testAccName("ws-poolonly-agent")
		tfresource.Test(t, tfresource.TestCase{
			PreCheck:                 func() { testAccStackweaverPreCheck(t) },
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Steps: []tfresource.TestStep{
				{
					Config: config(wsName, fmt.Sprintf("execution_mode = \"agent\"\n  agent_pool_id = %q", poolA)),
					Check:  tfresource.TestCheckResourceAttr(name, "agent_pool_id", poolA),
				},
				{
					// The mode is left out; the API keeps the stored agent mode and moves the pool.
					Config: config(wsName, fmt.Sprintf("agent_pool_id = %q", poolB)),
					Check: tfresource.ComposeAggregateTestCheckFunc(
						tfresource.TestCheckResourceAttr(name, "execution_mode", "agent"),
						tfresource.TestCheckResourceAttr(name, "agent_pool_id", poolB),
						func(s *terraform.State) error {
							id, err := testAccStateID(s, name)
							if err != nil {
								return err
							}
							if got := testAccRelationshipID(testAccAPI(t, http.MethodGet, "/workspaces/"+id, nil), "agent-pool"); got != poolB {
								return fmt.Errorf("the API assigns pool %q, want %s", got, poolB)
							}
							return nil
						},
					),
				},
			},
		})
	})

	t.Run("remote", func(t *testing.T) {
		wsName := testAccName("ws-poolonly-remote")
		tfresource.Test(t, tfresource.TestCase{
			PreCheck:                 func() { testAccStackweaverPreCheck(t) },
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Steps: []tfresource.TestStep{
				{
					Config: config(wsName, `execution_mode = "remote"`),
					Check:  tfresource.TestCheckResourceAttr(name, "execution_mode", "remote"),
				},
				{
					// The mode is left out, so the provider does not check; the API refuses a pool
					// for the stored remote mode.
					Config:      config(wsName, fmt.Sprintf("agent_pool_id = %q", poolA)),
					ExpectError: regexp.MustCompile(`agent-pool-id\s+needs\s+execution-mode\s+agent`),
				},
			},
		})
	})
}
