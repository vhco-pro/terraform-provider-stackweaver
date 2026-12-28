// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

func TestRunImageResourceSchema(t *testing.T) {
	s := resourceSchema(t, NewRunImageResource())
	checkMarkers(t, s, map[string]marker{
		"id":                     markComputed,
		"organization":           markRequired,
		"name":                   markRequired,
		"image":                  markRequired,
		"kind":                   markRequired,
		"digest":                 markOptional,
		"description":            markOptional,
		"registry_credential_id": markOptional,
	})
	for _, name := range []string{"organization", "kind"} {
		if !stringRequiresReplace(t, s, name) {
			t.Errorf("changing %s must plan a replacement", name)
		}
	}
	for _, name := range []string{"name", "image", "digest", "description", "registry_credential_id"} {
		if stringRequiresReplace(t, s, name) {
			t.Errorf("changing %s must not plan a replacement", name)
		}
	}
	for _, k := range []string{"tofu", "ansible"} {
		if d := validateString(t, s, "kind", types.StringValue(k)); d.HasError() {
			t.Errorf("kind %q refused: %v", k, d)
		}
	}
	if d := validateString(t, s, "kind", types.StringValue("terraform")); !d.HasError() {
		t.Error("kind terraform was accepted")
	}
	for _, name := range []string{"digest", "description", "registry_credential_id"} {
		if d := validateString(t, s, name, types.StringValue("")); !d.HasError() {
			t.Errorf("an empty %s was accepted", name)
		}
		valid := "x"
		if name == "registry_credential_id" {
			valid = "0b5c7a2e-3f4d-4e1a-9c8b-7d6e5f4a3b2c"
		}
		if d := validateString(t, s, name, types.StringValue(valid)); d.HasError() {
			t.Errorf("a non-empty %s was refused: %v", name, d)
		}
	}
}

const testDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

const runImageResponse = `{"data":{"id":"ri-1","type":"run-images","attributes":{
"name":"ansible","kind":"ansible","image":"ghcr.io/example/ansible:1","digest":"","registry-credential-id":null,"description":""},
"relationships":{"organization":{"data":{"id":"5b0e7a3c-0000-4000-8000-000000000000","type":"organizations"}}}}}`

func runImageModel(digest string) modelStackweaverRunImage {
	m := modelStackweaverRunImage{
		ID:                   types.StringValue("ri-1"),
		Organization:         types.StringValue("acme"),
		Name:                 types.StringValue("ansible"),
		Kind:                 types.StringValue("ansible"),
		Image:                types.StringValue("ghcr.io/example/ansible:1"),
		Digest:               types.StringNull(),
		Description:          types.StringNull(),
		RegistryCredentialID: types.StringNull(),
	}
	if digest != "" {
		m.Digest = types.StringValue(digest)
	}
	return m
}

func TestRunImageDocuments(t *testing.T) {
	c, cs := newRunnerCaptureClient(t, runImageResponse)
	svc := stackweaver.NewRunImagesService(c)

	if _, err := svc.Create(context.Background(), "acme", runImageCreateOptions(runImageModel(testDigest))); err != nil {
		t.Fatal(err)
	}
	want := "map[digest:" + testDigest + " image:ghcr.io/example/ansible:1 kind:ansible name:ansible]"
	if got := fmt.Sprint(cs.lastAttrs(t)); got != want {
		t.Fatalf("create attributes = %s, want %s", got, want)
	}

	// Removing the digest sends "", and nothing else changed.
	if _, err := svc.Update(context.Background(), "ri-1", runImageUpdateOptions(runImageModel(""), runImageModel(testDigest))); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cs.lastAttrs(t)); got != "map[digest:]" {
		t.Fatalf("removal attributes = %s, want map[digest:]", got)
	}

	// An image change sends only the image.
	plan := runImageModel(testDigest)
	plan.Image = types.StringValue("ghcr.io/example/ansible:2")
	if _, err := svc.Update(context.Background(), "ri-1", runImageUpdateOptions(plan, runImageModel(testDigest))); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cs.lastAttrs(t)); got != "map[image:ghcr.io/example/ansible:2]" {
		t.Fatalf("image attributes = %s, want map[image:ghcr.io/example/ansible:2]", got)
	}
}

func TestRunImageReadKeepsOrganization(t *testing.T) {
	c, _ := newRunnerCaptureClient(t, runImageResponse)
	ri, err := stackweaver.NewRunImagesService(c).Read(context.Background(), "ri-1")
	if err != nil {
		t.Fatal(err)
	}
	m := runImageModel(testDigest)
	m.applyServer(ri)
	if m.Organization.ValueString() != "acme" {
		t.Fatalf("a read replaced organization with %q", m.Organization.ValueString())
	}
	if !m.Digest.IsNull() || !m.Description.IsNull() || !m.RegistryCredentialID.IsNull() {
		t.Fatalf("unset values must read as null: %+v", m)
	}
}

func TestRunImageImportID(t *testing.T) {
	org, id, err := parseRunImageImportID("acme/ri-1")
	if err != nil || org != "acme" || id != "ri-1" {
		t.Fatalf("parse = %q, %q, %v", org, id, err)
	}
	for _, bad := range []string{"ri-1", "/ri-1", "acme/", "a/b/c", ""} {
		if _, _, err := parseRunImageImportID(bad); err == nil {
			t.Errorf("import ID %q was accepted", bad)
		}
	}
}

func TestRunImageImportChecksOrganization(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.api+json")
		if !strings.HasPrefix(r.URL.Path, "/api/v2/organizations/acme/run-images") {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"data":[{"id":"ri-1","type":"run-images","attributes":{"name":"a","kind":"ansible","image":"x"}}],"meta":{"pagination":{"current-page":1,"total-pages":1}}}`)
	}))
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	svc := stackweaver.NewRunImagesService(c)
	if err := runImageInOrganization(context.Background(), svc, "acme", "ri-1"); err != nil {
		t.Fatalf("a run image of the organization was refused: %v", err)
	}
	err = runImageInOrganization(context.Background(), svc, "acme", "ri-2")
	if err == nil || !strings.Contains(err.Error(), "acme") || !strings.Contains(err.Error(), "ri-2") {
		t.Fatalf("a run image outside the organization: %v", err)
	}
}

func TestAccStackweaverRunImage_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	const name = "stackweaver_run_image.test"
	const digestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const digestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	runName := testAccName("image")
	config := func(kind, image, digest string) string {
		d := ""
		if digest != "" {
			d = fmt.Sprintf("digest = %q", digest)
		}
		return fmt.Sprintf(`
resource "stackweaver_run_image" "test" {
  organization = %q
  name         = %q
  kind         = %q
  image        = %q
  description  = "acceptance test image"
  %s
}
`, org, runName, kind, image, d)
	}

	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		CheckDestroy:             ids.gone("/run-images/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config("ansible", "ghcr.io/example/ansible-runner:1", digestA),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name),
					tfresource.TestCheckResourceAttr(name, "organization", org),
					tfresource.TestCheckResourceAttr(name, "kind", "ansible"),
					tfresource.TestCheckResourceAttr(name, "digest", digestA),
					tfresource.TestCheckNoResourceAttr(name, "registry_credential_id"),
				),
			},
			{
				Config: config("ansible", "ghcr.io/example/ansible-runner:2", digestB),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name),
					tfresource.TestCheckResourceAttr(name, "image", "ghcr.io/example/ansible-runner:2"),
					tfresource.TestCheckResourceAttr(name, "digest", digestB),
				),
			},
			{
				// A whitespace-only digest, Unicode whitespace included, fails at plan, before any
				// request, so the pin the API holds stays (R-8 F-01, R-9 F-01).
				Config:      config("ansible", "ghcr.io/example/ansible-runner:2", " \u00a0\u2003"),
				ExpectError: regexp.MustCompile(`must\s+not\s+be\s+empty\s+or\s+start\s+or\s+end\s+with\s+whitespace`),
			},
			{
				PreConfig: func() {
					id := ids.ids[len(ids.ids)-1]
					doc := testAccAPI(t, http.MethodGet, "/run-images/"+id, nil)
					if d, _ := testAccAttribute(doc, "digest").(string); d != digestB {
						t.Errorf("after the refused whitespace digest the API holds digest %q, want %q", d, digestB)
					}
				},
				Config: config("ansible", "ghcr.io/example/ansible-runner:2", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name),
					tfresource.TestCheckNoResourceAttr(name, "digest"),
					func(s *terraform.State) error {
						id, err := testAccStateID(s, name)
						if err != nil {
							return err
						}
						doc := testAccAPI(t, http.MethodGet, "/run-images/"+id, nil)
						if d, _ := testAccAttribute(doc, "digest").(string); d != "" {
							return fmt.Errorf("the API still holds digest %q", d)
						}
						return nil
					},
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					id, err := testAccStateID(s, name)
					return org + "/" + id, err
				},
			},
			{
				Config: config("tofu", "ghcr.io/example/tofu-runner:2", ""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionReplace)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name), tfresource.TestCheckResourceAttr(name, "kind", "tofu")),
			},
		},
	})
}
