// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func runImageJSON(id, name, kind string) map[string]any {
	return map[string]any{
		"id":   id,
		"type": "run-images",
		"attributes": map[string]any{
			"name": name, "kind": kind, "image": "ghcr.io/example/" + name + ":1", "digest": "",
			"registry-credential-id": nil, "description": "",
		},
		"relationships": map[string]any{"organization": map[string]any{"data": map[string]any{"id": "5b0e7a3c-0000-4000-8000-000000000000", "type": "organizations"}}},
	}
}

func TestRunImageDataSourceConfig(t *testing.T) {
	d := NewRunImageDataSource().(datasource.DataSourceWithConfigValidators)
	for _, tc := range []struct {
		name   string
		values map[string]tftypes.Value
		refuse bool
	}{
		{"organization and id", map[string]tftypes.Value{"organization": tfString("acme"), "id": tfString("ri-1")}, false},
		{"organization and name", map[string]tftypes.Value{"organization": tfString("acme"), "name": tfString("ansible")}, false},
		{"id and name", map[string]tftypes.Value{"organization": tfString("acme"), "id": tfString("ri-1"), "name": tfString("ansible")}, true},
		{"neither", map[string]tftypes.Value{"organization": tfString("acme")}, true},
	} {
		if got := configErrors(t, d, tc.values); got != tc.refuse {
			t.Errorf("%s: refused = %v, want %v", tc.name, got, tc.refuse)
		}
	}
	if !dataSourceSchema(t, d).Attributes["organization"].IsRequired() {
		t.Error("organization must be required for both lookup forms")
	}
}

func TestRunImageLookup(t *testing.T) {
	c, _ := newPagedClient(t, "/organizations/acme/run-images",
		[]map[string]any{runImageJSON("ri-1", "ansible", "ansible")},
		[]map[string]any{runImageJSON("ri-2", "tofu", "tofu")},
	)
	svc := stackweaver.NewRunImagesService(c)

	ri, err := findRunImage(context.Background(), svc, "acme", "ri-2", "")
	if err != nil || ri.Name != "tofu" {
		t.Fatalf("id lookup = %+v, %v", ri, err)
	}
	ri, err = findRunImage(context.Background(), svc, "acme", "", "ansible")
	if err != nil || ri.ID != "ri-1" {
		t.Fatalf("name lookup = %+v, %v", ri, err)
	}
	_, err = findRunImage(context.Background(), svc, "acme", "ri-9", "")
	if err == nil || !strings.Contains(err.Error(), "acme") || !strings.Contains(err.Error(), "ri-9") {
		t.Fatalf("an id outside the organization = %v", err)
	}
	_, err = findRunImage(context.Background(), svc, "acme", "", "missing")
	if err == nil || !strings.Contains(err.Error(), "acme") || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("no match = %v", err)
	}
}

func TestRunImageDataSourceMapping(t *testing.T) {
	m := modelStackweaverRunImageDataSource{Organization: types.StringValue("acme")}
	m.applyServer(&stackweaver.RunImage{ID: "ri-1", OrganizationID: "5b0e7a3c", Name: "ansible", Kind: "ansible", Image: "x"})
	if m.Organization.ValueString() != "acme" {
		t.Fatalf("organization replaced with %q", m.Organization.ValueString())
	}
	if !m.Digest.IsNull() || !m.Description.IsNull() || !m.RegistryCredentialID.IsNull() {
		t.Fatalf("unset values must read as null: %+v", m)
	}
	if m.ID.ValueString() != "ri-1" || m.Kind.ValueString() != "ansible" {
		t.Fatalf("mapping lost fields: %+v", m)
	}
}

func TestAccStackweaverRunImageDataSource_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	config := fmt.Sprintf(`
resource "stackweaver_run_image" "test" {
  organization = %q
  name         = %q
  kind         = "ansible"
  image        = "ghcr.io/example/ansible-runner:1"
  digest       = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
  description  = "acceptance test image"
}

data "stackweaver_run_image" "by_id" {
  organization = stackweaver_run_image.test.organization
  id           = stackweaver_run_image.test.id
}

data "stackweaver_run_image" "by_name" {
  organization = stackweaver_run_image.test.organization
  name         = stackweaver_run_image.test.name
}
`, org, testAccName("image-ds"))
	const res = "stackweaver_run_image.test"
	var checks []tfresource.TestCheckFunc
	for _, ds := range []string{"data.stackweaver_run_image.by_id", "data.stackweaver_run_image.by_name"} {
		for _, a := range []string{"id", "organization", "name", "kind", "image", "digest", "registry_credential_id", "description"} {
			checks = append(checks, tfresource.TestCheckResourceAttrPair(ds, a, res, a))
		}
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{{
			Config: config,
			Check:  tfresource.ComposeAggregateTestCheckFunc(checks...),
		}},
	})
}
