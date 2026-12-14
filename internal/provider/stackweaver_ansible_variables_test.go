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
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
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
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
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
