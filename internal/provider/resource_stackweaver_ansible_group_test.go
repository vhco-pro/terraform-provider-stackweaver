// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestGroupParentRemovalRefused pins R-7 F-01: the API cannot detach a group from its parent in
// place, so removing an existing parent_id fails at plan with what to do instead; setting,
// keeping and changing a parent pass.
func TestGroupParentRemovalRefused(t *testing.T) {
	set, other, null := types.StringValue("grp-parent"), types.StringValue("grp-other"), types.StringNull()
	if msg := groupParentRemovalError(set, null); !strings.Contains(msg, "cannot detach") || !strings.Contains(msg, "remove its resource block") {
		t.Errorf("removing a parent: %q, want the refusal with its alternatives", msg)
	}
	if msg := groupParentRemovalError(set, types.StringValue("")); !strings.Contains(msg, "cannot detach") {
		t.Errorf("setting an attached group's parent to \"\": %q, want the same refusal (R-8 F-05)", msg)
	}
	for _, c := range []struct {
		name        string
		state, plan types.String
	}{
		{"set", null, set}, {"kept", set, set}, {"changed", set, other}, {"never set", null, null},
		{"unknown plan", set, types.StringUnknown()},
	} {
		if msg := groupParentRemovalError(c.state, c.plan); msg != "" {
			t.Errorf("%s: %q, want no error", c.name, msg)
		}
	}
}

// TestGroupParentEmptyRefused pins R-8 F-05: parent_id = "" never names a group, so it fails at plan
// on every group, with what to do instead, rather than applying as a silent no-op.
func TestGroupParentEmptyRefused(t *testing.T) {
	ctx := context.Background()
	var resp fwresource.SchemaResponse
	NewAnsibleGroupResource().Schema(ctx, fwresource.SchemaRequest{}, &resp)
	a := resp.Schema.Attributes["parent_id"].(fwschema.StringAttribute)
	check := func(v string) string {
		var msgs []string
		for _, val := range a.Validators {
			var out validator.StringResponse
			val.ValidateString(ctx, validator.StringRequest{Path: path.Root("parent_id"), ConfigValue: types.StringValue(v)}, &out)
			for _, d := range out.Diagnostics.Errors() {
				msgs = append(msgs, d.Detail())
			}
		}
		return strings.Join(msgs, " ")
	}
	if msg := check(""); !strings.Contains(msg, "cannot detach") || !strings.Contains(msg, "leave parent_id out") || !strings.Contains(msg, "remove its resource block") {
		t.Errorf("parent_id = \"\": %q, want the refusal with its alternatives", msg)
	}
	if msg := check("5c1e0a3e-7d42-4b8f-9a10-000000000002"); msg != "" {
		t.Errorf("parent_id = grp-parent: %q, want no error", msg)
	}
}

// groupDetachRefusalPattern matches the plan-time refusal as Terraform prints it, wrapped or not.
var groupDetachRefusalPattern = strings.Join(strings.Fields(
	`Stackweaver cannot detach a group from its parent in place\. Keep parent_id, or set it to another group of the inventory, `+
		`not the group itself or one of its descendants, which Stackweaver does not refuse yet and which makes a cycle\. `+
		`To make it a top-level group, remove its resource block and apply`), `\s+`)

// TestGroupDetachRefusalPattern lists the pattern's must-pass and must-fail examples (AC-09).
func TestGroupDetachRefusalPattern(t *testing.T) {
	re := regexp.MustCompile(groupDetachRefusalPattern)
	for _, v := range []string{
		groupParentDetachMessage,
		"Error: Cannot remove the parent group\n\n  Stackweaver cannot detach a group from its parent in place. Keep\n  parent_id, or set it to another group of the inventory, not the group itself\n  or one of its descendants, which Stackweaver does not refuse yet and which\n  makes a cycle. To make it a\n  top-level group, remove its resource block and apply, which deletes ...",
	} {
		if !re.MatchString(v) {
			t.Errorf("pattern does not match %q", v)
		}
	}
	for _, v := range []string{
		"Stackweaver cannot detach a group from its parent in place",
		"Stackweaver cannot detach a group from its parent in place. Keep parent_id, set it to another group of the inventory, or replace the group with terraform apply -replace",
	} {
		if re.MatchString(v) {
			t.Errorf("pattern matches %q", v)
		}
	}
}

// TestAccStackweaverAnsibleGroup_parentRemovalRefused proves R-7 F-01 against a live API: removing
// an existing parent_id fails at plan, and the group stays under its parent on the server.
func TestAccStackweaverAnsibleGroup_parentRemovalRefused(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv := testAccName("grp-parent")
	config := func(parent string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_group" "parent" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "parent"
}

resource "stackweaver_ansible_group" "child" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "child"
  %[3]s
}
`, org, inv, parent)
	}
	withParent := config(`parent_id = stackweaver_ansible_group.parent.id`)
	withoutChild := strings.SplitN(withParent, `resource "stackweaver_ansible_group" "child"`, 2)[0]
	var childID string
	stillUnderParent := func(s *terraform.State) error {
		child, parent := s.RootModule().Resources["stackweaver_ansible_group.child"], s.RootModule().Resources["stackweaver_ansible_group.parent"]
		if child == nil || parent == nil {
			return fmt.Errorf("groups not in state")
		}
		out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+child.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("reading the child group: status %d: %w", status, err)
		}
		if got := testAccRelationshipID(out, "parent"); got != parent.Primary.ID {
			return fmt.Errorf("child parent = %q, want %q", got, parent.Primary.ID)
		}
		return nil
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: withParent, Check: resource.ComposeTestCheckFunc(stillUnderParent, func(s *terraform.State) error {
				childID = s.RootModule().Resources["stackweaver_ansible_group.child"].Primary.ID
				return nil
			})},
			// Plan-time refusals (PlanOnly fails if they moved to apply) (R-10 F-08).
			{Config: config(""), PlanOnly: true, ExpectError: regexp.MustCompile(groupDetachRefusalPattern)},
			// An explicit "" fails the same way (R-8 F-05).
			{Config: config(`parent_id = ""`), PlanOnly: true, ExpectError: regexp.MustCompile(groupDetachRefusalPattern)},
			{Config: withParent, PlanOnly: true},
			{Config: withParent, Check: stillUnderParent},
			// The documented way to make it a top-level group (R-10 F-04): remove its block and
			// apply, which deletes it ...
			{Config: withoutChild, Check: func(*terraform.State) error {
				_, status, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+childID, nil, os.Getenv("TFE_TOKEN"))
				if err != nil {
					return fmt.Errorf("reading the removed child group: %w", err)
				}
				if status != http.StatusNotFound {
					return fmt.Errorf("reading the removed child group: status %d, want 404", status)
				}
				return nil
			}},
			// ... then add it back without parent_id and apply again: a top-level group of that name.
			{Config: config(""), Check: func(s *terraform.State) error {
				child := s.RootModule().Resources["stackweaver_ansible_group.child"]
				out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+child.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
				if err != nil || status != http.StatusOK {
					return fmt.Errorf("reading the new child group: status %d: %w", status, err)
				}
				if got := testAccRelationshipID(out, "parent"); got != "" {
					return fmt.Errorf("new child group parent = %q, want none", got)
				}
				if got := testAccAttribute(out, "name"); got != "child" {
					return fmt.Errorf("new child group name = %v, want child", got)
				}
				return nil
			}},
		},
	})
}

// TestGroupStateAfterUpdateKeepsPlan pins R-8 F-11: after a changed-only update, the state keeps
// every known planned value even when the response carries another writer's change to an unsent
// attribute, so Terraform accepts the apply; an unknown planned value takes the response's.
func TestGroupStateAfterUpdateKeepsPlan(t *testing.T) {
	plan := modelStackweaverAnsibleGroup{
		ID: types.StringValue("g1"), InventoryID: types.StringValue("inv"), Name: types.StringValue("web"),
		Description: types.StringValue("second"), Variables: types.DynamicUnknown(),
		ParentID: types.StringNull(), SourceID: types.StringNull(),
		CreatedAt: types.StringValue("c"), UpdatedAt: types.StringUnknown(),
	}
	other := types.DynamicValue(testObject(t, map[string]attr.Value{"zone": types.StringValue("b")}))
	response := plan
	response.Description = types.StringValue("written by another writer")
	response.Variables = other
	response.UpdatedAt = types.StringValue("u2")

	got := groupStateAfterUpdate(plan, response)
	if got.Description.ValueString() != "second" {
		t.Errorf("description = %v, want the planned value", got.Description)
	}
	if !got.Variables.Equal(other) {
		t.Errorf("variables = %v, want the response's map for an unknown planned value", got.Variables)
	}
	if got.UpdatedAt.ValueString() != "u2" {
		t.Errorf("updated_at = %v, want the response's u2", got.UpdatedAt)
	}

	// A known typed plan stays even when the response carries another writer's variables (AC-05).
	plan.Variables = types.DynamicValue(testObject(t, map[string]attr.Value{"retries": testNumber(t, "3")}))
	if got := groupStateAfterUpdate(plan, response); !got.Variables.Equal(plan.Variables) {
		t.Errorf("variables = %v, want the planned value", got.Variables)
	}
}

// testAccGroupSetDescription is a PreApply plan check that changes the group's description through
// the API after the plan is saved and before it is applied, as another writer would.
type testAccGroupSetDescription struct{ addr, description string }

func (c testAccGroupSetDescription) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.addr {
			continue
		}
		before, _ := rc.Change.Before.(map[string]any)
		id, _ := before["id"].(string)
		_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/groups/"+id, map[string]any{
			"data": map[string]any{"type": "ansible-groups", "attributes": map[string]any{"description": c.description}},
		}, os.Getenv("TFE_TOKEN"))
		if err != nil {
			resp.Error = fmt.Errorf("changing the description: %w", err)
		} else if status != http.StatusOK {
			resp.Error = fmt.Errorf("changing the description: status %d", status)
		}
		return
	}
	resp.Error = fmt.Errorf("%s not in the plan", c.addr)
}

// TestAccStackweaverAnsibleGroup_changedOnly proves AC-09 for groups against a live API (R-8 F-11):
// another writer changes the group's description between plan and apply, the name-only apply
// succeeds (Terraform accepts the state although the response carries the other description), and
// the API keeps the other writer's description; the next plan shows it as a difference to settle.
func TestAccStackweaverAnsibleGroup_changedOnly(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv := testAccName("grp-changed")
	addr := "stackweaver_ansible_group.g"
	const other = "written by another writer"
	config := func(name string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[3]q
  description  = "kept"
}
`, org, inv, name)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config("web")},
			{
				Config: config("web2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{testAccGroupSetDescription{addr, other}},
				},
				// The other writer's description differs from the configuration, so the plan after
				// the apply is not empty.
				ExpectNonEmptyPlan: true,
				Check: func(s *terraform.State) error {
					id := s.RootModule().Resources[addr].Primary.ID
					out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+id, nil, os.Getenv("TFE_TOKEN"))
					if err != nil || status != http.StatusOK {
						return fmt.Errorf("reading the group: status %d: %w", status, err)
					}
					if got := testAccAttribute(out, "description"); got != other {
						return fmt.Errorf("description = %v, want the other writer's %q", got, other)
					}
					if got := testAccAttribute(out, "name"); got != "web2" {
						return fmt.Errorf("name = %v, want web2", got)
					}
					return nil
				},
			},
		},
	})
}

// TestAccStackweaverAnsibleGroup_replacementLateParent proves the boundary R-18 F-03 and R-19 F-02
// state: the refused parent removal keeps a group under its parent only on an in-place update. Moving
// an attached group to another inventory replaces it; when its parent_id resolves to "" only at
// apply, the new group is refused before any write, but in Terraform's default order the old group was
// destroyed first: its host keeps existing without the membership, its child group becomes
// top-level, and its own parent is untouched.
func TestAccStackweaverAnsibleGroup_replacementLateParent(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	inv1, inv2 := testAccName("grp-repl-a"), testAccName("grp-repl-b")
	addr := "stackweaver_ansible_group.g"
	base := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory" "b" {
  organization = %[1]q
  name         = %[3]q
}

resource "stackweaver_ansible_group" "parent" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "parent"
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web1"
}
`, org, inv1, inv2)
	child := `
resource "stackweaver_ansible_group" "child" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "child"
  parent_id    = stackweaver_ansible_group.g.id
}
`
	token := os.Getenv("TFE_TOKEN")
	var oldID, parentID, hostID, childID string
	get := func(kind, id string) (map[string]any, int) {
		doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/"+kind+"/"+id, nil, token)
		if err != nil {
			t.Fatalf("reading %s %s: %v", kind, id, err)
		}
		return doc, status
	}
	rel := func(doc map[string]any, name string) any {
		data, _ := doc["data"].(map[string]any)
		rels, _ := data["relationships"].(map[string]any)
		r, _ := rels[name].(map[string]any)
		if r == nil {
			return nil
		}
		return r["data"]
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: base + child + `
resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web"
  parent_id    = stackweaver_ansible_group.parent.id
}
`,
				Check: func(s *terraform.State) error {
					res := s.RootModule().Resources
					oldID, parentID = res[addr].Primary.ID, res["stackweaver_ansible_group.parent"].Primary.ID
					hostID, childID = res["stackweaver_ansible_host.h"].Primary.ID, res["stackweaver_ansible_group.child"].Primary.ID
					_, status, err := testAccAPIRaw(http.MethodPost, "/ansible/hosts/"+hostID+"/groups/"+oldID, nil, token)
					if err != nil || status >= 300 {
						return fmt.Errorf("adding the host to the group: status %d, %w", status, err)
					}
					return nil
				},
			},
			{
				Config: base + child + `
resource "terraform_data" "parent" {
  input = ""
}

resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.b.id
  name         = "web"
  parent_id    = terraform_data.parent.output
}
`,
				ExpectError: regexp.MustCompile(`parent_id\s+must\s+name\s+a\s+group`),
			},
			{
				PreConfig: func() {
					if _, status := get("groups", oldID); status != http.StatusNotFound {
						t.Fatalf("the old group after the refused replacement answers %d; want 404 (destroyed first)", status)
					}
					host, status := get("hosts", hostID)
					if status != http.StatusOK {
						t.Fatalf("the host answers %d; want 200 (only its membership goes)", status)
					}
					if groups, _ := rel(host, "groups").([]any); len(groups) != 0 {
						t.Fatalf("the host's groups = %v; want none", groups)
					}
					c, status := get("groups", childID)
					if status != http.StatusOK || rel(c, "parent") != nil {
						t.Fatalf("the child group answers %d with parent %v; want 200 and no parent (top-level)", status, rel(c, "parent"))
					}
					if _, status := get("groups", parentID); status != http.StatusOK {
						t.Fatalf("the old group's parent answers %d; want 200", status)
					}
				},
				Config: base,
			},
		},
	})
}

// TestGroupReplacedSkipsParentRemoval pins R-20 F-02: the null-parent refusal is for in-place
// updates; a changed or unknown inventory_id replaces the group, whose create takes an omitted parent.
func TestGroupReplacedSkipsParentRemoval(t *testing.T) {
	a, b := types.StringValue("inv-a"), types.StringValue("inv-b")
	for _, c := range []struct {
		name        string
		state, plan types.String
		want        bool
	}{
		{"same inventory", a, a, false}, {"another inventory", a, b, true}, {"unknown inventory", a, types.StringUnknown(), true},
	} {
		if got := inventoryChangeReplaces(c.state, c.plan); got != c.want {
			t.Errorf("%s: replaced = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestAccStackweaverAnsibleGroup_moveWithoutParent proves R-20 F-02: moving an attached group to
// another inventory with parent_id left out replaces it with a top-level group there, the plan is not
// refused, and the next plan is empty.
func TestAccStackweaverAnsibleGroup_moveWithoutParent(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_group.g"
	base := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory" "b" {
  organization = %[1]q
  name         = %[3]q
}

resource "stackweaver_ansible_group" "parent" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "parent"
}
`, org, testAccName("grp-move-a"), testAccName("grp-move-b"))
	moved := base + `
resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.b.id
  name         = "web"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: base + `
resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web"
  parent_id    = stackweaver_ansible_group.parent.id
}
`,
			},
			{
				Config: moved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "parent_id"),
					resource.TestCheckResourceAttrPair(addr, "inventory_id", "stackweaver_ansible_inventory.b", "id"),
				),
			},
			{Config: moved, PlanOnly: true},
		},
	})
}

// TestAccStackweaverAnsibleGroup_replacementCreateBeforeDestroy proves R-20 F-04: with
// create_before_destroy, a replacement refused at apply leaves the old group in Stackweaver, deposed,
// with its host membership and its child's parent link; the next plan deletes the deposed group, and
// once that applies the membership and the link are gone.
func TestAccStackweaverAnsibleGroup_replacementCreateBeforeDestroy(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_group.g"
	token := os.Getenv("TFE_TOKEN")
	base := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory" "b" {
  organization = %[1]q
  name         = %[3]q
}

resource "stackweaver_ansible_group" "parent" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "parent"
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web1"
}
`, org, testAccName("grp-cbd-a"), testAccName("grp-cbd-b"))
	var oldID, hostID, childID string
	rel := func(kind, id, name string) (any, int) {
		doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/"+kind+"/"+id, nil, token)
		if err != nil {
			t.Fatalf("reading %s %s: %v", kind, id, err)
		}
		data, _ := doc["data"].(map[string]any)
		rels, _ := data["relationships"].(map[string]any)
		r, _ := rels[name].(map[string]any)
		if r == nil {
			return nil, status
		}
		return r["data"], status
	}
	hostGroups := func() []any {
		g, status := rel("hosts", hostID, "groups")
		if status != http.StatusOK {
			t.Fatalf("the host answers %d; want 200", status)
		}
		out, _ := g.([]any)
		return out
	}
	childParent := func() any {
		p, status := rel("groups", childID, "parent")
		if status != http.StatusOK {
			t.Fatalf("the child group answers %d; want 200", status)
		}
		return p
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: base + `
resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web"
  parent_id    = stackweaver_ansible_group.parent.id

  lifecycle {
    create_before_destroy = true
  }
}
`,
				Check: func(s *terraform.State) error {
					res := s.RootModule().Resources
					oldID, hostID = res[addr].Primary.ID, res["stackweaver_ansible_host.h"].Primary.ID
					invA := res["stackweaver_ansible_inventory.a"].Primary.ID
					if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/hosts/"+hostID+"/groups/"+oldID, nil, token); err != nil || status >= 300 {
						return fmt.Errorf("adding the host to the group: status %d, %w", status, err)
					}
					doc, status, err := testAccAPIRaw(http.MethodPost, "/ansible/inventories/"+invA+"/groups", map[string]any{"data": map[string]any{
						"type": "ansible-groups", "attributes": map[string]any{"name": "child"},
						"relationships": map[string]any{"parent": map[string]any{"data": map[string]any{"type": "ansible-groups", "id": oldID}}},
					}}, token)
					if err != nil || status >= 300 {
						return fmt.Errorf("creating the child group: status %d, %w", status, err)
					}
					data, _ := doc["data"].(map[string]any)
					childID, _ = data["id"].(string)
					return nil
				},
			},
			{
				Config: base + `
resource "terraform_data" "parent" {
  input = ""
}

resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.b.id
  name         = "web"
  parent_id    = terraform_data.parent.output

  lifecycle {
    create_before_destroy = true
  }
}
`,
				ExpectError: regexp.MustCompile(`parent_id\s+must\s+name\s+a\s+group`),
			},
			{
				// After the refused apply the old group is still there, deposed, with its membership
				// and its child's link; the next plan deletes it, and its apply removes both.
				PreConfig: func() {
					if len(hostGroups()) != 1 {
						t.Fatalf("after the refused apply the host's groups = %v; want the old group", hostGroups())
					}
					if p, _ := childParent().(map[string]any); p == nil || p["id"] != oldID {
						t.Fatalf("after the refused apply the child's parent = %v; want the old group", childParent())
					}
				},
				Config: base + `
resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.b.id
  name         = "web"

  lifecycle {
    create_before_destroy = true
  }
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{testAccExpectDeposedDelete{addr}},
				},
				Check: func(*terraform.State) error {
					if _, status, _ := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+oldID, nil, token); status != http.StatusNotFound {
						return fmt.Errorf("the deposed group answers %d after the cleanup; want 404", status)
					}
					if g := hostGroups(); len(g) != 0 {
						return fmt.Errorf("after the cleanup the host's groups = %v; want none", g)
					}
					if p := childParent(); p != nil {
						return fmt.Errorf("after the cleanup the child's parent = %v; want none", p)
					}
					return nil
				},
			},
		},
	})
}

func TestAnsibleHostAndGroupMovePlan(t *testing.T) {
	for _, resourceName := range []string{"host", "group"} {
		for _, kind := range []string{"vcs", "constructed", "static", "dynamic", "missing", "same"} {
			t.Run(resourceName+"/"+kind, func(t *testing.T) {
				var reads atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != "/api/v2/ansible/inventories/new" {
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					reads.Add(1)
					if kind == "missing" {
						w.WriteHeader(http.StatusNotFound)
						_, _ = io.WriteString(w, `{"errors":[{"title":"Not Found"}]}`)
						return
					}
					_, _ = fmt.Fprintf(w, `{"data":{"type":"ansible-inventories","id":"new","attributes":{"inventory-type":%q}}}`, kind)
				}))
				t.Cleanup(server.Close)
				r, schema := configuredAnsibleHostOrGroup(t, resourceName, server)
				state := updateValue(t, schema, map[string]any{"inventory_id": "old"})
				destination := "new"
				if kind == "same" {
					destination = "old"
				}
				plan := updateValue(t, schema, map[string]any{"inventory_id": destination})
				resp := fwresource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: schema, Raw: plan}}
				r.(fwresource.ResourceWithModifyPlan).ModifyPlan(t.Context(), fwresource.ModifyPlanRequest{
					State: tfsdk.State{Schema: schema, Raw: state}, Plan: resp.Plan,
				}, &resp)
				switch kind {
				case "vcs", "constructed":
					if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), "Cannot move to this inventory") {
						t.Errorf("move into %s inventory was not refused: %v", kind, resp.Diagnostics)
					}
				case "missing":
					if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), "Cannot read the destination inventory") {
						t.Errorf("move into a missing inventory was not refused: %v", resp.Diagnostics)
					}
				default:
					if resp.Diagnostics.HasError() {
						t.Errorf("plan diagnostics = %v", resp.Diagnostics)
					}
				}
				var want int32 = 1
				if kind == "same" {
					want = 0
				}
				if got := reads.Load(); got != want {
					t.Errorf("destination reads = %d, want %d", got, want)
				}
			})
		}
	}
}

func TestAnsibleHostAndGroupReadNotFound(t *testing.T) {
	for _, resourceName := range []string{"host", "group"} {
		t.Run(resourceName, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v2/ansible/"+resourceName+"s/item" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"errors":[{"title":"Not Found"}]}`)
			}))
			t.Cleanup(server.Close)
			r, schema := configuredAnsibleHostOrGroup(t, resourceName, server)
			state := tfsdk.State{Schema: schema, Raw: updateValue(t, schema, map[string]any{
				"id": "item", "inventory_id": "inv", "name": "item",
			})}
			resp := fwresource.ReadResponse{State: state}
			r.Read(t.Context(), fwresource.ReadRequest{State: state}, &resp)
			if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
				t.Fatalf("read left state %v, diagnostics %v, want the resource removed", resp.State.Raw, resp.Diagnostics)
			}
		})
	}
}

func configuredAnsibleHostOrGroup(t *testing.T, name string, server *httptest.Server) (fwresource.Resource, fwschema.Schema) {
	t.Helper()
	r := NewAnsibleGroupResource()
	if name == "host" {
		r = NewAnsibleHostResource()
	}
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: server.URL, Token: "test-token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	var configured fwresource.ConfigureResponse
	r.(fwresource.ResourceWithConfigure).Configure(t.Context(), fwresource.ConfigureRequest{
		ProviderData: ConfiguredClient{Stackweaver: c},
	}, &configured)
	if configured.Diagnostics.HasError() {
		t.Fatal(configured.Diagnostics)
	}
	var sr fwresource.SchemaResponse
	r.Schema(t.Context(), fwresource.SchemaRequest{}, &sr)
	return r, sr.Schema
}

// Moving into a VCS or constructed inventory must fail at plan and leave the old group in place.
// An invalid parent or duplicate name can still be refused at apply, after a destroy-first replacement.
func TestAccStackweaverAnsibleGroup_refusedMove(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org := testAccOrganization()
	addr := "stackweaver_ansible_group.g"
	token := os.Getenv("TFE_TOKEN")
	base := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory" "b" {
  organization = %[1]q
  name         = %[3]q
}

resource "stackweaver_ansible_inventory" "vcs" {
  organization      = %[1]q
  name              = %[4]q
  type              = "vcs"
  vcs_connection_id = %[7]q
  vcs_repository    = %[5]q
  vcs_branch        = "main"
  inventory_path    = "ansible-examples/inventory/test.ini"
}

resource "stackweaver_ansible_inventory" "constructed" {
  organization        = %[1]q
  name                = %[6]q
  type                = "constructed"
  source_vars         = "plugin: constructed"
  input_inventory_ids = [stackweaver_ansible_inventory.a.id]
}

resource "stackweaver_ansible_group" "parent" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "parent"
}

# A group of the destination: a parent there, and a group whose name a move would duplicate.
resource "stackweaver_ansible_group" "b_parent" {
  inventory_id = stackweaver_ansible_inventory.b.id
  name         = "b-parent"
}

resource "stackweaver_ansible_group" "b_web" {
  inventory_id = stackweaver_ansible_inventory.b.id
  name         = "web-taken"
}
`, org, testAccName("grp-mv-a"), testAccName("grp-mv-b"), testAccName("grp-mv-vcs"), vcs[1], testAccName("grp-mv-con"), vcs[0])
	named := func(name, inventory, parent string) string {
		line := ""
		if parent != "" {
			line = "\n  parent_id    = " + parent
		}
		return base + fmt.Sprintf(`
resource "stackweaver_ansible_group" "g" {
  inventory_id = %s
  name         = %q%s
}
`, inventory, name, line)
	}
	group := func(inventory, parent string) string { return named("web", inventory, parent) }
	var oldID string
	gone := func(when string) func() {
		return func() {
			if _, status, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+oldID, nil, token); err != nil || status != http.StatusNotFound {
				t.Fatalf("%s: the old group answers %d, %v; want 404 (destroyed before the refused create)", when, status, err)
			}
		}
	}
	stillThere := func() {
		if _, status, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+oldID, nil, token); err != nil || status != http.StatusOK {
			t.Fatalf("after the refused move the old group answers %d, %v, want 200", status, err)
		}
	}
	keep := func(s *terraform.State) error {
		oldID = s.RootModule().Resources[addr].Primary.ID
		return nil
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: group("stackweaver_ansible_inventory.a.id", "stackweaver_ansible_group.parent.id"), Check: keep},
			{
				// A VCS destination refuses manual groups.
				Config:      group("stackweaver_ansible_inventory.vcs.id", ""),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Cannot move to this inventory`),
			},
			{
				PreConfig: stillThere,
				Config:    group("stackweaver_ansible_inventory.a.id", "stackweaver_ansible_group.parent.id"),
				Check:     keep,
			},
			{
				// A parent of the original inventory does not belong to the destination.
				Config:      group("stackweaver_ansible_inventory.b.id", "stackweaver_ansible_group.parent.id"),
				ExpectError: regexp.MustCompile(`parent\s+group\s+not\s+found`),
			},
			{
				PreConfig: gone("after the move keeping the original parent"),
				Config:    group("stackweaver_ansible_inventory.a.id", "stackweaver_ansible_group.parent.id"),
				Check:     keep,
			},
			{
				// A constructed destination refuses manual groups (R-22 F-04).
				Config:      group("stackweaver_ansible_inventory.constructed.id", ""),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Cannot move to this inventory`),
			},
			{
				PreConfig: stillThere,
				Config:    named("web-taken", "stackweaver_ansible_inventory.a.id", "stackweaver_ansible_group.parent.id"),
				Check:     keep,
			},
			{
				// The name is already used in the destination (R-22 F-01).
				Config:      named("web-taken", "stackweaver_ansible_inventory.b.id", ""),
				ExpectError: regexp.MustCompile(`a\s+group\s+named\s+"web-taken"\s+already\s+exists\s+in\s+this\s+inventory`),
			},
			{
				PreConfig: gone("after the move onto a name the destination uses"),
				Config:    group("stackweaver_ansible_inventory.a.id", "stackweaver_ansible_group.parent.id"),
				Check:     keep,
			},
			{
				// An eligible move under a parent of the destination succeeds and reads the parent
				// back (R-22 F-04).
				Config: group("stackweaver_ansible_inventory.b.id", "stackweaver_ansible_group.b_parent.id"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "inventory_id", "stackweaver_ansible_inventory.b", "id"),
					resource.TestCheckResourceAttrPair(addr, "parent_id", "stackweaver_ansible_group.b_parent", "id"),
					func(s *terraform.State) error {
						id := s.RootModule().Resources[addr].Primary.ID
						doc, _, err := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+id, nil, token)
						if err != nil {
							return err
						}
						data, _ := doc["data"].(map[string]any)
						rels, _ := data["relationships"].(map[string]any)
						p, _ := rels["parent"].(map[string]any)
						pd, _ := p["data"].(map[string]any)
						if want := s.RootModule().Resources["stackweaver_ansible_group.b_parent"].Primary.ID; pd["id"] != want {
							return fmt.Errorf("the API reads parent %v, want %s", pd["id"], want)
						}
						return nil
					},
				),
			},
			{Config: group("stackweaver_ansible_inventory.b.id", "stackweaver_ansible_group.b_parent.id"), PlanOnly: true},
		},
	})
}

// TestAccStackweaverAnsibleGroup_moveLinks proves R-23 F-01 and F-04. A move with name = "" fails at
// plan, and the original group keeps its host membership and its child's parent link. A successful
// move to another static inventory deletes the source group, so the host loses that membership and
// the child group becomes top-level; the new group in the destination has no hosts and no children.
func TestAccStackweaverAnsibleGroup_moveLinks(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_group.g"
	token := os.Getenv("TFE_TOKEN")
	base := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory" "b" {
  organization = %[1]q
  name         = %[3]q
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web1"
}

resource "stackweaver_ansible_group" "b_parent" {
  inventory_id = stackweaver_ansible_inventory.b.id
  name         = "b-parent"
}
`, org, testAccName("grp-links-a"), testAccName("grp-links-b"))
	groupUnder := func(inventory, name, parent string) string {
		line := ""
		if parent != "" {
			line = "\n  parent_id    = " + parent
		}
		return base + fmt.Sprintf(`
resource "stackweaver_ansible_group" "g" {
  inventory_id = %s
  name         = %q%s
}
`, inventory, name, line)
	}
	group := func(inventory, name string) string { return groupUnder(inventory, name, "") }

	var oldID, hostID, childID string
	relData := func(kind, id, name string) (any, int) {
		doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/"+kind+"/"+id, nil, token)
		if err != nil {
			t.Fatalf("reading %s %s: %v", kind, id, err)
		}
		data, _ := doc["data"].(map[string]any)
		rels, _ := data["relationships"].(map[string]any)
		r, _ := rels[name].(map[string]any)
		if r == nil {
			return nil, status
		}
		return r["data"], status
	}
	hostGroups := func() []any {
		g, _ := relData("hosts", hostID, "groups")
		out, _ := g.([]any)
		return out
	}
	linksIntact := func(when string) func() {
		return func() {
			if _, status := relData("groups", oldID, "parent"); status != http.StatusOK {
				t.Fatalf("%s: the original group answers %d; want 200", when, status)
			}
			if len(hostGroups()) != 1 {
				t.Fatalf("%s: the host's groups = %v; want the original group", when, hostGroups())
			}
			if p, _ := relData("groups", childID, "parent"); p == nil {
				t.Fatalf("%s: the child lost its parent", when)
			}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: group("stackweaver_ansible_inventory.a.id", "web"),
				Check: func(s *terraform.State) error {
					res := s.RootModule().Resources
					oldID, hostID = res[addr].Primary.ID, res["stackweaver_ansible_host.h"].Primary.ID
					invA := res["stackweaver_ansible_inventory.a"].Primary.ID
					if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/hosts/"+hostID+"/groups/"+oldID, nil, token); err != nil || status >= 300 {
						return fmt.Errorf("adding the host to the group: status %d, %w", status, err)
					}
					doc, status, err := testAccAPIRaw(http.MethodPost, "/ansible/inventories/"+invA+"/groups", map[string]any{"data": map[string]any{
						"type": "ansible-groups", "attributes": map[string]any{"name": "child"},
						"relationships": map[string]any{"parent": map[string]any{"data": map[string]any{"type": "ansible-groups", "id": oldID}}},
					}}, token)
					if err != nil || status >= 300 {
						return fmt.Errorf("creating the child group: status %d, %w", status, err)
					}
					data, _ := doc["data"].(map[string]any)
					childID, _ = data["id"].(string)
					return nil
				},
			},
			{
				// An empty name fails at plan: nothing is destroyed (R-23 F-01).
				Config:      group("stackweaver_ansible_inventory.b.id", ""),
				ExpectError: regexp.MustCompile(`name\s+must\s+not\s+be\s+empty`),
			},
			{
				// A name over 255 code points fails at plan: nothing is destroyed (R-24 F-01).
				PreConfig:   linksIntact("after the empty-name move"),
				Config:      group("stackweaver_ansible_inventory.b.id", strings.Repeat("é", 256)),
				ExpectError: regexp.MustCompile(`1\s+to\s+255\s+characters`),
			},
			{
				// Another spelling of the same inventory id is not a move (R-24 F-02).
				PreConfig: linksIntact("after the overlength move"),
				Config:    group("upper(stackweaver_ansible_inventory.a.id)", "web"),
				Check: func(s *terraform.State) error {
					if got := s.RootModule().Resources[addr].Primary.ID; got != oldID {
						return fmt.Errorf("group id %s after a case-only inventory_id edit, want %s kept", got, oldID)
					}
					return nil
				},
			},
			{Config: group("upper(stackweaver_ansible_inventory.a.id)", "web"), PlanOnly: true},
			{
				PreConfig: linksIntact("after the case-only inventory_id edit"),
				// A successful move to another static inventory (R-23 F-04), under a destination
				// parent spelled in uppercase (R-24 F-02).
				Config: groupUnder("stackweaver_ansible_inventory.b.id", "web", "upper(stackweaver_ansible_group.b_parent.id)"),
				Check: func(s *terraform.State) error {
					if _, status, _ := testAccAPIRaw(http.MethodGet, "/ansible/groups/"+oldID, nil, token); status != http.StatusNotFound {
						return fmt.Errorf("the source group answers %d after the move; want 404", status)
					}
					if g := hostGroups(); len(g) != 0 {
						return fmt.Errorf("after the move the host's groups = %v; want none", g)
					}
					if p, status := relData("groups", childID, "parent"); status != http.StatusOK || p != nil {
						return fmt.Errorf("after the move the child answers %d with parent %v; want 200 and none", status, p)
					}
					newID := s.RootModule().Resources[addr].Primary.ID
					if h, _ := relData("groups", newID, "hosts"); len(h.([]any)) != 0 {
						return fmt.Errorf("the moved group has hosts %v; want none", h)
					}
					if c, _ := relData("groups", newID, "children"); len(c.([]any)) != 0 {
						return fmt.Errorf("the moved group has children %v; want none", c)
					}
					return nil
				},
			},
			{Config: groupUnder("stackweaver_ansible_inventory.b.id", "web", "upper(stackweaver_ansible_group.b_parent.id)"), PlanOnly: true},
		},
	})
}

// TestAccStackweaverAnsibleGroup_lateAndMalformedIDs proves R-25 F-01, F-02 and F-03. Malformed
// inventory_id and parent_id values fail at plan and the group keeps its host membership and child
// link. An existing group's inventory_id unknown at plan is refused at plan and the links stay. A name that resolves to "" only during a move is refused before the create, after
// Terraform's default order destroyed the source.
func TestAccStackweaverAnsibleGroup_lateAndMalformedIDs(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_group.g"
	token := os.Getenv("TFE_TOKEN")
	base := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_inventory" "b" {
  organization = %[1]q
  name         = %[3]q
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web1"
}
`, org, testAccName("grp-late-a"), testAccName("grp-late-b"))
	group := func(inventory, name, parent, extra string) string {
		line := ""
		if parent != "" {
			line = "\n  parent_id    = " + parent
		}
		return base + extra + fmt.Sprintf(`
resource "stackweaver_ansible_group" "g" {
  inventory_id = %s
  name         = %s%s
}
`, inventory, name, line)
	}
	plain := group("stackweaver_ansible_inventory.a.id", `"web"`, "", "")
	var groupID, hostID, childID string
	relData := func(kind, id, name string) (any, int) {
		doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/"+kind+"/"+id, nil, token)
		if err != nil {
			t.Fatalf("reading %s %s: %v", kind, id, err)
		}
		data, _ := doc["data"].(map[string]any)
		rels, _ := data["relationships"].(map[string]any)
		r, _ := rels[name].(map[string]any)
		if r == nil {
			return nil, status
		}
		return r["data"], status
	}
	link := func(s *terraform.State) error {
		res := s.RootModule().Resources
		groupID, hostID = res[addr].Primary.ID, res["stackweaver_ansible_host.h"].Primary.ID
		invA := res["stackweaver_ansible_inventory.a"].Primary.ID
		if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/hosts/"+hostID+"/groups/"+groupID, nil, token); err != nil || status >= 300 {
			return fmt.Errorf("adding the host to the group: status %d, %w", status, err)
		}
		doc, status, err := testAccAPIRaw(http.MethodPost, "/ansible/inventories/"+invA+"/groups", map[string]any{"data": map[string]any{
			"type": "ansible-groups", "attributes": map[string]any{"name": testAccName("child")},
			"relationships": map[string]any{"parent": map[string]any{"data": map[string]any{"type": "ansible-groups", "id": groupID}}},
		}}, token)
		if err != nil || status >= 300 {
			return fmt.Errorf("creating the child group: status %d, %w", status, err)
		}
		data, _ := doc["data"].(map[string]any)
		childID, _ = data["id"].(string)
		return nil
	}
	intact := func(when string) func() {
		return func() {
			if _, status := relData("groups", groupID, "parent"); status != http.StatusOK {
				t.Fatalf("%s: the group answers %d; want 200", when, status)
			}
			if g, _ := relData("hosts", hostID, "groups"); len(g.([]any)) != 1 {
				t.Fatalf("%s: the host's groups = %v; want the group", when, g)
			}
			if p, _ := relData("groups", childID, "parent"); p == nil {
				t.Fatalf("%s: the child lost its parent", when)
			}
		}
	}
	gone := func(when string) func() {
		return func() {
			if _, status := relData("groups", groupID, "parent"); status != http.StatusNotFound {
				t.Fatalf("%s: the old group answers %d; want 404", when, status)
			}
			if g, _ := relData("hosts", hostID, "groups"); len(g.([]any)) != 0 {
				t.Fatalf("%s: the host's groups = %v; want none", when, g)
			}
			if p, _ := relData("groups", childID, "parent"); p != nil {
				t.Fatalf("%s: the child still has parent %v", when, p)
			}
		}
	}
	lateInventory := `
resource "terraform_data" "inv" {
  input = stackweaver_ansible_inventory.a.id
}
`
	lateName := `
resource "terraform_data" "name" {
  input = ""
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{Config: plain, Check: link},
			{
				// Malformed ids fail at plan with the API's sentences (R-25 F-02).
				Config:      group(`"not-a-uuid"`, `"web"`, "", ""),
				ExpectError: regexp.MustCompile(`Invalid\s+inventory\s+ID`),
			},
			{
				PreConfig:   intact("after the malformed inventory_id"),
				Config:      group("stackweaver_ansible_inventory.b.id", `"web"`, `"not-a-uuid"`, ""),
				ExpectError: regexp.MustCompile(`Invalid\s+parent\s+group\s+ID`),
			},
			{
				// An existing group's inventory_id unknown at plan is refused at plan, though it would
				// resolve to the same inventory, so the group is never replaced on it (R-26 F-01).
				PreConfig:   intact("after the malformed parent_id"),
				Config:      group("terraform_data.inv.output", `"web"`, "", lateInventory),
				ExpectError: regexp.MustCompile(`inventory_id\s+must\s+be\s+known\s+at\s+plan`),
			},
			{
				// A name resolving to "" during a move is refused before the create, after the
				// default order destroyed the source (R-25 F-03).
				PreConfig:   intact("after the unknown inventory_id"),
				Config:      group("stackweaver_ansible_inventory.b.id", "terraform_data.name.output", "", lateName),
				ExpectError: regexp.MustCompile(`name\s+must\s+not\s+be\s+empty`),
			},
			{
				PreConfig: gone("after the late empty name in a move"),
				Config:    base,
			},
		},
	})
}
