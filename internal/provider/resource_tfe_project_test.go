// Copyright IBM Corp. 2018, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	tfe "github.com/hashicorp/go-tfe"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

type notFoundProjects struct{}

func (notFoundProjects) List(_ context.Context, _ string, _ *tfe.ProjectListOptions) (*tfe.ProjectList, error) {
	return nil, nil
}

func (notFoundProjects) Create(_ context.Context, _ string, _ tfe.ProjectCreateOptions) (*tfe.Project, error) {
	return nil, nil
}

func (notFoundProjects) Read(_ context.Context, _ string) (*tfe.Project, error) {
	return nil, tfe.ErrResourceNotFound
}

func (notFoundProjects) ReadWithOptions(_ context.Context, _ string, _ tfe.ProjectReadOptions) (*tfe.Project, error) {
	return nil, tfe.ErrResourceNotFound
}

func (notFoundProjects) Update(_ context.Context, _ string, _ tfe.ProjectUpdateOptions) (*tfe.Project, error) {
	return nil, nil
}

func (notFoundProjects) Delete(_ context.Context, _ string) error {
	return nil
}

func (notFoundProjects) ListTagBindings(_ context.Context, _ string) ([]*tfe.TagBinding, error) {
	return nil, nil
}

func (notFoundProjects) ListEffectiveTagBindings(_ context.Context, _ string) ([]*tfe.EffectiveTagBinding, error) {
	return nil, nil
}

func (notFoundProjects) AddTagBindings(_ context.Context, _ string, _ tfe.ProjectAddTagBindingsOptions) ([]*tfe.TagBinding, error) {
	return nil, nil
}

func (notFoundProjects) DeleteAllTagBindings(_ context.Context, _ string) error {
	return nil
}

func TestAccTFEProject_basic(t *testing.T) {
	project := &tfe.Project{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEProject_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "projecttest"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "organization", fmt.Sprintf("tst-terraform-%d", rInt)),
				),
			},
		},
	})
}

func TestAccTFEProject_invalidName(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config:      testAccTFEProject_invalidNameChar(rInt),
				ExpectError: regexp.MustCompile(`can only include letters, numbers, spaces, -, and _.`),
			},
			{
				Config:      testAccTFEProject_invalidNameLen(rInt),
				ExpectError: regexp.MustCompile(`string length must be between 3 and 40`),
			},
		},
	})
}

func TestAccTFEProject_update(t *testing.T) {
	project := &tfe.Project{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEProject_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "projecttest"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description"),
				),
			},
			{
				Config: testAccTFEProject_update(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributesUpdated(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "project updated"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description updated"),
				),
			},
			{
				Config: testAccTFEProject_updateRemoveBindings(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributesUpdated(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "project updated"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description updated"),
				),
			},
		},
	})
}

func TestAccTFEProject_ignoreAdditionalTags(t *testing.T) {
	project := &tfe.Project{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEProject_ignoreAdditionalTags(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "projecttest"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.%", "2"),
				),
			},
			{
				Config: testAccTFEProject_ignoreAdditionalTags(rInt),
				PreConfig: func() {
					organization := fmt.Sprintf("tst-terraform-%d", rInt)
					projects, err := testAccConfiguredClient.Client.Projects.List(ctx, organization, &tfe.ProjectListOptions{Name: "projecttest"})
					if err != nil {
						t.Fatalf("failed reading projecttest: %v", err)
					}
					if len(projects.Items) == 0 {
						t.Fatalf("expected to find projecttest, for %s", organization)
					}

					_, err = testAccConfiguredClient.Client.Projects.AddTagBindings(ctx, projects.Items[0].ID, tfe.ProjectAddTagBindingsOptions{
						TagBindings: []*tfe.TagBinding{{
							Key:   "additional",
							Value: "tag",
						}},
					})
					if err != nil {
						t.Fatalf("failed adding tag binding via API call: %v", err)
					}
				},
				PlanOnly: true,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "projecttest"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.%", "2"),
				),
			},
		},
	})
}

func TestAccTFEProject_tagBindings(t *testing.T) {
	project := &tfe.Project{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEProject_basicTagBindings(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "projecttest"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "organization", fmt.Sprintf("tst-terraform-%d", rInt)),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.%", "2"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.keyA", "valueA"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.keyB", "valueB"),
				),
			},
			{
				Config: testAccTFEProject_basicTagBindingsAddOne(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "projecttest"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "organization", fmt.Sprintf("tst-terraform-%d", rInt)),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.%", "3"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.keyA", "valueA"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.keyB", "valueB"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.keyC", "valueC"),
				),
			},
			{
				Config: testAccTFEProject_basicTagBindingsRemoveAll(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "name", "projecttest"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "description", "project description"),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "organization", fmt.Sprintf("tst-terraform-%d", rInt)),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "tags.%", "0"),
				),
			},
		},
	})
}

func TestAccTFEProject_import(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()
	project := &tfe.Project{}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEProject_basic(rInt),
				Check: testAccCheckTFEProjectExists(
					"tfe_project.foobar", project),
			},

			{
				ResourceName:      "tfe_project.foobar",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "tfe_project.foobar",
				ImportState:       true,
				ImportStateId:     project.ID,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccTFEProject_importByIdentity(t *testing.T) {
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEProject_basic(rInt),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity("tfe_project.foobar", map[string]knownvalue.Check{
						"id":       knownvalue.NotNull(),
						"hostname": knownvalue.StringExact(os.Getenv("TFE_HOSTNAME")),
					}),
				},
			},
			{
				ResourceName:    "tfe_project.foobar",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

func TestResourceTFEProjectRead_RemovedProjectBackfillsIdentity(t *testing.T) {
	ctx := context.Background()
	client := testTfeClient(t, testClientOptions{})
	client.Projects = notFoundProjects{}

	r := &resourceTFEProject{config: ConfiguredClient{Client: client}}

	readResp := runRemovedProjectRead(t, ctx, r, modelTFEProject{
		ID:                          types.StringValue("prj-123"),
		Name:                        types.StringValue("projecttest"),
		Description:                 types.StringValue("project description"),
		Organization:                types.StringValue("example-org"),
		AutoDestroyActivityDuration: types.StringNull(),
		Tags:                        types.MapNull(types.StringType),
		IgnoreAdditionalTags:        types.BoolValue(false),
		AnsibleImageCollections:     types.SetNull(types.StringType),
	})

	assertRemovedProjectRead(t, ctx, readResp, modelProjectIdentity{
		ID:       types.StringValue("prj-123"),
		Hostname: types.StringValue(client.BaseURL().Host),
	})
}

func TestResourceTFEProjectRead_RemovedProjectPreservesExistingIdentity(t *testing.T) {
	ctx := context.Background()
	client := testTfeClient(t, testClientOptions{})
	client.Projects = notFoundProjects{}

	r := &resourceTFEProject{config: ConfiguredClient{Client: client}}
	existingIdentity := &modelProjectIdentity{
		ID:       types.StringValue("prj-existing"),
		Hostname: types.StringValue("preserve.example.com"),
	}

	readResp := runRemovedProjectRead(t, ctx, r, modelTFEProject{
		ID:                          types.StringValue("prj-123"),
		Name:                        types.StringValue("projecttest"),
		Description:                 types.StringValue("project description"),
		Organization:                types.StringValue("example-org"),
		AutoDestroyActivityDuration: types.StringNull(),
		Tags:                        types.MapNull(types.StringType),
		IgnoreAdditionalTags:        types.BoolValue(false),
		AnsibleImageCollections:     types.SetNull(types.StringType),
	}, existingIdentity)

	assertRemovedProjectRead(t, ctx, readResp, *existingIdentity)
}

func runRemovedProjectRead(t *testing.T, ctx context.Context, r *resourceTFEProject, stateData modelTFEProject, existingIdentity ...*modelProjectIdentity) fwresource.ReadResponse {
	t.Helper()

	schemaResp := &fwresource.SchemaResponse{}
	r.Schema(ctx, fwresource.SchemaRequest{}, schemaResp)

	state := tfsdk.State{Schema: schemaResp.Schema}
	if diags := state.Set(ctx, &stateData); diags.HasError() {
		t.Fatalf("unexpected state set diagnostics: %v", diags)
	}

	identitySchemaResp := &fwresource.IdentitySchemaResponse{}
	r.IdentitySchema(ctx, fwresource.IdentitySchemaRequest{}, identitySchemaResp)
	nullIdentity := tftypes.NewValue(identitySchemaResp.IdentitySchema.Type().TerraformType(ctx), nil)

	requestIdentity := &tfsdk.ResourceIdentity{Schema: identitySchemaResp.IdentitySchema, Raw: nullIdentity.Copy()}
	responseIdentity := &tfsdk.ResourceIdentity{Schema: identitySchemaResp.IdentitySchema, Raw: nullIdentity.Copy()}

	if len(existingIdentity) > 0 && existingIdentity[0] != nil {
		if diags := requestIdentity.Set(ctx, existingIdentity[0]); diags.HasError() {
			t.Fatalf("unexpected request identity diagnostics: %v", diags)
		}
		if diags := responseIdentity.Set(ctx, existingIdentity[0]); diags.HasError() {
			t.Fatalf("unexpected response identity diagnostics: %v", diags)
		}
	}

	readResp := fwresource.ReadResponse{
		State:    tfsdk.State{Schema: schemaResp.Schema, Raw: state.Raw.Copy()},
		Identity: responseIdentity,
	}

	r.Read(ctx, fwresource.ReadRequest{
		State:    tfsdk.State{Schema: schemaResp.Schema, Raw: state.Raw.Copy()},
		Identity: requestIdentity,
	}, &readResp)

	return readResp
}

func assertRemovedProjectRead(t *testing.T, ctx context.Context, readResp fwresource.ReadResponse, expectedIdentity modelProjectIdentity) {
	t.Helper()

	if readResp.Diagnostics.HasError() {
		t.Fatalf("unexpected read diagnostics: %v", readResp.Diagnostics)
	}

	if !readResp.State.Raw.IsFullyNull() {
		t.Fatalf("expected resource to be removed from state, got %s", readResp.State.Raw.String())
	}

	if readResp.Identity == nil || readResp.Identity.Raw.IsFullyNull() {
		t.Fatal("expected project identity to be preserved for removed resource")
	}

	var gotIdentity modelProjectIdentity
	if diags := readResp.Identity.Get(ctx, &gotIdentity); diags.HasError() {
		t.Fatalf("unexpected identity diagnostics: %v", diags)
	}

	if gotIdentity.ID.ValueString() != expectedIdentity.ID.ValueString() {
		t.Fatalf("expected identity id %q, got %q", expectedIdentity.ID.ValueString(), gotIdentity.ID.ValueString())
	}

	if gotIdentity.Hostname.ValueString() != expectedIdentity.Hostname.ValueString() {
		t.Fatalf("expected hostname %q, got %q", expectedIdentity.Hostname.ValueString(), gotIdentity.Hostname.ValueString())
	}
}

func TestAccTFEProject_withAutoDestroy(t *testing.T) {
	project := &tfe.Project{}
	rInt := rand.New(rand.NewSource(time.Now().UnixNano())).Int()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccMuxedProviders,
		CheckDestroy:             testAccCheckTFEProjectDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccTFEProject_basicWithAutoDestroy(rInt, "3d"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckResourceAttr(
						"tfe_project.foobar", "auto_destroy_activity_duration", "3d"),
				),
			},
			{
				Config:      testAccTFEProject_basicWithAutoDestroy(rInt, "10m"),
				ExpectError: regexp.MustCompile("must be 1-4 digits followed by"),
			},
			{
				Config: testAccTFEProject_basic(rInt),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckTFEProjectExists(
						"tfe_project.foobar", project),
					testAccCheckTFEProjectAttributes(project),
					resource.TestCheckNoResourceAttr("tfe_project.foobar", "auto_destroy_activity_duration"),
				),
			},
		},
	})
}

func testAccTFEProject_update(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "project updated"
  description = "project description updated"
}`, rInt)
}

func testAccTFEProject_updateRemoveBindings(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "project updated"
  description = "project description updated"
}`, rInt)
}

func testAccTFEProject_basic(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "projecttest"
  description = "project description"
}`, rInt)
}

func testAccTFEProject_basicTagBindings(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "projecttest"
  description = "project description"
  tags = {
	  keyA = "valueA"
	  keyB = "valueB"
  }
}`, rInt)
}

func testAccTFEProject_basicTagBindingsAddOne(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "projecttest"
  description = "project description"
  tags = {
	  keyA = "valueA"
	  keyB = "valueB"
	  keyC = "valueC"
  }
}`, rInt)
}

func testAccTFEProject_basicTagBindingsRemoveAll(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "projecttest"
  description = "project description"
  tags = {}
}`, rInt)
}

func testAccTFEProject_ignoreAdditionalTags(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "projecttest"
  description = "project description"
  tags = {
	  keyA = "valueA"
	  keyB = "valueB"
  }
  ignore_additional_tags = true
}`, rInt)
}

func testAccTFEProject_invalidNameChar(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "invalidchar#"
}`, rInt)
}
func testAccTFEProject_invalidNameLen(rInt int) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "aa"
}`, rInt)
}

func testAccTFEProject_basicWithAutoDestroy(rInt int, duration string) string {
	return fmt.Sprintf(`
resource "tfe_organization" "foobar" {
  name  = "tst-terraform-%d"
  email = "admin@company.com"
}

resource "tfe_project" "foobar" {
  organization = tfe_organization.foobar.name
  name = "projecttest"
  auto_destroy_activity_duration = "%s"
}`, rInt, duration)
}

func testAccCheckTFEProjectDestroy(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "tfe_project" {
			continue
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No instance ID is set")
		}

		_, err := testAccConfiguredClient.Client.Projects.Read(ctx, rs.Primary.ID)
		if err == nil {
			return fmt.Errorf("Project %s still exists", rs.Primary.ID)
		}
	}

	return nil
}

func testAccCheckTFEProjectExists(n string, project *tfe.Project) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No instance ID is set")
		}

		p, err := testAccConfiguredClient.Client.Projects.Read(ctx, rs.Primary.ID)
		if err != nil {
			return fmt.Errorf("unable to read project with ID %s", project.ID)
		}

		*project = *p

		return nil
	}
}

func testAccCheckTFEProjectAttributes(
	project *tfe.Project) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if project.Name != "projecttest" {
			return fmt.Errorf("Bad name: %s", project.Name)
		}

		return nil
	}
}

func testAccCheckTFEProjectAttributesUpdated(
	project *tfe.Project) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if project.Name != "project updated" {
			return fmt.Errorf("Bad name: %s", project.Name)
		}

		return nil
	}
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native project settings
// ---------------------------------------------------------------------------

// projectNativeTestKeys are the native project settings.
var projectNativeTestKeys = []string{"tofu_version", "run_timeout", "tofu_run_image_id", "ansible_run_image_id", "identity_binding_id"}

// projectNativeTestConfig returns the configuration of project core in organization acme with
// settings.
func projectNativeTestConfig(settings map[string]any) map[string]any {
	return levelMerge(map[string]any{"name": "core", "organization": "acme", "description": "core project"}, settings)
}

// projectNativeTestAll sets every native setting.
func projectNativeTestAll() map[string]any {
	return map[string]any{
		"tofu_version": "1.9.0", "run_timeout": 3600, "tofu_run_image_id": "ri-tofu-1",
		"ansible_run_image_id": "ri-ansible-1", "identity_binding_id": "ib-1",
	}
}

// projectNativeTestCreate creates project core with every native setting and returns its state,
// forgetting the requests the create sent.
func projectNativeTestCreate(t *testing.T, api *levelAPI, meta ConfiguredClient) map[string]any {
	t.Helper()
	state, diags := levelProjectApply(t, meta, nil, projectNativeTestConfig(projectNativeTestAll()))
	if diags.HasError() {
		t.Fatal(diags)
	}
	api.take()
	return state
}

// projectNativeTestCheck compares the native settings in state with want.
func projectNativeTestCheck(t *testing.T, state, want map[string]any) {
	t.Helper()
	levelNoUnknowns(t, state)
	for k, v := range want {
		if fmt.Sprint(state[k]) != fmt.Sprint(v) {
			t.Errorf("state %s = %v, want %v", k, state[k], v)
		}
	}
}

func TestProjectNativeSchema(t *testing.T) {
	_, sch, _ := levelProjectResource(ConfiguredClient{})
	for _, k := range projectNativeTestKeys {
		a, ok := sch.Attributes[k]
		if !ok {
			t.Errorf("attribute %s is missing", k)
			continue
		}
		if !a.IsOptional() || !a.IsComputed() || a.IsRequired() {
			t.Errorf("attribute %s must be Optional and Computed", k)
		}
	}
	// No default, never a replacement, and a validator only on the run timeout's range.
	for _, k := range []string{"tofu_version", "tofu_run_image_id", "ansible_run_image_id", "identity_binding_id"} {
		a, ok := sch.Attributes[k].(fwschema.StringAttribute)
		if !ok {
			t.Errorf("attribute %s is not a string", k)
			continue
		}
		if a.Default != nil || len(a.Validators) != 0 {
			t.Errorf("attribute %s has a default or a validator", k)
		}
		for _, m := range a.PlanModifiers {
			if strings.Contains(m.Description(context.Background()), "replace") {
				t.Errorf("attribute %s requires replacement", k)
			}
		}
	}
	timeout, ok := sch.Attributes["run_timeout"].(fwschema.Int64Attribute)
	if !ok {
		t.Fatal("run_timeout is not an int64")
	}
	if timeout.Default != nil {
		t.Error("run_timeout has a default")
	}
	for v, valid := range map[int64]bool{-1: false, 0: true, 86400: true, 86401: false} {
		var diags diag.Diagnostics
		for _, vd := range timeout.Validators {
			resp := &validator.Int64Response{}
			vd.ValidateInt64(context.Background(), validator.Int64Request{ConfigValue: types.Int64Value(v)}, resp)
			diags.Append(resp.Diagnostics...)
		}
		if diags.HasError() == valid {
			t.Errorf("run_timeout = %d: valid %v, diagnostics %v", v, valid, diags)
		}
	}
}

func TestProjectNativeCreateSendsConfigured(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state, diags := levelProjectApply(t, meta, nil, projectNativeTestConfig(projectNativeTestAll()))
	if diags.HasError() {
		t.Fatal(diags)
	}
	native := levelWrites(api.take(), false)
	want := `{"data":{"attributes":{"ansible-run-image-id":"ri-ansible-1","identity-binding-id":"ib-1","run-timeout":3600,` +
		`"tofu-run-image-id":"ri-tofu-1","tofu-version":"1.9.0"},"type":"projects"}}`
	if len(native) != 1 || native[0].method != http.MethodPatch || native[0].path != "/api/v2/projects/prj-1" || native[0].body != want {
		t.Fatalf("native writes = %+v\nwant one PATCH /api/v2/projects/prj-1 %s", native, want)
	}
	projectNativeTestCheck(t, state, map[string]any{
		"tofu_version": "1.9.0", "run_timeout": 3600, "tofu_run_image_id": "ri-tofu-1",
		"ansible_run_image_id": "ri-ansible-1", "identity_binding_id": "ib-1",
	})

	// Only the configured settings are sent; the unconfigured ones, unknown in the plan, are saved
	// with the values read back.
	api2 := &levelAPI{}
	meta2 := startLevelAPI(t, api2)
	state, diags = levelProjectApply(t, meta2, nil, projectNativeTestConfig(map[string]any{"tofu_version": "1.9.0"}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api2.take(), false); len(native) != 1 || native[0].body != `{"data":{"attributes":{"tofu-version":"1.9.0"},"type":"projects"}}` {
		t.Fatalf("native writes = %+v, want one PATCH of tofu-version", native)
	}
	projectNativeTestCheck(t, state, map[string]any{
		"tofu_version": "1.9.0", "run_timeout": 0, "tofu_run_image_id": "", "ansible_run_image_id": "", "identity_binding_id": "",
	})

	// None configured: no native PATCH.
	api3 := &levelAPI{}
	meta3 := startLevelAPI(t, api3)
	state, diags = levelProjectApply(t, meta3, nil, projectNativeTestConfig(nil))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if native := levelWrites(api3.take(), false); len(native) != 0 {
		t.Fatalf("a create without native settings sent %+v", native)
	}
	projectNativeTestCheck(t, state, map[string]any{"tofu_version": "", "run_timeout": 0, "tofu_run_image_id": ""})
}

func TestProjectNativeUpdateCarriesOnlyConfiguredChanges(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := projectNativeTestCreate(t, api, meta)

	// run_timeout changes, tofu_run_image_id and tofu_version are reset, identity_binding_id
	// leaves the configuration, ansible_run_image_id stays.
	settings := projectNativeTestAll()
	settings["run_timeout"] = 7200
	settings["tofu_run_image_id"] = ""
	settings["tofu_version"] = ""
	delete(settings, "identity_binding_id")
	state, diags := levelProjectApply(t, meta, state, projectNativeTestConfig(settings))
	if diags.HasError() {
		t.Fatal(diags)
	}
	native := levelWrites(api.take(), false)
	want := `{"data":{"attributes":{"run-timeout":7200,"tofu-run-image-id":"","tofu-version":""},"type":"projects"}}`
	if len(native) != 1 || native[0].body != want {
		t.Fatalf("native writes = %+v\nwant one PATCH %s", native, want)
	}
	if api.projectNative["tofu-run-image-id"] != nil {
		t.Errorf("the API reads tofu-run-image-id %v, want null", api.projectNative["tofu-run-image-id"])
	}
	want2 := map[string]any{
		"tofu_version": "", "run_timeout": 7200, "tofu_run_image_id": "",
		"ansible_run_image_id": "ri-ansible-1", "identity_binding_id": "ib-1",
	}
	projectNativeTestCheck(t, state, want2)
	// A refresh reads the same values.
	projectNativeTestCheck(t, levelProjectRead(t, meta, state), want2)
}

func TestProjectNativeRemovalPlansNothing(t *testing.T) {
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	state := projectNativeTestCreate(t, api, meta)
	_, sch, _ := levelProjectResource(meta)
	plan := levelProjectPlan(t, sch, state, projectNativeTestConfig(nil))
	if fmt.Sprint(levelSorted(plan)) != fmt.Sprint(levelSorted(state)) {
		t.Fatalf("removing the native settings from the configuration planned\n%v\nover\n%v", levelSorted(plan), levelSorted(state))
	}
}

// TestProjectCreateNativeRefusedWarns: a refused native PATCH after create is a warning; the
// project saves the planned value of each configured setting and the value read back for each
// unconfigured one, so state holds no unknown (D-01).
func TestProjectCreateNativeRefusedWarns(t *testing.T) {
	const sentence = "invalid level reference: the run image is for ansible jobs, not tofu"
	api := &levelAPI{refuseStatus: http.StatusUnprocessableEntity, refuseDetail: sentence}
	meta := startLevelAPI(t, api)

	state, diags := levelProjectApply(t, meta, nil, projectNativeTestConfig(map[string]any{"tofu_run_image_id": "ri-ansible-1"}))
	if diags.HasError() {
		t.Fatalf("a refused native PATCH after create returned an error, which taints the project: %v", diags)
	}
	if diags.WarningsCount() != 1 {
		t.Fatalf("diagnostics = %v, want one warning", diags)
	}
	msg := diags[0].Summary() + " " + diags[0].Detail()
	for _, s := range []string{"tofu_run_image_id", sentence} {
		if !strings.Contains(msg, s) {
			t.Errorf("warning %q does not name %q", msg, s)
		}
	}
	projectNativeTestCheck(t, state, map[string]any{
		"id": "prj-1", "name": "core",
		// The configured setting keeps its planned value...
		"tofu_run_image_id": "ri-ansible-1",
		// ...and the unconfigured ones hold the values read back.
		"run_timeout": 0, "tofu_version": "", "ansible_run_image_id": "", "identity_binding_id": "",
	})
	// The next refresh reads the server's value, so the next plan shows the update.
	if got := levelProjectRead(t, meta, state)["tofu_run_image_id"]; got != "" {
		t.Errorf("refreshed tofu_run_image_id = %v, want the server's \"\"", got)
	}

	// On update a refused native PATCH is an error.
	refreshed := levelProjectRead(t, meta, state)
	_, diags = levelProjectApply(t, meta, refreshed, projectNativeTestConfig(map[string]any{"tofu_run_image_id": "ri-ansible-2"}))
	if !diags.HasError() || !strings.Contains(fmt.Sprint(diags), sentence) {
		t.Fatalf("a refused native PATCH on update gave %v, want an error with the API sentence", diags)
	}
}

// --- acceptance tests ---

func projectAccConfig(name, settings string) string {
	return fmt.Sprintf(`
resource "stackweaver_project" "test" {
  name         = %q
  organization = %q
  %s
}
`, name, testAccOrganization(), settings)
}

func projectAccPath(id string) string { return "/projects/" + id }

func TestAccStackweaverProject_nativeSettings(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_project.test"
	org := testAccOrganization()
	projectName := testAccName("lvl-prj")
	tofuA, tofuB := levelAccRunImage(t, org, "tofu"), levelAccRunImage(t, org, "tofu")
	ansibleA, ansibleB := levelAccRunImage(t, org, "ansible"), levelAccRunImage(t, org, "ansible")
	pool := levelAccAgentPool(t, org)
	bindingA, bindingB := levelAccBinding(t, pool), levelAccBinding(t, pool)

	settings := func(version string, timeout int, tofu, ansible, binding string) string {
		return fmt.Sprintf(`
  tofu_version         = %q
  run_timeout          = %d
  tofu_run_image_id    = %q
  ansible_run_image_id = %q
  identity_binding_id  = %q
`, version, timeout, tofu, ansible, binding)
	}
	apiB := map[string]any{
		"tofu-version": "1.10.0", "run-timeout": 7200, "tofu-run-image-id": tofuB,
		"ansible-run-image-id": ansibleB, "identity-binding-id": bindingB,
	}
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				Config: projectAccConfig(projectName, settings("1.9.0", 3600, tofuA, ansibleA, bindingA)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "tofu_version", "1.9.0"),
					resource.TestCheckResourceAttr(name, "run_timeout", "3600"),
					resource.TestCheckResourceAttr(name, "tofu_run_image_id", tofuA),
					resource.TestCheckResourceAttr(name, "ansible_run_image_id", ansibleA),
					resource.TestCheckResourceAttr(name, "identity_binding_id", bindingA),
					levelAccCheckAPI(t, name, projectAccPath, map[string]any{
						"tofu-version": "1.9.0", "run-timeout": 3600, "tofu-run-image-id": tofuA,
						"ansible-run-image-id": ansibleA, "identity-binding-id": bindingA,
					}),
				),
			},
			{
				Config:           projectAccConfig(projectName, settings("1.10.0", 7200, tofuB, ansibleB, bindingB)),
				ConfigPlanChecks: update,
				Check:            levelAccCheckAPI(t, name, projectAccPath, apiB),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// Removing them from the configuration plans no change and leaves the API values.
				Config: projectAccConfig(projectName, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: levelAccCheckAPI(t, name, projectAccPath, apiB),
			},
			{
				Config:           projectAccConfig(projectName, settings("", 0, "", "", "")),
				ConfigPlanChecks: update,
				Check: levelAccCheckAPI(t, name, projectAccPath, map[string]any{
					"tofu-version": "", "run-timeout": 0, "tofu-run-image-id": nil,
					"ansible-run-image-id": nil, "identity-binding-id": nil,
				}),
			},
		},
	})
}

func TestAccStackweaverProject_createNativeRefused(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_project.test"
	org := testAccOrganization()
	projectName := testAccName("lvl-prj")
	tofu, ansible := levelAccRunImage(t, org, "tofu"), levelAccRunImage(t, org, "ansible")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{
				// The API refuses an Ansible image as the OpenTofu run image (422); the create warns
				// and keeps the project untainted, so the post-apply plan shows the update.
				Config:             projectAccConfig(projectName, fmt.Sprintf("tofu_run_image_id = %q", ansible)),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					levelAccNotTainted(name),
					levelAccCheckAPI(t, name, projectAccPath, map[string]any{"tofu-run-image-id": nil}),
				),
			},
			{
				Config: projectAccConfig(projectName, fmt.Sprintf("tofu_run_image_id = %q", tofu)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: levelAccCheckAPI(t, name, projectAccPath, map[string]any{"tofu-run-image-id": tofu}),
			},
		},
	})
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
