// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Native Stackweaver resources carry a few jsonb fields (notification-template
// config, schedule config, job extra_vars). There is no jsontypes dependency in
// this provider, so these are modeled as JSON-string attributes. The helpers here
// keep them drift-free: the plan value is echoed on write, and a refresh only
// rewrites state when the server value is *semantically* different (so key
// reordering by the server never produces a perpetual diff).

// jsonStringToMap parses a JSON object string into a map. An empty/blank string
// yields a nil map (send nothing / let the server default apply).
func jsonStringToMap(s string) (map[string]interface{}, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil, err
	}
	return m, nil
}

// mapToJSONString marshals a map to its canonical JSON string ("{}" for empty).
func mapToJSONString(m map[string]interface{}) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// jsonSemanticEqual reports whether two JSON strings encode the same value,
// ignoring key order, whitespace and the spelling of a number. Numbers compare
// exactly, so one that the server rounded is a different value.
func jsonSemanticEqual(a, b string) bool {
	av, aok := decodeJSONExact(a)
	bv, bok := decodeJSONExact(b)
	return aok && bok && reflect.DeepEqual(av, bv)
}

// decodeJSONExact decodes one JSON value and replaces every number by its exact canonical spelling.
func decodeJSONExact(s string) (any, bool) {
	v, ok := decodeJSONNumbers(s)
	return mapNumbers(v, func(n json.Number) any { return canonicalNumber(n.String()) }), ok
}

// decodeJSONNumbers decodes one JSON value and keeps its numbers as written.
func decodeJSONNumbers(s string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return nil, false
	}
	return v, true
}

// mapNumbers replaces every number in v by what f returns for it.
func mapNumbers(v any, f func(json.Number) any) any {
	switch v := v.(type) {
	case map[string]any:
		for k := range v {
			v[k] = mapNumbers(v[k], f)
		}
	case []any:
		for i := range v {
			v[i] = mapNumbers(v[i], f)
		}
	case json.Number:
		return f(v)
	}
	return v
}

// canonicalNumber spells a JSON number as its significant digits and a power of ten, so equal numbers
// have one spelling. It never expands the power, which could need any amount of memory.
func canonicalNumber(s string) json.Number {
	mantissa, exponent, _ := strings.Cut(strings.ToLower(s), "e")
	exp, ok := new(big.Int).SetString(exponent, 10)
	if !ok {
		exp = new(big.Int)
	}
	digits, negative := strings.CutPrefix(mantissa, "-")
	whole, fraction, _ := strings.Cut(digits, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	significant := strings.TrimRight(digits, "0")
	if significant == "" {
		return "0"
	}
	exp.Add(exp, big.NewInt(int64(len(digits)-len(significant)-len(fraction))))
	if negative {
		significant = "-" + significant
	}
	return json.Number(significant + "e" + exp.String())
}

// jsonHasRoundedNumber reports whether s holds a number that would be stored as another one: these
// settings pass through 64-bit floats, in this provider's client and for an inventory source in
// Stackweaver too. Text that is not JSON has none.
func jsonHasRoundedNumber(s string) bool {
	v, _ := decodeJSONNumbers(s)
	rounded := false
	mapNumbers(v, func(n json.Number) any {
		f, err := n.Float64()
		if err != nil || canonicalNumber(strconv.FormatFloat(f, 'g', -1, 64)) != canonicalNumber(n.String()) {
			rounded = true
		}
		return n
	})
	return rounded
}

// jsonNumbersValidator refuses a JSON string with a number that would be rounded when it is stored, which would
// otherwise show as a change in every later plan.
type jsonNumbersValidator struct{}

func (jsonNumbersValidator) Description(context.Context) string {
	return "every number must fit a 64-bit float without rounding"
}

func (v jsonNumbersValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (jsonNumbersValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	resp.Diagnostics.Append(jsonNumbersCheck(req.Path, req.ConfigValue)...)
}

// jsonNumbersCheck is the validator's rule for Create and Update too, where a value unknown at plan is known.
func jsonNumbersCheck(p path.Path, v types.String) diag.Diagnostics {
	var diags diag.Diagnostics
	if jsonHasRoundedNumber(v.ValueString()) {
		diags.AddAttributeError(p, "Number cannot be stored exactly",
			"A number in this value would change when it is stored, because it has more digits than a 64-bit float holds or is outside its range. Write it as a string, for example \"9007199254740995\". The number is not shown, because the value can be sensitive.")
	}
	return diags
}

// planJSONState is the value to store for a jsonb attribute after a create/update:
// echo the configured plan value verbatim when set (so the result matches the
// plan exactly), otherwise fall back to the server's canonical rendering (for the
// Optional+Computed "unset, server-defaulted" case).
func planJSONState(configured types.String, serverMap map[string]interface{}) types.String {
	if !configured.IsNull() && !configured.IsUnknown() {
		return configured
	}
	return types.StringValue(mapToJSONString(serverMap))
}

// refreshJSONState is the value to store for a jsonb attribute during a Read:
// keep the prior state string when it is semantically equal to the server value
// (no drift from key reordering), otherwise adopt the server's canonical value.
func refreshJSONState(prior types.String, serverMap map[string]interface{}) types.String {
	server := mapToJSONString(serverMap)
	if !prior.IsNull() && !prior.IsUnknown() && jsonSemanticEqual(prior.ValueString(), server) {
		return prior
	}
	return types.StringValue(server)
}
