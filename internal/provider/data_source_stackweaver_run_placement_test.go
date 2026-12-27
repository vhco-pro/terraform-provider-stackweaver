// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestRunPlacementDataSourceRead(t *testing.T) {
	body := `{"data":{"id":"run-1","type":"placements","attributes":` + workItemTestPlacementNulls + `}}`
	lock := `{"data":{"id":"run-1","type":"provider-locks","attributes":{"mode":"readonly","level":"project","lock-file-sha256":"aa","lock-file-present":true,"plan":{"covered":false,"providers":[{"source-address":"registry.opentofu.org/hashicorp/random","version":"3.9.1","hashes":["h1:x"],"installed":true,"configured-source":"registry","in-committed-lock":false}]},"apply":null}}}`
	lockStatus := 200
	c, api := newPlatformDataTestClient(t, func(r *http.Request) (int, string) {
		if strings.HasSuffix(r.URL.Path, "/provider-lock") {
			return lockStatus, lock
		}
		return 200, body
	})
	ds := NewRunPlacementDataSource()
	config := map[string]tftypes.Value{"run_id": tftypes.NewValue(tftypes.String, "run-1")}

	st, diags := platformDataSourceRead(t, ds, c, config)
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := api.seen(); len(got) != 2 || got[0] != "GET /api/v2/runs/run-1/placement" || got[1] != "GET /api/v2/runs/run-1/provider-lock" {
		t.Fatalf("requests = %v", got)
	}
	record := path.Root("provider_lock")
	if v := platformStateValue[types.String](t, st, record.AtName("mode")); v.ValueString() != "readonly" {
		t.Errorf("provider_lock.mode = %s", v)
	}
	if v := platformStateValue[types.Bool](t, st, record.AtName("plan").AtName("covered")); v.IsNull() || v.ValueBool() {
		t.Errorf("provider_lock.plan.covered = %s, want false", v)
	}
	if v := platformStateValue[types.String](t, st, record.AtName("plan").AtName("providers").AtListIndex(0).AtName("version")); v.ValueString() != "3.9.1" {
		t.Errorf("provider_lock.plan.providers[0].version = %s", v)
	}
	if v := platformStateValue[types.Object](t, st, record.AtName("apply")); !v.IsNull() {
		t.Errorf("provider_lock.apply = %s, want null before the apply reported", v)
	}
	for name, want := range map[string]string{
		"run_id": "run-1", "driver": "container", "placement_id": "ctr-1", "image": "ghcr.io/acme/ansible:1",
		"image_digest": "sha256:aa", "image_level": "platform", "node": "", "queue_reason": "",
	} {
		if v := platformStateValue[types.String](t, st, path.Root(name)); v.IsNull() || v.ValueString() != want {
			t.Errorf("%s = %s, want %q", name, v, want)
		}
	}
	if v := platformStateValue[types.Int64](t, st, path.Root("attempt")); v.ValueInt64() != 1 {
		t.Errorf("attempt = %s", v)
	}
	if v := platformStateValue[types.String](t, st, path.Root("identity_binding_id")); !v.IsNull() {
		t.Errorf("identity_binding_id = %s, want null", v)
	}
	for _, name := range []string{"queue_cap", "queue_in_flight", "queue_position"} {
		if v := platformStateValue[types.Int64](t, st, path.Root(name)); !v.IsNull() {
			t.Errorf("%s = %s, want null, never 0", name, v)
		}
	}

	// A run without a record answers 404, as does a server without the route.
	lockStatus, lock = 404, `{"errors":[{"status":"404","title":"Not Found"}]}`
	body = `{"data":{"id":"run-1","type":"placements","attributes":` + workItemTestPlacementQueued + `}}`
	st, diags = platformDataSourceRead(t, ds, c, config)
	if diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if v := platformStateValue[types.Int64](t, st, path.Root("queue_cap")); v.IsNull() || v.ValueInt64() != 0 {
		t.Errorf("queue_cap = %s, want 0 (unlimited)", v)
	}
	if v := platformStateValue[types.Object](t, st, record); !v.IsNull() {
		t.Errorf("provider_lock = %s, want null without a record", v)
	}
	if v := platformStateValue[types.Int64](t, st, path.Root("queue_in_flight")); v.ValueInt64() != 3 {
		t.Errorf("queue_in_flight = %s", v)
	}
	if v := platformStateValue[types.String](t, st, path.Root("identity_binding_id")); v.ValueString() != "ib-1" {
		t.Errorf("identity_binding_id = %s", v)
	}
}

func TestRunPlacementDataSourceSchema(t *testing.T) {
	s := platformDataSourceSchema(t, NewRunPlacementDataSource())
	for _, k := range []string{"id", "run_id", "attempt", "driver", "placement_id", "image", "image_digest", "image_level", "identity_binding_id", "node", "queue_reason", "queue_cap", "queue_in_flight", "queue_position", "provider_lock"} {
		if _, ok := s.Attributes[k]; !ok {
			t.Errorf("the schema has no %q attribute", k)
		}
	}
}

// platformAccRunFinished reports whether a run status is final.
func platformAccRunFinished(status string) bool {
	switch status {
	case "applied", "planned_and_finished", "errored", "canceled", "force_canceled", "discarded":
		return true
	}
	return false
}

// platformAccConfigArchive returns a gzipped tar of one main.tf with a single output, which
// OpenTofu plans and applies without a provider.
func platformAccConfigArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content := []byte("output \"placement\" {\n  value = \"ok\"\n}\n")
	if err := tw.WriteHeader(&tar.Header{Name: "main.tf", Mode: 0o644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// platformAccUpload sends archive to the configuration version's upload URL, through
// TFE_HOSTNAME whatever host the URL names, since the slot's API may announce its own address.
func platformAccUpload(t *testing.T, uploadURL string, archive []byte) {
	t.Helper()
	u, err := url.Parse(uploadURL)
	if err != nil {
		t.Fatalf("parsing the upload URL %q: %v", uploadURL, err)
	}
	target := "https://" + strings.TrimSpace(os.Getenv("TFE_HOSTNAME")) + u.RequestURI()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv("TFE_TOKEN"))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("uploading the configuration: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("uploading the configuration: status %d: %s", resp.StatusCode, raw)
	}
}

// platformAccRun creates an auto-apply workspace, uploads a one-output configuration, starts a
// run and waits until the launcher finishes it, and returns the run id. The workspace is deleted
// at the end of the test.
func platformAccRun(t *testing.T, org string) string {
	t.Helper()
	ws := testAccCreate(t, "/organizations/"+org+"/workspaces", "workspaces",
		map[string]any{"name": testAccName("placement"), "auto-apply": true}, nil, "/workspaces/%s")
	cv := testAccAPI(t, http.MethodPost, "/workspaces/"+ws+"/configuration-versions",
		map[string]any{"data": map[string]any{"type": "configuration-versions", "attributes": map[string]any{"auto-queue-runs": false}}})
	cvID := testAccDataString(cv, "id")
	uploadURL, _ := testAccAttribute(cv, "upload-url").(string)
	if cvID == "" || uploadURL == "" {
		t.Fatalf("the configuration version has no id or upload URL: %v", cv)
	}
	platformAccUpload(t, uploadURL, platformAccConfigArchive(t))
	platformAccWaitFor(t, "the configuration to be uploaded", 2*time.Minute, func() bool {
		status, _ := testAccAttribute(testAccAPI(t, http.MethodGet, "/configuration-versions/"+cvID, nil), "status").(string)
		return status == "uploaded"
	})

	// The run asks for auto-apply itself: Stackweaver applies a workspace's auto-apply only to
	// VCS-triggered runs, so a run created through the API would otherwise wait at planned.
	run := testAccAPI(t, http.MethodPost, "/runs", map[string]any{"data": map[string]any{
		"type":       "runs",
		"attributes": map[string]any{"auto-apply": true},
		"relationships": map[string]any{
			"workspace":             map[string]any{"data": map[string]any{"type": "workspaces", "id": ws}},
			"configuration-version": map[string]any{"data": map[string]any{"type": "configuration-versions", "id": cvID}},
		},
	}})
	runID := testAccDataString(run, "id")
	if runID == "" {
		t.Fatalf("POST /runs returned no id: %v", run)
	}
	platformAccWaitFor(t, "the run to finish", 10*time.Minute, func() bool {
		status, _ := testAccAttribute(testAccAPI(t, http.MethodGet, "/runs/"+runID, nil), "status").(string)
		return platformAccRunFinished(status)
	})
	return runID
}

// TestAccStackweaverRunPlacementDataSource_basic proves the run half of AC-06 on a slot with a
// launcher: after an OpenTofu run finishes, stackweaver_run_placement reads its placement with a
// driver, matching the API.
func TestAccStackweaverRunPlacementDataSource_basic(t *testing.T) {
	org := testAccPlatformPreCheck(t, "STACKWEAVER_ACC_ORGANIZATION")[0]
	runID := platformAccRun(t, org)
	addr := "data.stackweaver_run_placement.test"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
data "stackweaver_run_placement" "test" {
  run_id = %q
}
`, runID),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(addr, "run_id", runID),
					tfresource.TestCheckResourceAttrSet(addr, "driver"),
					func(s *terraform.State) error {
						out := testAccAPI(t, http.MethodGet, "/runs/"+runID+"/placement", nil)
						driver, _ := testAccAttribute(out, "driver").(string)
						if driver == "" {
							return fmt.Errorf("the API reports no driver for run %s", runID)
						}
						return tfresource.TestCheckResourceAttr(addr, "driver", driver)(s)
					},
				),
			},
		},
	})
}
