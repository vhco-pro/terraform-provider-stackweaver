// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// The provider_lock attribute of stackweaver_run_placement (GET /runs/:id/provider-lock, JSON:API type
// provider-locks): which providers a run used, held against the lock file its configuration committed.

var runProviderLockProviderType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"source_address":    types.StringType,
	"version":           types.StringType,
	"hashes":            types.ListType{ElemType: types.StringType},
	"installed":         types.BoolType,
	"configured_source": types.StringType,
	"in_committed_lock": types.BoolType,
}}

var runProviderLockPhaseTypes = map[string]attr.Type{
	"covered":   types.BoolType,
	"providers": types.ListType{ElemType: runProviderLockProviderType},
}

var runProviderLockTypes = map[string]attr.Type{
	"mode":              types.StringType,
	"level":             types.StringType,
	"lock_file_sha256":  types.StringType,
	"lock_file_present": types.BoolType,
	"plan":              types.ObjectType{AttrTypes: runProviderLockPhaseTypes},
	"apply":             types.ObjectType{AttrTypes: runProviderLockPhaseTypes},
}

func runProviderLockSchema() schema.SingleNestedAttribute {
	str := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: description}
	}
	flag := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{Computed: true, Description: description}
	}
	phase := func(name string) schema.SingleNestedAttribute {
		return schema.SingleNestedAttribute{
			Computed:    true,
			Description: "What the " + name + " reported. Null until it has.",
			Attributes: map[string]schema.Attribute{
				"covered": flag("Whether the committed lock file records every provider version the " + name + " used. Null when not known."),
				"providers": schema.ListNestedAttribute{
					Computed:    true,
					Description: "The providers of the lock file after initialization.",
					NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
						"source_address":    str("Source address of the provider."),
						"version":           str("Version of the provider."),
						"hashes":            schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Checksums the lock file holds."},
						"installed":         flag("Whether the job installed the provider."),
						"configured_source": str("Where the job was configured to install it from: cache, mirror, registry or unknown."),
						"in_committed_lock": flag("Whether the committed lock file records this version."),
					}},
				},
			},
		}
	}
	return schema.SingleNestedAttribute{
		Computed:    true,
		Description: "Which providers the run used, held against the committed lock file. Null for a run without a record.",
		Attributes: map[string]schema.Attribute{
			"mode":              str("Provider lock mode of the run: update or readonly."),
			"level":             str("Level that decided the mode."),
			"lock_file_sha256":  str("SHA-256 of the committed lock file. Null when there is none."),
			"lock_file_present": flag("Whether the configuration has a lock file. Null when Stackweaver could not tell."),
			"plan":              phase("plan"),
			"apply":             phase("apply"),
		},
	}
}

func runProviderLockObject(lock *stackweaver.RunProviderLock) (types.Object, diag.Diagnostics) {
	if lock == nil {
		return types.ObjectNull(runProviderLockTypes), nil
	}
	plan, diags := runProviderLockPhaseObject(lock.Plan)
	apply, d := runProviderLockPhaseObject(lock.Apply)
	diags.Append(d...)
	obj, d := types.ObjectValue(runProviderLockTypes, map[string]attr.Value{
		"mode":              types.StringValue(lock.Mode),
		"level":             types.StringValue(lock.Level),
		"lock_file_sha256":  stringOrNull(lock.LockFileSHA256),
		"lock_file_present": types.BoolPointerValue(lock.LockFilePresent),
		"plan":              plan,
		"apply":             apply,
	})
	diags.Append(d...)
	return obj, diags
}

func runProviderLockPhaseObject(phase *stackweaver.RunProviderLockPhase) (types.Object, diag.Diagnostics) {
	if phase == nil {
		return types.ObjectNull(runProviderLockPhaseTypes), nil
	}
	var diags diag.Diagnostics
	providers := make([]attr.Value, 0, len(phase.Providers))
	for _, p := range phase.Providers {
		hashes, d := platformStringList(p.Hashes)
		diags.Append(d...)
		obj, d := types.ObjectValue(runProviderLockProviderType.AttrTypes, map[string]attr.Value{
			"source_address":    types.StringValue(p.SourceAddress),
			"version":           types.StringValue(p.Version),
			"hashes":            hashes,
			"installed":         types.BoolValue(p.Installed),
			"configured_source": types.StringValue(p.ConfiguredSource),
			"in_committed_lock": types.BoolValue(p.InCommittedLock),
		})
		diags.Append(d...)
		providers = append(providers, obj)
	}
	list, d := types.ListValue(runProviderLockProviderType, providers)
	diags.Append(d...)
	obj, d := types.ObjectValue(runProviderLockPhaseTypes, map[string]attr.Value{
		"covered":   types.BoolPointerValue(phase.Covered),
		"providers": list,
	})
	diags.Append(d...)
	return obj, diags
}
