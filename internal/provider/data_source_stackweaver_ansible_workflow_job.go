// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native data source - no terraform-provider-tfe equivalent. Reads one run of an Ansible workflow with
// its steps (GET /ansible/workflow-jobs/:id).
var (
	_ datasource.DataSource              = &dataSourceStackweaverAnsibleWorkflowJob{}
	_ datasource.DataSourceWithConfigure = &dataSourceStackweaverAnsibleWorkflowJob{}
)

// NewAnsibleWorkflowJobDataSource is the factory registered in frameworkDataSources.
func NewAnsibleWorkflowJobDataSource() datasource.DataSource {
	return &dataSourceStackweaverAnsibleWorkflowJob{}
}

type dataSourceStackweaverAnsibleWorkflowJob struct {
	config ConfiguredClient
}

type modelAnsibleWorkflowJob struct {
	ID         types.String                  `tfsdk:"id"`
	WorkflowID types.String                  `tfsdk:"workflow_id"`
	Name       types.String                  `tfsdk:"name"`
	Status     types.String                  `tfsdk:"status"`
	NodeJobs   []modelAnsibleWorkflowJobStep `tfsdk:"node_jobs"`
}

type modelAnsibleWorkflowJobStep struct {
	ID         types.String `tfsdk:"id"`
	Identifier types.String `tfsdk:"identifier"`
	NodeType   types.String `tfsdk:"node_type"`
	Status     types.String `tfsdk:"status"`
	JobID      types.String `tfsdk:"job_id"`
	// Nil slices are null: an API without the members did not say that nothing was passed.
	ReceivedArtifactNames []string                    `tfsdk:"received_artifact_names"`
	WithheldArtifactNames []modelWithheldArtifactName `tfsdk:"withheld_artifact_names"`
	OmittedArtifactCount  types.Int64                 `tfsdk:"omitted_artifact_count"`
}

type modelWithheldArtifactName struct {
	Name   types.String `tfsdk:"name"`
	Reason types.String `tfsdk:"reason"`
}

func (d *dataSourceStackweaverAnsibleWorkflowJob) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_workflow_job"
}

func (d *dataSourceStackweaverAnsibleWorkflowJob) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computed := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: description}
	}
	resp.Schema = schema.Schema{
		Description: "Reads one run of an Ansible workflow with its steps, and which published values each step was given.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Required: true, Description: "ID of the workflow run."},
			"workflow_id": computed("ID of the workflow."),
			"name":        computed("Name of the run."),
			"status":      computed("Status of the run: pending, running, successful, failed or canceled."),
			"node_jobs": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The run's steps, one for each node of the workflow.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":         computed("ID of the step."),
					"identifier": computed("Identifier of the workflow node."),
					"node_type":  computed("Type of the node: job_template, inventory_sync or approval."),
					"status":     computed("Status of the step."),
					"job_id":     computed("ID of the Ansible job the step launched. Null when it launched none."),
					"received_artifact_names": schema.ListAttribute{
						ElementType: types.StringType,
						Computed:    true,
						Description: "Names of the values published by earlier nodes that the step's job was given. A value marked as not to be logged is not named. Null on a Stackweaver that does not report it.",
					},
					"withheld_artifact_names": schema.ListNestedAttribute{
						Computed:    true,
						Description: "The published values the step's job was not given. A value marked as not to be logged is not named. Null on a Stackweaver that does not report it.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"name":   computed("Name of the value."),
							"reason": computed("Why it was not passed."),
						}},
					},
					"omitted_artifact_count": schema.Int64Attribute{
						Computed:    true,
						Description: "How many more values the step's job was not given that withheld_artifact_names does not list. Values marked as not to be logged are not counted. Null on a Stackweaver that does not report it.",
					},
				}},
			},
		},
	}
}

func (d *dataSourceStackweaverAnsibleWorkflowJob) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	platformConfigure(req, resp, &d.config)
}

func (d *dataSourceStackweaverAnsibleWorkflowJob) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if d.config.Stackweaver == nil {
		resp.Diagnostics.AddError("Provider not configured", "The Stackweaver API client is not configured. Set the provider hostname and token.")
		return
	}
	run, err := stackweaver.NewAnsibleWorkflowJobsService(d.config.Stackweaver).Read(ctx, id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading Ansible workflow run", fmt.Sprintf("Reading workflow run %s: %v", id.ValueString(), err))
		return
	}
	state := modelAnsibleWorkflowJob{
		ID:         types.StringValue(run.ID),
		WorkflowID: stringOrNull(run.WorkflowID),
		Name:       types.StringValue(run.Name),
		Status:     types.StringValue(run.Status),
		NodeJobs:   make([]modelAnsibleWorkflowJobStep, 0, len(run.NodeJobs)),
	}
	for i := range run.NodeJobs {
		step := &run.NodeJobs[i]
		m := modelAnsibleWorkflowJobStep{
			ID:                    types.StringValue(step.ID),
			Identifier:            types.StringValue(step.Identifier),
			NodeType:              types.StringValue(step.NodeType),
			Status:                types.StringValue(step.Status),
			JobID:                 stringOrNull(step.JobID),
			ReceivedArtifactNames: step.ReceivedArtifactNames,
			OmittedArtifactCount:  types.Int64PointerValue(step.OmittedArtifactCount),
		}
		if step.WithheldArtifactNames != nil {
			m.WithheldArtifactNames = make([]modelWithheldArtifactName, 0, len(step.WithheldArtifactNames))
		}
		for _, withheld := range step.WithheldArtifactNames {
			m.WithheldArtifactNames = append(m.WithheldArtifactNames, modelWithheldArtifactName{
				Name: types.StringValue(withheld.Name), Reason: types.StringValue(withheld.Reason),
			})
		}
		state.NodeJobs = append(state.NodeJobs, m)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}
