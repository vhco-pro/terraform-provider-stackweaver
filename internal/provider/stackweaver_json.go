// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"math"
	"math/big"
	"reflect"
	"strings"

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
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return nil, false
	}
	return canonicalNumbers(v), true
}

func canonicalNumbers(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k := range v {
			v[k] = canonicalNumbers(v[k])
		}
	case []any:
		for i := range v {
			v[i] = canonicalNumbers(v[i])
		}
	case json.Number:
		// A number no 64-bit float holds, such as 1e999, keeps its spelling: expanding it could need
		// any amount of memory.
		if f, err := v.Float64(); err != nil || (f != 0 && math.Abs(f) < 1e-300) {
			return v
		}
		if r, ok := new(big.Rat).SetString(v.String()); ok {
			return json.Number(r.RatString())
		}
	}
	return v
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
