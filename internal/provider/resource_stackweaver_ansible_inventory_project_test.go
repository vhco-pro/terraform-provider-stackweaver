// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestInventoryProjectFromAPI pins #84: project_id comes from the API's project relationship when the
// response carries it, a project or null, keeping the prior spelling of the same id; against an API
// that leaves the member out, the prior value stays, and an unknown one becomes null.
func TestInventoryProjectFromAPI(t *testing.T) {
	const id = "3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f"
	for name, tc := range map[string]struct {
		inv  stackweaver.AnsibleInventory
		base types.String
		want types.String
	}{
		"reported, prior null (import)":       {stackweaver.AnsibleInventory{ProjectReported: true, ProjectID: id}, types.StringNull(), types.StringValue(id)},
		"reported, prior unknown (create)":    {stackweaver.AnsibleInventory{ProjectReported: true, ProjectID: id}, types.StringUnknown(), types.StringValue(id)},
		"reported, prior spelled in capitals": {stackweaver.AnsibleInventory{ProjectReported: true, ProjectID: id}, types.StringValue("3C4D5E6F-7A8B-4C9D-8E0F-1A2B3C4D5E6F"), types.StringValue("3C4D5E6F-7A8B-4C9D-8E0F-1A2B3C4D5E6F")},
		"reported null":                       {stackweaver.AnsibleInventory{ProjectReported: true}, types.StringValue(id), types.StringNull()},
		"not reported, prior kept":            {stackweaver.AnsibleInventory{}, types.StringValue(id), types.StringValue(id)},
		"not reported, prior unknown":         {stackweaver.AnsibleInventory{}, types.StringUnknown(), types.StringNull()},
	} {
		t.Run(name, func(t *testing.T) {
			inv := tc.inv
			inv.ID, inv.Name, inv.Type = "inv-1", "i", "static"
			m, d := modelFromInventory(context.Background(), &inv, modelStackweaverAnsibleInventory{
				ProjectID: tc.base, Variables: types.DynamicNull(), InputInventoryIDs: types.ListNull(types.StringType),
			})
			if d.HasError() {
				t.Fatal(d)
			}
			if !m.ProjectID.Equal(tc.want) {
				t.Errorf("project_id = %s, want %s", m.ProjectID, tc.want)
			}
		})
	}
}

// TestInventoryProjectIDSchema pins #84's schema: project_id is optional and computed, so a
// configuration that leaves it out takes the project Stackweaver assigned without a diff, and it
// forces replacement only when configured.
func TestInventoryProjectIDSchema(t *testing.T) {
	var resp resource.SchemaResponse
	NewAnsibleInventoryResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	a, ok := resp.Schema.Attributes["project_id"].(schema.StringAttribute)
	if !ok {
		t.Fatal("project_id is not a string attribute")
	}
	if !a.Optional || !a.Computed {
		t.Errorf("project_id optional %v computed %v, want both", a.Optional, a.Computed)
	}
	var descs []string
	for _, m := range a.PlanModifiers {
		descs = append(descs, m.Description(context.Background()))
	}
	if len(a.PlanModifiers) != 2 {
		t.Fatalf("project_id plan modifiers = %q, want UseStateForUnknown and RequiresReplaceIfConfigured", descs)
	}
}
