// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// readFrameworkDataSource reads data source d, configured with meta, with the given configuration
// values (every other attribute null) and returns the response.
func readFrameworkDataSource(t *testing.T, d datasource.DataSource, meta ConfiguredClient, values map[string]tftypes.Value) datasource.ReadResponse {
	t.Helper()
	if c, ok := d.(datasource.DataSourceWithConfigure); ok {
		var cresp datasource.ConfigureResponse
		c.Configure(context.Background(), datasource.ConfigureRequest{ProviderData: meta}, &cresp)
		if cresp.Diagnostics.HasError() {
			t.Fatal(cresp.Diagnostics)
		}
	}
	s := dataSourceSchema(t, d)
	ty := s.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, at := range ty.AttributeTypes {
		if v, ok := values[name]; ok {
			vals[name] = v
		} else {
			vals[name] = tftypes.NewValue(at, nil)
		}
	}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(ty, nil)}}
	d.Read(context.Background(), datasource.ReadRequest{Config: tfsdk.Config{Schema: s, Raw: tftypes.NewValue(ty, vals)}}, &resp)
	return resp
}

func errorDetails(diags diag.Diagnostics) string {
	var b strings.Builder
	for _, d := range diags.Errors() {
		b.WriteString(d.Summary() + ": " + d.Detail() + "\n")
	}
	return b.String()
}

func TestHostedCapacityDataSourceSchema(t *testing.T) {
	s := dataSourceSchema(t, NewHostedCapacityDataSource())
	if a := s.Attributes["organization"]; a == nil || !a.IsOptional() {
		t.Error("organization must be Optional")
	}
	for _, k := range []string{"id", "pool_id", "max_concurrent_jobs", "placement_group", "in_flight", "queued", "launchers_online", "queue_reason"} {
		if a := s.Attributes[k]; a == nil || !a.IsComputed() {
			t.Errorf("%s must be Computed", k)
		}
	}
}

func TestHostedCapacityDataSourceMapping(t *testing.T) {
	rec := &seamRecorder{response: `{"data":{"id":"acme","type":"hosted-capacities","attributes":{
"pool-id":"apool-hosted","max-concurrent-jobs":5,"placement-group":"eu-1","in-flight":2,"queued":3,
"launchers-online":4,"queue-reason":""}}}`}
	meta := newSeamClient(t, rec)
	resp := readFrameworkDataSource(t, NewHostedCapacityDataSource(), meta, map[string]tftypes.Value{
		"organization": tftypes.NewValue(tftypes.String, "acme"),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if rec.requests[0] != "GET /api/v2/organizations/acme/hosted-capacity" {
		t.Errorf("request = %s", rec.requests[0])
	}
	get := func(name string, target any) {
		resp.Diagnostics.Append(resp.State.GetAttribute(context.Background(), path.Root(name), target)...)
	}
	var id, poolID, group, reason types.String
	var maxJobs, inFlight, queued, online types.Int64
	get("id", &id)
	get("pool_id", &poolID)
	get("placement_group", &group)
	get("queue_reason", &reason)
	get("max_concurrent_jobs", &maxJobs)
	get("in_flight", &inFlight)
	get("queued", &queued)
	get("launchers_online", &online)
	if id.ValueString() != "acme" || poolID.ValueString() != "apool-hosted" || group.ValueString() != "eu-1" {
		t.Errorf("id %v pool_id %v placement_group %v", id, poolID, group)
	}
	if maxJobs.ValueInt64() != 5 || inFlight.ValueInt64() != 2 || queued.ValueInt64() != 3 || online.ValueInt64() != 4 {
		t.Errorf("max %v in_flight %v queued %v online %v", maxJobs, inFlight, queued, online)
	}
	if !reason.IsNull() {
		t.Errorf("an empty queue_reason read as %v, want null", reason)
	}
}

func TestHostedCapacityDataSourceRefusals(t *testing.T) {
	for status, sentence := range map[int]string{
		http.StatusForbidden: "You are not a member of this organization",
		http.StatusNotFound:  "the organization has no hosted capacity",
	} {
		rec := &seamRecorder{status: status,
			response: `{"errors":[{"status":"` + http.StatusText(status) + `","title":"` + http.StatusText(status) + `","detail":"` + sentence + `"}]}`}
		meta := newSeamClient(t, rec)
		resp := readFrameworkDataSource(t, NewHostedCapacityDataSource(), meta, map[string]tftypes.Value{
			"organization": tftypes.NewValue(tftypes.String, "acme"),
		})
		if !resp.Diagnostics.HasError() {
			t.Errorf("status %d returned no error", status)
			continue
		}
		if got := errorDetails(resp.Diagnostics); !strings.Contains(got, sentence) {
			t.Errorf("status %d error %q does not carry %q", status, got, sentence)
		}
	}
}

// --- acceptance tests ---

func TestAccStackweaverHostedCapacityDataSource_basic(t *testing.T) {
	testAccRunnerPreCheck(t)
	otherToken := testAccRequireEnv(t, "STACKWEAVER_ACC_OTHER_ORG_TOKEN")[0]
	const name = "data.stackweaver_hosted_capacity.test"
	config := `
data "stackweaver_hosted_capacity" "test" {
  organization = "` + testAccOrganization() + `"
}
`
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrSet(name, "max_concurrent_jobs"),
					tfresource.TestCheckResourceAttrSet(name, "launchers_online"),
					tfresource.TestCheckResourceAttrSet(name, "pool_id"),
				),
			},
		},
	})

	// An owner of another organization is refused with the API's sentence.
	t.Setenv("TFE_TOKEN", otherToken)
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccStackweaverPreCheck(t) },
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?i)you\s+are\s+not\s+a\s+member\s+of\s+this\s+organization`),
			},
		},
	})
}
