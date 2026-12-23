// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-provider-tfe/internal/client"
)

// TestProviderTokenIsSensitive reads the provider block's schema the way Terraform does, from the
// server that muxes the SDK and the framework provider. The mux refuses two schemas that differ, so
// this also pins that both mark the token.
func TestProviderTokenIsSensitive(t *testing.T) {
	server, err := testAccMuxedProviders["tfe"]()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("provider schema: %s: %s", d.Summary, d.Detail)
		}
	}
	for _, a := range resp.Provider.Block.Attributes {
		if a.Name == "token" {
			if !a.Sensitive {
				t.Error("the provider's token argument is not sensitive")
			}
			return
		}
	}
	t.Fatal("the provider block has no token argument")
}

// TestDefaultHostnameIsOnAnOwnedDomain pins that a configuration that names no host never sends its
// token to a domain the project does not own.
func TestDefaultHostnameIsOnAnOwnedDomain(t *testing.T) {
	if !strings.HasSuffix(client.DefaultHostname, ".stackweaver.sh") {
		t.Errorf("DefaultHostname = %q, want a host under stackweaver.sh", client.DefaultHostname)
	}
	if !strings.Contains(descriptions["hostname"], client.DefaultHostname) {
		t.Errorf("the hostname description %q does not name the default %q", descriptions["hostname"], client.DefaultHostname)
	}
}
