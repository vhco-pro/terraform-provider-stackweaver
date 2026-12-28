// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// testNumber parses s the way Terraform parses a number literal (512-bit precision).
func testNumber(t *testing.T, s string) types.Number {
	t.Helper()
	f, _, err := big.ParseFloat(s, 10, 512, big.ToNearestEven)
	if err != nil {
		t.Fatalf("parsing %q: %v", s, err)
	}
	return types.NumberValue(f)
}

// testObject builds an object value whose attribute types follow its values.
func testObject(t *testing.T, vals map[string]attr.Value) types.Object {
	t.Helper()
	typs := make(map[string]attr.Type, len(vals))
	for k, v := range vals {
		typs[k] = v.Type(t.Context())
	}
	o, d := types.ObjectValue(typs, vals)
	if d.HasError() {
		t.Fatalf("building object: %v", d)
	}
	return o
}

func testTuple(t *testing.T, vals ...attr.Value) types.Tuple {
	t.Helper()
	typs := make([]attr.Type, len(vals))
	for i, v := range vals {
		typs[i] = v.Type(t.Context())
	}
	tu, d := types.TupleValue(typs, vals)
	if d.HasError() {
		t.Fatalf("building tuple: %v", d)
	}
	return tu
}

// testTypedVariables is the Test Plan's fixture: a number, the decimals 0.1 and -2.5e-3, a
// boolean, a null, a list of mixed types and a nested object.
func testTypedVariables(t *testing.T) types.Dynamic {
	t.Helper()
	return types.DynamicValue(testObject(t, map[string]attr.Value{
		"retries": testNumber(t, "3"),
		"ratio":   testNumber(t, "0.1"),
		"delta":   testNumber(t, "-2.5e-3"),
		"enabled": types.BoolValue(true),
		"nothing": types.DynamicNull(),
		"list":    testTuple(t, types.StringValue("a"), testNumber(t, "1")),
		"obj":     testObject(t, map[string]attr.Value{"a": testObject(t, map[string]attr.Value{"b": testNumber(t, "1.5")})}),
	}))
}

// TestAnsibleVariablesToRequest pins D2: the request keeps every JSON type.
func TestAnsibleVariablesToRequest(t *testing.T) {
	got, err := ansibleVarsToRequest(testTypedVariables(t))
	if err != nil {
		t.Fatalf("converting: %v", err)
	}
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}
	const want = `{"delta":-0.0025,"enabled":true,"list":["a",1],"nothing":null,"obj":{"a":{"b":1.5}},"ratio":0.1,"retries":3}`
	if string(body) != want {
		t.Fatalf("request body\n got %s\nwant %s", body, want)
	}

	// A map, a set and a list convert like an object and a tuple.
	m, _ := types.MapValue(types.NumberType, map[string]attr.Value{"n": testNumber(t, "7")})
	s, _ := types.SetValue(types.StringType, []attr.Value{types.StringValue("x")})
	l, _ := types.ListValue(types.BoolType, []attr.Value{types.BoolValue(false)})
	got, err = ansibleVarsToRequest(types.DynamicValue(testObject(t, map[string]attr.Value{"m": m, "s": s, "l": l})))
	if err != nil {
		t.Fatalf("converting collections: %v", err)
	}
	if want := map[string]any{"m": map[string]any{"n": float64(7)}, "s": []any{"x"}, "l": []any{false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("collections: got %#v, want %#v", got, want)
	}

	for name, v := range map[string]types.Dynamic{"null": types.DynamicNull(), "unknown": types.DynamicUnknown()} {
		got, err := ansibleVarsToRequest(v)
		if err != nil || got != nil {
			t.Fatalf("%s: got %#v, %v; want nil, nil", name, got, err)
		}
	}
}

// testDecode decodes JSON the way the native client does, with UseNumber.
func testDecode(t *testing.T, s string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decoding %s: %v", s, err)
	}
	return out
}

// TestAnsibleVariablesFromJSON pins D3: a value read keeps its JSON type, a large integer keeps every
// digit, and a prior value equal as JSON keeps its own type.
func TestAnsibleVariablesFromJSON(t *testing.T) {
	raw := testDecode(t, `{"retries":3,"ratio":0.1,"delta":-0.0025,"enabled":true,"nothing":null,"list":["a",1],"obj":{"a":{"b":1.5}}}`)
	got, err := ansibleVarsFromJSON(raw, types.DynamicNull())
	if err != nil {
		t.Fatalf("converting: %v", err)
	}
	if !got.Equal(testTypedVariables(t)) {
		t.Fatalf("read value\n got %s\nwant %s", got, testTypedVariables(t))
	}

	large, err := ansibleVarsFromJSON(testDecode(t, `{"big":9007199254740993}`), types.DynamicNull())
	if err != nil {
		t.Fatalf("converting a large integer: %v", err)
	}
	want := types.DynamicValue(testObject(t, map[string]attr.Value{"big": testNumber(t, "9007199254740993")}))
	if !large.Equal(want) {
		t.Fatalf("large integer: got %s, want %s", large, want)
	}

	prior, _ := types.MapValue(types.StringType, map[string]attr.Value{"a": types.StringValue("x")})
	kept, err := ansibleVarsFromJSON(testDecode(t, `{"a":"x"}`), types.DynamicValue(prior))
	if err != nil {
		t.Fatalf("converting with a prior value: %v", err)
	}
	if !kept.Equal(types.DynamicValue(prior)) {
		t.Fatalf("an equal prior map(string) value was replaced: got %s", kept)
	}

	// A prior number written as 2.50 and a stored 2.5 are the same value.
	priorNum := types.DynamicValue(testObject(t, map[string]attr.Value{"n": testNumber(t, "2.50")}))
	if kept, _ := ansibleVarsFromJSON(testDecode(t, `{"n":2.5}`), priorNum); !kept.Equal(priorNum) {
		t.Fatalf("an equal prior number was replaced: got %s", kept)
	}

	// A string "3" and a number 3 are different values, so the read replaces the prior value.
	priorStr := types.DynamicValue(testObject(t, map[string]attr.Value{"n": types.StringValue("3")}))
	replaced, _ := ansibleVarsFromJSON(testDecode(t, `{"n":3}`), priorStr)
	if want := types.DynamicValue(testObject(t, map[string]attr.Value{"n": testNumber(t, "3")})); !replaced.Equal(want) {
		t.Fatalf("a different type kept the prior value: got %s", replaced)
	}

	empty, err := ansibleVarsFromJSON(nil, types.DynamicNull())
	if err != nil || !empty.Equal(types.DynamicValue(testObject(t, map[string]attr.Value{}))) {
		t.Fatalf("absent variables: got %s, %v; want an empty object", empty, err)
	}
}

// TestAnsibleVariablesExactNumbers pins D4: a number is accepted only when Stackweaver's float64 gives
// it back unchanged, and the refusal is fixed text that names only the argument.
func TestAnsibleVariablesExactNumbers(t *testing.T) {
	const wantDetail = "variables holds a number Stackweaver cannot store exactly, because it keeps numbers as 64-bit " +
		"floating point. Write such a value as a quoted string, for example \"3\" instead of 3."
	for _, n := range []string{"3", "-2.5e-3", "0.1", "9007199254740992"} {
		v := types.DynamicValue(testObject(t, map[string]attr.Value{"retries": testNumber(t, n)}))
		if d := ansibleVarsValidate("variables", v); d.HasError() {
			t.Errorf("%s: refused: %v", n, d)
		}
	}
	for _, n := range []string{"9007199254740993", "9007199254740995", "0.10000000000000000555", "1e400", "1e-400"} {
		num := testNumber(t, n)
		set, _ := types.SetValue(types.ObjectType{AttrTypes: map[string]attr.Type{"n": types.NumberType, "k7Qsecret": types.StringType}},
			[]attr.Value{types.ObjectValueMust(map[string]attr.Type{"n": types.NumberType, "k7Qsecret": types.StringType},
				map[string]attr.Value{"n": num, "k7Qsecret": types.StringValue("s3cr3t")})})
		cases := map[string]types.Dynamic{
			"top":    types.DynamicValue(testObject(t, map[string]attr.Value{"retries": num})),
			"object": types.DynamicValue(testObject(t, map[string]attr.Value{"obj": testObject(t, map[string]attr.Value{"k7Qsecret": num})})),
			"list":   types.DynamicValue(testObject(t, map[string]attr.Value{"list": testTuple(t, types.StringValue("a"), num)})),
			"set":    types.DynamicValue(testObject(t, map[string]attr.Value{"tags": set})),
			"beside unknown": types.DynamicValue(testObject(t, map[string]attr.Value{
				"big": num, "ip": types.StringUnknown(),
			})),
		}
		for name, v := range cases {
			d := ansibleVarsValidate("variables", v)
			if d.ErrorsCount() != 1 {
				t.Errorf("%s %s: got %d errors, want 1: %v", n, name, d.ErrorsCount(), d)
				continue
			}
			e := d.Errors()[0]
			if e.Summary() != "Invalid variables" || e.Detail() != wantDetail {
				t.Errorf("%s %s: summary %q, detail %q", n, name, e.Summary(), e.Detail())
			}
			ap, ok := e.(interface{ Path() path.Path })
			if !ok || !ap.Path().Equal(path.Root("variables")) {
				t.Errorf("%s %s: not an error on the argument's root path: %v", n, name, e)
			}
			for _, leak := range []string{n, "k7Qsecret", "s3cr3t", "retries"} {
				if strings.Contains(e.Summary()+e.Detail(), leak) {
					t.Errorf("%s %s: the diagnostic contains %q", n, name, leak)
				}
			}
		}
	}

	// An unknown number waits for apply; a top-level value that is not an object is refused.
	if d := ansibleVarsValidate("variables", types.DynamicValue(testObject(t, map[string]attr.Value{"n": types.NumberUnknown()}))); d.HasError() {
		t.Errorf("an unknown number was refused at plan: %v", d)
	}
	for _, v := range []types.Dynamic{types.DynamicUnknown(), types.DynamicNull()} {
		if d := ansibleVarsValidate("variables", v); d.HasError() {
			t.Errorf("%s was refused: %v", v, d)
		}
	}
	d := ansibleVarsValidate("extra_vars", types.DynamicValue(types.StringValue("x")))
	if d.ErrorsCount() != 1 || d.Errors()[0].Detail() != "extra_vars must be an object of variable names to values" {
		t.Errorf("a string at the top level: %v", d)
	}
}

// testVarsResource is a resource whose variables argument this feature changes, with the name of that
// argument.
type testVarsResource struct {
	name     string
	argument string
	new      func() fwresource.Resource
}

// testVarsStringMapResources are the resources whose version 0 state holds a string map: the
// inventory, host and group (T3) and the job template (T5).
var testVarsStringMapResources = []testVarsResource{
	{"inventory", "variables", NewAnsibleInventoryResource},
	{"host", "variables", NewAnsibleHostResource},
	{"group", "variables", NewAnsibleGroupResource},
	{"job template", "extra_vars", NewAnsibleJobTemplateResource},
}

// testUpgradeV0 runs r's registered version 0 upgrader on a state holding id and the given string map
// (nil for a null map) and returns the upgraded state.
func testUpgradeV0(t *testing.T, r testVarsResource, vars map[string]string) tfsdk.State {
	t.Helper()
	return testUpgradeFrom(t, r, 0, vars)
}

// testUpgradeFrom is testUpgradeV0 from the given schema version.
func testUpgradeFrom(t *testing.T, r testVarsResource, version int64, vars map[string]string) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	res := r.new()
	up, ok := res.(fwresource.ResourceWithUpgradeState).UpgradeState(ctx)[version]
	if !ok || up.PriorSchema == nil {
		t.Fatalf("%s: no registered upgrader from schema version %d", r.name, version)
	}
	prior := tfsdk.State{Schema: *up.PriorSchema, Raw: tftypes.NewValue(up.PriorSchema.Type().TerraformType(ctx), nil)}
	if d := prior.SetAttribute(ctx, path.Root("id"), "obj-1"); d.HasError() {
		t.Fatal(d)
	}
	m := types.MapNull(types.StringType)
	if vars != nil {
		m, _ = types.MapValueFrom(ctx, types.StringType, vars)
	}
	if d := prior.SetAttribute(ctx, path.Root(r.argument), m); d.HasError() {
		t.Fatal(d)
	}
	var sr fwresource.SchemaResponse
	res.Schema(ctx, fwresource.SchemaRequest{}, &sr)
	resp := &fwresource.UpgradeStateResponse{State: tfsdk.State{Schema: sr.Schema}}
	up.StateUpgrader(ctx, fwresource.UpgradeStateRequest{State: &prior}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("%s: upgrade failed: %v", r.name, resp.Diagnostics)
	}
	return resp.State
}

// TestAnsibleVariablesUpgrade pins D5: a version 0 string map upgrades to an object of the same
// strings, null stays null, an empty map becomes an empty object, and other attributes are copied.
func TestAnsibleVariablesUpgrade(t *testing.T) {
	ctx := context.Background()
	type upgradeCase struct {
		testVarsResource
		from int64
	}
	cases := []upgradeCase{{testVarsResource{"schedule", "extra_vars", NewAnsibleScheduleResource}, 1}}
	for _, r := range testVarsStringMapResources {
		cases = append(cases, upgradeCase{r, 0})
	}
	for _, c := range cases {
		r := c.testVarsResource
		t.Run(fmt.Sprintf("%s from version %d", r.name, c.from), func(t *testing.T) {
			for name, tc := range map[string]struct {
				in   map[string]string
				want types.Dynamic
			}{
				"strings": {map[string]string{"retries": "3", "obj": `{"a":1}`}, types.DynamicValue(testObject(t, map[string]attr.Value{
					"retries": types.StringValue("3"), "obj": types.StringValue(`{"a":1}`),
				}))},
				"empty": {map[string]string{}, types.DynamicValue(testObject(t, map[string]attr.Value{}))},
				"null":  {nil, types.DynamicNull()},
			} {
				st := testUpgradeFrom(t, r, c.from, tc.in)
				var got types.Dynamic
				if d := st.GetAttribute(ctx, path.Root(r.argument), &got); d.HasError() {
					t.Fatal(d)
				}
				if !got.Equal(tc.want) {
					t.Errorf("%s: %s = %s, want %s", name, r.argument, got, tc.want)
				}
				var id types.String
				if d := st.GetAttribute(ctx, path.Root("id"), &id); d.HasError() || id.ValueString() != "obj-1" {
					t.Errorf("%s: id = %s, %v; want it copied", name, id, d)
				}
			}
		})
	}
}

// testRecordingClient is a provider client against a server that counts every request and answers 500.
func testRecordingClient(t *testing.T) (ConfiguredClient, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Stackweaver: c, Organization: "acme"}, &n
}

// testVarsLateResources lists, per resource, the attributes a plan needs beside the variables argument
// for Create and Update to reach their request.
var testVarsLateResources = []struct {
	testVarsResource
	attrs map[string]string
}{
	{testVarsResource{"inventory", "variables", NewAnsibleInventoryResource}, map[string]string{"id": "obj-1", "organization": "acme", "name": "i", "type": "static"}},
	{testVarsResource{"host", "variables", NewAnsibleHostResource}, map[string]string{"id": "1e2d3c4b-5a69-4788-9a0b-1c2d3e4f5a6b", "inventory_id": "6f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f", "name": "web1"}},
	{testVarsResource{"group", "variables", NewAnsibleGroupResource}, map[string]string{"id": "1e2d3c4b-5a69-4788-9a0b-1c2d3e4f5a6b", "inventory_id": "6f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f", "name": "web"}},
	{testVarsResource{"schedule", "extra_vars", NewAnsibleScheduleResource}, map[string]string{
		"id": "1e2d3c4b-5a69-4788-9a0b-1c2d3e4f5a6b", "name": "nightly", "type": "job_template",
		"job_template_id": "3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f", "cron_expression": "0 4 * * *", "timezone": "UTC",
	}},
	{testVarsResource{"job template", "extra_vars", NewAnsibleJobTemplateResource}, map[string]string{
		"id": "1e2d3c4b-5a69-4788-9a0b-1c2d3e4f5a6b", "organization": "acme", "name": "jt",
		"playbook_id": "2a3b4c5d-6e7f-4801-9234-56789abcdef0", "inventory_id": "6f0c1d2e-3a4b-4c5d-8e6f-7a8b9c0d1e2f",
	}},
}

// TestAnsibleVariablesLateNumberSendsNothing pins D4's apply-time check: a number that became known only
// at apply and that Stackweaver cannot store exactly fails Create and Update before any request.
func TestAnsibleVariablesLateNumberSendsNothing(t *testing.T) {
	ctx := context.Background()
	for _, r := range testVarsLateResources {
		t.Run(r.name, func(t *testing.T) {
			client, requests := testRecordingClient(t)
			res := r.new()
			res.(fwresource.ResourceWithConfigure).Configure(ctx, fwresource.ConfigureRequest{ProviderData: client}, &fwresource.ConfigureResponse{})
			var sr fwresource.SchemaResponse
			res.Schema(ctx, fwresource.SchemaRequest{}, &sr)
			value := func(vars types.Dynamic) tftypes.Value {
				st := tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)}
				for k, v := range r.attrs {
					if d := st.SetAttribute(ctx, path.Root(k), v); d.HasError() {
						t.Fatal(d)
					}
				}
				if d := st.SetAttribute(ctx, path.Root(r.argument), vars); d.HasError() {
					t.Fatal(d)
				}
				return st.Raw
			}
			inexact := types.DynamicValue(testObject(t, map[string]attr.Value{"big": testNumber(t, "9007199254740993")}))
			stored := types.DynamicValue(testObject(t, map[string]attr.Value{"big": types.StringValue("x")}))

			create := &fwresource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)}}
			res.Create(ctx, fwresource.CreateRequest{Plan: tfsdk.Plan{Schema: sr.Schema, Raw: value(inexact)}}, create)
			update := &fwresource.UpdateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: value(stored)}}
			res.Update(ctx, fwresource.UpdateRequest{
				Plan:  tfsdk.Plan{Schema: sr.Schema, Raw: value(inexact)},
				State: tfsdk.State{Schema: sr.Schema, Raw: value(stored)},
			}, update)
			for op, d := range map[string]diag.Diagnostics{"create": create.Diagnostics, "update": update.Diagnostics} {
				if d.ErrorsCount() != 1 || d.Errors()[0].Detail() != ansibleVarsInexactDetail(r.argument) {
					t.Errorf("%s: diagnostics = %v, want only D4's refusal", op, d)
				}
			}
			if n := requests.Load(); n != 0 {
				t.Errorf("%d requests reached Stackweaver, want none", n)
			}
		})
	}
}

// testDyn is a dynamic value holding an object of vals.
func testDyn(t *testing.T, vals map[string]attr.Value) types.Dynamic {
	t.Helper()
	return types.DynamicValue(testObject(t, vals))
}

// testAccVarsTarget is one of the five objects in testAccVarsConfig, with where Stackweaver keeps its
// variables.
type testAccVarsTarget struct {
	key, addr, argument string // key in testAccVarsConfig's map, resource address, Terraform argument
	path, jsonType      string // API path prefix and JSON:API type
}

var testAccVarsTargets = []testAccVarsTarget{
	{"inventory", "stackweaver_ansible_inventory.inv", "variables", "/ansible/inventories/", "ansible-inventories"},
	{"host", "stackweaver_ansible_host.h", "variables", "/ansible/hosts/", "ansible-hosts"},
	{"group", "stackweaver_ansible_group.g", "variables", "/ansible/groups/", "ansible-groups"},
	{"job_template", "stackweaver_ansible_job_template.jt", "extra_vars", "/ansible/job-templates/", "ansible-job-templates"},
	{"schedule", "stackweaver_ansible_schedule.s", "extra_vars", "/ansible/schedules/", "schedules"},
}

// testAccVarsConfig is an inventory with a host and a group, a job template on it and a job_template
// schedule, each with the argument line vars holds under its key ("" leaves it out), the given
// description ("" leaves it out), and extra appended. vars["schedule_config"] gives the schedule a
// version 0 config argument instead, for provider 0.6.x and earlier, and vars["prompt"] sets the
// template's ask_variables_on_launch, which a schedule needs for values that differ from the template's.
// name is computed once per test. The host names its port, because providers 0.6.x and earlier send port 0
// with every update of a host that names none, which the API refuses.
func testAccVarsConfig(org, name, connection, repository, description string, vars map[string]string, extra string) string {
	line := func(key, argument string) string {
		if v := vars[key]; v != "" {
			return "  " + argument + " = " + v + "\n"
		}
		return ""
	}
	desc := ""
	if description != "" {
		desc = fmt.Sprintf("  description  = %q\n", description)
	}
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_playbook" "pb" {
  project_id        = stackweaver_project.p.id
  name              = %[2]q
  vcs_connection_id = %[3]q
  vcs_repository    = %[4]q
  playbook_path     = "ping.yml"
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[2]q
%[5]s%[6]s}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "web1"
  port         = 22
%[5]s%[7]s}

resource "stackweaver_ansible_group" "g" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "web"
%[5]s%[8]s}

resource "stackweaver_ansible_job_template" "jt" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  playbook_id  = stackweaver_ansible_playbook.pb.id
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = %[2]q
  forks        = 5
%[9]s}

resource "stackweaver_ansible_schedule" "s" {
  name            = %[2]q
  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.jt.id
  cron_expression = "0 3 * * *"
%[5]s%[10]s}
%[11]s`, org, name, connection, repository, desc,
		line("inventory", "variables"), line("host", "variables"), line("group", "variables"),
		line("job_template", "extra_vars")+line("prompt", "ask_variables_on_launch"), line("schedule", "extra_vars")+line("schedule_config", "config"), extra)
}

// testAccVarsAll gives every one of the five objects the same argument value.
func testAccVarsAll(v string) map[string]string {
	m := map[string]string{}
	for _, tg := range testAccVarsTargets {
		m[tg.key] = v
	}
	return m
}

// testAccVarsStored reads the variables Stackweaver holds for tg's object, decoded with plain
// encoding/json, so a number reads as float64 and a string as string.
func testAccVarsStored(s *terraform.State, tg testAccVarsTarget) (map[string]any, error) {
	rs, ok := s.RootModule().Resources[tg.addr]
	if !ok {
		return nil, fmt.Errorf("%s not in state", tg.addr)
	}
	out, status, err := testAccAPIRaw(http.MethodGet, tg.path+rs.Primary.ID, nil, os.Getenv("TFE_TOKEN"))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", tg.addr, err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("reading %s: status %d", tg.addr, status)
	}
	var vars any
	switch tg.key {
	case "job_template":
		vars = testAccAttribute(out, "extra-vars")
	case "schedule":
		cfg, _ := testAccAttribute(out, "config").(map[string]any)
		vars = cfg["extra_vars"]
	default:
		vars = testAccAttribute(out, "variables")
	}
	m, _ := vars.(map[string]any)
	return m, nil
}

// testAccVarsPatch replaces tg's stored variables through the API, as another client would.
func testAccVarsPatch(id string, tg testAccVarsTarget, vars map[string]any) error {
	attrs := map[string]any{"variables": vars}
	switch tg.key {
	case "job_template":
		attrs = map[string]any{"extra-vars": vars}
	case "schedule":
		attrs = map[string]any{"config": map[string]any{"extra_vars": vars}}
	}
	_, status, err := testAccAPIRaw(http.MethodPatch, tg.path+id, map[string]any{
		"data": map[string]any{"type": tg.jsonType, "attributes": attrs},
	}, os.Getenv("TFE_TOKEN"))
	if err != nil {
		return fmt.Errorf("changing %s's variables: %w", tg.addr, err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("changing %s's variables: status %d", tg.addr, status)
	}
	return nil
}

// testAccVarsCheckStored asserts that every object's stored variables equal want.
func testAccVarsCheckStored(want map[string]any) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, tg := range testAccVarsTargets {
			got, err := testAccVarsStored(s, tg)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(got, want) {
				return fmt.Errorf("%s stores %#v, want %#v", tg.addr, got, want)
			}
		}
		return nil
	}
}

// testAccVarsStateChecks asserts the typed state value of each member in want on every object.
func testAccVarsStateChecks(want map[string]knownvalue.Check) []statecheck.StateCheck {
	var checks []statecheck.StateCheck
	for _, tg := range testAccVarsTargets {
		for k, v := range want {
			checks = append(checks, statecheck.ExpectKnownValue(tg.addr, tfjsonpath.New(tg.argument).AtMapKey(k), v))
		}
	}
	return checks
}

// TestAccStackweaverAnsibleVariables_types proves AC-01: typed values reach Stackweaver with their JSON
// types on all five objects, settle with an empty plan, and a left-out argument settles as before.
func TestAccStackweaverAnsibleVariables_types(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, name := testAccOrganization(), testAccName("vars-types")
	typed := `{ retries = 3, ratio = 0.1, delta = -2.5e-3, enabled = true, nothing = null, list = ["a", 1], obj = { a = { b = 1.5 } } }`
	cfg := testAccVarsConfig(org, name, vcs[0], vcs[1], "d", testAccVarsAll(typed), "")
	omitted := testAccVarsConfig(org, name+"-o", vcs[0], vcs[1], "d", nil, "")
	var omittedChecks []statecheck.StateCheck
	for _, tg := range testAccVarsTargets {
		want := knownvalue.Check(knownvalue.MapExact(map[string]knownvalue.Check{}))
		if tg.key == "schedule" {
			want = knownvalue.Null()
		}
		omittedChecks = append(omittedChecks, statecheck.ExpectKnownValue(tg.addr, tfjsonpath.New(tg.argument), want))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: testAccVarsCheckStored(map[string]any{
					"retries": float64(3), "ratio": 0.1, "delta": -0.0025, "enabled": true, "nothing": nil,
					"list": []any{"a", float64(1)}, "obj": map[string]any{"a": map[string]any{"b": 1.5}},
				}),
				ConfigStateChecks: testAccVarsStateChecks(map[string]knownvalue.Check{
					"retries": knownvalue.Int64Exact(3), "ratio": knownvalue.Float64Exact(0.1), "delta": knownvalue.Float64Exact(-0.0025),
					"enabled": knownvalue.Bool(true), "nothing": knownvalue.Null(),
					"list": knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("a"), knownvalue.Int64Exact(1)}),
					"obj":  knownvalue.MapExact(map[string]knownvalue.Check{"a": knownvalue.MapExact(map[string]knownvalue.Check{"b": knownvalue.Float64Exact(1.5)})}),
				}),
			},
			{Config: cfg, PlanOnly: true},
		},
	})
	// Fresh objects without the argument: an existing object whose argument is left out keeps what
	// Stackweaver stores, so the default needs objects created without it.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: omitted, ConfigStateChecks: omittedChecks},
			{Config: omitted, PlanOnly: true},
		},
	})
}

// testAccVarsOther is what another client writes in TestAccStackweaverAnsibleVariables_otherWriter, and
// testAccVarsOtherHCL is the same value in a configuration.
var testAccVarsOther = map[string]any{"s": "3", "n": float64(3), "b": true, "z": nil, "obj": map[string]any{"k": []any{float64(1), "x"}}}

const testAccVarsOtherHCL = `{ s = "3", n = 3, b = true, z = null, obj = { k = [1, "x"] } }`

// testAccVarsImportedTyped is an import plan check: the imported object's value, the change's before
// state, holds testAccVarsOther with each JSON type, so a number read as the string "3" fails.
type testAccVarsImportedTyped struct{ tg testAccVarsTarget }

func (c testAccVarsImportedTyped) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.tg.addr || rc.Change.Importing == nil {
			continue
		}
		before, _ := rc.Change.Before.(map[string]any)
		got, _ := before[c.tg.argument].(map[string]any)
		want := map[string]any{"s": "3", "n": json.Number("3"), "b": true, "z": nil, "obj": map[string]any{"k": []any{json.Number("1"), "x"}}}
		if !reflect.DeepEqual(got, want) && !reflect.DeepEqual(got, testAccVarsOther) {
			resp.Error = fmt.Errorf("%s imported %s = %#v, want %#v", c.tg.addr, c.tg.argument, got, testAccVarsOther)
		}
		return
	}
	resp.Error = fmt.Errorf("%s is not imported in the plan", c.tg.addr)
}

// TestAccStackweaverAnsibleVariables_otherWriter proves AC-02: values of any JSON type another client
// stored read into state with their type after a refresh and after an import, and a configuration
// stating them plans nothing.
func TestAccStackweaverAnsibleVariables_otherWriter(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, name := testAccOrganization(), testAccName("vars-other")
	first := testAccVarsConfig(org, name, vcs[0], vcs[1], "d", testAccVarsAll(`{ s = "a" }`), "")
	stated := testAccVarsConfig(org, name, vcs[0], vcs[1], "d", testAccVarsAll(testAccVarsOtherHCL), "")
	ids := map[string]string{}
	steps := []resource.TestStep{
		{
			Config: first,
			Check: func(s *terraform.State) error {
				for _, tg := range testAccVarsTargets {
					ids[tg.key] = s.RootModule().Resources[tg.addr].Primary.ID
				}
				for _, a := range []string{"stackweaver_project.p", "stackweaver_ansible_playbook.pb"} {
					ids[a] = s.RootModule().Resources[a].Primary.ID
				}
				return nil
			},
		},
		{
			// The other writer acts after step 1's final plan, before this step's refresh.
			PreConfig: func() {
				for _, tg := range testAccVarsTargets {
					if err := testAccVarsPatch(ids[tg.key], tg, testAccVarsOther); err != nil {
						t.Fatal(err)
					}
				}
			},
			Config:           stated,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			ConfigStateChecks: testAccVarsStateChecks(map[string]knownvalue.Check{
				"s": knownvalue.StringExact("3"), "n": knownvalue.Int64Exact(3), "b": knownvalue.Bool(true), "z": knownvalue.Null(),
				"obj": knownvalue.MapExact(map[string]knownvalue.Check{"k": knownvalue.ListExact([]knownvalue.Check{knownvalue.Int64Exact(1), knownvalue.StringExact("x")})}),
			}),
		},
	}
	// Each import step plans an import of one object from the state the earlier steps left, without
	// applying it, and finds the imported value typed with no change planned. The inventory read does not
	// return project_id, so the inventory's import step configures it without project_id, which an import
	// cannot fill (a pre-existing limit of the inventory resource, outside this feature).
	inventoryOnly := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
  description  = "d"
  variables    = %[3]s
}
`, org, name, testAccVarsOtherHCL)
	for _, tg := range testAccVarsTargets {
		step := resource.TestStep{
			Config:          stated,
			ResourceName:    tg.addr,
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
			ImportPlanChecks: resource.ImportPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(tg.addr, plancheck.ResourceActionNoop), testAccVarsImportedTyped{tg},
			}},
		}
		if tg.key == "inventory" {
			step.Config = inventoryOnly
		}
		steps = append(steps, step)
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccStackweaverProviders(), Steps: steps})
}

// testAccWS turns a phrase into a pattern that matches it however Terraform wraps its lines.
func testAccWS(phrase string) string {
	return strings.Join(strings.Fields(regexp.QuoteMeta(phrase)), `\s+`)
}

// testAccVarsSecretVariables declares the sensitive key and number the redaction steps use.
const testAccVarsSecretVariables = `
variable "secret_key" {
  type      = string
  sensitive = true
  default   = "k7Qsecret"
}

variable "secret_number" {
  type      = number
  sensitive = true
  default   = 9007199254740993
}
`

// testAccVarsLateInput is a terraform_data whose output is unknown at plan whenever its input changes.
func testAccVarsLateInput(input string) string {
	return fmt.Sprintf("\nresource \"terraform_data\" \"late\" {\n  input = %s\n}\n", input)
}

// TestAccStackweaverAnsibleVariables_inexactNumber proves AC-03: a known number Stackweaver cannot store
// exactly is refused at plan on each of the five objects, including beside a member unknown until apply,
// and a key and number from sensitive input variables never appear in the refusal, at plan or during
// apply.
func TestAccStackweaverAnsibleVariables_inexactNumber(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	t.Run("known at plan", testAccVarsInexactKnown)
	t.Run("from sensitive input variables", testAccVarsInexactSecret)
}

func testAccVarsInexactKnown(t *testing.T) {
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, name := testAccOrganization(), testAccName("vars-inexact")
	var steps []resource.TestStep
	for _, tg := range testAccVarsTargets {
		steps = append(steps, resource.TestStep{
			Config:      testAccVarsConfig(org, name, vcs[0], vcs[1], "d", map[string]string{tg.key: `{ big = 9007199254740993 }`}, ""),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(testAccWS(tg.argument + " holds a number Stackweaver cannot store exactly")),
		})
	}
	steps = append(steps, resource.TestStep{
		Config: testAccVarsConfig(org, name, vcs[0], vcs[1], "d",
			map[string]string{"host": `{ big = 9007199254740993, ip = terraform_data.late.output }`}, testAccVarsLateInput(`"10.0.0.1"`)),
		PlanOnly:    true,
		ExpectError: regexp.MustCompile(testAccWS("variables holds a number Stackweaver cannot store exactly")),
	})
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccStackweaverProviders(), Steps: steps})
}

// testAccPlanFlag is a plan check that runs check and records that it passed.
type testAccPlanFlag struct {
	check plancheck.PlanCheck
	ok    *bool
}

func (c testAccPlanFlag) CheckPlan(ctx context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	c.check.CheckPlan(ctx, req, resp)
	*c.ok = resp.Error == nil
}

// testAccVarsInexactSecret proves AC-03's redaction: a key and a number that reach variables through
// sensitive input variables never appear in the refusal, at plan or during apply, and the late refusal
// leaves the stored host unchanged.
func testAccVarsInexactSecret(t *testing.T) {
	org, name := testAccOrganization(), testAccName("vars-secret")
	config := func(vars, late string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "web1"
  variables    = %[3]s
}
`, org, name, vars) + testAccVarsSecretVariables + testAccVarsLateInput(late)
	}
	const addr = "stackweaver_ansible_host.h"
	var hostID, updatedAt, stage string
	var unknownAtPlan, planRefused, applyRefused bool
	refusal := regexp.MustCompile(testAccWS("variables holds a number Stackweaver cannot store exactly"))
	remedy := regexp.MustCompile(testAccWS(`Write such a value as a quoted string, for example "3" instead of 3.`))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		ExternalProviders:        map[string]resource.ExternalProvider{"terraform": {Source: "terraform.io/builtin/terraform"}},
		ErrorCheck: func(err error) error {
			msg := err.Error()
			if !refusal.MatchString(msg) || !remedy.MatchString(msg) || strings.Contains(msg, "9007199254740993") || strings.Contains(msg, "k7Qsecret") {
				return err
			}
			switch stage {
			case "plan":
				planRefused = true
				return nil
			case "apply":
				if strings.Contains(msg, "Error running apply") && unknownAtPlan {
					applyRefused = true
					return nil
				}
			}
			return err
		},
		Steps: []resource.TestStep{
			{
				Config: config(`{ s = "a" }`, `"one"`),
				Check: func(s *terraform.State) error {
					hostID = s.RootModule().Resources[addr].Primary.ID
					out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/hosts/"+hostID, nil, os.Getenv("TFE_TOKEN"))
					if err != nil {
						return fmt.Errorf("reading the host: %w", err)
					}
					if status != http.StatusOK {
						return fmt.Errorf("reading the host: status %d", status)
					}
					updatedAt, _ = testAccAttribute(out, "updated-at").(string)
					return nil
				},
			},
			{
				PreConfig: func() { stage = "plan" },
				Config:    config(`{ (var.secret_key) = var.secret_number }`, `"one"`),
				PlanOnly:  true,
			},
			{
				PreConfig: func() { stage = "apply" },
				Config:    config(`{ (var.secret_key) = terraform_data.late.output }`, `var.secret_number`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{testAccPlanFlag{
					check: plancheck.ExpectUnknownValue(addr, tfjsonpath.New("variables").AtMapKey("k7Qsecret")), ok: &unknownAtPlan,
				}}},
			},
			{
				PreConfig: func() {
					stage = ""
					if !planRefused || !applyRefused {
						t.Fatalf("refusals seen: at plan %v, during apply %v; want both", planRefused, applyRefused)
					}
				},
				Config: config(`{ s = "a" }`, `"one"`),
				Check: func(s *terraform.State) error {
					out, status, err := testAccAPIRaw(http.MethodGet, "/ansible/hosts/"+hostID, nil, os.Getenv("TFE_TOKEN"))
					if err != nil {
						return fmt.Errorf("reading the host: %w", err)
					}
					if status != http.StatusOK {
						return fmt.Errorf("reading the host: status %d", status)
					}
					if vars := testAccAttribute(out, "variables"); !reflect.DeepEqual(vars, map[string]any{"s": "a"}) {
						return fmt.Errorf("host variables = %#v after the refused apply, want the stored {s = a}", vars)
					}
					if got, _ := testAccAttribute(out, "updated-at").(string); got != updatedAt {
						return fmt.Errorf("host updated-at = %q, was %q: a write reached Stackweaver", got, updatedAt)
					}
					return nil
				},
			},
		},
	})
}

// testAccVarsAddMember is a PreApply plan check that adds "n": 7 to the stored variables of each listed
// object through the API after the plan is saved, as another writer would.
type testAccVarsAddMember struct{ targets []testAccVarsTarget }

func (c testAccVarsAddMember) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, tg := range c.targets {
		for _, rc := range req.Plan.ResourceChanges {
			if rc.Address != tg.addr {
				continue
			}
			before, _ := rc.Change.Before.(map[string]any)
			id, _ := before["id"].(string)
			if err := testAccVarsPatch(id, tg, map[string]any{"retries": 3, "n": 7}); err != nil {
				resp.Error = err
				return
			}
		}
	}
}

// testAccVarsDrift is a plan check that finds, for each listed object, a refreshed value holding the
// other writer's number n = 7 and a planned value of the configured {retries = 3} alone.
type testAccVarsDrift struct{ targets []testAccVarsTarget }

func (c testAccVarsDrift) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, tg := range c.targets {
		found := false
		for _, rc := range req.Plan.ResourceChanges {
			if rc.Address != tg.addr {
				continue
			}
			found = true
			before, _ := rc.Change.Before.(map[string]any)
			after, _ := rc.Change.After.(map[string]any)
			b, _ := before[tg.argument].(map[string]any)
			a, _ := after[tg.argument].(map[string]any)
			if n, ok := b["n"].(json.Number); !ok || n.String() != "7" {
				if f, ok := b["n"].(float64); !ok || f != 7 {
					resp.Error = fmt.Errorf("%s: refreshed %s = %#v, want the other writer's number n = 7", tg.addr, tg.argument, b)
					return
				}
			}
			if len(a) != 1 || a["retries"] == nil {
				resp.Error = fmt.Errorf("%s: planned %s = %#v, want the configured {retries = 3}", tg.addr, tg.argument, a)
				return
			}
		}
		if !found {
			resp.Error = fmt.Errorf("%s not in the plan", tg.addr)
			return
		}
	}
}

// TestAccStackweaverAnsibleVariables_concurrentEdit proves AC-05: another writer's typed edit to a host's
// or group's variables or a schedule's extra_vars between plan and a description-only apply leaves the
// apply successful, is kept in Stackweaver, and shows on the next refresh.
func TestAccStackweaverAnsibleVariables_concurrentEdit(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	org, name := testAccOrganization(), testAccName("vars-cc")
	var targets []testAccVarsTarget
	vars := map[string]string{"prompt": "true"}
	for _, tg := range testAccVarsTargets {
		if tg.key == "host" || tg.key == "group" || tg.key == "schedule" {
			targets = append(targets, tg)
			vars[tg.key] = `{ retries = 3 }`
		}
	}
	var post []plancheck.PlanCheck
	for _, tg := range targets {
		post = append(post, plancheck.ExpectResourceAction(tg.addr, plancheck.ResourceActionUpdate))
	}
	post = append(post, testAccVarsDrift{targets})
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: testAccVarsConfig(org, name, vcs[0], vcs[1], "first", vars, "")},
			{
				Config: testAccVarsConfig(org, name, vcs[0], vcs[1], "second", vars, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{testAccVarsAddMember{targets}},
					PostApplyPostRefresh: post,
				},
				ExpectNonEmptyPlan: true,
				Check: func(s *terraform.State) error {
					for _, tg := range targets {
						got, err := testAccVarsStored(s, tg)
						if err != nil {
							return err
						}
						if got["n"] != float64(7) {
							return fmt.Errorf("%s stores %#v, want the other writer's n = 7 kept", tg.addr, got)
						}
					}
					return nil
				},
			},
		},
	})
}

// testAccVarsReleases are the released provider versions every upgrade subtest starts from. The Registry
// serves 0.4.0 and 0.4.1; testAccProviderMirror supplies the rest from their GitHub releases.
var testAccVarsReleases = []string{"0.4.0", "0.4.1", "0.5.0", "0.5.1", "0.6.0", "0.7.0", "0.7.1", "0.7.2"}

// testAccVarsConfigSchedule reports whether a version's schedule still takes a version 0 config string.
func testAccVarsConfigSchedule(version string) bool {
	return version < "0.7.0"
}

// testAccVarsOld returns vars for an old provider: the schedule's value moves into config on versions
// before 0.7.0.
func testAccVarsOld(version string, vars map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range vars {
		out[k] = v
	}
	if testAccVarsConfigSchedule(version) && out["schedule"] != "" {
		out["schedule_config"] = "jsonencode({ extra_vars = " + out["schedule"] + " })"
		delete(out, "schedule")
	}
	return out
}

// testAccVarsPromptStep creates testAccVarsConfig's objects with a published provider and then turns the
// template's prompts on through the API, so a later step's schedule may hold values of its own. The
// inventory gets its variables here: providers before 0.10.0 send inventory_path with every update of an
// inventory, which the API refuses, so no later step may change it with one of them.
func testAccVarsPromptStep(org, name string, vcs []string, version, inventoryVars string) resource.TestStep {
	return resource.TestStep{
		ExternalProviders: testAccOldProvider(version),
		Config:            testAccVarsConfig(org, name, vcs[0], vcs[1], "", map[string]string{"inventory": inventoryVars}, ""),
		Check:             testAccTurnOnTemplatePrompts,
	}
}

func testAccOldProvider(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{"stackweaver": {Source: "vhco-pro/stackweaver", VersionConstraint: version}}
}

// TestAccStackweaverAnsibleVariables_upgrade proves AC-04 from every released version: state each wrote
// for the five resources upgrades without error or loss; matching values plan nothing; retries = 3 where
// Stackweaver holds "3" plans one update per resource and then settles; a typed map(string) input
// resends its values once; a legacy schedule config the upgrade refuses is reported; and a VCS host keeps
// its file's types.
func TestAccStackweaverAnsibleVariables_upgrade(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC")
	}
	testAccStackweaverPreCheck(t)
	vcs := testAccRequireEnv(t, "STACKWEAVER_ACC_VCS_CONNECTION_ID", "STACKWEAVER_ACC_VCS_REPOSITORY")
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vhco-pro")
	testAccProviderMirror(t, "0.5.0", "0.5.1", "0.6.0", "0.7.0", "0.7.1", "0.7.2")
	org := testAccOrganization()
	for _, v := range testAccVarsReleases {
		t.Run(v+" typed", func(t *testing.T) { testAccVarsUpgradeTyped(t, org, vcs, v) })
		t.Run(v+" matching", func(t *testing.T) { testAccVarsUpgradeMatching(t, org, vcs, v) })
		t.Run(v+" typed collection", func(t *testing.T) { testAccVarsUpgradeCollection(t, org, v) })
		if testAccVarsConfigSchedule(v) {
			t.Run(v+" rounded schedule number", func(t *testing.T) { testAccVarsUpgradeRounded(t, org, vcs, v) })
		}
	}
	t.Run("0.4.0 refused legacy config", func(t *testing.T) { testAccVarsUpgradeRefused(t, org, vcs) })
	for _, v := range []string{"0.4.1", "0.7.2"} {
		t.Run(v+" VCS host", func(t *testing.T) { testAccVarsUpgradeVCSHost(t, org, vcs, v) })
	}
}

// testAccVarsUpgradeTyped: retries = "3" written by the old version, then retries = 3 with this build.
func testAccVarsUpgradeTyped(t *testing.T, org string, vcs []string, version string) {
	name := testAccName("vars-up-typed")
	before := testAccVarsAll(`{ user = "deploy", retries = "3" }`)
	after := testAccVarsAll(`{ user = "deploy", retries = 3 }`)
	var pre []plancheck.PlanCheck
	for _, tg := range testAccVarsTargets {
		pre = append(pre, plancheck.ExpectResourceAction(tg.addr, plancheck.ResourceActionUpdate),
			plancheck.ExpectKnownValue(tg.addr, tfjsonpath.New(tg.argument).AtMapKey("retries"), knownvalue.Int64Exact(3)))
	}
	resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
		{
			ExternalProviders: testAccOldProvider(version),
			Config:            testAccVarsConfig(org, name, vcs[0], vcs[1], "", testAccVarsOld(version, before), ""),
		},
		{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config:                   testAccVarsConfig(org, name, vcs[0], vcs[1], "", after, ""),
			ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: pre},
			Check:                    testAccVarsCheckStored(map[string]any{"user": "deploy", "retries": float64(3)}),
		},
		{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config:                   testAccVarsConfig(org, name, vcs[0], vcs[1], "", after, ""),
			PlanOnly:                 true,
		},
	}})
}

// testAccVarsUpgradeMatching: values that match what Stackweaver holds plan nothing after the switch,
// including a schedule whose 0.6.x config held a number and a big literal the old string map stored as a
// string, quoted after the switch.
func testAccVarsUpgradeMatching(t *testing.T, org string, vcs []string, version string) {
	name := testAccName("vars-up-match")
	before := testAccVarsAll(`{ user = "deploy" }`)
	after := testAccVarsAll(`{ user = "deploy" }`)
	before["host"] = `{ user = "deploy", big = 9007199254740993 }`
	after["host"] = `{ user = "deploy", big = "9007199254740993" }`
	if testAccVarsConfigSchedule(version) {
		before["schedule"] = `{ user = "deploy", retries = 3 }`
		after["schedule"] = `{ user = "deploy", retries = 3 }`
	} else {
		before["schedule"] = `{ user = "deploy", big = 9007199254740993 }`
		after["schedule"] = `{ user = "deploy", big = "9007199254740993" }`
	}
	resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
		testAccVarsPromptStep(org, name, vcs, version, before["inventory"]),
		{
			ExternalProviders: testAccOldProvider(version),
			Config:            testAccVarsConfig(org, name, vcs[0], vcs[1], "", testAccVarsOld(version, before), ""),
		},
		{
			// An apply that plans nothing, so the upgraded state is stored: Terraform's state JSON refuses
			// state at an older schema version than the provider's.
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config:                   testAccVarsConfig(org, name, vcs[0], vcs[1], "", after, ""),
			ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
	}})
}

// testAccVarsUpgradeCollection: a host whose variables come from an input typed map(string) resends the
// same values once after the switch, then settles.
func testAccVarsUpgradeCollection(t *testing.T, org, version string) {
	name := testAccName("vars-up-coll")
	config := fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

variable "host_vars" {
  type    = map(string)
  default = { user = "deploy", port = "2222" }
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  name         = %[2]q
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = stackweaver_ansible_inventory.inv.id
  name         = "web1"
  variables    = var.host_vars
}
`, org, name)
	const addr = "stackweaver_ansible_host.h"
	resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
		{ExternalProviders: testAccOldProvider(version), Config: config},
		{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config:                   config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
			}},
			Check: func(s *terraform.State) error {
				got, err := testAccVarsStored(s, testAccVarsTargets[1])
				if err != nil {
					return err
				}
				if want := map[string]any{"user": "deploy", "port": "2222"}; !reflect.DeepEqual(got, want) {
					return fmt.Errorf("the resend stored %#v, want the same strings %#v", got, want)
				}
				return nil
			},
		},
		{ProtoV6ProviderFactories: testAccStackweaverProviders(), Config: config, PlanOnly: true},
	}})
}

// testAccVarsUpgradeRounded: a 0.6.x schedule config held 9007199254740993, which Stackweaver stored as
// 9007199254740992 while the old state kept the digits; configuring the stored number plans nothing and
// state holds that number.
func testAccVarsUpgradeRounded(t *testing.T, org string, vcs []string, version string) {
	name := testAccName("vars-up-round")
	const addr = "stackweaver_ansible_schedule.s"
	resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
		testAccVarsPromptStep(org, name, vcs, version, ""),
		{
			ExternalProviders: testAccOldProvider(version),
			Config: testAccVarsConfig(org, name, vcs[0], vcs[1], "",
				map[string]string{"schedule_config": `jsonencode({ extra_vars = { big = 9007199254740993 } })`}, ""),
			Check: func(s *terraform.State) error {
				if cfg := s.RootModule().Resources[addr].Primary.Attributes["config"]; !strings.Contains(cfg, "9007199254740993") {
					return fmt.Errorf("old state config = %q, want the original digits", cfg)
				}
				got, err := testAccVarsStored(s, testAccVarsTargets[4])
				if err != nil {
					return err
				}
				if got["big"] != float64(9007199254740992) {
					return fmt.Errorf("Stackweaver stores big = %v, want the rounded 9007199254740992", got["big"])
				}
				return nil
			},
		},
		{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config: testAccVarsConfig(org, name, vcs[0], vcs[1], "",
				map[string]string{"schedule": `{ big = 9007199254740992 }`}, ""),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("extra_vars").AtMapKey("big"), knownvalue.Int64Exact(9007199254740992)),
			},
		},
	}})
}

// testAccVarsUpgradeRefused: a schedule whose stored config holds a key other than the four launch values,
// which 0.4.0 accepted and the current API refuses to create, stops the upgrade with an error naming the
// schedule and counting the keys.
func testAccVarsUpgradeRefused(t *testing.T, org string, vcs []string) {
	name := testAccName("vars-up-ref")
	const addr = "stackweaver_ansible_schedule.s"
	config := testAccVarsConfig(org, name, vcs[0], vcs[1], "",
		map[string]string{"schedule_config": `jsonencode({ extra_vars = { a = "x" } })`}, "")
	var id string
	resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
		testAccVarsPromptStep(org, name, vcs, "0.4.0", ""),
		{
			ExternalProviders: testAccOldProvider("0.4.0"),
			Config:            config,
			Check: func(s *terraform.State) error {
				id = s.RootModule().Resources[addr].Primary.ID
				if !regexp.MustCompile(`^[0-9a-f-]{36}$`).MatchString(id) {
					return fmt.Errorf("schedule id %q is not a UUID", id)
				}
				return nil
			},
		},
		{
			// The current API refuses an unknown config key, so the legacy config is written to the row; 0.4.0
			// then reads it, with its extra key, into its state. Its configured config now differs from that.
			PreConfig: func() {
				testAccSlotSQL(t, `UPDATE ansible_schedules SET config = '{"extra_vars":{"a":"x"},"other":"y"}' WHERE id = '`+id+`'`)
			},
			ExternalProviders:  testAccOldProvider("0.4.0"),
			RefreshState:       true,
			ExpectNonEmptyPlan: true,
		},
		{
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config:                   testAccVarsConfig(org, name, vcs[0], vcs[1], "", map[string]string{"schedule": `{ a = "x" }`}, ""),
			PlanOnly:                 true,
			ExpectError:              regexp.MustCompile(`schedule\s+[0-9a-f-]{36}:\s+config\s+has\s+1\s+unsupported\s+key\s+with\s+no\s+attribute`),
		},
		{
			// Put the stored config back so the old provider destroys a schedule it can read.
			ExternalProviders: testAccOldProvider("0.4.0"),
			PreConfig: func() {
				testAccSlotSQL(t, `UPDATE ansible_schedules SET config = '{"extra_vars":{"a":"x"}}' WHERE id = '`+id+`'`)
			},
			Config: config,
		},
	}})
}

// testAccVarsUpgradeVCSHost: a host of a VCS inventory, its variables written as a file sync would, imported
// by the old version, keeps the file's number and string after the switch with no change planned. The API
// creates the inventory, because it refuses the repository names an old version sends.
func testAccVarsUpgradeVCSHost(t *testing.T, org string, vcs []string, version string) {
	name := testAccName("vars-up-vcs")
	const hostAddr = "stackweaver_ansible_host.h"
	inventoryID := testAccCreate(t, "/organizations/"+org+"/ansible/inventories", "inventories",
		map[string]any{"name": name, "inventory-type": "vcs", "vcs-repository": vcs[1]},
		map[string]any{"vcs-connection": map[string]any{"data": map[string]any{"type": "vcs-connections", "id": vcs[0]}}},
		"/ansible/inventories/%s")
	host := func(vars string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %q
}

resource "stackweaver_ansible_host" "h" {
  inventory_id = %q
  name         = "file-host"
  variables    = %s
}
`, org, inventoryID, vars)
	}
	// The host row is written as a file sync would, under an id chosen here, so the old version can import
	// it through an import block in an ordinary configuration step.
	hostID := uuid.NewString()
	t.Cleanup(func() { testAccSlotSQL(t, `DELETE FROM ansible_inventory_hosts WHERE id = '`+hostID+`'`) })
	testAccSlotSQL(t, `INSERT INTO ansible_inventory_hosts (id, inventory_id, name, description, hostname, port, variables, enabled, created_at, updated_at)
VALUES ('`+hostID+`', '`+inventoryID+`', 'file-host', '', '', NULL, '{"n":3,"s":"3"}', true, now(), now())`)
	imported := func(vars string) string {
		return host(vars) + fmt.Sprintf("\nimport {\n  to = %s\n  id = %q\n}\n", hostAddr, hostID)
	}
	resource.Test(t, resource.TestCase{Steps: []resource.TestStep{
		{
			ExternalProviders: testAccOldProvider(version),
			Config:            imported(`{ n = "3", s = "3" }`),
			Check: func(s *terraform.State) error {
				a := s.RootModule().Resources[hostAddr].Primary.Attributes
				if a["variables.n"] != "3" || a["variables.s"] != "3" {
					return fmt.Errorf("old import state = %v, want n and s as the strings \"3\"", a)
				}
				return nil
			},
		},
		{
			PreConfig: func() {
				if got := testAccSlotSQL(t, `SELECT variables::text FROM ansible_inventory_hosts WHERE id = '`+hostID+`'`); got != `{"n": 3, "s": "3"}` {
					t.Fatalf("stored host variables = %s, want the file's {n: 3, s: \"3\"}", got)
				}
			},
			ProtoV6ProviderFactories: testAccStackweaverProviders(),
			Config:                   host(`{ n = 3, s = "3" }`),
			ConfigPlanChecks:         resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(hostAddr, tfjsonpath.New("variables").AtMapKey("n"), knownvalue.Int64Exact(3)),
				statecheck.ExpectKnownValue(hostAddr, tfjsonpath.New("variables").AtMapKey("s"), knownvalue.StringExact("3")),
			},
		},
	}})
}
