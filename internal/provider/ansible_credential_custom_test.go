// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// A secret goes only to a field that is a secret in the type the write is checked with, and no secret field
// takes a value from inputs, which is in state. A refusal does not repeat the value.
func TestCustomWrite(t *testing.T) {
	fields := map[string]stackweaver.AnsibleCredentialField{
		"url": {ID: "url"}, "verify": {ID: "verify", Type: "boolean"}, "token": {ID: "token", Type: "string", Secret: true},
	}
	const value = "tf-acc-value"
	for name, tc := range map[string]struct {
		put  func(*customWrite)
		want any
	}{
		"a text":                            {func(w *customWrite) { w.input("url", value) }, map[string]any{"url": value}},
		"a yes or no":                       {func(w *customWrite) { w.input("verify", "false") }, map[string]any{"verify": false}},
		"a secret":                          {func(w *customWrite) { w.secret("token", value) }, map[string]any{"token": value}},
		"a yes or no that is a text":        {func(w *customWrite) { w.input("verify", value) }, "true or false"},
		"a secret in inputs":                {func(w *customWrite) { w.input("token", value) }, "Move it to secret_inputs"},
		"a secret for a field that is none": {func(w *customWrite) { w.secret("url", value) }, "Move it to inputs"},
		"an unknown field":                  {func(w *customWrite) { w.input("nope", value) }, `no field "nope"`},
		"an unknown secret":                 {func(w *customWrite) { w.secret("nope", value) }, `no field "nope"`},
	} {
		t.Run(name, func(t *testing.T) {
			var diags diag.Diagnostics
			write := customWrite{fields: fields, values: map[string]any{}, diags: &diags}
			tc.put(&write)
			detail, refused := tc.want.(string)
			switch {
			case !refused && (diags.HasError() || !reflect.DeepEqual(any(write.values), tc.want)):
				t.Errorf("writes %v (%v), want %v", write.values, diags, tc.want)
			case refused && (len(write.values) != 0 || len(diags) != 1 || !strings.Contains(diags[0].Detail(), detail)):
				t.Errorf("writes %v (%v), want a refusal with %q", write.values, diags, detail)
			case refused && strings.Contains(diags[0].Summary()+diags[0].Detail(), value):
				t.Errorf("the refusal repeats the value: %v", diags)
			}
		})
	}
}

// A custom credential names its type, and the arguments of one are refused on any other credential.
func TestCredentialCustomArguments(t *testing.T) {
	unknown := updateUnknown{}
	for name, tc := range map[string]struct {
		typ, id, version any
		refused          bool
	}{
		"custom":                 {"custom", "ct-1", int64(1), false},
		"custom, ID known later": {"custom", unknown, nil, false},
		"custom without a type":  {"custom", nil, nil, true},
		"ssh with a type":        {"ssh", "ct-1", nil, true},
		"ssh with a version":     {"ssh", nil, int64(1), true},
		"ssh":                    {"ssh", nil, nil, false},
		"type known later":       {unknown, "ct-1", nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := credentialScopeSchema(t)
			resp := &fwresource.ValidateConfigResponse{}
			(&resourceStackweaverAnsibleCredential{}).ValidateConfig(t.Context(), fwresource.ValidateConfigRequest{Config: tfsdk.Config{
				Schema: s, Raw: updateValue(t, s, map[string]any{
					"organization": "acme", "name": "n", "credential_type": tc.typ, "credential_type_id": tc.id, "secret_inputs_version": tc.version,
				}),
			}}, resp)
			if resp.Diagnostics.HasError() != tc.refused {
				t.Fatalf("validation = %v, want it refused %t", resp.Diagnostics, tc.refused)
			}
		})
	}
}
