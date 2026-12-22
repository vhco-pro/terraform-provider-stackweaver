// Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// updateDocument runs r's Update against a fake API and returns the attributes and relationships of the
// PATCH it sent. state holds the prior values; plan overrides them. Every other attribute is null.
func updateDocument(t *testing.T, r resource.ResourceWithConfigure, typ string, state, plan map[string]any) (attributes, relationships map[string]any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPatch {
			var doc struct {
				Data struct {
					Attributes    map[string]any `json:"attributes"`
					Relationships map[string]any `json:"relationships"`
				} `json:"data"`
			}
			body, _ := io.ReadAll(req.Body)
			if err := json.Unmarshal(body, &doc); err != nil {
				t.Errorf("PATCH body %s: %v", body, err)
			}
			attributes, relationships = doc.Data.Attributes, doc.Data.Relationships
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = fmt.Fprintf(w, `{"data":{"id":"x-1","type":%q,"attributes":{"name":"n"}}}`, typ)
	}))
	defer srv.Close()
	c, err := stackweaver.NewClient(stackweaver.Config{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r.Configure(ctx, resource.ConfigureRequest{ProviderData: ConfiguredClient{Stackweaver: c, Organization: "acme"}}, &resource.ConfigureResponse{})
	var sr resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sr)

	merged := map[string]any{"id": "x-1"}
	for k, v := range state {
		merged[k] = v
	}
	prior := updateValue(t, sr.Schema, merged)
	for k, v := range plan {
		merged[k] = v
	}
	planned := updateValue(t, sr.Schema, merged)
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: prior}}
	r.Update(ctx, resource.UpdateRequest{
		State:  tfsdk.State{Schema: sr.Schema, Raw: prior},
		Plan:   tfsdk.Plan{Schema: sr.Schema, Raw: planned},
		Config: tfsdk.Config{Schema: sr.Schema, Raw: planned},
	}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("update: %v", resp.Diagnostics)
	}
	return attributes, relationships
}

// updateUnknown marks an attribute the plan left unknown.
type updateUnknown struct{}

func updateValue(t *testing.T, s schema.Schema, values map[string]any) tftypes.Value {
	t.Helper()
	obj, ok := s.Type().TerraformType(context.Background()).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	out := make(map[string]tftypes.Value, len(obj.AttributeTypes))
	for name, typ := range obj.AttributeTypes {
		v := values[name]
		if v == (updateUnknown{}) {
			v = tftypes.UnknownValue
		}
		out[name] = tftypes.NewValue(typ, v)
	}
	for name := range values {
		if _, ok := obj.AttributeTypes[name]; !ok {
			t.Fatalf("the schema has no attribute %s", name)
		}
	}
	return tftypes.NewValue(obj, out)
}

// TestAnsibleUpdateSendsOnlyChanges pins what an update sends: a known planned value that differs from
// state, and nothing for an unknown one. The API stores an empty string it is sent.
func TestAnsibleUpdateSendsOnlyChanges(t *testing.T) {
	configurable := func(r resource.Resource) resource.ResourceWithConfigure {
		c, ok := r.(resource.ResourceWithConfigure)
		if !ok {
			t.Fatalf("%T has no Configure", r)
		}
		return c
	}
	for name, tc := range map[string]struct {
		resource          resource.Resource
		typ               string
		state, plan       map[string]any
		wantAttributes    map[string]any
		wantRelationships map[string]any
	}{
		"playbook, unknown values": {
			resource: NewAnsiblePlaybookResource(), typ: "ansible-playbooks",
			state: map[string]any{"name": "a", "vcs_branch": "main", "playbook_path": "site.yml", "description": "d", "source_mode": "cached", "vcs_connection_id": "c-1"},
			plan: map[string]any{"name": "b", "vcs_branch": updateUnknown{}, "playbook_path": updateUnknown{}, "description": updateUnknown{},
				"source_mode": updateUnknown{}, "vcs_connection_id": updateUnknown{}},
			wantAttributes: map[string]any{"name": "b"},
		},
		"playbook, removed connection": {
			resource: NewAnsiblePlaybookResource(), typ: "ansible-playbooks",
			state:             map[string]any{"name": "a", "vcs_connection_id": "c-1"},
			plan:              map[string]any{"vcs_connection_id": ""},
			wantAttributes:    map[string]any{},
			wantRelationships: map[string]any{"vcs-connection": map[string]any{"data": map[string]any{"type": "vcs-connections", "id": ""}}},
		},
		"inventory source, unknown values": {
			resource: NewAnsibleInventorySourceResource(), typ: "ansible-inventory-sources",
			state:          map[string]any{"name": "a", "description": "d", "hostname_var": "public_ip", "config": `{"regions":["x"]}`, "enabled": false, "credential_id": "cr-1"},
			plan:           map[string]any{"name": "b", "description": updateUnknown{}, "hostname_var": updateUnknown{}, "config": updateUnknown{}, "enabled": updateUnknown{}},
			wantAttributes: map[string]any{"name": "b"},
		},
		"inventory source, removed values": {
			resource: NewAnsibleInventorySourceResource(), typ: "ansible-inventory-sources",
			state:          map[string]any{"name": "a", "config": `{"regions":["x"]}`, "credential_id": "cr-1", "overwrite": true},
			plan:           map[string]any{"config": "{}", "credential_id": nil, "overwrite": false},
			wantAttributes: map[string]any{"config": map[string]any{}, "credential-id": "", "overwrite": false},
		},
		"job template, removed pool": {
			resource: NewAnsibleJobTemplateResource(), typ: "ansible-job-templates",
			state:             map[string]any{"name": "a", "agent_pool_id": "p-1", "become_enabled": true},
			plan:              map[string]any{"agent_pool_id": nil, "become_enabled": false},
			wantAttributes:    map[string]any{"become-enabled": false},
			wantRelationships: map[string]any{"agent-pool": map[string]any{"data": map[string]any{"type": "agent-pools", "id": ""}}},
		},
		"variable, unknown sensitive": {
			resource: NewAnsibleJobTemplateVariableResource(), typ: "vars",
			state:          map[string]any{"job_template_id": "t-1", "key": "k", "value": "v", "sensitive": true, "category": "env"},
			plan:           map[string]any{"category": "terraform", "sensitive": updateUnknown{}},
			wantAttributes: map[string]any{"category": "terraform"},
		},
		"notification template, unknown description": {
			resource: NewAnsibleNotificationTemplateResource(), typ: "ansible-notification-templates",
			state:          map[string]any{"name": "a", "type": "webhook", "description": "d", "config": `{"url":"u"}`, "secret": "s"},
			plan:           map[string]any{"name": "b", "description": updateUnknown{}},
			wantAttributes: map[string]any{"name": "b"},
		},
		"notification template, removed secret and config": {
			resource: NewAnsibleNotificationTemplateResource(), typ: "ansible-notification-templates",
			state:          map[string]any{"name": "a", "type": "webhook", "config": `{"url":"u"}`, "secret": "s"},
			plan:           map[string]any{"config": "{}", "secret": nil},
			wantAttributes: map[string]any{"config": map[string]any{}, "secret": ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			attributes, relationships := updateDocument(t, configurable(tc.resource), tc.typ, tc.state, tc.plan)
			if !reflect.DeepEqual(attributes, tc.wantAttributes) {
				t.Errorf("attributes = %v, want %v", attributes, tc.wantAttributes)
			}
			if len(relationships)+len(tc.wantRelationships) > 0 && !reflect.DeepEqual(relationships, tc.wantRelationships) {
				t.Errorf("relationships = %v, want %v", relationships, tc.wantRelationships)
			}
		})
	}
}
