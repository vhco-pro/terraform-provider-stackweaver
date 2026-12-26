// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// The set is sent when it is configured and when it changed, an empty one clears it, and a configuration
// without it neither sends nor plans anything.
func TestProjectImageCollections(t *testing.T) {
	const key = "ansible_image_collections"
	api := &levelAPI{}
	meta := startLevelAPI(t, api)
	var state map[string]any
	for _, step := range []struct {
		name   string
		config map[string]any
		sent   string
		want   []string
	}{
		{"created without it", nil, "", []string{}},
		{"set", map[string]any{key: []string{"azure.azcollection", "ansible.windows"}}, `["ansible.windows","azure.azcollection"]`, []string{"ansible.windows", "azure.azcollection"}},
		{"unchanged beside another setting", map[string]any{key: []string{"ansible.windows", "azure.azcollection"}, "tofu_version": "1.9.0"}, "", []string{"ansible.windows", "azure.azcollection"}},
		{"changed", map[string]any{key: []string{"azure.azcollection"}}, `["azure.azcollection"]`, []string{"azure.azcollection"}},
		{"removed", map[string]any{"tofu_version": "1.10.0"}, "", []string{"azure.azcollection"}},
		{"cleared", map[string]any{key: []string{}}, `[]`, []string{}},
	} {
		next, diags := levelProjectApply(t, meta, state, projectNativeTestConfig(step.config))
		if diags.HasError() {
			t.Fatalf("%s: %v", step.name, diags)
		}
		state = next
		sent := ""
		for _, w := range levelWrites(api.take(), false) {
			if m := regexp.MustCompile(`"ansible-image-collections":(\[[^\]]*\])`).FindStringSubmatch(w.body); m != nil {
				sent += m[1]
			}
		}
		if sent != step.sent {
			t.Errorf("%s: sent %q, want %q", step.name, sent, step.sent)
		}
		projectNativeTestCheck(t, state, map[string]any{key: step.want})
		projectNativeTestCheck(t, levelProjectRead(t, meta, state), map[string]any{key: step.want})
	}

	created, diags := levelProjectApply(t, startLevelAPI(t, &levelAPI{}), nil, projectNativeTestConfig(map[string]any{key: []string{"azure.azcollection"}}))
	if diags.HasError() {
		t.Fatal(diags)
	}
	projectNativeTestCheck(t, created, map[string]any{key: []string{"azure.azcollection"}})
	_, sch, _ := levelProjectResource(meta)
	if plan := levelProjectPlan(t, sch, created, projectNativeTestConfig(nil)); fmt.Sprint(levelSorted(plan)) != fmt.Sprint(levelSorted(created)) {
		t.Errorf("removing the set planned\n%v\nover\n%v", levelSorted(plan), levelSorted(created))
	}
}

// A name that is not namespace.name, and more than 50 names, are refused before a plan.
func TestProjectImageCollectionsValidation(t *testing.T) {
	_, sch, _ := levelProjectResource(ConfiguredClient{})
	a, ok := sch.Attributes["ansible_image_collections"].(fwschema.SetAttribute)
	if !ok {
		t.Fatal("ansible_image_collections is not a set")
	}
	names := func(n int) []string {
		out := make([]string, 0, n)
		for i := range n {
			out = append(out, fmt.Sprintf("acme.c%d", i))
		}
		return out
	}
	for name, tc := range map[string]struct {
		value   []string
		refused bool
	}{
		"empty": {[]string{}, false}, "name": {[]string{"azure.azcollection"}, false}, "50 names": {names(50), false},
		"51 names": {names(51), true}, "no namespace": {[]string{"azcollection"}, true}, "a module": {[]string{"azure.azcollection.azure_rm"}, true},
		"a version": {[]string{"azure.azcollection:2.7.0"}, true}, "empty name": {[]string{""}, true},
	} {
		var diags diag.Diagnostics
		for _, v := range a.Validators {
			resp := &validator.SetResponse{}
			v.ValidateSet(context.Background(), validator.SetRequest{Path: path.Root("ansible_image_collections"), ConfigValue: levelFrameworkSet(tc.value)}, resp)
			diags.Append(resp.Diagnostics...)
		}
		if diags.HasError() != tc.refused {
			t.Errorf("%s: %v, want it refused %t", name, diags, tc.refused)
		}
	}
}

// TestAccStackweaverProject_imageCollections sets, changes, imports, leaves out and clears the set. It
// needs a Stackweaver version whose projects have image collections.
func TestAccStackweaverProject_imageCollections(t *testing.T) {
	levelAccPreCheck(t)
	const name = "stackweaver_project.test"
	projectName := testAccName("img-coll")
	step := func(settings string, action plancheck.ResourceActionType, want ...any) resource.TestStep {
		return resource.TestStep{
			Config:           projectAccConfig(projectName, settings),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, action)}},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(name, "ansible_image_collections.#", fmt.Sprint(len(want))),
				levelAccCheckAPI(t, name, projectAccPath, map[string]any{"ansible-image-collections": append([]any{}, want...)}),
			),
		}
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: projectAccConfig(projectName, `ansible_image_collections = ["azcollection"]`), PlanOnly: true, ExpectError: regexp.MustCompile(`namespace\.name`)},
			step(`ansible_image_collections = ["azure.azcollection", "ansible.windows"]`, plancheck.ResourceActionCreate, "ansible.windows", "azure.azcollection"),
			step(`ansible_image_collections = ["azure.azcollection"]`, plancheck.ResourceActionUpdate, "azure.azcollection"),
			{ResourceName: name, ImportState: true, ImportStateVerify: true},
			step("", plancheck.ResourceActionNoop, "azure.azcollection"),
			step("ansible_image_collections = []", plancheck.ResourceActionUpdate),
			step("ansible_image_collections = []", plancheck.ResourceActionNoop),
		},
	})
}
