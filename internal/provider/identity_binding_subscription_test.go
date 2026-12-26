// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

const (
	testSubscriptionA = "aaaaaaaa-0000-4000-8000-000000000001"
	testSubscriptionB = "BBBBBBBB-0000-4000-8000-000000000002"
)

// A create sends a configured subscription and no other; an update sends it alone when only it changed,
// which a binding declared by another tool accepts, and empty when it was removed.
func TestIdentityBindingSubscriptionDocuments(t *testing.T) {
	c, cs := newRunnerCaptureClient(t, identityBindingResponse)
	svc := stackweaver.NewIdentityBindingsService(c)
	with := func(subscription types.String) modelStackweaverIdentityBinding {
		m := identityBindingModel(nil)
		m.AzureSubscriptionID = subscription
		return m
	}
	none, a, b := types.StringNull(), types.StringValue(testSubscriptionA), types.StringValue(testSubscriptionB)

	for _, subscription := range []types.String{a, none} {
		o, diags := identityBindingCreateOptions(t.Context(), with(subscription))
		if diags.HasError() {
			t.Fatal(diags)
		}
		if _, err := svc.Create(t.Context(), "apool-1", o); err != nil {
			t.Fatal(err)
		}
		if got, sent := cs.lastAttrs(t)["azure-subscription-id"]; sent == subscription.IsNull() || (sent && got != subscription.ValueString()) {
			t.Errorf("a create with %s sent %v", subscription, got)
		}
	}
	for _, tc := range []struct {
		plan, state types.String
		want        string
	}{
		{a, none, "map[azure-subscription-id:" + testSubscriptionA + "]"},
		{b, a, "map[azure-subscription-id:" + testSubscriptionB + "]"},
		{none, a, "map[azure-subscription-id:]"},
		{a, a, "map[]"},
	} {
		o, diags := identityBindingUpdateOptions(t.Context(), with(tc.plan), with(tc.state))
		if diags.HasError() {
			t.Fatal(diags)
		}
		if _, err := svc.Update(t.Context(), "ib-1", o); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(cs.lastAttrs(t)); got != tc.want {
			t.Errorf("%s to %s sent %s, want %s", tc.state, tc.plan, got, tc.want)
		}
	}
}

// The resource and the data source read the subscription the API returns, and an empty one as null.
func TestIdentityBindingSubscriptionIsRead(t *testing.T) {
	for _, subscription := range []string{testSubscriptionA, ""} {
		c, _ := newRunnerCaptureClient(t, `{"data":{"id":"ib-1","type":"identity-bindings","attributes":{"azure-subscription-id":"`+subscription+`"}}}`)
		b, err := stackweaver.NewIdentityBindingsService(c).Read(t.Context(), "ib-1")
		if err != nil {
			t.Fatal(err)
		}
		var r modelStackweaverIdentityBinding
		var d modelStackweaverIdentityBindingDataSource
		if diags := append(r.applyServer(b), d.applyServer(b)...); diags.HasError() {
			t.Fatal(diags)
		}
		for name, got := range map[string]types.String{"resource": r.AzureSubscriptionID, "data source": d.AzureSubscriptionID} {
			if got.ValueString() != subscription || got.IsNull() != (subscription == "") {
				t.Errorf("the %s read %q as %s", name, subscription, got)
			}
		}
	}
}

// A subscription that is not a UUID, and one on a binding of another mechanism, are refused before a plan.
func TestIdentityBindingSubscriptionValidation(t *testing.T) {
	s := resourceSchema(t, NewIdentityBindingResource())
	for value, refused := range map[string]bool{testSubscriptionA: false, testSubscriptionB: false, "": true, "production": true, " " + testSubscriptionA: true, "{" + testSubscriptionA + "}": true} {
		if diags := validateString(t, s, "azure_subscription_id", types.StringValue(value)); diags.HasError() != refused {
			t.Errorf("%q: %v, want it refused %t", value, diags, refused)
		}
	}
	unknown := updateUnknown{}
	for name, tc := range map[string]struct {
		mechanism, subscription any
		refused                 bool
	}{
		"azure":                    {"azure-workload-identity", testSubscriptionA, false},
		"aws":                      {"aws-irsa", testSubscriptionA, true},
		"aws without one":          {"aws-irsa", nil, false},
		"mechanism known later":    {unknown, testSubscriptionA, false},
		"subscription known later": {"aws-irsa", unknown, false},
	} {
		resp := &fwresource.ValidateConfigResponse{}
		(&resourceStackweaverIdentityBinding{}).ValidateConfig(t.Context(), fwresource.ValidateConfigRequest{Config: tfsdk.Config{
			Schema: s, Raw: updateValue(t, s, map[string]any{"mechanism": tc.mechanism, "azure_subscription_id": tc.subscription}),
		}}, resp)
		if resp.Diagnostics.HasError() != tc.refused {
			t.Errorf("%s: %v, want it refused %t", name, resp.Diagnostics, tc.refused)
		}
	}
}

// TestAccStackweaverIdentityBinding_azureSubscription sets, changes, imports and removes the subscription
// of a binding, and reads it through the data source. It needs a Stackweaver version whose identity
// bindings have a subscription.
func TestAccStackweaverIdentityBinding_azureSubscription(t *testing.T) {
	testAccRunnerPreCheck(t)
	pool := testAccAgentPoolFixture(t)
	const name, data = "stackweaver_identity_binding.test", "data.stackweaver_identity_binding.test"
	config := func(mechanism, subscription string) string {
		return testAccIdentityBindingConfig(pool, mechanism, `annotations = {
    "azure.workload.identity/client-id" = "11111111-1111-1111-1111-111111111111"
    "eks.amazonaws.com/role-arn"        = "arn:aws:iam::123456789012:role/acc"
  }
  `+subscription) + fmt.Sprintf(`
data "stackweaver_identity_binding" "test" {
  organization  = %q
  name          = stackweaver_identity_binding.test.name
  agent_pool_id = stackweaver_identity_binding.test.agent_pool_id
  depends_on    = [stackweaver_identity_binding.test]
}
`, testAccOrganization())
	}
	argument := func(v string) string { return fmt.Sprintf("azure_subscription_id = %q", v) }
	var ids testAccIDs
	step := func(subscription string, action plancheck.ResourceActionType) resource.TestStep {
		arg := ""
		attribute := resource.ComposeAggregateTestCheckFunc(resource.TestCheckNoResourceAttr(name, "azure_subscription_id"), resource.TestCheckNoResourceAttr(data, "azure_subscription_id"))
		if subscription != "" {
			arg = argument(subscription)
			attribute = resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(name, "azure_subscription_id", subscription), resource.TestCheckResourceAttr(data, "azure_subscription_id", subscription))
		}
		return resource.TestStep{
			Config:           config("azure-workload-identity", arg),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, action)}},
			Check: resource.ComposeAggregateTestCheckFunc(ids.record(name), attribute, func(s *terraform.State) error {
				id, err := testAccStateID(s, name)
				if err != nil {
					return err
				}
				if got := testAccAttribute(testAccAPI(t, http.MethodGet, "/identity-bindings/"+id, nil), "azure-subscription-id"); got != subscription {
					return fmt.Errorf("the API holds azure-subscription-id %v, want %q", got, subscription)
				}
				return nil
			}),
		}
	}
	resource.Test(t, resource.TestCase{
		CheckDestroy:             ids.gone("/identity-bindings/"),
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []resource.TestStep{
			{Config: config("aws-irsa", argument(testSubscriptionA)), PlanOnly: true, ExpectError: regexp.MustCompile(`azure_subscription_id\s+applies\s+only`)},
			{Config: config("azure-workload-identity", argument("production")), PlanOnly: true, ExpectError: regexp.MustCompile(`must\s+be\s+a\s+subscription\s+ID`)},
			step(testSubscriptionA, plancheck.ResourceActionCreate),
			step(testSubscriptionB, plancheck.ResourceActionUpdate),
			{ResourceName: name, ImportState: true, ImportStateVerify: true},
			step(testSubscriptionB, plancheck.ResourceActionNoop),
			step("", plancheck.ResourceActionUpdate),
			step("", plancheck.ResourceActionNoop),
		},
	})
}
