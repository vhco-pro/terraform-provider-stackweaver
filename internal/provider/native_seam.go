// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

// The native seam: the Stackweaver settings of objects the provider shares with Terraform
// Enterprise configurations (agent pools, organizations, projects, workspaces). Their go-tfe
// requests stay exactly as upstream sends them; after the go-tfe call a resource reads its
// native attributes with nativeRead and writes the changed ones with nativePatch, inside a
// comment block marking the Stackweaver delta. The contract is the same for SDKv2 and framework
// resources:
//
//   - nativeRead(ctx, path) reads the attributes of the object at path with one native GET.
//   - nativePatch(ctx, path, jsonapiType, changed) sends one PATCH carrying only changed, and
//     sends nothing when changed is empty.
//
// A resource builds changed from the attributes its configuration sets whose planned value
// differs from state. After a go-tfe create succeeds, a failed nativePatch is returned as a
// warning naming the settings it could not apply, never as an error, because an error from
// create taints the new object and replaces it on the next apply. On update it is an error.

import (
	"context"
	"encoding/json"
	"errors"
)

// errNativeUnconfigured is returned when the provider has no native client (no hostname or
// token could be resolved).
var errNativeUnconfigured = errors.New("the Stackweaver native client is not configured: set the provider's hostname and token")

// nativeRead reads the attributes of the object at path (relative to /api/v2) with one native
// GET.
func (c ConfiguredClient) nativeRead(ctx context.Context, path string) (map[string]any, error) {
	if c.Stackweaver == nil {
		return nil, errNativeUnconfigured
	}
	return c.Stackweaver.ReadAttributes(ctx, path)
}

// nativePatch sends one PATCH of path (relative to /api/v2) whose jsonapiType document carries
// only changed. It sends nothing when changed is empty.
func (c ConfiguredClient) nativePatch(ctx context.Context, path, jsonapiType string, changed map[string]any) error { //nolint:unparam // the seam contract: the organization settings feature passes organizations, projects and workspaces
	if len(changed) == 0 {
		return nil
	}
	if c.Stackweaver == nil {
		return errNativeUnconfigured
	}
	return c.Stackweaver.PatchAttributes(ctx, path, jsonapiType, changed, nil)
}

// nativeString returns the string attribute key of attrs, and whether it is present and a
// string.
func nativeString(attrs map[string]any, key string) (string, bool) {
	s, ok := attrs[key].(string)
	return s, ok
}

// nativeBool returns the boolean attribute key of attrs, and whether it is present and a
// boolean.
func nativeBool(attrs map[string]any, key string) (bool, bool) {
	b, ok := attrs[key].(bool)
	return b, ok
}

// nativeInt returns the integer attribute key of attrs, and whether it is present and an
// integer. It accepts the json.Number nativeRead decodes and a float64 from a plain decoder.
func nativeInt(attrs map[string]any, key string) (int64, bool) {
	switch v := attrs[key].(type) {
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case float64:
		return int64(v), v == float64(int64(v))
	default:
		return 0, false
	}
}

// nativeStrings returns the attribute key of attrs as a list of strings, and whether it is present and
// one.
func nativeStrings(attrs map[string]any, key string) ([]string, bool) {
	list, ok := attrs[key].([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}
