// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// --- shared helpers for the runner resource tests ---

// runnerCaptureServer records the attributes object of each request body and answers every
// request with response.
type runnerCaptureServer struct {
	mu       sync.Mutex
	requests []string
	attrs    []map[string]any
	response string
}

func (s *runnerCaptureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var doc struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &doc)
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
	s.attrs = append(s.attrs, doc.Data.Attributes)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/vnd.api+json")
	_, _ = io.WriteString(w, s.response)
}

func (s *runnerCaptureServer) lastAttrs(t *testing.T) map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.attrs) == 0 {
		t.Fatal("no request was sent")
	}
	return s.attrs[len(s.attrs)-1]
}

// newRunnerCaptureClient returns a native client whose requests reach a capture server.
func newRunnerCaptureClient(t *testing.T, response string) (*stackweaver.Client, *runnerCaptureServer) {
	t.Helper()
	cs := &runnerCaptureServer{response: response}
	srv := httptest.NewServer(cs)
	t.Cleanup(srv.Close)
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "sw-test-bearer", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return c, cs
}

// resourceSchema returns the schema of r.
func resourceSchema(t *testing.T, r resource.Resource) schema.Schema {
	t.Helper()
	var resp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp.Schema
}

// marker is an attribute's Required, Optional and Computed flags.
type marker struct{ required, optional, computed bool }

var (
	markRequired         = marker{required: true}
	markOptional         = marker{optional: true}
	markOptionalComputed = marker{optional: true, computed: true}
	markComputed         = marker{computed: true}
)

// checkMarkers fails the test when an attribute of s is missing or carries other markers.
func checkMarkers(t *testing.T, s schema.Schema, want map[string]marker) {
	t.Helper()
	for name, w := range want {
		a, ok := s.Attributes[name]
		if !ok {
			t.Errorf("attribute %q is missing", name)
			continue
		}
		got := marker{a.IsRequired(), a.IsOptional(), a.IsComputed()}
		if got != w {
			t.Errorf("attribute %q markers = %+v, want %+v", name, got, w)
		}
	}
}

// nonNullRaw is a state or plan raw value with a non-null raw value, so a plan modifier sees an update.
func nonNullRaw() tftypes.Value {
	return tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, map[string]tftypes.Value{})
}

// stringRequiresReplace reports whether changing the string attribute name of s plans a
// replacement.
func stringRequiresReplace(t *testing.T, s schema.Schema, name string) bool {
	t.Helper()
	a, ok := s.Attributes[name].(schema.StringAttribute)
	if !ok {
		t.Fatalf("attribute %q is not a string attribute", name)
	}
	req := planmodifier.StringRequest{
		Path:        path.Root(name),
		StateValue:  types.StringValue("old"),
		PlanValue:   types.StringValue("new"),
		ConfigValue: types.StringValue("new"),
		State:       tfsdk.State{Raw: nonNullRaw()},
		Plan:        tfsdk.Plan{Raw: nonNullRaw()},
	}
	for _, m := range a.PlanModifiers {
		resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
		m.PlanModifyString(context.Background(), req, resp)
		if resp.RequiresReplace {
			return true
		}
	}
	return false
}

// validateString runs the validators of the string attribute name of s on v.
func validateString(t *testing.T, s schema.Schema, name string, v types.String) diag.Diagnostics {
	t.Helper()
	a, ok := s.Attributes[name].(schema.StringAttribute)
	if !ok {
		t.Fatalf("attribute %q is not a string attribute", name)
	}
	var diags diag.Diagnostics
	for _, val := range a.Validators {
		resp := &validator.StringResponse{}
		val.ValidateString(context.Background(), validator.StringRequest{Path: path.Root(name), ConfigValue: v}, resp)
		diags.Append(resp.Diagnostics...)
	}
	return diags
}

// validateMap runs the validators of the map attribute name of s on v.
func validateMap(t *testing.T, s schema.Schema, name string, v types.Map) diag.Diagnostics {
	t.Helper()
	a, ok := s.Attributes[name].(schema.MapAttribute)
	if !ok {
		t.Fatalf("attribute %q is not a map attribute", name)
	}
	var diags diag.Diagnostics
	for _, val := range a.Validators {
		resp := &validator.MapResponse{}
		val.ValidateMap(context.Background(), validator.MapRequest{Path: path.Root(name), ConfigValue: v}, resp)
		diags.Append(resp.Diagnostics...)
	}
	return diags
}

// testAccRunnerPreCheck skips an acceptance test that creates fixtures in its body unless TF_ACC
// and the connection variables are set.
func testAccRunnerPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("skipping: set TF_ACC to run this acceptance test")
	}
	testAccRunnerTests.Store(t.Name(), true)
	testAccStackweaverPreCheck(t)
}

// testAccAgentPoolFixture creates an agent pool through the API and returns its id.
func testAccAgentPoolFixture(t *testing.T) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+testAccOrganization()+"/agent-pools", "agent-pools",
		map[string]any{"name": testAccName("pool")}, nil, "/agent-pools/%s")
}

// testAccRegistryCredentialFixture creates a registry credential through the API and returns its
// id. The registry credential type on stackweaver_ansible_credential belongs to another feature.
func testAccRegistryCredentialFixture(t *testing.T) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+testAccOrganization()+"/ansible/credentials", "ansible-credentials",
		map[string]any{
			"name":            testAccName("registry"),
			"credential-type": "registry",
			"username":        "tf-acc",
			"password":        "tf-acc-password",
		}, nil, "/ansible/credentials/%s")
}

// testAccStateID reads the id of resource name from the state.
func testAccStateID(s *terraform.State, name string) (string, error) {
	rs, ok := s.RootModule().Resources[name]
	if !ok {
		return "", fmt.Errorf("resource %s not found in state", name)
	}
	return rs.Primary.ID, nil
}

// --- unit tests ---

func TestIdentityBindingResourceSchema(t *testing.T) {
	s := resourceSchema(t, NewIdentityBindingResource())
	checkMarkers(t, s, map[string]marker{
		"id":                  markComputed,
		"agent_pool_id":       markRequired,
		"name":                markRequired,
		"mechanism":           markRequired,
		"service_account":     markRequired,
		"annotations":         markOptional,
		"per_job_sa":          markOptionalComputed,
		"reference":           markOptionalComputed,
		"declared_externally": markComputed,
		"external_manager":    markComputed,
		"object_present":      markComputed,
	})
	if !stringRequiresReplace(t, s, "agent_pool_id") {
		t.Error("changing agent_pool_id must plan a replacement")
	}
	for _, name := range []string{"name", "mechanism", "service_account"} {
		if stringRequiresReplace(t, s, name) {
			t.Errorf("changing %s must not plan a replacement", name)
		}
	}
	for _, name := range []string{"per_job_sa", "reference"} {
		a := s.Attributes[name].(schema.BoolAttribute)
		if a.Default == nil {
			t.Errorf("%s needs a default", name)
			continue
		}
		resp := &defaults.BoolResponse{}
		a.Default.DefaultBool(context.Background(), defaults.BoolRequest{Path: path.Root(name)}, resp)
		if resp.PlanValue.IsNull() || resp.PlanValue.ValueBool() {
			t.Errorf("%s default = %v, want false", name, resp.PlanValue)
		}
	}
}

func TestIdentityBindingResourceValidators(t *testing.T) {
	s := resourceSchema(t, NewIdentityBindingResource())
	for _, m := range []string{"aws-irsa", "aws-pod-identity", "azure-workload-identity", "gcp-workload-identity"} {
		if d := validateString(t, s, "mechanism", types.StringValue(m)); d.HasError() {
			t.Errorf("mechanism %q refused: %v", m, d)
		}
	}
	if d := validateString(t, s, "mechanism", types.StringValue("bogus")); !d.HasError() {
		t.Error("mechanism bogus was accepted")
	}
	empty := types.MapValueMust(types.StringType, nil)
	if d := validateMap(t, s, "annotations", empty); !d.HasError() {
		t.Error("an empty annotations map was accepted")
	}
	one := types.MapValueMust(types.StringType, map[string]attr.Value{"k": types.StringValue("v")})
	if d := validateMap(t, s, "annotations", one); d.HasError() {
		t.Errorf("one annotation refused: %v", d)
	}
}

const identityBindingResponse = `{"data":{"id":"ib-1","type":"identity-bindings","attributes":{
"name":"deploy","mechanism":"gcp-workload-identity","service-account":"sw-deploy","annotations":{},
"per-job-sa":false,"reference":true,"declared-externally":false,"external-manager":"","object-present":null},
"relationships":{"agent-pool":{"data":{"id":"apool-1","type":"agent-pools"}}}}}`

func identityBindingModel(annotations map[string]string) modelStackweaverIdentityBinding {
	m := modelStackweaverIdentityBinding{
		ID:             types.StringValue("ib-1"),
		AgentPoolID:    types.StringValue("apool-1"),
		Name:           types.StringValue("deploy"),
		Mechanism:      types.StringValue("gcp-workload-identity"),
		ServiceAccount: types.StringValue("sw-deploy"),
		Annotations:    types.MapNull(types.StringType),
		PerJobSA:       types.BoolValue(false),
		Reference:      types.BoolValue(true),
	}
	if annotations != nil {
		elems := map[string]attr.Value{}
		for k, v := range annotations {
			elems[k] = types.StringValue(v)
		}
		m.Annotations = types.MapValueMust(types.StringType, elems)
	}
	return m
}

func TestIdentityBindingCreateDocument(t *testing.T) {
	c, cs := newRunnerCaptureClient(t, identityBindingResponse)
	plan := identityBindingModel(map[string]string{"iam.gke.io/gcp-service-account": "sa@p.iam.gserviceaccount.com"})
	o, diags := identityBindingCreateOptions(context.Background(), plan)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if _, err := stackweaver.NewIdentityBindingsService(c).Create(context.Background(), "apool-1", o); err != nil {
		t.Fatal(err)
	}
	got := cs.lastAttrs(t)
	want := map[string]any{
		"name": "deploy", "mechanism": "gcp-workload-identity", "service-account": "sw-deploy",
		"annotations": map[string]any{"iam.gke.io/gcp-service-account": "sa@p.iam.gserviceaccount.com"},
		"per-job-sa":  false, "reference": true,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("create attributes = %v, want %v", got, want)
	}

	// No annotations configured: the create omits them.
	o, _ = identityBindingCreateOptions(context.Background(), identityBindingModel(nil))
	if _, err := stackweaver.NewIdentityBindingsService(c).Create(context.Background(), "apool-1", o); err != nil {
		t.Fatal(err)
	}
	if _, ok := cs.lastAttrs(t)["annotations"]; ok {
		t.Fatal("a create without annotations sent them")
	}
}

func TestIdentityBindingUpdateDocument(t *testing.T) {
	c, cs := newRunnerCaptureClient(t, identityBindingResponse)
	svc := stackweaver.NewIdentityBindingsService(c)
	state := identityBindingModel(map[string]string{"iam.gke.io/gcp-service-account": "sa@p.iam.gserviceaccount.com"})

	// Removing the annotations sends an empty map, and nothing else changed.
	o, diags := identityBindingUpdateOptions(context.Background(), identityBindingModel(nil), state)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if _, err := svc.Update(context.Background(), "ib-1", o); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cs.lastAttrs(t)); got != "map[annotations:map[]]" {
		t.Fatalf("removal attributes = %s, want map[annotations:map[]]", got)
	}

	// A rename sends only the name.
	plan := state
	plan.Name = types.StringValue("deploy-2")
	o, _ = identityBindingUpdateOptions(context.Background(), plan, state)
	if _, err := svc.Update(context.Background(), "ib-1", o); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cs.lastAttrs(t)); got != "map[name:deploy-2]" {
		t.Fatalf("rename attributes = %s, want map[name:deploy-2]", got)
	}

	// Turning reference off sends false.
	plan = state
	plan.Reference = types.BoolValue(false)
	o, _ = identityBindingUpdateOptions(context.Background(), plan, state)
	if _, err := svc.Update(context.Background(), "ib-1", o); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(cs.lastAttrs(t)); got != "map[reference:false]" {
		t.Fatalf("reference attributes = %s, want map[reference:false]", got)
	}
}

func TestIdentityBindingReadMapping(t *testing.T) {
	var m modelStackweaverIdentityBinding
	diags := m.applyServer(&stackweaver.IdentityBinding{
		ID: "ib-1", AgentPoolID: "apool-1", Name: "deploy", Mechanism: "gcp-workload-identity",
		ServiceAccount: "sw-deploy", Annotations: map[string]string{}, Reference: true,
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !m.Annotations.IsNull() {
		t.Errorf("empty annotations read as %v, want null", m.Annotations)
	}
	if !m.ExternalManager.IsNull() {
		t.Errorf("empty external manager read as %v, want null", m.ExternalManager)
	}
	if !m.ObjectPresent.IsNull() {
		t.Errorf("unreported object read as %v, want null", m.ObjectPresent)
	}
	if m.AgentPoolID.ValueString() != "apool-1" || !m.Reference.ValueBool() || m.PerJobSA.ValueBool() {
		t.Errorf("read mapping lost fields: %+v", m)
	}

	present := true
	diags = m.applyServer(&stackweaver.IdentityBinding{
		ID: "ib-1", AgentPoolID: "apool-1", Annotations: map[string]string{"k": "v"},
		DeclaredExternally: true, ExternalManager: "argocd", ObjectPresent: &present,
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	if m.Annotations.IsNull() || len(m.Annotations.Elements()) != 1 {
		t.Errorf("annotations read as %v", m.Annotations)
	}
	if m.ExternalManager.ValueString() != "argocd" || !m.ObjectPresent.ValueBool() || !m.DeclaredExternally.ValueBool() {
		t.Errorf("read mapping lost fields: %+v", m)
	}
}

// --- acceptance tests ---

func testAccIdentityBindingConfig(poolID, mechanism, annotations string) string {
	return fmt.Sprintf(`
resource "stackweaver_identity_binding" "test" {
  agent_pool_id   = %q
  name            = "tf-acc-binding"
  mechanism       = %q
  service_account = "sw-acc-binding"
  %s
}
`, poolID, mechanism, annotations)
}

func TestAccStackweaverIdentityBinding_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	poolA := testAccAgentPoolFixture(t)
	poolB := testAccAgentPoolFixture(t)
	const name = "stackweaver_identity_binding.test"
	const clientA = "11111111-1111-1111-1111-111111111111"
	const clientB = "22222222-2222-2222-2222-222222222222"

	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		CheckDestroy:             ids.gone("/identity-bindings/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				// The invalid mechanism comes first: the destroy after the last step plans from
				// that step's configuration.
				Config:      testAccIdentityBindingConfig(poolB, "bogus", ""),
				ExpectError: regexp.MustCompile(`(?s)mechanism.*aws-irsa`),
			},
			{
				Config: testAccIdentityBindingConfig(poolA, "azure-workload-identity",
					fmt.Sprintf(`annotations = { "azure.workload.identity/client-id" = %q }`, clientA)),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name),
					tfresource.TestCheckResourceAttr(name, "agent_pool_id", poolA),
					tfresource.TestCheckResourceAttr(name, "mechanism", "azure-workload-identity"),
					tfresource.TestCheckResourceAttr(name, "annotations.azure.workload.identity/client-id", clientA),
					tfresource.TestCheckResourceAttr(name, "per_job_sa", "false"),
					tfresource.TestCheckResourceAttr(name, "reference", "false"),
					tfresource.TestCheckResourceAttrSet(name, "id"),
				),
			},
			{
				Config: testAccIdentityBindingConfig(poolA, "azure-workload-identity",
					fmt.Sprintf(`annotations = { "azure.workload.identity/client-id" = %q, "example.com/team" = "platform" }`, clientB)),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name),
					tfresource.TestCheckResourceAttr(name, "annotations.%", "2"),
					tfresource.TestCheckResourceAttr(name, "annotations.azure.workload.identity/client-id", clientB),
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccIdentityBindingConfig(poolB, "azure-workload-identity",
					fmt.Sprintf(`annotations = { "azure.workload.identity/client-id" = %q }`, clientB)),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionReplace)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name), tfresource.TestCheckResourceAttr(name, "agent_pool_id", poolB)),
			},
		},
	})
}

func TestAccStackweaverIdentityBinding_clearAnnotations(t *testing.T) {
	testAccRunnerPreCheck(t)
	pool := testAccAgentPoolFixture(t)
	const name = "stackweaver_identity_binding.test"
	config := func(annotations string) string {
		return fmt.Sprintf(`
resource "stackweaver_identity_binding" "test" {
  agent_pool_id   = %q
  name            = "tf-acc-gcp"
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-gcp"
  reference       = true
  %s
}
`, pool, annotations)
	}

	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		CheckDestroy:             ids.gone("/identity-bindings/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(`annotations = { "iam.gke.io/gcp-service-account" = "acc@example.iam.gserviceaccount.com" }`),
				Check:  tfresource.ComposeAggregateTestCheckFunc(ids.record(name), tfresource.TestCheckResourceAttr(name, "annotations.%", "1")),
			},
			{
				Config: config(""),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record(name),
					tfresource.TestCheckNoResourceAttr(name, "annotations.%"),
					func(s *terraform.State) error {
						id, err := testAccStateID(s, name)
						if err != nil {
							return err
						}
						doc := testAccAPI(t, http.MethodGet, "/identity-bindings/"+id, nil)
						if a, _ := testAccAttribute(doc, "annotations").(map[string]any); len(a) != 0 {
							return fmt.Errorf("the API still holds annotations %v", a)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAccStackweaverIdentityBinding_moveConsumer proves the procedure the docs give for replacing a
// binding that something selects (R-8 F-02): deleting a binding clears it from every workspace,
// project, organization, job template, inventory source and inventory that selected it, so a new
// binding is created first, the consumer moves to it, and only then is the old one removed. The
// workspace's effective identity is the new binding throughout, never a fallback.
func TestAccStackweaverIdentityBinding_moveConsumer(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	pool := testAccAgentPoolFixture(t)
	oldName, newName, wsName := testAccName("bind-old"), testAccName("bind-new"), testAccName("bind-ws")
	binding := func(label, name string) string {
		return fmt.Sprintf(`
resource "stackweaver_identity_binding" %q {
  agent_pool_id   = %q
  name            = %q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-move"
  reference       = true
}
`, label, pool, name)
	}
	config := func(bindings, selected string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}
%[2]s
resource "stackweaver_workspace" "w" {
  organization        = %[1]q
  name                = %[3]q
  execution_mode      = "agent"
  agent_pool_id       = %[4]q
  identity_binding_id = stackweaver_identity_binding.%[5]s.id
}

data "stackweaver_effective_settings" "w" {
  object = "workspace"
  id     = stackweaver_workspace.w.id
}
`, org, bindings, wsName, pool, selected)
	}
	effective := func(label string) tfresource.TestCheckFunc {
		return tfresource.TestCheckResourceAttrPair("data.stackweaver_effective_settings.w", "settings.identity_binding_id.value",
			"stackweaver_identity_binding."+label, "id")
	}
	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		CheckDestroy:             ids.gone("/identity-bindings/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(binding("old", oldName), "old"),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record("stackweaver_identity_binding.old"), effective("old"),
					tfresource.TestCheckResourceAttr("data.stackweaver_effective_settings.w", "settings.identity_binding_id.level", "workspace")),
			},
			{
				// The new binding first, and the workspace moves to it; the old one stays.
				Config: config(binding("old", oldName)+binding("new", newName), "new"),
				Check:  tfresource.ComposeAggregateTestCheckFunc(ids.record("stackweaver_identity_binding.new"), effective("new")),
			},
			{
				// Only now is the old binding removed; the workspace keeps the new one.
				Config: config(binding("new", newName), "new"),
				Check: tfresource.ComposeAggregateTestCheckFunc(effective("new"),
					tfresource.TestCheckResourceAttrPair("stackweaver_workspace.w", "identity_binding_id", "stackweaver_identity_binding.new", "id")),
			},
		},
	})
}

// testAccCrossPoolConfig is a workspace in its own project with a binding on each of two pools. The
// workspace runs on pool and selects selected ("" to inherit, or a binding label); the project
// selects projectBinding: a binding label, "" to clear the project's selection, or "-" to leave the
// argument out.
func testAccCrossPoolConfig(org, poolA, poolB, oldName, newName, projName, wsName, pool, selected, projectBinding string) string {
	ref := func(label string) string {
		if label == "" {
			return `""`
		}
		return "stackweaver_identity_binding." + label + ".id"
	}
	project := ""
	if projectBinding != "-" {
		project = "  identity_binding_id = " + ref(projectBinding)
	}
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_identity_binding" "old" {
  agent_pool_id   = %[2]q
  name            = %[4]q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-cross"
  reference       = true
}

resource "stackweaver_identity_binding" "new" {
  agent_pool_id   = %[3]q
  name            = %[5]q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-cross"
  reference       = true
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[6]q
%[10]s
}

resource "stackweaver_workspace" "w" {
  organization        = %[1]q
  project_id          = stackweaver_project.p.id
  name                = %[7]q
  execution_mode      = "agent"
  agent_pool_id       = %[8]q
  identity_binding_id = %[9]s
}

data "stackweaver_effective_settings" "w" {
  object     = "workspace"
  id         = stackweaver_workspace.w.id
  depends_on = [stackweaver_project.p]
}
`, org, poolA, poolB, oldName, newName, projName, wsName, pool, ref(selected), project)
}

// TestAccStackweaverIdentityBinding_crossPoolMove proves the one-apply move of a workspace to a
// binding on another pool: changing agent_pool_id and identity_binding_id together applies in one
// step, with no fallback in between, and the workspace resolves the new binding at its own level.
func TestAccStackweaverIdentityBinding_crossPoolMove(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	poolA, poolB := testAccAgentPoolFixture(t), testAccAgentPoolFixture(t)
	oldName, newName := testAccName("xpool-old"), testAccName("xpool-new")
	projName, wsName := testAccName("xpool"), testAccName("xpool-ws")
	config := func(pool, selected string) string {
		return testAccCrossPoolConfig(org, poolA, poolB, oldName, newName, projName, wsName, pool, selected, "-")
	}
	const eff = "data.stackweaver_effective_settings.w"
	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		CheckDestroy:             ids.gone("/identity-bindings/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(poolA, "old"),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record("stackweaver_identity_binding.old"), ids.record("stackweaver_identity_binding.new"),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.old", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "workspace")),
			},
			{
				// Pool and binding in one apply.
				Config: config(poolB, "new"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("stackweaver_workspace.w", plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "agent_pool_id", poolB),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.new", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "workspace")),
			},
		},
	})
}

// TestAccStackweaverIdentityBinding_crossPoolInheritedBlocks proves the caveat the docs state: a
// workspace that selects no binding of its own resolves its project's, and while that one is on the
// old pool the API refuses a pool change alone. Selecting a binding of the new pool in the same
// apply moves it, without touching the project.
func TestAccStackweaverIdentityBinding_crossPoolInheritedBlocks(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	poolA, poolB := testAccAgentPoolFixture(t), testAccAgentPoolFixture(t)
	oldName, newName := testAccName("xinh-old"), testAccName("xinh-new")
	projName, wsName := testAccName("xinh"), testAccName("xinh-ws")
	const eff = "data.stackweaver_effective_settings.w"
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: testAccCrossPoolConfig(org, poolA, poolB, oldName, newName, projName, wsName, poolA, "", "old"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.old", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "project")),
			},
			{
				Config:      testAccCrossPoolConfig(org, poolA, poolB, oldName, newName, projName, wsName, poolB, "", "old"),
				ExpectError: regexp.MustCompile(`belongs\s+to\s+another\s+pool\s+than\s+the\s+one\s+the\s+job\s+runs\s+on`),
			},
			{
				Config: testAccCrossPoolConfig(org, poolA, poolB, oldName, newName, projName, wsName, poolB, "new", "old"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "agent_pool_id", poolB),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.new", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "workspace")),
			},
		},
	})
}

// TestAccStackweaverIdentityBinding_inheritedAgentMove proves R-15 F-01 on two pools: a workspace
// that runs on pool A through its project's default execution settings has a stored execution mode
// of remote, so a pool and binding change alone is refused; the documented move sets
// execution_mode = "agent" in the same apply and moves the workspace to pool B and its binding.
func TestAccStackweaverIdentityBinding_inheritedAgentMove(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	poolA, poolB := testAccAgentPoolFixture(t), testAccAgentPoolFixture(t)
	oldName, newName := testAccName("inh-old"), testAccName("inh-new")
	projName, wsName := testAccName("inh"), testAccName("inh-ws")
	config := func(workspace string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_identity_binding" "old" {
  agent_pool_id   = %[2]q
  name            = %[4]q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-inh"
  reference       = true
}

resource "stackweaver_identity_binding" "new" {
  agent_pool_id   = %[3]q
  name            = %[5]q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-inh"
  reference       = true
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[6]q
}

resource "stackweaver_project_settings" "p" {
  project_id             = stackweaver_project.p.id
  default_execution_mode = "agent"
  default_agent_pool_id  = %[2]q
}

resource "stackweaver_workspace" "w" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[7]q
%[8]s
  depends_on   = [stackweaver_project_settings.p]
}

data "stackweaver_effective_settings" "w" {
  object = "workspace"
  id     = stackweaver_workspace.w.id
}
`, org, poolA, poolB, oldName, newName, projName, wsName, workspace)
	}
	const eff = "data.stackweaver_effective_settings.w"
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				// Agent execution on pool A comes from the project; the workspace's own mode is remote.
				Config: config(`  identity_binding_id = stackweaver_identity_binding.old.id`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "execution_mode", "remote"),
					tfresource.TestCheckResourceAttr(eff, "settings.agent_pool_id.value", poolA),
					tfresource.TestCheckResourceAttr(eff, "settings.agent_pool_id.level", "project"),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.old", "id"),
				),
			},
			{
				// Without the mode the pool write is refused for the stored remote mode.
				Config:      config(fmt.Sprintf("  agent_pool_id       = %q\n  identity_binding_id = stackweaver_identity_binding.new.id", poolB)),
				ExpectError: regexp.MustCompile(`agent-pool-id\s+needs\s+execution-mode\s+agent`),
			},
			{
				// The documented move: execution_mode, pool and binding in one apply.
				Config: config(fmt.Sprintf("  execution_mode      = \"agent\"\n  agent_pool_id       = %q\n  identity_binding_id = stackweaver_identity_binding.new.id", poolB)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "execution_mode", "agent"),
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "agent_pool_id", poolB),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.new", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "workspace"),
				),
			},
		},
	})
}

// TestAccStackweaverIdentityBinding_replaceInheritedOnInventory proves the replacement procedure for
// an object that only inherits (R-16 F-01): a non-VCS inventory resolves its project's binding at
// level project, Stackweaver refuses a direct identity-binding-id on it, and replacing the binding
// at the project moves the inventory, which then resolves the replacement's id, still at level
// project, before the old binding is removed.
func TestAccStackweaverIdentityBinding_replaceInheritedOnInventory(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	pool := testAccAgentPoolFixture(t)
	oldName, newName, projName, invName := testAccName("rinv-old"), testAccName("rinv-new"), testAccName("rinv"), testAccName("rinv-inv")
	binding := func(label, name string) string {
		return fmt.Sprintf(`
resource "stackweaver_identity_binding" %q {
  agent_pool_id   = %q
  name            = %q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-rinv"
  reference       = true
}
`, label, pool, name)
	}
	config := func(bindings, selected string) string {
		return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}
%[2]s
resource "stackweaver_project" "p" {
  organization        = %[1]q
  name                = %[3]q
  identity_binding_id = stackweaver_identity_binding.%[5]s.id
}

resource "stackweaver_ansible_inventory" "inv" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[4]q
}

data "stackweaver_effective_settings" "inv" {
  object     = "inventory"
  id         = stackweaver_ansible_inventory.inv.id
  depends_on = [stackweaver_project.p]
}
`, org, bindings, projName, invName, selected)
	}
	const eff = "data.stackweaver_effective_settings.inv"
	var ids testAccIDs
	tfresource.Test(t, tfresource.TestCase{
		CheckDestroy:             ids.gone("/identity-bindings/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(binding("old", oldName), "old"),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record("stackweaver_identity_binding.old"),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.old", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "project"),
					func(s *terraform.State) error {
						// The inventory only inherits: a direct selection is refused.
						inv, err := testAccStateID(s, "stackweaver_ansible_inventory.inv")
						if err != nil {
							return err
						}
						out, status, err := testAccAPIRaw(http.MethodPatch, "/ansible/inventories/"+inv, map[string]any{"data": map[string]any{
							"type": "ansible-inventories", "attributes": map[string]any{"identity-binding-id": s.RootModule().Resources["stackweaver_identity_binding.old"].Primary.ID},
						}}, os.Getenv("TFE_TOKEN"))
						if err != nil {
							return err
						}
						if status != http.StatusUnprocessableEntity || !strings.Contains(fmt.Sprint(out), "identity-binding-id is set only on an inventory of type vcs") {
							return fmt.Errorf("a direct binding on a static inventory answered %d %v, want 422 with the VCS-only rule", status, out)
						}
						return nil
					},
				),
			},
			{
				// The replacement is added and the project, the level the inventory inherits from,
				// points at it.
				Config: config(binding("old", oldName)+binding("new", newName), "new"),
				Check: tfresource.ComposeAggregateTestCheckFunc(ids.record("stackweaver_identity_binding.new"),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.new", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "project"),
				),
			},
			{
				// Only now is the old binding removed.
				Config: config(binding("new", newName), "new"),
				Check:  tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.new", "id"),
			},
		},
	})
}

// testAccBindingOrderConfig is two bindings on pools A and B, a project that runs on pool A and
// selects binding old when projectBinding is set, and a workspace with the given lines.
func testAccBindingOrderConfig(org, poolA, poolB, oldName, newName, projName, wsName string, projectBinding bool, workspace string) string {
	project := ""
	if projectBinding {
		project = "  identity_binding_id = stackweaver_identity_binding.old.id"
	}
	return fmt.Sprintf(`
provider "stackweaver" {
  organization = %[1]q
}

resource "stackweaver_identity_binding" "old" {
  agent_pool_id   = %[2]q
  name            = %[4]q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-order"
  reference       = true
}

resource "stackweaver_identity_binding" "new" {
  agent_pool_id   = %[3]q
  name            = %[5]q
  mechanism       = "gcp-workload-identity"
  service_account = "sw-acc-order"
  reference       = true
}

resource "stackweaver_project" "p" {
  organization = %[1]q
  name         = %[6]q
%[8]s
}

resource "stackweaver_project_settings" "p" {
  project_id             = stackweaver_project.p.id
  default_execution_mode = "agent"
  default_agent_pool_id  = %[2]q
}

resource "stackweaver_workspace" "w" {
  organization = %[1]q
  project_id   = stackweaver_project.p.id
  name         = %[7]q
%[9]s
  depends_on   = [stackweaver_project_settings.p]
}

data "stackweaver_effective_settings" "w" {
  object = "workspace"
  id     = stackweaver_workspace.w.id
}
`, org, poolA, poolB, oldName, newName, projName, wsName, project, workspace)
}

// TestAccStackweaverWorkspace_remoteClearsCustomerBinding proves #58 against a live API: an agent
// workspace with a customer binding moves to remote and clears its binding in one apply.
func TestAccStackweaverWorkspace_remoteClearsCustomerBinding(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	poolA, poolB := testAccAgentPoolFixture(t), testAccAgentPoolFixture(t)
	oldName, newName := testAccName("rm-old"), testAccName("rm-new")
	projName, wsName := testAccName("rm"), testAccName("rm-ws")
	const eff = "data.stackweaver_effective_settings.w"
	config := func(workspace string) string {
		return testAccBindingOrderConfig(org, poolA, poolB, oldName, newName, projName, wsName, false, workspace)
	}
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config(fmt.Sprintf("  execution_mode      = \"agent\"\n  agent_pool_id       = %q\n  identity_binding_id = stackweaver_identity_binding.old.id", poolA)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.old", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "workspace")),
			},
			{
				Config: config("  execution_mode      = \"remote\"\n  identity_binding_id = \"\""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("stackweaver_workspace.w", plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "execution_mode", "remote"),
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "identity_binding_id", ""),
					tfresource.TestCheckResourceAttr(eff, "settings.execution_mode.value", "remote")),
			},
		},
	})
}

// TestAccStackweaverWorkspace_createOwnBindingUnderAnotherPoolsBinding proves #59 against a live API:
// under a project that runs on pool A and selects pool A's binding, a workspace is created on pool B
// with its own pool B binding in one apply, and resolves both at its own level.
func TestAccStackweaverWorkspace_createOwnBindingUnderAnotherPoolsBinding(t *testing.T) {
	testAccRunnerPreCheck(t)
	org := testAccOrganization()
	poolA, poolB := testAccAgentPoolFixture(t), testAccAgentPoolFixture(t)
	oldName, newName := testAccName("cr-old"), testAccName("cr-new")
	projName, wsName := testAccName("cr"), testAccName("cr-ws")
	const eff = "data.stackweaver_effective_settings.w"
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: testAccBindingOrderConfig(org, poolA, poolB, oldName, newName, projName, wsName, true,
					fmt.Sprintf("  execution_mode      = \"agent\"\n  agent_pool_id       = %q\n  identity_binding_id = stackweaver_identity_binding.new.id", poolB)),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "execution_mode", "agent"),
					tfresource.TestCheckResourceAttr("stackweaver_workspace.w", "agent_pool_id", poolB),
					tfresource.TestCheckResourceAttr(eff, "settings.agent_pool_id.value", poolB),
					tfresource.TestCheckResourceAttrPair(eff, "settings.identity_binding_id.value", "stackweaver_identity_binding.new", "id"),
					tfresource.TestCheckResourceAttr(eff, "settings.identity_binding_id.level", "workspace")),
			},
		},
	})
}
