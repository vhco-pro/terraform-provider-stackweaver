// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// The part of stackweaver_ansible_credential that is about a custom credential type: values by field ID, and
// secrets that only the configuration holds.

const customCredentialType = "custom"

// checkCustom refuses a custom credential without a type, and the arguments of one on any other credential.
func (m *modelStackweaverAnsibleCredential) checkCustom(diags *diag.Diagnostics) {
	if m.CredentialType.ValueString() == customCredentialType {
		if m.CredentialTypeID.IsNull() {
			diags.AddAttributeError(path.Root("credential_type_id"), "Credential type required",
				"A credential of type custom needs the ID of a stackweaver_ansible_credential_type in credential_type_id.")
		}
		return
	}
	for _, argument := range []struct {
		name  string
		value attr.Value
	}{
		{"credential_type_id", m.CredentialTypeID},
		{"inputs", m.Inputs},
		{"secret_inputs", m.SecretInputs},
		{"secret_inputs_version", m.SecretInputsVersion},
	} {
		if !argument.value.IsNull() {
			diags.AddAttributeError(path.Root(argument.name), "Argument of a custom credential",
				argument.name+" applies only to a credential of type custom.")
		}
	}
}

// texts are the elements of a map argument that have a value.
func texts(m types.Map) map[string]string {
	values := map[string]string{}
	for id, element := range m.Elements() {
		if text, ok := element.(types.String); ok && !text.IsNull() && !text.IsUnknown() {
			values[id] = text.ValueString()
		}
	}
	return values
}

// inputText is a value of the API as the inputs map holds it.
func inputText(value any) string {
	if flag, ok := value.(bool); ok {
		return strconv.FormatBool(flag)
	}
	return fmt.Sprint(value)
}

// customWrite collects what a create or an update sends of the values of a custom credential.
type customWrite struct {
	fields map[string]stackweaver.AnsibleCredentialField
	values map[string]any
	diags  *diag.Diagnostics
}

// input takes a value from the inputs argument, which Terraform keeps in state. A field that is a secret by
// now is refused, also when the type changed after the plan.
func (w *customWrite) input(id, text string) {
	field, known := w.fields[id]
	at := path.Root("inputs").AtMapKey(id)
	switch {
	case !known:
		w.diags.AddAttributeError(at, "Unknown field", fmt.Sprintf("The credential type has no field %q.", id))
	case field.Secret:
		w.diags.AddAttributeError(at, "Value of a secret field",
			fmt.Sprintf("%q is a secret field of the credential type. Move it to secret_inputs: inputs is kept in state.", id))
	case field.Type == "boolean":
		flag, err := strconv.ParseBool(text)
		if err != nil {
			w.diags.AddAttributeError(at, "Invalid value", fmt.Sprintf("%q takes true or false.", id))
			return
		}
		w.values[id] = flag
	default:
		w.values[id] = text
	}
}

// secret takes a value from secret_inputs. A field that is no secret is refused: everyone who may read the
// credential would see it.
func (w *customWrite) secret(id, text string) {
	field, known := w.fields[id]
	at := path.Root("secret_inputs")
	switch {
	case !known:
		w.diags.AddAttributeError(at, "Unknown field", fmt.Sprintf("The credential type has no field %q.", id))
	case !field.Secret:
		w.diags.AddAttributeError(at, "Value of a field that is no secret",
			fmt.Sprintf("%q is not a secret field of the credential type, so Stackweaver would show its value. Move it to inputs.", id))
	default:
		w.values[id] = text
	}
}

// customValues is what a write sends of a custom credential, for the version of the type's inputs that it
// was checked with: the API refuses it when the type has others by then. state is nil for a create. secrets
// is the configuration's, which a plan does not hold.
func (r *resourceStackweaverAnsibleCredential) customValues(ctx context.Context, plan, state *modelStackweaverAnsibleCredential, secrets types.Map, diags *diag.Diagnostics) (values map[string]any, version string) {
	if plan.CredentialType.ValueString() != customCredentialType {
		return nil, ""
	}
	credentialType, fields := r.credentialType(ctx, plan.CredentialTypeID.ValueString(), diags)
	if diags.HasError() {
		return nil, ""
	}
	write := customWrite{fields: fields, values: map[string]any{}, diags: diags}
	planned, stored := texts(plan.Inputs), map[string]string{}
	if state != nil {
		stored = texts(state.Inputs)
	}
	for _, id := range slices.Sorted(maps.Keys(planned)) {
		if text, held := stored[id]; !held || text != planned[id] {
			write.input(id, planned[id])
		}
	}
	for id := range stored {
		if _, kept := planned[id]; !kept && !fields[id].Secret && fields[id].ID != "" {
			write.values[id] = fields[id].Default // nil clears a field without a default
		}
	}
	if state == nil || !plan.SecretInputsVersion.Equal(state.SecretInputsVersion) {
		given := texts(secrets)
		for _, id := range slices.Sorted(maps.Keys(given)) {
			write.secret(id, given[id])
		}
		for id, field := range fields {
			if _, named := given[id]; field.Secret && !named && state != nil {
				write.values[id] = nil
			}
		}
	}
	return write.values, credentialType.InputsVersion
}

func (r *resourceStackweaverAnsibleCredential) credentialType(ctx context.Context, id string, diags *diag.Diagnostics) (*stackweaver.AnsibleCredentialType, map[string]stackweaver.AnsibleCredentialField) {
	credentialType, err := stackweaver.NewAnsibleCredentialTypesService(r.config.Stackweaver).Read(ctx, id)
	if errors.Is(err, stackweaver.ErrNotFound) {
		diags.AddAttributeError(path.Root("credential_type_id"), "Credential type not found", fmt.Sprintf("No credential type has the ID %q.", id))
		return nil, nil
	}
	if err != nil {
		diags.AddError("Error reading the credential's type", err.Error())
		return nil, nil
	}
	fields, err := credentialType.Fields()
	if err != nil {
		diags.AddError("Error reading the credential's type", err.Error())
	}
	return credentialType, fields
}

// readCustom puts what the API holds of a custom credential into the state. A field the configuration left
// out appears only when it holds something else than the type gave it. An import takes every value.
func (r *resourceStackweaverAnsibleCredential) readCustom(ctx context.Context, state *modelStackweaverAnsibleCredential, c *stackweaver.AnsibleCredential, imported bool, diags *diag.Diagnostics) {
	if c.Type != customCredentialType {
		return
	}
	state.CredentialTypeID = keepIDSpelling(state.CredentialTypeID, types.StringValue(c.CredentialTypeID))
	elements := map[string]attr.Value{}
	for id, held := range state.Inputs.Elements() {
		if value, stored := c.Inputs[id]; stored {
			elements[id] = types.StringValue(inputText(value))
		} else if held.IsNull() {
			elements[id] = held
		}
	}
	var fields map[string]stackweaver.AnsibleCredentialField
	for id, value := range c.Inputs {
		if element, named := elements[id]; named && !element.IsNull() {
			continue
		}
		if !imported {
			if fields == nil {
				if _, fields = r.credentialType(ctx, c.CredentialTypeID, diags); diags.HasError() {
					return
				}
			}
			if fields[id].Default == value {
				continue
			}
		}
		elements[id] = types.StringValue(inputText(value))
	}
	if len(elements) == 0 && state.Inputs.IsNull() {
		return
	}
	state.Inputs = types.MapValueMust(types.StringType, elements)
}

// configuredSecrets reads secret_inputs, which is in the configuration alone.
func configuredSecrets(ctx context.Context, config interface {
	GetAttribute(context.Context, path.Path, any) diag.Diagnostics
}, diags *diag.Diagnostics,
) types.Map {
	var secrets types.Map
	diags.Append(config.GetAttribute(ctx, path.Root("secret_inputs"), &secrets)...)
	return secrets
}
