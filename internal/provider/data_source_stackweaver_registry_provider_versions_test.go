// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestRegistryProviderVersionsDataSourceRegistrationAndSchema(t *testing.T) {
	ds := frameworkDataSourceTypeNames(t)
	if !ds["stackweaver_registry_provider_versions"] {
		t.Fatal("stackweaver_registry_provider_versions is not registered")
	}
	if ds["tfe_registry_provider_versions"] {
		t.Fatal("tfe_registry_provider_versions must not be registered")
	}
	s := platformDataSourceSchema(t, NewRegistryProviderVersionsDataSource())
	if a := s.Attributes["name"]; a == nil || !a.IsRequired() {
		t.Error("name must be Required")
	}
	for _, k := range []string{"organization", "registry_name", "namespace"} {
		if a := s.Attributes[k]; a == nil || !a.IsOptional() || !a.IsComputed() {
			t.Errorf("%s must be Optional and Computed", k)
		}
	}
	versions, ok := s.Attributes["versions"].(dsschema.ListNestedAttribute)
	if !ok || !versions.IsComputed() {
		t.Fatal("versions must be a Computed ListNestedAttribute")
	}
	for _, k := range []string{"id", "version", "key_id", "protocols", "shasums_uploaded", "shasums_sig_uploaded", "size_bytes", "created_at", "updated_at"} {
		if _, ok := versions.NestedObject.Attributes[k]; !ok {
			t.Errorf("versions element missing attribute %q", k)
		}
	}
}

func TestRegistryProviderVersionsDataSourceValidateConfig(t *testing.T) {
	ds := NewRegistryProviderVersionsDataSource().(datasource.DataSourceWithValidateConfig)
	s := platformDataSourceSchema(t, NewRegistryProviderVersionsDataSource())
	ty := s.Type().TerraformType(context.Background()).(tftypes.Object)
	validate := func(vals map[string]tftypes.Value) datasource.ValidateConfigResponse {
		attrs := map[string]tftypes.Value{}
		for name, at := range ty.AttributeTypes {
			if v, ok := vals[name]; ok {
				attrs[name] = v
			} else {
				attrs[name] = tftypes.NewValue(at, nil)
			}
		}
		var resp datasource.ValidateConfigResponse
		ds.ValidateConfig(context.Background(), datasource.ValidateConfigRequest{
			Config: tfsdk.Config{Schema: s, Raw: tftypes.NewValue(ty, attrs)},
		}, &resp)
		return resp
	}

	if resp := validate(map[string]tftypes.Value{
		"name":          tftypes.NewValue(tftypes.String, "aws"),
		"registry_name": tftypes.NewValue(tftypes.String, "public"),
	}); !resp.Diagnostics.HasError() {
		t.Error("public without namespace should fail validation")
	}
	if resp := validate(map[string]tftypes.Value{
		"name":      tftypes.NewValue(tftypes.String, "demo"),
		"namespace": tftypes.NewValue(tftypes.String, "acme"),
	}); !resp.Diagnostics.HasError() {
		t.Error("private (omitted) with namespace should fail validation")
	}
	if resp := validate(map[string]tftypes.Value{
		"name":          tftypes.NewValue(tftypes.String, "aws"),
		"registry_name": tftypes.NewValue(tftypes.String, "public"),
		"namespace":     tftypes.NewValue(tftypes.String, "hashicorp"),
	}); resp.Diagnostics.HasError() {
		t.Errorf("valid public config failed validation: %v", resp.Diagnostics)
	}
}

func TestRegistryProviderVersionsDataSourceRead(t *testing.T) {
	c, api := newPlatformDataTestClient(t, func(r *http.Request) (int, string) {
		if r.URL.Query().Get("page[number]") == "2" {
			return 200, `{"data":[{"id":"v-2","type":"registry-provider-versions","attributes":{
  "version":"1.1.0","key-id":"KEY2","protocols":["6.0"],"shasums-uploaded":true,"shasums-sig-uploaded":false,
  "size-bytes":2048,"created-at":"2026-12-21T00:00:00Z","updated-at":"2026-12-21T00:00:00Z"}}],
  "meta":{"pagination":{"current-page":2,"page-size":100,"prev-page":1,"next-page":null,"total-pages":2,"total-count":2}}}`
		}
		return 200, `{"data":[{"id":"v-1","type":"registry-provider-versions","attributes":{
  "version":"1.0.0","key-id":"KEY1","protocols":["5.0","6.0"],"shasums-uploaded":true,"shasums-sig-uploaded":true,
  "size-bytes":1024,"created-at":"2026-12-20T00:00:00Z","updated-at":"2026-12-20T00:00:00Z"}}],
  "meta":{"pagination":{"current-page":1,"page-size":100,"prev-page":null,"next-page":2,"total-pages":2,"total-count":2}}}`
	})
	meta := ConfiguredClient{Stackweaver: c, Organization: "acme"}

	resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
		"name": tftypes.NewValue(tftypes.String, "demo"),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	wantReqs := []string{
		"GET /api/v2/organizations/acme/registry-providers/private/acme/demo/versions?page%5Bnumber%5D=1&page%5Bsize%5D=100",
		"GET /api/v2/organizations/acme/registry-providers/private/acme/demo/versions?page%5Bnumber%5D=2&page%5Bsize%5D=100",
	}
	if got := api.seen(); strings.Join(got, "\n") != strings.Join(wantReqs, "\n") {
		t.Fatalf("requests =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantReqs, "\n"))
	}

	ctx := context.Background()
	var id, org, reg, ns types.String
	var versions types.List
	resp.State.GetAttribute(ctx, path.Root("id"), &id)
	resp.State.GetAttribute(ctx, path.Root("organization"), &org)
	resp.State.GetAttribute(ctx, path.Root("registry_name"), &reg)
	resp.State.GetAttribute(ctx, path.Root("namespace"), &ns)
	resp.State.GetAttribute(ctx, path.Root("versions"), &versions)
	if id.ValueString() != "acme/private/acme/demo" || org.ValueString() != "acme" || reg.ValueString() != "private" || ns.ValueString() != "acme" {
		t.Errorf("identity = %v %v %v %v", id, org, reg, ns)
	}
	if len(versions.Elements()) != 2 {
		t.Fatalf("got %d versions, want 2", len(versions.Elements()))
	}
	var v0Ver types.String
	var v0Size, v1Size types.Int64
	resp.State.GetAttribute(ctx, path.Root("versions").AtListIndex(0).AtName("version"), &v0Ver)
	resp.State.GetAttribute(ctx, path.Root("versions").AtListIndex(0).AtName("size_bytes"), &v0Size)
	resp.State.GetAttribute(ctx, path.Root("versions").AtListIndex(1).AtName("size_bytes"), &v1Size)
	if v0Ver.ValueString() != "1.0.0" || v0Size.ValueInt64() != 1024 || v1Size.ValueInt64() != 2048 {
		t.Errorf("v0=(%v, %v) v1_size=%v", v0Ver, v0Size, v1Size)
	}
}

func TestRegistryProviderVersionsDataSourceSizeBytesMissingNullAndZero(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sizeAttr string
		wantNull bool
	}{
		{"missing", "", true},
		{"null", `,"size-bytes":null`, true},
		{"zero", `,"size-bytes":0`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return 200, `{"data":[{"id":"v-1","type":"registry-provider-versions","attributes":{
  "version":"1.0.0","key-id":"KEY1","protocols":["5.0"],"shasums-uploaded":true,"shasums-sig-uploaded":true` + tc.sizeAttr + `,
  "created-at":"2026-12-20T00:00:00Z","updated-at":"2026-12-20T00:00:00Z"}}],
  "meta":{"pagination":{"current-page":1,"page-size":100,"prev-page":null,"next-page":null,"total-pages":1,"total-count":1}}}`
			})
			meta := ConfiguredClient{Stackweaver: c, Organization: "acme"}
			resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
				"name": tftypes.NewValue(tftypes.String, "demo"),
			})
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}
			var size types.Int64
			resp.State.GetAttribute(context.Background(), path.Root("versions").AtListIndex(0).AtName("size_bytes"), &size)
			if tc.wantNull {
				if !size.IsNull() {
					t.Errorf("size_bytes = %v, want null", size)
				}
			} else {
				if size.IsNull() || size.ValueInt64() != 0 {
					t.Errorf("size_bytes = %v, want known 0", size)
				}
			}
		})
	}
}

func TestRegistryProviderVersionsDataSourceRejectsBlankAndUnknownOrg(t *testing.T) {
	for _, tc := range []struct {
		name string
		val  tftypes.Value
	}{
		{"empty", tftypes.NewValue(tftypes.String, "")},
		{"whitespace", tftypes.NewValue(tftypes.String, "   ")},
		{"unknown", tftypes.NewValue(tftypes.String, tftypes.UnknownValue)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, api := newPlatformDataTestClient(t, func(*http.Request) (int, string) {
				return 200, `{"data":[],"meta":{"pagination":{"current-page":1,"page-size":100,"prev-page":null,"next-page":null,"total-pages":1,"total-count":0}}}`
			})
			meta := ConfiguredClient{Stackweaver: c, Organization: "default-org"}
			resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
				"organization": tc.val,
				"name":         tftypes.NewValue(tftypes.String, "demo"),
			})
			if !resp.Diagnostics.HasError() {
				t.Fatalf("%s organization succeeded with state %v, want attribute error", tc.name, resp.State.Raw)
			}
			foundOrgPath := false
			for _, d := range resp.Diagnostics.Errors() {
				if p, ok := d.(diag.DiagnosticWithPath); ok && p.Path().Equal(path.Root("organization")) {
					foundOrgPath = true
				}
			}
			if !foundOrgPath {
				t.Errorf("%s organization error %v is not an attribute diagnostic on organization", tc.name, resp.Diagnostics)
			}
			if got := api.seen(); len(got) != 0 {
				t.Errorf("%s organization queried API: %v", tc.name, got)
			}
		})
	}
}

func TestRegistryProviderVersionsDataSourceRefusals(t *testing.T) {
	for status, detail := range map[int]string{
		http.StatusForbidden:           "You are not a member of this organization",
		http.StatusNotFound:            "Registry provider not found",
		http.StatusConflict:            "Provider is being deleted",
		http.StatusUnprocessableEntity: "Invalid provider name",
	} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			rec := &seamRecorder{status: status,
				response: fmt.Sprintf(`{"errors":[{"status":"%d","title":"%s","detail":%q}]}`, status, http.StatusText(status), detail)}
			meta := newSeamClient(t, rec)
			resp := readFrameworkDataSource(t, NewRegistryProviderVersionsDataSource(), meta, map[string]tftypes.Value{
				"organization": tftypes.NewValue(tftypes.String, "acme"),
				"name":         tftypes.NewValue(tftypes.String, "demo"),
			})
			if !resp.Diagnostics.HasError() {
				t.Fatalf("status %d returned no error", status)
			}
			if got := errorDetails(resp.Diagnostics); !strings.Contains(got, detail) {
				t.Errorf("status %d error %q does not contain %q", status, got, detail)
			}
		})
	}
}

// --- acceptance tests ---

func TestAccStackweaverRegistryProviderVersionsAndStorage(t *testing.T) {
	testAccPlatformPreCheck(t)
	deploymentLimit := testAccRegistryDeploymentLimit(t, os.Getenv("TFE_TOKEN"))
	org := testAccName("registry")
	const name = "example"
	const version = "1.0.0"
	const versionsAddr = "data.stackweaver_registry_provider_versions.test"
	const storageAddr = "data.stackweaver_registry_storage.test"

	signer, err := openpgp.NewEntity("Registry test", "", levelAccEmail, nil)
	if err != nil {
		t.Fatal(err)
	}
	var publicKey bytes.Buffer
	armored, err := armor.Encode(&publicKey, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := signer.Serialize(armored); err != nil {
		t.Fatal(err)
	}
	if err := armored.Close(); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(`
resource "stackweaver_organization" "test" {
  name  = %[1]q
  email = %[2]q
}

resource "stackweaver_registry_gpg_key" "test" {
  organization = stackweaver_organization.test.name
  ascii_armor  = %[3]q
}

resource "stackweaver_registry_provider" "test" {
  organization = stackweaver_organization.test.name
  name         = %[4]q
}

data "stackweaver_registry_provider_versions" "test" {
  organization = stackweaver_registry_provider.test.organization
  name         = stackweaver_registry_provider.test.name
  depends_on   = [stackweaver_registry_provider.test]
}

data "stackweaver_registry_storage" "test" {
  organization = stackweaver_organization.test.name
  depends_on   = [stackweaver_organization.test]
}
`, org, levelAccEmail, publicKey.String(), name)

	checkStorage := func(usedBytes string) tfresource.TestCheckFunc {
		return tfresource.ComposeAggregateTestCheckFunc(
			tfresource.TestCheckResourceAttr(storageAddr, "organization", org),
			tfresource.TestCheckResourceAttr(storageAddr, "used_bytes", usedBytes),
			tfresource.TestCheckResourceAttr(storageAddr, "removing_bytes", "0"),
			tfresource.TestCheckResourceAttr(storageAddr, "limit_bytes", fmt.Sprint(deploymentLimit)),
			tfresource.TestCheckResourceAttr(storageAddr, "limit_level", "deployment"),
		)
	}
	var publishedBytes int
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccStackweaverProviders(),
		Steps: []tfresource.TestStep{
			{
				Config: config,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(versionsAddr, "organization", org),
					tfresource.TestCheckResourceAttr(versionsAddr, "registry_name", "private"),
					tfresource.TestCheckResourceAttr(versionsAddr, "namespace", org),
					tfresource.TestCheckResourceAttr(versionsAddr, "name", name),
					tfresource.TestCheckResourceAttr(versionsAddr, "versions.#", "0"),
					checkStorage("0"),
				),
			},
			{
				PreConfig: func() {
					publishedBytes = testAccPublishRegistryProvider(t, org, name, version, signer)
				},
				Config: config,
				Check: func(s *terraform.State) error {
					size := fmt.Sprint(publishedBytes)
					return tfresource.ComposeAggregateTestCheckFunc(
						tfresource.TestCheckResourceAttr(versionsAddr, "versions.#", "1"),
						tfresource.TestCheckResourceAttr(versionsAddr, "versions.0.version", version),
						tfresource.TestCheckResourceAttr(versionsAddr, "versions.0.size_bytes", size),
						checkStorage(size),
					)(s)
				},
			},
		},
	})
}

// testAccPublishRegistryProvider uploads a signed fixture and returns the total size of its files.
func testAccPublishRegistryProvider(t *testing.T, org, name, version string, signer *openpgp.Entity) int {
	t.Helper()
	const targetOS, arch = "linux", "amd64"
	base := "terraform-provider-" + name + "_" + version
	filename := base + "_" + targetOS + "_" + arch + ".zip"

	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	header := &zip.FileHeader{Name: base}
	header.SetMode(0o755)
	entry, err := zw.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("#!/bin/sh\nexit 0\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	checksums := fmt.Sprintf("%x  %s\n", sha256.Sum256(archive.Bytes()), filename)
	var signature bytes.Buffer
	if err := openpgp.DetachSign(&signature, signer, strings.NewReader(checksums), nil); err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for name, value := range map[string]string{
		"os": targetOS, "arch": arch, "protocols": "6.0", "key_id": signer.PrimaryKey.KeyIdString(),
	} {
		if err := form.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	checksumFile := base + "_SHA256SUMS"
	for _, file := range []struct {
		field, name string
		body        []byte
	}{
		{"file", filename, archive.Bytes()},
		{"shasums", checksumFile, []byte(checksums)},
		{"shasums_sig", checksumFile + ".sig", signature.Bytes()},
	} {
		part, err := form.CreateFormFile(file.field, file.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(file.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	route := fmt.Sprintf("/api/v2/organizations/%s/registry-providers/private/%s/%s/versions/%s/platforms", org, org, name, version)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+strings.TrimSpace(os.Getenv("TFE_HOSTNAME"))+route, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv("TFE_TOKEN"))
	req.Header.Set("Accept", "application/vnd.api+json")
	req.Header.Set("Content-Type", form.FormDataContentType())
	client := &http.Client{Timeout: time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("publishing acceptance provider: expected HTTP 201, got %d", resp.StatusCode)
	}
	return archive.Len() + len(checksums) + signature.Len()
}
