// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

// Regression guards for the agent pool policy rules (michielvha/stackweaver#1261): the
// allowed-workspaces, allowed-projects and excluded-workspaces relationships must carry a data
// array of typed entries, and [] clears a set. go-tfe already sends that, so the relationship
// resources keep go-tfe unchanged; these tests pin the bytes it sends for a set, a change and an
// empty set.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// policyValue builds a value of a relationship resource's schema: agent_pool_id, the ids of its
// set attribute, and id when withID is set.
func policyValue(r *schema.Resource, setKey string, ids []string, withID bool) cty.Value {
	vals := map[string]cty.Value{}
	for name, at := range r.CoreConfigSchema().ImpliedType().AttributeTypes() {
		vals[name] = cty.NullVal(at)
	}
	vals["agent_pool_id"] = cty.StringVal("apool-1")
	if withID {
		vals["id"] = cty.StringVal("apool-1")
	}
	elems := make([]cty.Value, 0, len(ids))
	for _, id := range ids {
		elems = append(elems, cty.StringVal(id))
	}
	if len(elems) == 0 {
		vals[setKey] = cty.SetValEmpty(cty.String)
	} else {
		vals[setKey] = cty.SetVal(elems)
	}
	return cty.ObjectVal(vals)
}

// policyApply applies a relationship resource from prior ids (nil to create) to ids, or destroys
// it when ids is nil, building the diff the way the SDK's ApplyResourceChange does.
func policyApply(t *testing.T, r *schema.Resource, meta ConfiguredClient, setKey string, prior, ids []string) diag.Diagnostics {
	t.Helper()
	ty := r.CoreConfigSchema().ImpliedType()
	priorVal := cty.NullVal(ty)
	if prior != nil {
		priorVal = policyValue(r, setKey, prior, true)
	}
	plannedVal, configVal := cty.NullVal(ty), cty.NullVal(ty)
	if ids != nil {
		plannedVal = policyValue(r, setKey, ids, prior != nil)
		if prior == nil {
			plannedVal = cty.ObjectVal(withUnknownID(plannedVal))
		}
		configVal = policyValue(r, setKey, ids, false)
	}
	priorState, err := r.ShimInstanceStateFromValue(priorVal)
	if err != nil {
		t.Fatal(err)
	}
	var d *sdkterraform.InstanceDiff
	if ids == nil {
		d = &sdkterraform.InstanceDiff{Destroy: true, RawConfig: configVal, RawPlan: plannedVal, RawState: priorVal}
	} else {
		d, err = schema.DiffFromValues(context.Background(), priorVal, plannedVal, configVal, r)
		if err != nil {
			t.Fatalf("diff: %v", err)
		}
		for k, a := range d.Attributes {
			a.RequiresNew = false
			if _, ok := priorState.Attributes[k]; a.NewRemoved && !ok {
				delete(d.Attributes, k)
			}
		}
	}
	_, diags := r.Apply(context.Background(), priorState, d, meta)
	return diags
}

func withUnknownID(v cty.Value) map[string]cty.Value {
	m := v.AsValueMap()
	m["id"] = cty.UnknownVal(cty.String)
	return m
}

// lastPatch returns the body of the only go-tfe PATCH among the API's requests since the last
// call.
func lastPatch(t *testing.T, api *agentPoolAPI) string {
	t.Helper()
	var bodies []string
	for _, r := range writes(api.take()) {
		if r.goTFE && r.method == http.MethodPatch && r.path == "/api/v2/agent-pools/apool-1" {
			bodies = append(bodies, r.body)
		}
	}
	if len(bodies) != 1 {
		t.Fatalf("go-tfe PATCH bodies = %q, want one", bodies)
	}
	return bodies[0]
}

func TestAgentPoolPolicyRelationshipBytes(t *testing.T) {
	cases := []struct {
		name     string
		resource *schema.Resource
		setKey   string
		relation string
		jsonType string
		one, two string
	}{
		{"allowed workspaces", resourceTFEAgentPoolAllowedWorkspaces(), "allowed_workspace_ids", "allowed-workspaces", "workspaces", "ws-1", "ws-2"},
		{"allowed projects", resourceTFEAgentPoolAllowedProjects(), "allowed_project_ids", "allowed-projects", "projects", "prj-1", "prj-2"},
		{"excluded workspaces", resourceTFEAgentPoolExcludedWorkspaces(), "excluded_workspace_ids", "excluded-workspaces", "workspaces", "ws-1", "ws-2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := &agentPoolAPI{name: "pool-a"}
			meta := startAgentPoolAPI(t, api)
			entry := func(id string) string { return fmt.Sprintf(`{"type":%q,"id":%q}`, tc.jsonType, id) }
			doc := func(entries string) string {
				return fmt.Sprintf(`{"data":{"type":"agent-pools","relationships":{%q:{"data":[%s]}}}}`+"\n", tc.relation, entries)
			}

			// Set: two typed entries.
			if diags := policyApply(t, tc.resource, meta, tc.setKey, nil, []string{tc.one, tc.two}); diags.HasError() {
				t.Fatal(diags)
			}
			got := lastPatch(t, api)
			want1 := doc(entry(tc.one) + "," + entry(tc.two))
			want2 := doc(entry(tc.two) + "," + entry(tc.one))
			if got != want1 && got != want2 {
				t.Fatalf("set body\n got: %s\nwant: %s", got, want1)
			}

			// Change: one typed entry.
			if diags := policyApply(t, tc.resource, meta, tc.setKey, []string{tc.one, tc.two}, []string{tc.one}); diags.HasError() {
				t.Fatal(diags)
			}
			if got, want := lastPatch(t, api), doc(entry(tc.one)); got != want {
				t.Fatalf("change body\n got: %s\nwant: %s", got, want)
			}

			// Empty set, configured: the data array is [].
			if diags := policyApply(t, tc.resource, meta, tc.setKey, []string{tc.one}, []string{}); diags.HasError() {
				t.Fatal(diags)
			}
			if got, want := lastPatch(t, api), doc(""); got != want {
				t.Fatalf("empty set body\n got: %s\nwant: %s", got, want)
			}

			// Destroy clears the set with [] too.
			if diags := policyApply(t, tc.resource, meta, tc.setKey, []string{tc.one}, nil); diags.HasError() {
				t.Fatal(diags)
			}
			if got, want := lastPatch(t, api), doc(""); got != want {
				t.Fatalf("destroy body\n got: %s\nwant: %s", got, want)
			}
		})
	}
}

// --- acceptance tests ---

// testAccPolicyIDs reads the ids of relationship name from an agent pool document.
func testAccPolicyIDs(doc map[string]any, name string) []string {
	data, _ := doc["data"].(map[string]any)
	rels, _ := data["relationships"].(map[string]any)
	rel, _ := rels[name].(map[string]any)
	entries, _ := rel["data"].([]any)
	var ids []string
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if id, ok := m["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// testAccCheckPoolRelationship compares the pool's relationship name, read through the API, with
// want.
func testAccCheckPoolRelationship(t *testing.T, poolID, name string, want ...string) tfresource.TestCheckFunc {
	return func(*terraform.State) error {
		got := testAccPolicyIDs(testAccAPI(t, http.MethodGet, "/agent-pools/"+poolID, nil), name)
		if fmt.Sprint(slices.Sorted(slices.Values(got))) != fmt.Sprint(slices.Sorted(slices.Values(want))) {
			return fmt.Errorf("the API reads %s = %v, want %v", name, got, want)
		}
		return nil
	}
}

// testAccWorkspaceFixture creates a workspace through the API and returns its id.
func testAccWorkspaceFixture(t *testing.T) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+testAccOrganization()+"/workspaces", "workspaces",
		map[string]any{"name": testAccName("ws")}, nil, "/workspaces/%s")
}

// testAccProjectFixture creates a project through the API and returns its id.
func testAccProjectFixture(t *testing.T) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+testAccOrganization()+"/projects", "projects",
		map[string]any{"name": testAccName("prj")}, nil, "/projects/%s")
}

func TestAccStackweaverAgentPoolPolicy_relationships(t *testing.T) {
	testAccRunnerPreCheck(t)
	pool := testAccAgentPoolFixture(t)
	ws1, ws2 := testAccWorkspaceFixture(t), testAccWorkspaceFixture(t)
	prj1, prj2 := testAccProjectFixture(t), testAccProjectFixture(t)
	ws3 := testAccWorkspaceFixture(t)

	config := func(allowed, projects, excluded string) string {
		return fmt.Sprintf(`
resource "stackweaver_agent_pool_allowed_workspaces" "test" {
  agent_pool_id         = %[1]q
  allowed_workspace_ids = [%[2]s]
}

resource "stackweaver_agent_pool_allowed_projects" "test" {
  agent_pool_id       = %[1]q
  allowed_project_ids = [%[3]s]
}

resource "stackweaver_agent_pool_excluded_workspaces" "test" {
  agent_pool_id          = %[1]q
  excluded_workspace_ids = [%[4]s]
}
`, pool, allowed, projects, excluded)
	}
	q := func(ids ...string) string {
		out := ""
		for i, id := range ids {
			if i > 0 {
				out += ", "
			}
			out += fmt.Sprintf("%q", id)
		}
		return out
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(q(ws1, ws2), q(prj1, prj2), q(ws3)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckPoolRelationship(t, pool, "allowed-workspaces", ws1, ws2),
					testAccCheckPoolRelationship(t, pool, "allowed-projects", prj1, prj2),
					testAccCheckPoolRelationship(t, pool, "excluded-workspaces", ws3),
				),
			},
			{
				Config: config(q(ws1), q(prj2), q(ws2)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckPoolRelationship(t, pool, "allowed-workspaces", ws1),
					testAccCheckPoolRelationship(t, pool, "allowed-projects", prj2),
					testAccCheckPoolRelationship(t, pool, "excluded-workspaces", ws2),
				),
			},
			{
				Config: config("", "", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					testAccCheckPoolRelationship(t, pool, "allowed-workspaces"),
					testAccCheckPoolRelationship(t, pool, "allowed-projects"),
					testAccCheckPoolRelationship(t, pool, "excluded-workspaces"),
				),
			},
		},
	})
}
