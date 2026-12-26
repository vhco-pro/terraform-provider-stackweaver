// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const inventoryTypeName = "stackweaver_ansible_inventory"

func inventoryFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// inventoryStateV0230 is the instance in the state file that provider 0.23.0 wrote for a VCS inventory on
// the Stackweaver release before the kebab-case names.
func inventoryStateV0230(t *testing.T) (version int64, attributes []byte) {
	t.Helper()
	var state struct {
		Resources []struct {
			Instances []struct {
				SchemaVersion int64           `json:"schema_version"`
				Attributes    json.RawMessage `json:"attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(inventoryFixture(t, "ansible_inventory_vcs_v0.23.0.tfstate.json"), &state); err != nil {
		t.Fatal(err)
	}
	instance := state.Resources[0].Instances[0]
	return instance.SchemaVersion, instance.Attributes
}

// inventoryConfigV0230 is the configuration behind inventoryStateV0230.
var inventoryConfigV0230 = map[string]string{
	"organization": "demo", "name": "from-repo", "type": "vcs",
	"vcs_connection_id": "56505b51-5fea-4b79-9b9a-8d4c4c2d1e47",
	"vcs_repository":    "acme/inventories",
	"vcs_branch":        "production",
	"inventory_path":    "sites/production.yml",
}

// TestInventoryUpgradeFromV0230 upgrades both sides of a VCS inventory: the state is the one provider
// 0.23.0 wrote, and the answer is the one Stackweaver gives for that inventory after its own upgrade. The
// first plan changes nothing.
func TestInventoryUpgradeFromV0230(t *testing.T) {
	p := newResourceProtocol(t, inventoryTypeName, string(inventoryFixture(t, "ansible_inventory_vcs_answer.json")))
	state := p.refresh(inventoryStateV0230(t))
	for name, want := range inventoryConfigV0230 {
		if !state[name].Equal(tftypes.NewValue(tftypes.String, want)) {
			t.Errorf("%s after the upgrade = %s, want %q", name, state[name], want)
		}
	}
	planned := p.plan(p.full(inventoryConfigV0230), state)
	p.diagnostics(planned.Diagnostics)
	if len(planned.RequiresReplace) != 0 {
		t.Errorf("the plan replaces the inventory for %v", planned.RequiresReplace)
	}
	for name, v := range p.value(planned.PlannedState) {
		if !v.Equal(state[name]) {
			t.Errorf("the plan changes %s from %s to %s", name, state[name], v)
		}
	}
}

// inventoryAnswer is an API answer for an inventory of type typ with the given further attributes.
func inventoryAnswer(typ, attributes string) string {
	return `{"data":{"id":"c36d3bfb-d2e9-4af8-9949-51fa067e559d","type":"ansible-inventories","attributes":{"name":"from-repo","description":"","source":"","variables":{},"source-vars":"","constructed-limit":"","constructed-cache-timeout":0,"inventory-type":"` + typ +
		`","identity-binding-id":null,"update-on-launch":false,"update-cache-timeout":0,"require-refresh":false` + attributes +
		`},"relationships":{"project":{"data":null},"credential":{"data":null}}}}`
}

// TestInventoryUpdateChecksTheSource changes the source of an inventory on an API that does not store it
// as sent. The apply fails, and the state keeps what it held.
func TestInventoryUpdateChecksTheSource(t *testing.T) {
	const connection = "7f0b8f0e-1111-4222-8333-444455556666"
	for name, tc := range map[string]struct {
		change map[string]string
		answer string
		want   string // part of the error; empty for a successful apply
	}{
		"stored": {
			map[string]string{"vcs_connection_id": strings.ToUpper(connection), "inventory_path": "b.yml"},
			`,"vcs-connection-id":"` + connection + `","vcs-repository":"acme/inventories","vcs-branch":"production","inventory-path":"b.yml"`, "",
		},
		"older API, the connection alone": {
			map[string]string{"vcs_connection_id": connection}, `,"vcs_branch":"main"`, "vcs_connection_id",
		},
		"older API, the path removed": {
			map[string]string{"inventory_path": ""}, `,"vcs_branch":"main","inventory_path":"sites/production.yml"`, "inventory_path",
		},
		"nothing answered": {
			map[string]string{"vcs_repository": "acme/other"}, ``, "vcs_repository",
		},
		"another path answered": {
			map[string]string{"inventory_path": "b.yml"},
			`,"vcs-connection-id":"56505b51-5fea-4b79-9b9a-8d4c4c2d1e47","vcs-repository":"acme/inventories","vcs-branch":"production","inventory-path":"c.yml"`, "c.yml",
		},
		// An unsent value that another writer changed does not fail the apply.
		"another writer's repository": {
			map[string]string{"inventory_path": "b.yml"},
			`,"vcs-connection-id":"56505b51-5fea-4b79-9b9a-8d4c4c2d1e47","vcs-repository":"acme/other","vcs-branch":"production","inventory-path":"b.yml"`, "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newResourceProtocol(t, inventoryTypeName, string(inventoryFixture(t, "ansible_inventory_vcs_answer.json")))
			state := p.refresh(inventoryStateV0230(t))
			changed := maps.Clone(inventoryConfigV0230)
			maps.Copy(changed, tc.change)
			config := p.full(changed)
			planned := p.plan(config, state)
			p.diagnostics(planned.Diagnostics)
			p.answer = inventoryAnswer("vcs", tc.answer)
			applied := p.apply(config, state, planned.PlannedState)
			msg := protocolError(applied.Diagnostics)
			stored := p.value(applied.NewState)
			for attribute, want := range tc.change {
				if tc.want == "" && !stored[attribute].Equal(tftypes.NewValue(tftypes.String, want)) {
					t.Errorf("%s in state = %s, want %q", attribute, stored[attribute], want)
				}
				if tc.want != "" && !stored[attribute].Equal(state[attribute]) {
					t.Errorf("%s in state = %s after a failed apply, want the earlier %s", attribute, stored[attribute], state[attribute])
				}
			}
			if (msg == "") != (tc.want == "") || !strings.Contains(msg, tc.want) {
				t.Errorf("error = %q, want one with %q", msg, tc.want)
			}
		})
	}
}

// TestInventoryEmptyConnection sets vcs_connection_id = "" on an inventory that has a connection. Stackweaver
// detaches it from any inventory but a VCS one, for which the plan fails, or the apply before any request
// when the value is known only then.
func TestInventoryEmptyConnection(t *testing.T) {
	const refusal = "cannot detach"
	state := func(p *resourceProtocol, typ string) map[string]tftypes.Value {
		version, attributes := inventoryStateV0230(t)
		p.answer = strings.Replace(p.answer, `"inventory-type": "vcs"`, `"inventory-type": "`+typ+`"`, 1)
		return p.refresh(version, []byte(strings.Replace(string(attributes), `"type": "vcs"`, `"type": "`+typ+`"`, 1)))
	}
	config := func(p *resourceProtocol, typ, connection string) map[string]tftypes.Value {
		c := maps.Clone(inventoryConfigV0230)
		c["type"], c["vcs_connection_id"] = typ, connection
		return p.full(c)
	}
	answer := string(inventoryFixture(t, "ansible_inventory_vcs_answer.json"))

	t.Run("vcs", func(t *testing.T) {
		p := newResourceProtocol(t, inventoryTypeName, answer)
		msg := protocolError(p.plan(config(p, "vcs", ""), state(p, "vcs")).Diagnostics)
		if !strings.Contains(msg, "vcs_connection_id") || !strings.Contains(msg, refusal) {
			t.Errorf("plan error = %q, want a refusal of vcs_connection_id", msg)
		}
	})
	t.Run("vcs, left out", func(t *testing.T) {
		p := newResourceProtocol(t, inventoryTypeName, answer)
		c, prior := config(p, "vcs", ""), state(p, "vcs")
		c["vcs_connection_id"] = tftypes.NewValue(tftypes.String, nil)
		planned := p.plan(c, prior)
		p.diagnostics(planned.Diagnostics)
		if got := p.value(planned.PlannedState)["vcs_connection_id"]; !got.Equal(prior["vcs_connection_id"]) {
			t.Errorf("planned connection = %s, want the stored one", got)
		}
	})
	t.Run("vcs, replaced", func(t *testing.T) {
		p := newResourceProtocol(t, inventoryTypeName, answer)
		c := config(p, "vcs", "")
		c["organization"] = tftypes.NewValue(tftypes.String, "other")
		p.diagnostics(p.plan(c, state(p, "vcs")).Diagnostics)
	})
	t.Run("vcs, known at apply", func(t *testing.T) {
		p := newResourceProtocol(t, inventoryTypeName, answer)
		c, prior := config(p, "vcs", ""), state(p, "vcs")
		unknown := maps.Clone(c)
		unknown["vcs_connection_id"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
		planned := p.plan(unknown, prior)
		p.diagnostics(planned.Diagnostics)
		final := p.value(planned.PlannedState)
		final["vcs_connection_id"] = c["vcs_connection_id"]
		msg := protocolError(p.apply(c, prior, p.dynamic(p.object, tftypes.NewValue(p.object, final))).Diagnostics)
		if !strings.Contains(msg, refusal) || p.writes != 0 {
			t.Errorf("apply error = %q after %d writes, want a refusal before any", msg, p.writes)
		}
	})
	t.Run("static", func(t *testing.T) {
		p := newResourceProtocol(t, inventoryTypeName, answer)
		c, prior := config(p, "static", ""), state(p, "static")
		planned := p.plan(c, prior)
		p.diagnostics(planned.Diagnostics)
		p.answer = inventoryAnswer("static", `,"vcs-repository":"acme/inventories","vcs-branch":"production","inventory-path":"sites/production.yml"`)
		p.diagnostics(p.apply(c, prior, planned.PlannedState).Diagnostics)
		if p.writes != 1 {
			t.Errorf("%d writes, want 1", p.writes)
		}
		// An API that keeps the connection must not pass for one that removed it.
		p.answer = strings.Replace(answer, `"inventory-type": "vcs"`, `"inventory-type": "static"`, 1)
		if msg := protocolError(p.apply(c, prior, planned.PlannedState).Diagnostics); !strings.Contains(msg, "vcs_connection_id") {
			t.Errorf("error = %q for a connection that is still there, want one", msg)
		}
	})
}
