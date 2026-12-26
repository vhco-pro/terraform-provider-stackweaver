// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// resourceProtocol drives one resource type through the provider protocol, as Terraform does, in front of a
// server that answers every API request with answer.
type resourceProtocol struct {
	t      *testing.T
	name   string
	server tfprotov6.ProviderServer
	schema *tfprotov6.Schema
	object tftypes.Object
	answer string
	// writes counts the requests that were not a read.
	writes int
}

func newResourceProtocol(t *testing.T, name, answer string) *resourceProtocol {
	t.Helper()
	p := &resourceProtocol{t: t, name: name, answer: answer}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/terraform.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tfe.v2":"/api/v2/","tfe.v2.1":"/api/v2/","tfe.v2.2":"/api/v2/"}`)
	})
	mux.HandleFunc("/api/v2/ping", func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("TFP-API-Version", "2.5") })
	mux.HandleFunc("/api/v2/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			p.writes++
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = io.WriteString(w, p.answer)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)

	p.server = providerserver.NewProtocol6(NewFrameworkProvider())()
	schemas, err := p.server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	p.diagnostics(schemas.Diagnostics)
	p.schema = schemas.ResourceSchemas[name]
	object, ok := p.schema.ValueType().(tftypes.Object)
	if !ok {
		t.Fatal("the schema of the resource is not an object")
	}
	p.object = object
	configType := schemas.Provider.ValueType()
	configured, err := p.server.ConfigureProvider(t.Context(), &tfprotov6.ConfigureProviderRequest{
		Config: p.dynamic(configType, tftypes.NewValue(configType, map[string]tftypes.Value{
			"hostname":        tftypes.NewValue(tftypes.String, strings.TrimPrefix(srv.URL, "https://")),
			"token":           tftypes.NewValue(tftypes.String, "t"),
			"organization":    tftypes.NewValue(tftypes.String, "demo"),
			"ssl_skip_verify": tftypes.NewValue(tftypes.Bool, true),
		})),
	})
	if err != nil {
		t.Fatal(err)
	}
	p.diagnostics(configured.Diagnostics)
	return p
}

// diagnostics fails the test on an error.
func (p *resourceProtocol) diagnostics(diags []*tfprotov6.Diagnostic) {
	p.t.Helper()
	if msg := protocolError(diags); msg != "" {
		p.t.Fatal(msg)
	}
}

// protocolError is the text of the errors in diags, empty when there is none.
func protocolError(diags []*tfprotov6.Diagnostic) string {
	var out []string
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			out = append(out, d.Attribute.String()+": "+d.Summary+": "+d.Detail)
		}
	}
	return strings.Join(out, "\n")
}

func (p *resourceProtocol) dynamic(typ tftypes.Type, v tftypes.Value) *tfprotov6.DynamicValue {
	p.t.Helper()
	d, err := tfprotov6.NewDynamicValue(typ, v)
	if err != nil {
		p.t.Fatal(err)
	}
	return &d
}

func (p *resourceProtocol) value(d *tfprotov6.DynamicValue) map[string]tftypes.Value {
	p.t.Helper()
	v, err := d.Unmarshal(p.object)
	if err != nil {
		p.t.Fatal(err)
	}
	attrs := map[string]tftypes.Value{}
	if err := v.As(&attrs); err != nil {
		p.t.Fatal(err)
	}
	return attrs
}

// refresh upgrades the attributes of a state file's instance to the current schema and reads the
// resource, as the first plan after a provider upgrade does.
func (p *resourceProtocol) refresh(version int64, attributes []byte) map[string]tftypes.Value {
	p.t.Helper()
	upgraded, err := p.server.UpgradeResourceState(p.t.Context(), &tfprotov6.UpgradeResourceStateRequest{
		TypeName: p.name, Version: version, RawState: &tfprotov6.RawState{JSON: attributes},
	})
	if err != nil {
		p.t.Fatal(err)
	}
	p.diagnostics(upgraded.Diagnostics)
	read, err := p.server.ReadResource(p.t.Context(), &tfprotov6.ReadResourceRequest{TypeName: p.name, CurrentState: upgraded.UpgradedState})
	if err != nil {
		p.t.Fatal(err)
	}
	p.diagnostics(read.Diagnostics)
	return p.value(read.NewState)
}

// full is a resource with the given strings and every other attribute null.
func (p *resourceProtocol) full(set map[string]string) map[string]tftypes.Value {
	attrs := map[string]tftypes.Value{}
	for name, typ := range p.object.AttributeTypes {
		attrs[name] = tftypes.NewValue(typ, nil)
	}
	for name, v := range set {
		attrs[name] = tftypes.NewValue(tftypes.String, v)
	}
	return attrs
}

// plan plans config over prior. Like Terraform, it proposes the prior value of a computed attribute that
// the configuration leaves out.
func (p *resourceProtocol) plan(config, prior map[string]tftypes.Value) *tfprotov6.PlanResourceChangeResponse {
	p.t.Helper()
	proposed := maps.Clone(config)
	for _, a := range p.schema.Block.Attributes {
		if a.Computed && config[a.Name].IsNull() {
			proposed[a.Name] = prior[a.Name]
		}
	}
	planned, err := p.server.PlanResourceChange(p.t.Context(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         p.name,
		Config:           p.dynamic(p.object, tftypes.NewValue(p.object, config)),
		PriorState:       p.dynamic(p.object, tftypes.NewValue(p.object, prior)),
		ProposedNewState: p.dynamic(p.object, tftypes.NewValue(p.object, proposed)),
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return planned
}

// apply applies planned over prior.
func (p *resourceProtocol) apply(config, prior map[string]tftypes.Value, planned *tfprotov6.DynamicValue) *tfprotov6.ApplyResourceChangeResponse {
	p.t.Helper()
	applied, err := p.server.ApplyResourceChange(p.t.Context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     p.name,
		Config:       p.dynamic(p.object, tftypes.NewValue(p.object, config)),
		PriorState:   p.dynamic(p.object, tftypes.NewValue(p.object, prior)),
		PlannedState: planned,
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return applied
}
