// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

// Test harness for the native settings of the organization, project and workspace resources:
// a fake Stackweaver API that serves one organization, one project and one workspace to go-tfe
// and to the native client, an SDKv2 plan-and-apply driver, a framework driver for the project,
// and the go-tfe request goldens captured from the resources at 2238b26, before the native seam.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	fwdiag "github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	sdkdiag "github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// --- the fake API ---

// levelRequest is one request the fake API received; goTFE marks go-tfe's requests by their
// User-Agent.
type levelRequest struct {
	method, path, body string
	goTFE              bool
}

// levelAPI serves organization orgName, project prj-1 and workspace ws-1 to go-tfe and the native
// client. Each object keeps the attributes go-tfe wrote (echoed back on reads) apart from its
// native settings, which follow the API's PATCH rules. A native PATCH answers refuseStatus with
// refuseDetail when refuseStatus is set.
type levelAPI struct {
	mu       sync.Mutex
	requests []levelRequest

	orgName   string
	orgTFE    map[string]any
	orgNative map[string]any

	projectTFE    map[string]any
	projectNative map[string]any

	workspaceTFE    map[string]any
	workspaceNative map[string]any

	refuseStatus int
	refuseDetail string
}

// levelNewOrgNative returns the native settings of a new organization.
func levelNewOrgNative() map[string]any {
	return map[string]any{
		"default-terraform-version":                   "",
		"run-timeout":                                 int64(0),
		"tofu-run-image-id":                           nil,
		"ansible-run-image-id":                        nil,
		"identity-binding-id":                         nil,
		"cache-size-limit":                            int64(0),
		"ansible-job-retention-days":                  int64(90),
		"ansible-adhoc-modules":                       "",
		"allow-stored-vcs-credentials-on-agent-pools": false,
	}
}

// levelNewProjectNative returns the native settings of a new project.
func levelNewProjectNative() map[string]any {
	return map[string]any{
		"tofu-version":         "",
		"run-timeout":          int64(0),
		"tofu-run-image-id":    nil,
		"ansible-run-image-id": nil,
		"identity-binding-id":  nil,
	}
}

// levelNewWorkspaceNative returns the native settings of a new workspace.
func levelNewWorkspaceNative() map[string]any {
	return map[string]any{
		"run-timeout":         int64(0),
		"run-image-id":        nil,
		"identity-binding-id": nil,
	}
}

func levelMerge(dst map[string]any, srcs ...map[string]any) map[string]any {
	for _, src := range srcs {
		for k, v := range src {
			dst[k] = v
		}
	}
	return dst
}

func (a *levelAPI) orgDoc() map[string]any {
	attrs := levelMerge(map[string]any{
		"name": a.orgName, "collaborator-auth-policy": "password",
		"speculative-plan-management-enabled": true, "user-tokens-enabled": true,
	}, a.orgTFE, a.orgNative)
	attrs["name"] = a.orgName
	return map[string]any{"id": a.orgName, "type": "organizations", "attributes": attrs}
}

func (a *levelAPI) projectDoc() map[string]any {
	attrs := levelMerge(map[string]any{"description": ""}, a.projectTFE, a.projectNative)
	return map[string]any{
		"id": "prj-1", "type": "projects", "attributes": attrs,
		"relationships": map[string]any{
			"organization": map[string]any{"data": map[string]any{"id": a.orgName, "type": "organizations"}},
		},
	}
}

func (a *levelAPI) workspaceDoc() map[string]any {
	attrs := levelMerge(map[string]any{}, a.workspaceTFE)
	for k, v := range a.workspaceNative {
		// The API omits a workspace's run-timeout of 0 (workspace_types.go, omitempty).
		if k == "run-timeout" && v == int64(0) {
			continue
		}
		attrs[k] = v
	}
	return map[string]any{
		"id": "ws-1", "type": "workspaces", "attributes": attrs,
		"relationships": map[string]any{
			"organization": map[string]any{"data": map[string]any{"id": a.orgName, "type": "organizations"}},
			"project":      map[string]any{"data": map[string]any{"id": "prj-1", "type": "projects"}},
		},
	}
}

// levelApplyNative applies a native PATCH's attributes to native the way the API does: numbers are
// integers, a run image or binding id of "" clears it (reads back null), and the organization's
// default-terraform-version clears on null and keeps its value on "".
func levelApplyNative(native, attrs map[string]any) {
	for k, v := range attrs {
		switch {
		case k == "default-terraform-version":
			if v == nil {
				native[k] = ""
			} else if s, _ := v.(string); s != "" {
				native[k] = s
			}
			continue
		case strings.HasSuffix(k, "-id") && v == "":
			v = nil
		}
		if f, ok := v.(float64); ok {
			v = int64(f)
		}
		native[k] = v
	}
}

func (a *levelAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	goTFE := r.Header.Get("User-Agent") == "go-tfe"
	if r.URL.Path != "/api/v2/ping" {
		a.requests = append(a.requests, levelRequest{method: r.Method, path: r.URL.Path, body: string(b), goTFE: goTFE})
	}
	w.Header().Set("Content-Type", "application/vnd.api+json")
	var in struct {
		Data struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"data"`
	}
	_ = json.Unmarshal(b, &in)
	write := func(status int, doc any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(doc)
	}
	refuse := func() bool {
		if a.refuseStatus == 0 {
			return false
		}
		write(a.refuseStatus, map[string]any{"errors": []any{map[string]any{
			"status": fmt.Sprint(a.refuseStatus), "title": http.StatusText(a.refuseStatus), "detail": a.refuseDetail,
		}}})
		return true
	}
	orgPath := "/api/v2/organizations/" + a.orgName
	switch {
	case r.URL.Path == "/api/v2/ping":
		w.Header().Set("TFP-API-Version", "2.5")
		w.WriteHeader(http.StatusNoContent)

	// Organizations.
	case r.Method == http.MethodPost && r.URL.Path == "/api/v2/organizations":
		a.orgName, _ = in.Data.Attributes["name"].(string)
		a.orgTFE = levelMerge(map[string]any{}, in.Data.Attributes)
		a.orgNative = levelNewOrgNative()
		write(http.StatusCreated, map[string]any{"data": a.orgDoc()})
	case r.Method == http.MethodGet && r.URL.Path == orgPath:
		write(http.StatusOK, map[string]any{"data": a.orgDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == orgPath && goTFE:
		levelMerge(a.orgTFE, in.Data.Attributes)
		if v, ok := in.Data.Attributes["name"].(string); ok {
			a.orgName = v
		}
		write(http.StatusOK, map[string]any{"data": a.orgDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == orgPath:
		if refuse() {
			return
		}
		levelApplyNative(a.orgNative, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.orgDoc()})

	// Projects.
	case r.Method == http.MethodPost && r.URL.Path == orgPath+"/projects":
		a.projectTFE = levelMerge(map[string]any{}, in.Data.Attributes)
		a.projectNative = levelNewProjectNative()
		write(http.StatusCreated, map[string]any{"data": a.projectDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/projects/prj-1":
		write(http.StatusOK, map[string]any{"data": a.projectDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/projects/prj-1" && goTFE:
		levelMerge(a.projectTFE, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.projectDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/projects/prj-1":
		if refuse() {
			return
		}
		levelApplyNative(a.projectNative, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.projectDoc()})

	// Workspaces.
	case r.Method == http.MethodPost && r.URL.Path == orgPath+"/workspaces":
		a.workspaceTFE = levelMerge(map[string]any{}, in.Data.Attributes)
		a.workspaceNative = levelNewWorkspaceNative()
		write(http.StatusCreated, map[string]any{"data": a.workspaceDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/workspaces/ws-1":
		write(http.StatusOK, map[string]any{"data": a.workspaceDoc()})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/workspaces/ws-1/relationships/remote-state-consumers":
		write(http.StatusOK, map[string]any{
			"data": []any{},
			"meta": map[string]any{"pagination": map[string]any{"current-page": 1, "total-pages": 1, "total-count": 0}},
		})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/workspaces/ws-1" && goTFE:
		levelMerge(a.workspaceTFE, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.workspaceDoc()})
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v2/workspaces/ws-1":
		if refuse() {
			return
		}
		levelApplyNative(a.workspaceNative, in.Data.Attributes)
		write(http.StatusOK, map[string]any{"data": a.workspaceDoc()})

	default:
		write(http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": "404", "title": "not found"}}})
	}
}

// startLevelAPI starts the fake API and returns a provider meta pointing both clients at it.
func startLevelAPI(t *testing.T, api *levelAPI) ConfiguredClient {
	t.Helper()
	if api.orgName == "" {
		api.orgName = "acme"
	}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Organization: "acme", Stackweaver: sw}
}

// take returns and forgets the requests received since the last call.
func (a *levelAPI) take() []levelRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.requests
	a.requests = nil
	return out
}

// levelWrites returns the POST, PATCH and DELETE requests among reqs, by go-tfe when goTFE is set,
// by the native client otherwise.
func levelWrites(reqs []levelRequest, goTFE bool) []levelRequest {
	var out []levelRequest
	for _, r := range reqs {
		if r.method != http.MethodGet && r.goTFE == goTFE {
			out = append(out, r)
		}
	}
	return out
}

// levelPatches returns the PATCH requests among reqs, by go-tfe when goTFE is set, by the native
// client otherwise.
func levelPatches(reqs []levelRequest, goTFE bool) []levelRequest {
	var out []levelRequest
	for _, r := range levelWrites(reqs, goTFE) {
		if r.method == http.MethodPatch {
			out = append(out, r)
		}
	}
	return out
}

// levelFormatWrites renders requests as the golden files hold them: one "METHOD path" line, then
// the body, for each request in order.
func levelFormatWrites(reqs []levelRequest) string {
	var b strings.Builder
	for _, r := range reqs {
		fmt.Fprintf(&b, "%s %s\n%s", r.method, r.path, r.body)
		if !strings.HasSuffix(r.body, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// levelCheckGolden compares got with testdata/name. With LEVEL_SETTINGS_WRITE_GOLDEN=1 it writes
// got instead; the goldens were written that way from the resources at 2238b26.
func levelCheckGolden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if os.Getenv("LEVEL_SETTINGS_WRITE_GOLDEN") == "1" {
		if err := os.WriteFile(p, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("go-tfe requests differ from %s\n got:\n%s\nwant:\n%s", p, got, want)
	}
}

// --- the SDKv2 driver ---

// levelConfigValue builds the raw configuration value of an SDKv2 resource from config; every
// attribute config does not name is null and every block empty.
func levelConfigValue(t *testing.T, r *schema.Resource, config map[string]any) cty.Value {
	t.Helper()
	block := r.CoreConfigSchema()
	vals := map[string]cty.Value{}
	for name, at := range block.ImpliedType().AttributeTypes() {
		if nb, ok := block.BlockTypes[name]; ok {
			if at.IsSetType() {
				vals[name] = cty.SetValEmpty(nb.ImpliedType())
			} else {
				vals[name] = cty.ListValEmpty(nb.ImpliedType())
			}
			continue
		}
		v, ok := config[name]
		if !ok {
			vals[name] = cty.NullVal(at)
			continue
		}
		switch at {
		case cty.String:
			vals[name] = cty.StringVal(v.(string))
		case cty.Bool:
			vals[name] = cty.BoolVal(v.(bool))
		case cty.Number:
			switch n := v.(type) {
			case int:
				vals[name] = cty.NumberIntVal(int64(n))
			case int64:
				vals[name] = cty.NumberIntVal(n)
			default:
				t.Fatalf("attribute %s: unsupported number %T", name, v)
			}
		default:
			t.Fatalf("attribute %s has a type the test does not build: %s", name, at.FriendlyName())
		}
	}
	for name := range config {
		if _, ok := vals[name]; !ok {
			t.Fatalf("the resource has no attribute %s", name)
		}
	}
	return cty.ObjectVal(vals)
}

// levelSDKPlan plans config against prior (nil to create) the way PlanResourceChange does: the
// proposed new state (the configuration, with prior values for unset Computed attributes and
// unknown ones on create) diffed with CustomizeDiff. It returns the planned diff, nil when no
// change is planned.
func levelSDKPlan(t *testing.T, r *schema.Resource, meta ConfiguredClient, prior *sdkterraform.InstanceState, config map[string]any) (*sdkterraform.InstanceDiff, *sdkterraform.InstanceState, cty.Value) {
	t.Helper()
	ctx := context.Background()
	block := r.CoreConfigSchema()
	ty := block.ImpliedType()
	configVal := levelConfigValue(t, r, config)

	planState := &sdkterraform.InstanceState{RawConfig: configVal}
	priorVal := cty.NullVal(ty)
	if prior != nil {
		planState = prior.DeepCopy()
		planState.RawConfig = configVal
		v, err := planState.AttrsAsObjectValue(ty)
		if err != nil {
			t.Fatal(err)
		}
		priorVal = v
	}
	proposed := map[string]cty.Value{}
	for name, at := range ty.AttributeTypes() {
		attr := block.Attributes[name]
		c := configVal.GetAttr(name)
		switch {
		case attr == nil || !c.IsNull():
			proposed[name] = c
		case !priorVal.IsNull() && attr.Computed:
			proposed[name] = priorVal.GetAttr(name)
		case attr.Computed:
			proposed[name] = cty.UnknownVal(at)
		default:
			proposed[name] = cty.NullVal(at)
		}
	}
	planDiff, err := r.SimpleDiff(ctx, planState, sdkterraform.NewResourceConfigShimmed(cty.ObjectVal(proposed), block), meta)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if planDiff == nil || len(planDiff.Attributes) == 0 {
		return nil, planState, configVal
	}
	return planDiff, planState, configVal
}

// levelSDKApply plans config against prior (nil to create) and applies the plan in the two phases
// Terraform drives an SDKv2 resource through: levelSDKPlan, then the apply as
// ApplyResourceChange builds it (DiffFromValues of the prior and planned values, without
// CustomizeDiff). When nothing is planned it returns prior unchanged.
func levelSDKApply(t *testing.T, r *schema.Resource, meta ConfiguredClient, prior *sdkterraform.InstanceState, config map[string]any) (*sdkterraform.InstanceState, sdkdiag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	ty := r.CoreConfigSchema().ImpliedType()
	planDiff, planState, configVal := levelSDKPlan(t, r, meta, prior, config)
	if planDiff == nil {
		return prior, nil
	}
	priorVal := cty.NullVal(ty)
	if prior != nil {
		v, err := prior.AttrsAsObjectValue(ty)
		if err != nil {
			t.Fatal(err)
		}
		priorVal = v
	}
	plannedState := planState.MergeDiff(planDiff)
	plannedVal, err := plannedState.AttrsAsObjectValue(ty)
	if err != nil {
		t.Fatalf("planned value: %v", err)
	}
	// Attributes the plan marks computed are unknown in the planned value.
	m := plannedVal.AsValueMap()
	for k, a := range planDiff.Attributes {
		if a.NewComputed && !strings.Contains(k, ".") {
			m[k] = cty.UnknownVal(ty.AttributeType(k))
		}
	}
	if prior == nil {
		m["id"] = cty.UnknownVal(cty.String)
	}
	plannedVal = cty.ObjectVal(m)

	applyState, err := r.ShimInstanceStateFromValue(priorVal)
	if err != nil {
		t.Fatal(err)
	}
	d, err := schema.DiffFromValues(ctx, priorVal, plannedVal, configVal, r)
	if err != nil {
		t.Fatalf("apply diff: %v", err)
	}
	if d == nil {
		d = &sdkterraform.InstanceDiff{Attributes: map[string]*sdkterraform.ResourceAttrDiff{}, RawConfig: configVal, RawPlan: plannedVal, RawState: priorVal}
	}
	for k, a := range d.Attributes {
		a.RequiresNew = false
		if _, ok := applyState.Attributes[k]; a.NewRemoved && !ok {
			delete(d.Attributes, k)
		}
	}
	state, diags := r.Apply(ctx, applyState, d, meta)
	if state != nil {
		state.RawConfig = configVal
	}
	return state, diags
}

// --- the framework driver for the project ---

// levelUnknown marks an unknown value in a framework value map.
type levelUnknownValue struct{}

var levelUnknown = levelUnknownValue{}

func levelProjectResource(meta ConfiguredClient) (*resourceTFEProject, fwschema.Schema, tftypes.Object) {
	ctx := context.Background()
	r := &resourceTFEProject{config: meta}
	var sresp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sresp)
	return r, sresp.Schema, sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
}

// levelTFValue builds a tftypes value of type ty from v (nil for null, levelUnknown, a string, an
// int, an int64, a bool or a map of strings).
func levelTFValue(t *testing.T, ty tftypes.Type, v any) tftypes.Value {
	t.Helper()
	switch x := v.(type) {
	case nil:
		return tftypes.NewValue(ty, nil)
	case levelUnknownValue:
		return tftypes.NewValue(ty, tftypes.UnknownValue)
	case string, bool:
		return tftypes.NewValue(ty, x)
	case int:
		return tftypes.NewValue(ty, new(big.Float).SetInt64(int64(x)))
	case int64:
		return tftypes.NewValue(ty, new(big.Float).SetInt64(x))
	case map[string]string:
		elems := map[string]tftypes.Value{}
		for k, e := range x {
			elems[k] = tftypes.NewValue(tftypes.String, e)
		}
		return tftypes.NewValue(ty, elems)
	default:
		t.Fatalf("unsupported value %T", v)
		return tftypes.Value{}
	}
}

func levelTFObject(t *testing.T, ty tftypes.Object, vals map[string]any) tftypes.Value {
	t.Helper()
	out := map[string]tftypes.Value{}
	for name, at := range ty.AttributeTypes {
		out[name] = levelTFValue(t, at, vals[name])
	}
	for name := range vals {
		if _, ok := ty.AttributeTypes[name]; !ok {
			t.Fatalf("the project has no attribute %s", name)
		}
	}
	return tftypes.NewValue(ty, out)
}

// levelTFMap converts an object value back to a value map.
func levelTFMap(t *testing.T, v tftypes.Value) map[string]any {
	t.Helper()
	var attrs map[string]tftypes.Value
	if err := v.As(&attrs); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for name, a := range attrs {
		switch {
		case !a.IsKnown():
			out[name] = levelUnknown
		case a.IsNull():
			out[name] = nil
		case a.Type().Is(tftypes.String):
			var s string
			_ = a.As(&s)
			out[name] = s
		case a.Type().Is(tftypes.Bool):
			var b bool
			_ = a.As(&b)
			out[name] = b
		case a.Type().Is(tftypes.Number):
			var f big.Float
			_ = a.As(&f)
			n, _ := f.Int64()
			out[name] = n
		default:
			var elems map[string]tftypes.Value
			if err := a.As(&elems); err != nil {
				t.Fatal(err)
			}
			m := map[string]string{}
			for k, e := range elems {
				var s string
				_ = e.As(&s)
				m[k] = s
			}
			out[name] = m
		}
	}
	return out
}

// levelFrameworkValue converts a value map entry to the framework value of attribute a.
func levelFrameworkString(v any) types.String {
	switch x := v.(type) {
	case nil:
		return types.StringNull()
	case levelUnknownValue:
		return types.StringUnknown()
	default:
		return types.StringValue(x.(string))
	}
}

func levelFrameworkInt64(v any) types.Int64 {
	switch x := v.(type) {
	case nil:
		return types.Int64Null()
	case levelUnknownValue:
		return types.Int64Unknown()
	case int:
		return types.Int64Value(int64(x))
	default:
		return types.Int64Value(x.(int64))
	}
}

func levelFromString(v types.String) any {
	switch {
	case v.IsUnknown():
		return levelUnknown
	case v.IsNull():
		return nil
	default:
		return v.ValueString()
	}
}

func levelFromInt64(v types.Int64) any {
	switch {
	case v.IsUnknown():
		return levelUnknown
	case v.IsNull():
		return nil
	default:
		return v.ValueInt64()
	}
}

// levelProjectPlan plans config against prior (nil to create) the way the framework does: the
// configuration, with prior values for unset Computed attributes (unknown on create); when that
// differs from prior every unset Computed attribute becomes unknown; then the attributes' string
// and int64 plan modifiers run.
func levelProjectPlan(t *testing.T, sch fwschema.Schema, prior, config map[string]any) map[string]any {
	t.Helper()
	ctx := context.Background()
	plan := map[string]any{}
	for name, a := range sch.Attributes {
		c, configured := config[name]
		switch {
		case configured:
			plan[name] = c
		case a.IsComputed() && prior == nil:
			plan[name] = levelUnknown
		case a.IsComputed():
			plan[name] = prior[name]
		default:
			plan[name] = nil
		}
	}
	if prior != nil && fmt.Sprint(levelSorted(plan)) != fmt.Sprint(levelSorted(prior)) {
		for name, a := range sch.Attributes {
			if _, configured := config[name]; !configured && a.IsComputed() {
				plan[name] = levelUnknown
			}
		}
	}
	for name, a := range sch.Attributes {
		var stateV any
		if prior != nil {
			stateV = prior[name]
		}
		switch at := a.(type) {
		case fwschema.StringAttribute:
			for _, m := range at.PlanModifiers {
				req := planmodifier.StringRequest{ConfigValue: levelFrameworkString(config[name]), StateValue: levelFrameworkString(stateV), PlanValue: levelFrameworkString(plan[name])}
				resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
				m.PlanModifyString(ctx, req, resp)
				plan[name] = levelFromString(resp.PlanValue)
			}
		case fwschema.Int64Attribute:
			for _, m := range at.PlanModifiers {
				req := planmodifier.Int64Request{ConfigValue: levelFrameworkInt64(config[name]), StateValue: levelFrameworkInt64(stateV), PlanValue: levelFrameworkInt64(plan[name])}
				resp := &planmodifier.Int64Response{PlanValue: req.PlanValue}
				m.PlanModifyInt64(ctx, req, resp)
				plan[name] = levelFromInt64(resp.PlanValue)
			}
		}
	}
	return plan
}

func levelSorted(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(out)
	return out
}

// levelProjectApply plans config against prior (nil to create) and calls the project's Create or
// Update with that plan, returning the state it saved and its diagnostics.
func levelProjectApply(t *testing.T, meta ConfiguredClient, prior, config map[string]any) (map[string]any, fwdiag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	r, sch, ty := levelProjectResource(meta)
	plan := levelProjectPlan(t, sch, prior, config)
	configRaw := levelTFObject(t, ty, config)
	planRaw := levelTFObject(t, ty, plan)

	var isresp resource.IdentitySchemaResponse
	r.IdentitySchema(ctx, resource.IdentitySchemaRequest{}, &isresp)
	idType := isresp.IdentitySchema.Type().TerraformType(ctx)
	identity := &tfsdk.ResourceIdentity{Schema: isresp.IdentitySchema, Raw: tftypes.NewValue(idType, nil)}

	var stateRaw tftypes.Value
	var diags fwdiag.Diagnostics
	if prior == nil {
		resp := &resource.CreateResponse{State: tfsdk.State{Schema: sch, Raw: tftypes.NewValue(ty, nil)}, Identity: identity}
		r.Create(ctx, resource.CreateRequest{
			Config: tfsdk.Config{Schema: sch, Raw: configRaw},
			Plan:   tfsdk.Plan{Schema: sch, Raw: planRaw},
		}, resp)
		stateRaw, diags = resp.State.Raw, resp.Diagnostics
	} else {
		resp := &resource.UpdateResponse{State: tfsdk.State{Schema: sch, Raw: planRaw}, Identity: identity}
		r.Update(ctx, resource.UpdateRequest{
			Config:   tfsdk.Config{Schema: sch, Raw: configRaw},
			Plan:     tfsdk.Plan{Schema: sch, Raw: planRaw},
			State:    tfsdk.State{Schema: sch, Raw: levelTFObject(t, ty, prior)},
			Identity: identity,
		}, resp)
		stateRaw, diags = resp.State.Raw, resp.Diagnostics
	}
	if stateRaw.IsNull() {
		return nil, diags
	}
	return levelTFMap(t, stateRaw), diags
}

// levelProjectRead refreshes prior with the project's Read.
func levelProjectRead(t *testing.T, meta ConfiguredClient, prior map[string]any) map[string]any {
	t.Helper()
	ctx := context.Background()
	r, sch, ty := levelProjectResource(meta)
	var isresp resource.IdentitySchemaResponse
	r.IdentitySchema(ctx, resource.IdentitySchemaRequest{}, &isresp)
	idType := isresp.IdentitySchema.Type().TerraformType(ctx)
	raw := levelTFObject(t, ty, prior)
	resp := &resource.ReadResponse{
		State:    tfsdk.State{Schema: sch, Raw: raw},
		Identity: &tfsdk.ResourceIdentity{Schema: isresp.IdentitySchema, Raw: tftypes.NewValue(idType, nil)},
	}
	r.Read(ctx, resource.ReadRequest{State: tfsdk.State{Schema: sch, Raw: raw}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	return levelTFMap(t, resp.State.Raw)
}

// levelNoUnknowns fails the test when state holds an unknown value, which Terraform refuses after
// apply ("Provider returned invalid result object after apply").
func levelNoUnknowns(t *testing.T, state map[string]any) {
	t.Helper()
	for k, v := range state {
		if v == levelUnknown {
			t.Errorf("state %s is unknown after apply", k)
		}
	}
}

// --- go-tfe request goldens (AC-04) ---

// TestLevelSettingsGoTFERequestsMatchGolden compares the go-tfe requests of the organization,
// project and workspace create and update with the goldens captured from the resources at 2238b26,
// before the native seam.
func TestLevelSettingsGoTFERequestsMatchGolden(t *testing.T) {
	t.Run("organization", func(t *testing.T) {
		api := &levelAPI{}
		meta := startLevelAPI(t, api)
		r := resourceTFEOrganization()
		// The native settings in the configuration change none of go-tfe's bytes.
		state, diags := levelSDKApply(t, r, meta, nil, map[string]any{
			"name": "acme", "email": "admin@example.com", "session_timeout_minutes": 20,
			"run_timeout": 3600, "tofu_run_image_id": "ri-1", "default_terraform_version": "1.9.0",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "organization_gotfe_create.golden", levelFormatWrites(levelWrites(api.take(), true)))

		_, diags = levelSDKApply(t, r, meta, state, map[string]any{
			"name": "acme", "email": "ops@example.com", "session_timeout_minutes": 30,
			"run_timeout": 7200, "tofu_run_image_id": "", "default_terraform_version": "",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "organization_gotfe_update.golden", levelFormatWrites(levelWrites(api.take(), true)))
	})

	t.Run("project", func(t *testing.T) {
		api := &levelAPI{}
		meta := startLevelAPI(t, api)
		state, diags := levelProjectApply(t, meta, nil, map[string]any{
			"name": "core", "organization": "acme", "description": "first",
			"run_timeout": 3600, "tofu_run_image_id": "ri-1", "tofu_version": "1.9.0",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "project_gotfe_create.golden", levelFormatWrites(levelWrites(api.take(), true)))

		_, diags = levelProjectApply(t, meta, state, map[string]any{
			"name": "core", "organization": "acme", "description": "second",
			"run_timeout": 7200, "tofu_run_image_id": "", "tofu_version": "",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "project_gotfe_update.golden", levelFormatWrites(levelWrites(api.take(), true)))
	})

	t.Run("workspace", func(t *testing.T) {
		api := &levelAPI{}
		meta := startLevelAPI(t, api)
		r := resourceTFEWorkspace()
		state, diags := levelSDKApply(t, r, meta, nil, map[string]any{
			"name": "network", "organization": "acme", "description": "first", "terraform_version": "1.9.0",
			"run_timeout": 3600, "run_image_id": "ri-1", "identity_binding_id": "ib-1",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "workspace_gotfe_create.golden", levelFormatWrites(levelWrites(api.take(), true)))

		_, diags = levelSDKApply(t, r, meta, state, map[string]any{
			"name": "network", "organization": "acme", "description": "second", "terraform_version": "1.10.0",
			"run_timeout": 0, "run_image_id": "", "identity_binding_id": "ib-2",
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		levelCheckGolden(t, "workspace_gotfe_update.golden", levelFormatWrites(levelWrites(api.take(), true)))
	})
}

// --- acceptance fixtures ---

// levelAccPreCheck skips an acceptance test that creates fixtures in its body unless TF_ACC and
// the connection variables are set.
func levelAccPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("skipping: set TF_ACC to run this acceptance test")
	}
	testAccStackweaverPreCheck(t)
}

// levelAccOrganization creates an organization through the API, deleted at the end of the test,
// and returns its name. The test owns it, so it may change every setting.
func levelAccOrganization(t *testing.T) string {
	t.Helper()
	name := testAccName("lvl-org")
	return testAccCreate(t, "/organizations", "organizations",
		map[string]any{"name": name, "email": levelAccEmail}, nil, "/organizations/%s")
}

// levelAccEmail is the email of the organizations the tests create.
const levelAccEmail = "tf-acc@example.com"

// levelAccRunImage creates a run image of kind ("tofu" or "ansible") in org and returns its id.
func levelAccRunImage(t *testing.T, org, kind string) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+org+"/run-images", "run-images", map[string]any{
		"name": testAccName("image-" + kind), "kind": kind, "image": "ghcr.io/example/" + kind + ":1",
	}, nil, "/run-images/%s")
}

// levelAccAgentPool creates an agent pool in org and returns its id.
func levelAccAgentPool(t *testing.T, org string) string {
	t.Helper()
	return testAccCreate(t, "/organizations/"+org+"/agent-pools", "agent-pools",
		map[string]any{"name": testAccName("pool")}, nil, "/agent-pools/%s")
}

// levelAccBinding creates an identity binding on agent pool pool and returns its id.
func levelAccBinding(t *testing.T, pool string) string {
	t.Helper()
	return testAccCreate(t, "/agent-pools/"+pool+"/identity-bindings", "identity-bindings", map[string]any{
		"name": testAccName("binding"), "mechanism": "azure-workload-identity", "service-account": "sw-acc-level",
		"annotations": map[string]any{"azure.workload.identity/client-id": "11111111-1111-1111-1111-111111111111"},
	}, nil, "/identity-bindings/%s")
}

// levelAccStateID reads the id of resource name from the state.
func levelAccStateID(s *terraform.State, name string) (string, error) {
	rs, ok := s.RootModule().Resources[name]
	if !ok {
		return "", fmt.Errorf("resource %s not found in state", name)
	}
	return rs.Primary.ID, nil
}

// levelAccValue normalizes an attribute the API answered for comparison: JSON numbers are integers.
func levelAccValue(v any) string {
	if f, ok := v.(float64); ok {
		return fmt.Sprint(int64(f))
	}
	return fmt.Sprint(v)
}

// levelAccCheckAPI compares the attributes the API reads at pathOf(id) with want (nil for null),
// id being resource name's id in state.
func levelAccCheckAPI(t *testing.T, name string, pathOf func(id string) string, want map[string]any) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := levelAccStateID(s, name)
		if err != nil {
			return err
		}
		doc := testAccAPI(t, http.MethodGet, pathOf(id), nil)
		for k, v := range want {
			if got := levelAccValue(testAccAttribute(doc, k)); got != levelAccValue(v) {
				return fmt.Errorf("the API reads %s = %s, want %s", k, got, levelAccValue(v))
			}
		}
		return nil
	}
}

// levelAccNotTainted checks that resource name is in state and not tainted.
func levelAccNotTainted(name string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s is not in state", name)
		}
		if rs.Primary.Tainted {
			return fmt.Errorf("%s is tainted", name)
		}
		return nil
	}
}

// levelAccLiveMeta returns a provider meta for the live API authenticated with token, for tests
// that drive a resource's functions directly.
func levelAccLiveMeta(t *testing.T, token string) ConfiguredClient {
	t.Helper()
	host := strings.TrimSpace(os.Getenv("TFE_HOSTNAME"))
	tfeClient, err := tfe.NewClient(&tfe.Config{Address: "https://" + host, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := stackweaver.NewClient(stackweaver.Config{BaseURL: "https://" + host, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return ConfiguredClient{Client: tfeClient, Organization: testAccOrganization(), Stackweaver: sw}
}
