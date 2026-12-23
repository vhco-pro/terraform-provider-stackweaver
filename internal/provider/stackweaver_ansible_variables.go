// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/dynamicdefault"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Ansible variables (an inventory's, host's or group's variables, a job template's or schedule's
// extra_vars) are a JSON object Stackweaver stores as jsonb. The provider models each as a dynamic
// attribute so a value keeps its JSON type both ways (plan/features/ansible-variable-types.md).

// ansibleVarsPrecision is the precision Terraform parses a number literal with, so a number read from
// JSON compares equal to the same number written in HCL.
const ansibleVarsPrecision = 512

// ansibleVarsInexactDetail is D4's refusal. It is fixed text apart from the argument's name: a key or a
// number of the argument may come from a sensitive expression, whose mark Terraform removes before the
// provider validates, so nothing of the value is interpolated.
func ansibleVarsInexactDetail(argument string) string {
	return argument + " holds a number Stackweaver cannot store exactly, because it keeps numbers as 64-bit " +
		"floating point. Write such a value as a quoted string, for example \"3\" instead of 3."
}

// ansibleVarsInexactError is D4's refusal as a diagnostic on the argument's root path. A path through a
// set would embed the element's value, so the error never points deeper.
func ansibleVarsInexactError(argument string) diag.Diagnostic {
	return diag.NewAttributeErrorDiagnostic(path.Root(argument), "Invalid "+argument, ansibleVarsInexactDetail(argument))
}

// ansibleVarsValidate refuses a known value that is not an object or a map, and a known number anywhere
// in the value that Stackweaver cannot store exactly. Unknown members wait for apply, where Create and
// Update call this again before any request.
func ansibleVarsValidate(argument string, v types.Dynamic) diag.Diagnostics {
	var diags diag.Diagnostics
	if v.IsNull() || v.IsUnknown() || v.IsUnderlyingValueNull() || v.IsUnderlyingValueUnknown() {
		return diags
	}
	switch v.UnderlyingValue().(type) {
	case basetypes.ObjectValue, basetypes.MapValue:
	default:
		diags.AddAttributeError(path.Root(argument), "Invalid "+argument, argument+" must be an object of variable names to values")
		return diags
	}
	if ansibleVarsHasInexactNumber(v.UnderlyingValue()) {
		diags.Append(ansibleVarsInexactError(argument))
	}
	return diags
}

// ansibleVarsNumbersOnly refuses an inexact known number without judging the value's shape, for callers
// (the schedule) that refuse a wrong shape with their own message first.
func ansibleVarsNumbersOnly(argument string, v types.Dynamic) diag.Diagnostics {
	var diags diag.Diagnostics
	if v.IsNull() || v.IsUnknown() || v.IsUnderlyingValueNull() || v.IsUnderlyingValueUnknown() {
		return diags
	}
	if ansibleVarsHasInexactNumber(v.UnderlyingValue()) {
		diags.Append(ansibleVarsInexactError(argument))
	}
	return diags
}

// ansibleVarsHasInexactNumber reports whether a known number anywhere in v fails ansibleVarsExact.
func ansibleVarsHasInexactNumber(v attr.Value) bool {
	if v == nil || v.IsNull() || v.IsUnknown() {
		return false
	}
	switch x := v.(type) {
	case basetypes.DynamicValue:
		return ansibleVarsHasInexactNumber(x.UnderlyingValue())
	case basetypes.NumberValue:
		return !ansibleVarsExact(x.ValueBigFloat())
	case basetypes.ObjectValue:
		for _, e := range x.Attributes() {
			if ansibleVarsHasInexactNumber(e) {
				return true
			}
		}
	case basetypes.MapValue:
		for _, e := range x.Elements() {
			if ansibleVarsHasInexactNumber(e) {
				return true
			}
		}
	case basetypes.ListValue:
		return ansibleVarsAnyInexact(x.Elements())
	case basetypes.SetValue:
		return ansibleVarsAnyInexact(x.Elements())
	case basetypes.TupleValue:
		return ansibleVarsAnyInexact(x.Elements())
	}
	return false
}

func ansibleVarsAnyInexact(elems []attr.Value) bool {
	for _, e := range elems {
		if ansibleVarsHasInexactNumber(e) {
			return true
		}
	}
	return false
}

// ansibleVarsExact reports whether Stackweaver gives n back unchanged: the JSON text Go writes for n's
// nearest float64 has n's numeric value. An overflow to infinity or an underflow to zero is refused.
func ansibleVarsExact(n *big.Float) bool {
	if n == nil {
		return true
	}
	f, _ := n.Float64()
	if math.IsInf(f, 0) || (f == 0 && n.Sign() != 0) {
		return false
	}
	back, _, err := big.ParseFloat(strconv.FormatFloat(f, 'g', -1, 64), 10, ansibleVarsPrecision, big.ToNearestEven)
	return err == nil && back.Cmp(n) == 0
}

// ansibleVarsToRequest converts a known value into the JSON object a request sends, or nil when the
// value is null or unknown (the argument is then left out). A number becomes its nearest float64, which
// ansibleVarsValidate has already made exact.
func ansibleVarsToRequest(v types.Dynamic) (map[string]any, error) {
	if v.IsNull() || v.IsUnknown() || v.IsUnderlyingValueNull() || v.IsUnderlyingValueUnknown() {
		return nil, nil
	}
	out, err := ansibleVarsToJSON(v.UnderlyingValue())
	if err != nil {
		return nil, err
	}
	m, ok := out.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("variables must be an object of variable names to values, not %s", v.UnderlyingValue().Type(context.Background()))
	}
	return m, nil
}

func ansibleVarsToJSON(v attr.Value) (any, error) {
	if v == nil || v.IsNull() {
		return nil, nil
	}
	if v.IsUnknown() {
		return nil, fmt.Errorf("a variable value is still unknown")
	}
	switch x := v.(type) {
	case basetypes.DynamicValue:
		return ansibleVarsToJSON(x.UnderlyingValue())
	case basetypes.StringValue:
		return x.ValueString(), nil
	case basetypes.BoolValue:
		return x.ValueBool(), nil
	case basetypes.NumberValue:
		f, _ := x.ValueBigFloat().Float64()
		return f, nil
	case basetypes.ObjectValue:
		return ansibleVarsObjectToJSON(x.Attributes())
	case basetypes.MapValue:
		return ansibleVarsObjectToJSON(x.Elements())
	case basetypes.ListValue:
		return ansibleVarsArrayToJSON(x.Elements())
	case basetypes.SetValue:
		return ansibleVarsArrayToJSON(x.Elements())
	case basetypes.TupleValue:
		return ansibleVarsArrayToJSON(x.Elements())
	}
	return nil, fmt.Errorf("unsupported variable value of type %s", v.Type(context.Background()))
}

func ansibleVarsObjectToJSON(elems map[string]attr.Value) (any, error) {
	out := make(map[string]any, len(elems))
	for k, e := range elems {
		j, err := ansibleVarsToJSON(e)
		if err != nil {
			return nil, err
		}
		out[k] = j
	}
	return out, nil
}

func ansibleVarsArrayToJSON(elems []attr.Value) (any, error) {
	out := make([]any, 0, len(elems))
	for _, e := range elems {
		j, err := ansibleVarsToJSON(e)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, nil
}

// ansibleVarsFromJSON builds the state value for variables read from Stackweaver, decoded with
// UseNumber. When prior is known and equal to raw as JSON, prior is kept with its own type, so a
// configuration that builds the value with tomap() or a typed module input does not drift. nil reads
// as an empty object.
func ansibleVarsFromJSON(raw map[string]any, prior types.Dynamic) (types.Dynamic, error) {
	if raw == nil {
		raw = map[string]any{}
	}
	if !prior.IsNull() && !prior.IsUnknown() && !prior.IsUnderlyingValueNull() && !prior.IsUnderlyingValueUnknown() &&
		ansibleVarsEqual(prior.UnderlyingValue(), raw) {
		return prior, nil
	}
	v, err := ansibleVarsFromAny(raw)
	if err != nil {
		return types.DynamicNull(), err
	}
	return types.DynamicValue(v), nil
}

// ansibleVarsFromAny converts a decoded JSON value into the value Terraform gives the same literal in
// HCL: an object, a tuple, a string, a number, a bool or a dynamic null.
func ansibleVarsFromAny(raw any) (attr.Value, error) {
	switch x := raw.(type) {
	case nil:
		return types.DynamicNull(), nil
	case string:
		return types.StringValue(x), nil
	case bool:
		return types.BoolValue(x), nil
	case json.Number:
		return ansibleVarsNumber(x.String())
	case float64:
		return ansibleVarsNumber(strconv.FormatFloat(x, 'g', -1, 64))
	case []any:
		vals := make([]attr.Value, len(x))
		typs := make([]attr.Type, len(x))
		for i, e := range x {
			v, err := ansibleVarsFromAny(e)
			if err != nil {
				return nil, err
			}
			vals[i], typs[i] = v, v.Type(context.Background())
		}
		t, d := types.TupleValue(typs, vals)
		if d.HasError() {
			return nil, fmt.Errorf("building a variable list: %v", d)
		}
		return t, nil
	case map[string]any:
		vals := make(map[string]attr.Value, len(x))
		typs := make(map[string]attr.Type, len(x))
		for k, e := range x {
			v, err := ansibleVarsFromAny(e)
			if err != nil {
				return nil, err
			}
			vals[k], typs[k] = v, v.Type(context.Background())
		}
		o, d := types.ObjectValue(typs, vals)
		if d.HasError() {
			return nil, fmt.Errorf("building a variable object: %v", d)
		}
		return o, nil
	}
	return nil, fmt.Errorf("unsupported JSON value %T", raw)
}

func ansibleVarsNumber(text string) (attr.Value, error) {
	f, _, err := big.ParseFloat(text, 10, ansibleVarsPrecision, big.ToNearestEven)
	if err != nil {
		return nil, fmt.Errorf("reading the number %q: %w", text, err)
	}
	return types.NumberValue(f), nil
}

// ansibleVarsEqual reports whether a Terraform value and a decoded JSON value are the same JSON value:
// objects and maps by key set and members, lists, sets and tuples by order, numbers by numeric value,
// strings and booleans exactly. An unknown member is never equal.
func ansibleVarsEqual(v attr.Value, raw any) bool {
	if v == nil || v.IsNull() {
		return raw == nil
	}
	if v.IsUnknown() {
		return false
	}
	switch x := v.(type) {
	case basetypes.DynamicValue:
		return ansibleVarsEqual(x.UnderlyingValue(), raw)
	case basetypes.StringValue:
		s, ok := raw.(string)
		return ok && s == x.ValueString()
	case basetypes.BoolValue:
		b, ok := raw.(bool)
		return ok && b == x.ValueBool()
	case basetypes.NumberValue:
		var text string
		switch n := raw.(type) {
		case json.Number:
			text = n.String()
		case float64:
			text = strconv.FormatFloat(n, 'g', -1, 64)
		default:
			return false
		}
		f, _, err := big.ParseFloat(text, 10, ansibleVarsPrecision, big.ToNearestEven)
		return err == nil && x.ValueBigFloat() != nil && f.Cmp(x.ValueBigFloat()) == 0
	case basetypes.ObjectValue:
		return ansibleVarsEqualObject(x.Attributes(), raw)
	case basetypes.MapValue:
		return ansibleVarsEqualObject(x.Elements(), raw)
	case basetypes.ListValue:
		return ansibleVarsEqualArray(x.Elements(), raw)
	case basetypes.SetValue:
		return ansibleVarsEqualArray(x.Elements(), raw)
	case basetypes.TupleValue:
		return ansibleVarsEqualArray(x.Elements(), raw)
	}
	return false
}

func ansibleVarsEqualObject(elems map[string]attr.Value, raw any) bool {
	m, ok := raw.(map[string]any)
	if !ok || len(m) != len(elems) {
		return false
	}
	for k, e := range elems {
		r, ok := m[k]
		if !ok || !ansibleVarsEqual(e, r) {
			return false
		}
	}
	return true
}

func ansibleVarsEqualArray(elems []attr.Value, raw any) bool {
	a, ok := raw.([]any)
	if !ok || len(a) != len(elems) {
		return false
	}
	for i, e := range elems {
		if !ansibleVarsEqual(e, a[i]) {
			return false
		}
	}
	return true
}

// ansibleVarsAttribute is the schema of a variables argument: an Optional and Computed dynamic value that
// must be an object. A caller whose argument is not computed (the schedule's extra_vars) clears Computed.
func ansibleVarsAttribute(description string) schema.DynamicAttribute {
	return schema.DynamicAttribute{
		Description: description + " Values may be of any JSON type: a string, number, boolean, null, list or object. " +
			"Stackweaver stores numbers as 64-bit floating point, so a number must come back from it unchanged: some " +
			"integers above 9007199254740992 and decimals with more significant digits than a 64-bit float keeps do " +
			"not; write such a value as a string. May carry secret values (not encrypted at rest).",
		Optional: true,
		Computed: true,
	}
}

// ansibleVarsAttributeWithDefault is ansibleVarsAttribute for an argument only its own resource writes:
// left out it is an empty object, so removing it from the configuration removes the variables. A host's
// and a group's variables have no default, because inventory syncs write them too.
func ansibleVarsAttributeWithDefault(description string) schema.DynamicAttribute {
	a := ansibleVarsAttribute(description)
	a.Default = dynamicdefault.StaticValue(types.DynamicValue(types.ObjectValueMust(map[string]attr.Type{}, map[string]attr.Value{})))
	return a
}

// ansibleVarsPriorSchema is the schema version 0 state of a resource whose current schema is current: the
// same attributes, with argument as the string map every release up to 0.7.2 declared.
func ansibleVarsPriorSchema(current schema.Schema, argument string) schema.Schema {
	prior := current
	prior.Version = 0
	prior.Attributes = make(map[string]schema.Attribute, len(current.Attributes))
	for k, v := range current.Attributes {
		prior.Attributes[k] = v
	}
	prior.Attributes[argument] = schema.MapAttribute{ElementType: types.StringType, Optional: true, Computed: true}
	return prior
}

// ansibleVarsStringMapUpgrader upgrades state whose argument is a string map: the argument becomes an
// object whose members are the stored strings, unchanged (a null map stays null), and every other
// attribute is copied. It cannot know whether "3" was meant as a string, so it keeps the string; the
// refresh after the upgrade reads the type Stackweaver holds (D5).
func ansibleVarsStringMapUpgrader(prior schema.Schema, argument string) resource.StateUpgrader {
	return resource.StateUpgrader{
		PriorSchema: &prior,
		StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			raw, err := ansibleVarsUpgradeRaw(req.State.Raw, resp.State.Schema.Type().TerraformType(ctx), argument)
			if err != nil {
				resp.Diagnostics.AddError("Cannot upgrade "+argument, err.Error())
				return
			}
			resp.State.Raw = raw
		},
	}
}

// ansibleVarsUpgradeRaw rewrites argument in the prior state value as ansibleVarsStringMapUpgrader
// describes and returns a value of the current schema's type.
func ansibleVarsUpgradeRaw(prior tftypes.Value, current tftypes.Type, argument string) (tftypes.Value, error) {
	objType, ok := current.(tftypes.Object)
	if !ok {
		return tftypes.Value{}, fmt.Errorf("the current schema is not an object")
	}
	var attrs map[string]tftypes.Value
	if err := prior.As(&attrs); err != nil {
		return tftypes.Value{}, fmt.Errorf("reading the prior state: %w", err)
	}
	var stored map[string]tftypes.Value
	upgraded := tftypes.NewValue(tftypes.DynamicPseudoType, nil)
	if v, ok := attrs[argument]; ok && !v.IsNull() {
		if err := v.As(&stored); err != nil {
			return tftypes.Value{}, fmt.Errorf("reading %s: %w", argument, err)
		}
		typs := make(map[string]tftypes.Type, len(stored))
		for k := range stored {
			typs[k] = tftypes.String
		}
		upgraded = tftypes.NewValue(tftypes.Object{AttributeTypes: typs}, stored)
	}
	vals := make(map[string]tftypes.Value, len(objType.AttributeTypes))
	for name, typ := range objType.AttributeTypes {
		switch v, ok := attrs[name]; {
		case name == argument:
			vals[name] = upgraded
		case ok:
			vals[name] = v
		default:
			vals[name] = tftypes.NewValue(typ, nil)
		}
	}
	return tftypes.NewValue(objType, vals), nil
}

// ansibleVarsAfterWrite is the state value of a variables argument after a create or update (D3): the
// known planned value, whether or not the request sent it, or, when the plan left it unknown, the value
// Stackweaver answered.
func ansibleVarsAfterWrite(planned types.Dynamic, answered map[string]any) (types.Dynamic, error) {
	if !planned.IsUnknown() {
		return planned, nil
	}
	return ansibleVarsFromJSON(answered, types.DynamicNull())
}
