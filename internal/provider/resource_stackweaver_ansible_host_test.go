// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func testHostModel(description, hostname string) modelStackweaverAnsibleHost {
	vars := types.DynamicValue(types.ObjectValueMust(map[string]attr.Type{"a": types.StringType}, map[string]attr.Value{"a": types.StringValue("1")}))
	return modelStackweaverAnsibleHost{
		ID: types.StringValue("h1"), InventoryID: types.StringValue("inv"), Name: types.StringValue("web1"),
		Description: types.StringValue(description), Hostname: types.StringValue(hostname),
		Port: types.Int64Value(22), Variables: vars, Enabled: types.BoolValue(true),
		SourceID: types.StringNull(), CreatedAt: types.StringValue("c"), UpdatedAt: types.StringValue("u1"),
	}
}

// TestHostUpdateOptionsChangedOnly pins D9: only attributes whose known planned value differs from
// state are sent.
func TestHostUpdateOptionsChangedOnly(t *testing.T) {
	state := testHostModel("old", "10.0.0.1")
	plan := testHostModel("new", "10.0.0.1")
	opts, diags := hostUpdateOptions(plan, state)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if opts.Description == nil || *opts.Description != "new" {
		t.Errorf("description = %v, want \"new\"", opts.Description)
	}
	if opts.Name != nil || opts.Hostname != nil || opts.Port != nil || opts.Variables != nil || opts.Enabled != nil {
		t.Errorf("unchanged attributes were sent: %+v", opts)
	}

	plan.Variables = types.DynamicUnknown()
	opts, _ = hostUpdateOptions(plan, state)
	if opts.Variables != nil {
		t.Errorf("an unknown planned variables value was sent: %v", opts.Variables)
	}

	// Typed values (AC-05): an equal number sends nothing, a changed one sends the whole typed object.
	typed := func(n string) types.Dynamic {
		return types.DynamicValue(testObject(t, map[string]attr.Value{"retries": testNumber(t, n), "user": types.StringValue("deploy")}))
	}
	state.Variables, plan.Variables = typed("3"), typed("3")
	if opts, _ = hostUpdateOptions(plan, state); opts.Variables != nil {
		t.Errorf("equal typed variables were sent: %v", opts.Variables)
	}
	plan.Variables = typed("4")
	opts, _ = hostUpdateOptions(plan, state)
	if want := map[string]any{"retries": float64(4), "user": "deploy"}; !reflect.DeepEqual(opts.Variables, want) {
		t.Errorf("changed typed variables sent %#v, want %#v", opts.Variables, want)
	}
}

// TestHostStateAfterUpdateKeepsPlan pins D9's state rule: known planned values stay, even when the
// response carries another writer's value; computed fields and unknown planned values come from
// the response.
func TestHostStateAfterUpdateKeepsPlan(t *testing.T) {
	plan := testHostModel("new", "10.0.0.1")
	plan.Variables = types.DynamicUnknown()
	plan.UpdatedAt = types.StringUnknown()
	response := testHostModel("new", "10.9.9.9")
	response.UpdatedAt = types.StringValue("u2")

	got := hostStateAfterUpdate(plan, response)
	if got.Hostname.ValueString() != "10.0.0.1" {
		t.Errorf("hostname = %v, want the planned 10.0.0.1, not the other writer's value", got.Hostname)
	}
	if got.UpdatedAt.ValueString() != "u2" {
		t.Errorf("updated_at = %v, want the response's u2", got.UpdatedAt)
	}
	if got.Variables.IsUnknown() || got.Variables.IsNull() {
		t.Errorf("variables = %v, want the response's value for an unknown planned value", got.Variables)
	}

	// A known typed plan stays even when the response carries another writer's variables (AC-05).
	plan.Variables = types.DynamicValue(testObject(t, map[string]attr.Value{"retries": testNumber(t, "3")}))
	response.Variables = types.DynamicValue(testObject(t, map[string]attr.Value{"retries": testNumber(t, "3"), "n": testNumber(t, "7")}))
	if got := hostStateAfterUpdate(plan, response); !got.Variables.Equal(plan.Variables) {
		t.Errorf("variables = %v, want the planned value", got.Variables)
	}
}

// TestGroupUpdateOptionsChangedOnly pins D9 for groups.
func TestGroupUpdateOptionsChangedOnly(t *testing.T) {
	vars := types.DynamicValue(types.ObjectValueMust(map[string]attr.Type{}, map[string]attr.Value{}))
	state := modelStackweaverAnsibleGroup{
		ID: types.StringValue("g1"), InventoryID: types.StringValue("inv"), Name: types.StringValue("web"),
		Description: types.StringValue("old"), Variables: vars, ParentID: types.StringValue("p1"),
		SourceID: types.StringNull(), CreatedAt: types.StringValue("c"), UpdatedAt: types.StringValue("u1"),
	}
	plan := state
	plan.Description = types.StringValue("new")
	opts, diags := groupUpdateOptions(plan, state)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if opts.Description == nil || *opts.Description != "new" || opts.Name != nil || opts.ParentID != nil || opts.Variables != nil {
		t.Errorf("options = %+v, want only description", opts)
	}
	plan.ParentID = types.StringNull()
	opts, _ = groupUpdateOptions(plan, state)
	if opts.ParentID == nil || *opts.ParentID != "" {
		t.Errorf("removed parent: parent_id = %v, want \"\"", opts.ParentID)
	}

	// Typed values (AC-05): an equal number sends nothing, a changed one sends the whole typed object.
	plan.ParentID = state.ParentID
	typed := func(n string) types.Dynamic {
		return types.DynamicValue(testObject(t, map[string]attr.Value{"retries": testNumber(t, n), "tags": testTuple(t, types.StringValue("web"))}))
	}
	state.Variables, plan.Variables = typed("3"), typed("3")
	if opts, _ = groupUpdateOptions(plan, state); opts.Variables != nil {
		t.Errorf("equal typed variables were sent: %v", opts.Variables)
	}
	plan.Variables = typed("4")
	opts, _ = groupUpdateOptions(plan, state)
	if want := map[string]any{"retries": float64(4), "tags": []any{"web"}}; !reflect.DeepEqual(opts.Variables, want) {
		t.Errorf("changed typed variables sent %#v, want %#v", opts.Variables, want)
	}
}

// testAccHostChangeHostname is a PreApply plan check that changes the host's hostname through the
// API after the plan is saved and before it is applied, as a sync would.
type testAccHostChangeHostname struct{ addr, hostname string }

func (c testAccHostChangeHostname) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.addr {
			continue
		}
		before, _ := rc.Change.Before.(map[string]any)
		id, _ := before["id"].(string)
		_, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/hosts/"+id, map[string]any{
			"data": map[string]any{"type": "ansible-hosts", "attributes": map[string]any{"hostname": c.hostname}},
		}, os.Getenv("TFE_TOKEN"))
		if err != nil {
			resp.Error = fmt.Errorf("changing the hostname: %w", err)
		} else if status != http.StatusOK {
			resp.Error = fmt.Errorf("changing the hostname: status %d", status)
		}
		return
	}
	resp.Error = fmt.Errorf("%s not in the plan", c.addr)
}

// testAccHostDriftIn is a post-refresh plan check that finds the hostname change in the plan's
// resource drift.
type testAccHostDriftIn struct{ addr, hostname string }

func (c testAccHostDriftIn) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceDrift {
		if rc.Address != c.addr {
			continue
		}
		after, _ := rc.Change.After.(map[string]any)
		if after["hostname"] == c.hostname {
			return
		}
	}
	resp.Error = fmt.Errorf("no drift to hostname %q on %s", c.hostname, c.addr)
}

func testAccHostConfig(org, description string) string {
	return testAccRunNames(fmt.Sprintf(`
resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = "tf-acc-host-changed-only"
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "web1"
  description  = %[2]q
}
`, org, description))
}

// TestAccStackweaverAnsibleHost_changedOnly proves AC-09 against a live API: another writer
// changes the hostname between plan and apply, the description-only apply succeeds, the API keeps
// that hostname, and the refresh shows it as drift.
func TestAccStackweaverAnsibleHost_changedOnly(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_host.h"
	const synced = "10.42.0.7"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: testAccHostConfig(org, "first")},
			{
				Config: testAccHostConfig(org, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{testAccHostChangeHostname{addr, synced}},
					PostApplyPostRefresh: []plancheck.PlanCheck{testAccHostDriftIn{addr, synced}},
				},
				Check: func(s *terraform.State) error {
					id := s.RootModule().Resources[addr].Primary.ID
					out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/hosts/"+id, nil, os.Getenv("TFE_TOKEN"))
					if err != nil {
						return fmt.Errorf("reading the host: %w", err)
					}
					if status != http.StatusOK {
						return fmt.Errorf("reading the host: status %d", status)
					}
					if got := testAccAttribute(out, "hostname"); got != synced {
						return fmt.Errorf("hostname = %v, want the other writer's %s", got, synced)
					}
					return nil
				},
			},
		},
	})
}

// TestHostPortOptional pins the optional port: leaving it out is no port, 22 is a value like any other,
// an update sends the difference, and a port outside 1 to 65535 is refused at plan.
func TestHostPortOptional(t *testing.T) {
	none, ssh := types.Int64Null(), types.Int64Value(22)
	for _, tc := range []struct {
		name        string
		state, plan types.Int64
		want        *int64
		clears      bool
	}{
		{"kept", ssh, ssh, nil, false},
		{"kept without one", none, none, nil, false},
		{"set", none, ssh, ssh.ValueInt64Pointer(), false},
		{"removed", ssh, none, nil, true},
	} {
		state, plan := testHostModel("d", "h"), testHostModel("d", "h")
		state.Port, plan.Port = tc.state, tc.plan
		opts, diags := hostUpdateOptions(plan, state)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if !reflect.DeepEqual(opts.Port, tc.want) || opts.ClearPort != tc.clears {
			t.Errorf("%s: sends port %v, clears %t; want %v, %t", tc.name, opts.Port, opts.ClearPort, tc.want, tc.clears)
		}
	}

	var sr fwresource.SchemaResponse
	NewAnsibleHostResource().Schema(t.Context(), fwresource.SchemaRequest{}, &sr)
	port, ok := sr.Schema.Attributes["port"].(fwschema.Int64Attribute)
	if !ok || port.Computed || port.Default != nil {
		t.Fatalf("port is %#v, want an optional number without a default", sr.Schema.Attributes["port"])
	}
	for value, valid := range map[int64]bool{0: false, 1: true, 65535: true, 65536: false} {
		var resp validator.Int64Response
		for _, v := range port.Validators {
			v.ValidateInt64(t.Context(), validator.Int64Request{Path: path.Root("port"), ConfigValue: types.Int64Value(value)}, &resp)
		}
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("port %d: %v, want valid %t", value, resp.Diagnostics, valid)
		}
	}
}

// TestHostPortStillSet pins that a Stackweaver which gives a host without a port one fails the apply.
func TestHostPortStillSet(t *testing.T) {
	port := int64(22)
	if !hostPortStillSet(&stackweaver.AnsibleHost{Port: &port}).HasError() || hostPortStillSet(&stackweaver.AnsibleHost{}).HasError() {
		t.Error("want an error for a host that has a port, and none for one without")
	}
}

func testAccHostPortConfig(org, port string) string {
	return testAccRunNames(fmt.Sprintf(`
resource "stackweaver_ansible_inventory" "port" {
  organization = %[1]q
  name         = "tf-acc-host-port"
}

resource "stackweaver_ansible_host" "port" {
  inventory_id = stackweaver_ansible_inventory.port.id
  name         = "web1"
  %[2]s
}
`, org, port))
}

// TestAccStackweaverAnsibleHost_port proves the optional port against a live API: a host an earlier
// provider created without a port plans no change, 22 is stored and read back, another port replaces it,
// removing the argument leaves the host without one, and each value is confirmed by a read of the API.
func TestAccStackweaverAnsibleHost_port(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org, providers := testAccOrganization(), testAccStackweaverProviders()
	const addr = "stackweaver_ansible_host.port"
	stored := func(want any) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/hosts/"+s.RootModule().Resources[addr].Primary.ID, nil, os.Getenv("TFE_TOKEN"))
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("reading the host: status %d, error %w", status, err)
			}
			if got := testAccAttribute(out, "port"); got != want {
				return fmt.Errorf("the API holds port %v, want %v", got, want)
			}
			return nil
		}
	}
	with := func(port string, checks ...resource.TestCheckFunc) resource.TestStep {
		return resource.TestStep{ProtoV6ProviderFactories: providers, Config: testAccHostPortConfig(org, port), Check: resource.ComposeAggregateTestCheckFunc(checks...)}
	}
	unchanged := func(port string) resource.TestStep {
		step := with(port)
		step.ConfigPlanChecks = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
		return step
	}
	imported := resource.TestStep{
		ProtoV6ProviderFactories: providers, Config: testAccHostPortConfig(org, "port = 2222"),
		ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"updated_at"},
	}

	resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
		{ExternalProviders: testAccOldProvider("0.21.0"), Config: testAccHostPortConfig(org, "")},
		unchanged(""),
		with("port = 22", resource.TestCheckResourceAttr(addr, "port", "22"), stored(float64(22))),
		unchanged("port = 22"),
		with("port = 2222", resource.TestCheckResourceAttr(addr, "port", "2222"), stored(float64(2222))),
		imported,
		with("", resource.TestCheckNoResourceAttr(addr, "port"), stored(nil)),
		unchanged(""),
		{ProtoV6ProviderFactories: providers, Config: testAccHostPortConfig(org, "port = 0"), PlanOnly: true, ExpectError: regexpWS("must be between 1 and 65535")},
		with(""),
	}})
}

// TestHostInventoryIDReplacement pins #69: only another inventory replaces a host. Another spelling of
// the same inventory UUID keeps it, and an existing host's inventory_id unknown at plan is refused at
// plan rather than replacing the host, which would drop its group memberships.
func TestHostInventoryIDReplacement(t *testing.T) {
	ctx := context.Background()
	var sresp fwresource.SchemaResponse
	NewAnsibleHostResource().Schema(ctx, fwresource.SchemaRequest{}, &sresp)
	a := sresp.Schema.Attributes["inventory_id"].(fwschema.StringAttribute)
	const lower = "5c1e0a3e-7d42-4b8f-9a10-00000000000a"
	replaces := func(state, plan types.String) bool {
		for _, m := range a.PlanModifiers {
			out := planmodifier.StringResponse{PlanValue: plan}
			m.PlanModifyString(ctx, planmodifier.StringRequest{
				Path: path.Root("inventory_id"), StateValue: state, PlanValue: plan, ConfigValue: plan,
				State: tfsdk.State{Raw: tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})},
				Plan:  tfsdk.Plan{Raw: tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})},
			}, &out)
			if out.RequiresReplace {
				return true
			}
		}
		return false
	}
	if replaces(types.StringValue(lower), types.StringValue(strings.ToUpper(lower))) {
		t.Error("another spelling of the same inventory UUID replaces the host; want an in-place plan")
	}
	if !replaces(types.StringValue(lower), types.StringValue("5c1e0a3e-7d42-4b8f-9a10-00000000000b")) {
		t.Error("another inventory does not replace the host; want a replacement")
	}

	mp, ok := NewAnsibleHostResource().(fwresource.ResourceWithModifyPlan)
	if !ok {
		t.Fatal("the host resource has no ModifyPlan; want the unknown inventory_id refused at plan")
	}
	hostState := func(inv types.String) (tfsdk.State, tfsdk.Plan) {
		m := testHostModel("d", "h")
		m.InventoryID = inv
		s, p := tfsdk.State{Schema: sresp.Schema}, tfsdk.Plan{Schema: sresp.Schema}
		if d := s.Set(ctx, m); d.HasError() {
			t.Fatal(d)
		}
		if d := p.Set(ctx, m); d.HasError() {
			t.Fatal(d)
		}
		return s, p
	}
	s, _ := hostState(types.StringValue(lower))
	_, p := hostState(types.StringUnknown())
	resp := &fwresource.ModifyPlanResponse{Plan: p}
	mp.ModifyPlan(ctx, fwresource.ModifyPlanRequest{State: s, Plan: p}, resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "inventory_id must be known at plan") {
		t.Fatalf("diagnostics = %v, want the unknown inventory_id refused", resp.Diagnostics)
	}
	created := &fwresource.ModifyPlanResponse{Plan: p}
	mp.ModifyPlan(ctx, fwresource.ModifyPlanRequest{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(sresp.Schema.Type().TerraformType(ctx), nil)}, Plan: p}, created)
	if created.Diagnostics.HasError() {
		t.Errorf("a first create: %v, want an unknown inventory_id allowed", created.Diagnostics)
	}
}

// TestAccStackweaverAnsibleHost_inventoryIDKept proves #69 against a live API: a host in a group keeps
// its id and its group membership when inventory_id is respelled in upper case, and an inventory_id
// unknown at plan, which would resolve to the same inventory, is refused at plan.
func TestAccStackweaverAnsibleHost_inventoryIDKept(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	org := testAccOrganization()
	addr := "stackweaver_ansible_host.h"
	token := os.Getenv("TFE_TOKEN")
	inv := testAccName("host-inv")
	config := func(inventory, extra string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "a" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.a.id
  name         = "web"
}
%[4]s
resource "stackweaver_ansible_host" "h" {
  inventory_id = %[3]s
  name         = "web1"
}
`, org, inv, inventory, extra)
	}
	var hostID, groupID string
	member := func(when string) error {
		doc, status, err := testAccAPIRaw(http.MethodGet, "/ansible/hosts/"+hostID, nil, token)
		if err != nil {
			return fmt.Errorf("%s: reading the host: %w", when, err)
		}
		if status != http.StatusOK {
			return fmt.Errorf("%s: the host answers %d; want 200", when, status)
		}
		data, _ := doc["data"].(map[string]any)
		rels, _ := data["relationships"].(map[string]any)
		groups, _ := rels["groups"].(map[string]any)
		list, _ := groups["data"].([]any)
		if len(list) != 1 {
			return fmt.Errorf("%s: the host's groups = %v; want the group %s", when, list, groupID)
		}
		return nil
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		Steps: []resource.TestStep{
			{
				Config: config("stackweaver_ansible_inventory.a.id", ""),
				Check: func(s *terraform.State) error {
					res := s.RootModule().Resources
					hostID, groupID = res[addr].Primary.ID, res["stackweaver_ansible_group.g"].Primary.ID
					if _, status, err := testAccAPIRaw(http.MethodPost, "/ansible/hosts/"+hostID+"/groups/"+groupID, nil, token); err != nil || status >= 300 {
						return fmt.Errorf("adding the host to the group: status %d, %w", status, err)
					}
					return nil
				},
			},
			{
				Config: config("upper(stackweaver_ansible_inventory.a.id)", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: func(s *terraform.State) error {
					if id := s.RootModule().Resources[addr].Primary.ID; id != hostID {
						return fmt.Errorf("host id = %s, want the original %s", id, hostID)
					}
					return member("after the respelled inventory_id")
				},
			},
			{
				Config: config("terraform_data.inv.output", `
resource "terraform_data" "inv" {
  input = stackweaver_ansible_inventory.a.id
}
`),
				ExpectError: regexp.MustCompile(`inventory_id\s+must\s+be\s+known\s+at\s+plan`),
			},
			{
				PreConfig: func() {
					if err := member("after the refused plan"); err != nil {
						t.Fatal(err)
					}
				},
				Config:   config("upper(stackweaver_ansible_inventory.a.id)", ""),
				PlanOnly: true,
			},
		},
	})
}
