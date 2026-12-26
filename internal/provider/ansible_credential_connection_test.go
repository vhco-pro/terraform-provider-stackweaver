// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// TestCredentialUpdateSendsOnlyWhatChanged pins what an update sends of a credential's connection
// settings, key and passphrase: nothing that did not change, an empty value for a removed setting, and
// the passphrase only with a new key or a changed version.
func TestCredentialUpdateSendsOnlyWhatChanged(t *testing.T) {
	stored := modelStackweaverAnsibleCredential{
		CredentialType: types.StringValue("ssh"),
		SSHPort:        types.Int64Value(2222), SSHBecomeUser: types.StringValue("app"), BecomeMethod: types.StringValue("su"),
		SSHPrivateKey: types.StringValue("key"), SSHPassphraseVersion: types.Int64Value(1),
	}
	text := func(v string) *string { return &v }
	port := func(v int64) *int64 { return &v }
	for name, tc := range map[string]struct {
		change     func(*modelStackweaverAnsibleCredential)
		passphrase types.String
		want       stackweaver.AnsibleCredentialUpdateOptions
	}{
		"nothing": {passphrase: types.StringValue("phrase")},
		"settings removed": {
			change: func(m *modelStackweaverAnsibleCredential) {
				m.SSHPort, m.SSHBecomeUser, m.BecomeMethod = types.Int64Null(), types.StringNull(), types.StringNull()
			},
			passphrase: types.StringValue("phrase"),
			want:       stackweaver.AnsibleCredentialUpdateOptions{SSHPort: port(0), SSHBecomeUser: text(""), BecomeMethod: text("")},
		},
		"another user": {
			change: func(m *modelStackweaverAnsibleCredential) { m.SSHBecomeUser = types.StringValue("ops") },
			want:   stackweaver.AnsibleCredentialUpdateOptions{SSHBecomeUser: text("ops")},
		},
		"a new key": {
			change:     func(m *modelStackweaverAnsibleCredential) { m.SSHPrivateKey = types.StringValue("new") },
			passphrase: types.StringValue("phrase"),
			want:       stackweaver.AnsibleCredentialUpdateOptions{SSHPrivateKey: text("new"), SSHPassphrase: text("phrase")},
		},
		"a new key without a passphrase": {
			change: func(m *modelStackweaverAnsibleCredential) { m.SSHPrivateKey = types.StringValue("new") },
			want:   stackweaver.AnsibleCredentialUpdateOptions{SSHPrivateKey: text("new"), SSHPassphrase: text("")},
		},
		"a raised version": {
			change:     func(m *modelStackweaverAnsibleCredential) { m.SSHPassphraseVersion = types.Int64Value(2) },
			passphrase: types.StringValue("phrase"),
			want:       stackweaver.AnsibleCredentialUpdateOptions{SSHPassphrase: text("phrase")},
		},
		"the key and version removed": {
			change: func(m *modelStackweaverAnsibleCredential) {
				m.SSHPrivateKey, m.SSHPassphraseVersion = types.StringNull(), types.Int64Null()
			},
		},
		// State an earlier provider wrote holds root and 22 for every type, and the API refuses to clear a
		// setting that a vault credential cannot have.
		"another type with stored defaults": {
			change: func(m *modelStackweaverAnsibleCredential) {
				m.CredentialType = types.StringValue("vault")
				m.SSHPort, m.SSHBecomeUser, m.BecomeMethod = types.Int64Null(), types.StringNull(), types.StringNull()
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			planned := stored
			if tc.change != nil {
				tc.change(&planned)
			}
			var got stackweaver.AnsibleCredentialUpdateOptions
			planned.setConnection(&got, &stored, tc.passphrase)
			equal := func(attribute string, got, want *string) {
				t.Helper()
				if (got == nil) != (want == nil) || got != nil && *got != *want {
					t.Errorf("%s is sent: %v, want %v", attribute, got != nil, want != nil)
				}
			}
			equal("ssh_become_user", got.SSHBecomeUser, tc.want.SSHBecomeUser)
			equal("become_method", got.BecomeMethod, tc.want.BecomeMethod)
			equal("ssh_private_key", got.SSHPrivateKey, tc.want.SSHPrivateKey)
			equal("ssh_passphrase", got.SSHPassphrase, tc.want.SSHPassphrase)
			if (got.SSHPort == nil) != (tc.want.SSHPort == nil) || got.SSHPort != nil && *got.SSHPort != *tc.want.SSHPort {
				t.Errorf("ssh_port = %v, want %v", got.SSHPort, tc.want.SSHPort)
			}
		})
	}
}

// TestCredentialBecomePasswordUpdate pins that removing the become password from a configuration that
// stored it removes it, and that a password Terraform never held is left alone.
func TestCredentialBecomePasswordUpdate(t *testing.T) {
	text := func(v string) *string { return &v }
	none, empty, first, second := types.StringNull(), types.StringValue(""), types.StringValue("first"), types.StringValue("second")
	for name, tc := range map[string]struct {
		planned, stored types.String
		want            *string
	}{
		"never set":             {none, none, nil},
		"empty and never set":   {empty, none, nil},
		"kept":                  {first, first, text("first")},
		"changed":               {second, first, text("second")},
		"removed":               {none, first, text("")},
		"emptied":               {empty, first, text("")},
		"removed a second time": {none, empty, nil},
	} {
		got := becomePasswordUpdate(tc.planned, tc.stored)
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: sent = %v, want sent = %v", name, got != nil, tc.want != nil)
		}
	}
}

// TestCredentialStateUpgradeDropsThePassphrase upgrades the state of a credential that provider 0.17.x
// wrote with its passphrase: everything else stays, and the new attributes are null.
func TestCredentialStateUpgradeDropsThePassphrase(t *testing.T) {
	s := credentialScopeSchema(t)
	resp := &resource.UpgradeStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}}
	upgrade := (&resourceStackweaverAnsibleCredential{}).UpgradeState(t.Context())[0]
	upgrade.StateUpgrader(t.Context(), resource.UpgradeStateRequest{RawState: &tfprotov6.RawState{JSON: []byte(
		`{"id":"c-1","name":"n","credential_type":"ssh","ssh_port":22,"ssh_become_user":"root","ssh_private_key":"key","ssh_passphrase":"phrase","has_ssh_private_key":true}`)}}, resp)
	var got modelStackweaverAnsibleCredential
	resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if !got.SSHPassphrase.IsNull() {
		t.Error("the upgraded state holds the passphrase")
	}
	if got.ID.ValueString() != "c-1" || got.SSHPrivateKey.ValueString() != "key" || got.SSHPort.ValueInt64() != 22 || got.SSHBecomeUser.ValueString() != "root" || !got.HasSSHPrivateKey.ValueBool() {
		t.Errorf("the upgraded state lost a value: %+v", got)
	}
	if !got.BecomeMethod.IsNull() || !got.SSHPassphraseVersion.IsNull() || !got.HasSSHPassphrase.IsNull() {
		t.Errorf("a new attribute is not null: %+v", got)
	}
}
