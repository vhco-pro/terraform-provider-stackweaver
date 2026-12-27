// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// A document keeps the spelling of the configuration while the API holds the same, and one that differs is
// shown as jsonencode writes it.
func TestKeepJSONSpelling(t *testing.T) {
	const stored = `{"b": [1, {"c": "<x>"}], "a": null}`
	for name, tc := range map[string]struct{ held, want types.String }{
		"the same, other spelling": {types.StringValue("{\n \"a\": null, \"b\": [1, {\"c\": \"<x>\"}]}"), types.StringValue("{\n \"a\": null, \"b\": [1, {\"c\": \"<x>\"}]}")},
		"another value":            {types.StringValue(`{"a":1}`), types.StringValue(`{"a":null,"b":[1,{"c":"\u003cx\u003e"}]}`)},
		"none, as in an import":    {types.StringNull(), types.StringValue(`{"a":null,"b":[1,{"c":"\u003cx\u003e"}]}`)},
	} {
		if got := keepJSONSpelling(tc.held, json.RawMessage(stored)); !got.Equal(tc.want) {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
	if changedDocument(types.StringValue(`{ "a": 1 }`), types.StringValue(`{"a":1}`)) != nil {
		t.Error("another spelling is sent as a change")
	}
	if got := changedDocument(types.StringValue(`{"a":2}`), types.StringValue(`{"a":1}`)); string(got) != `{"a":2}` {
		t.Errorf("a change is sent as %s", got)
	}
}

func TestJSONObjectValidator(t *testing.T) {
	for value, refused := range map[string]bool{`{}`: false, "{\n\"a\": 1}": false, `[]`: true, `null`: true, `"x"`: true, `{`: true, ``: true} {
		resp := &validator.StringResponse{}
		jsonObjectValidator{}.ValidateString(t.Context(), validator.StringRequest{ConfigValue: types.StringValue(value)}, resp)
		if resp.Diagnostics.HasError() != refused {
			t.Errorf("%q: %v, want it refused %t", value, resp.Diagnostics, refused)
		}
	}
}
