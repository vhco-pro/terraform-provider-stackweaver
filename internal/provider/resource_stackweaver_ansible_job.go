// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent; modeled on
// tfe_workspace_run. A lifecycle TRIGGER: create launches a job from a template
// and (by default) waits for a terminal status; update is a no-op (launch inputs
// are ForceNew); delete removes the resource from state without undoing the run.
// Registered only under "stackweaver_ansible_job" (no tfe_ alias).
var (
	_ resource.Resource                = &resourceStackweaverAnsibleJob{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverAnsibleJob{}
	_ resource.ResourceWithImportState = &resourceStackweaverAnsibleJob{}
)

const (
	// jobPollInterval is the delay between job status polls while waiting for a terminal status.
	jobPollInterval = 3 * time.Second
	// jobPollErrorLimit is how long the reads may keep failing before the wait gives up.
	jobPollErrorLimit = 5 * time.Minute
)

// NewAnsibleJobResource is the factory registered in frameworkResources.
func NewAnsibleJobResource() resource.Resource {
	return &resourceStackweaverAnsibleJob{pollInterval: jobPollInterval, pollErrorLimit: jobPollErrorLimit}
}

type resourceStackweaverAnsibleJob struct {
	config                       ConfiguredClient
	pollInterval, pollErrorLimit time.Duration
}

type modelStackweaverAnsibleJob struct {
	ID                types.String `tfsdk:"id"`
	JobTemplateID     types.String `tfsdk:"job_template_id"`
	ExtraVars         types.String `tfsdk:"extra_vars"`
	WaitForCompletion types.Bool   `tfsdk:"wait_for_completion"`
	CheckMode         types.Bool   `tfsdk:"check_mode"`
	Status            types.String `tfsdk:"status"`
	StartedAt         types.String `tfsdk:"started_at"`
	FinishedAt        types.String `tfsdk:"finished_at"`
	ExitCode          types.Int64  `tfsdk:"exit_code"`
	HostsOk           types.Int64  `tfsdk:"hosts_ok"`
	HostsChanged      types.Int64  `tfsdk:"hosts_changed"`
	HostsFailed       types.Int64  `tfsdk:"hosts_failed"`
	HostsUnreachable  types.Int64  `tfsdk:"hosts_unreachable"`
	SourceCommit      types.String `tfsdk:"source_commit"`
	CallbackAddress   types.String `tfsdk:"callback_address"`
	TimeoutSeconds    types.Int64  `tfsdk:"timeout_seconds"`
	TimeoutLevel      types.String `tfsdk:"timeout_level"`
	TimedOut          types.Bool   `tfsdk:"timed_out"`
	TimeoutPhase      types.String `tfsdk:"timeout_phase"`
	LaunchType        types.String `tfsdk:"launch_type"`
	WorkflowJobID     types.String `tfsdk:"workflow_job_id"`
	Placement         types.Object `tfsdk:"placement"`
	WaitingFor        types.List   `tfsdk:"waiting_for"`
	Artifacts         types.String `tfsdk:"artifacts"`
	ArtifactsHidden   types.Bool   `tfsdk:"artifacts_hidden"`
	ArtifactsDropped  types.Bool   `tfsdk:"artifacts_dropped"`
}

// platformPlacementResourceAttributes returns the computed resource attributes of the placement
// record, the same members as the data sources' placement.
func platformPlacementResourceAttributes() map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{}
	for name, typ := range platformPlacementAttrTypes() {
		if typ == types.Int64Type {
			attrs[name] = schema.Int64Attribute{Computed: true, Description: platformPlacementDescriptions[name]}
		} else {
			attrs[name] = schema.StringAttribute{Computed: true, Description: platformPlacementDescriptions[name]}
		}
	}
	return attrs
}

func (r *resourceStackweaverAnsibleJob) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(ConfiguredClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected resource Configure type",
			fmt.Sprintf("Expected provider.ConfiguredClient, got %T. This is a bug in the provider, so please report it on GitHub.", req.ProviderData),
		)
		return
	}
	r.config = client
}

func (r *resourceStackweaverAnsibleJob) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_job"
}

func (r *resourceStackweaverAnsibleJob) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Launches an Ansible job from a job template. This is a lifecycle trigger (modeled on tfe_workspace_run): it records a point-in-time execution, not reconciled config. Changing any launch input performs a new launch (ForceNew); a no-op re-plan does not re-launch.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The launched job's identifier.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"job_template_id": schema.StringAttribute{
				Description:   "Job template to launch from. A new value performs a new launch (forces replacement).",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"extra_vars": schema.StringAttribute{
				Description:   "Extra-vars override as a JSON object string. Changing it performs a new launch (forces replacement). Note: on the template-launch endpoint only extra_vars is honored today; limit/tags/inventory overrides are not yet backed.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"wait_for_completion": schema.BoolAttribute{
				Description: "Whether to poll until the job reaches a terminal status (default true); a job that does not succeed then fails the apply. When false, apply returns immediately with a pending/running status and does not report the outcome.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"check_mode": schema.BoolAttribute{
				Description: "Whether the job was launched with --check: a check job, or an imported ad hoc command launched in check mode. False on a Stackweaver that does not report it.",
				Computed:    true,
			},
			"status": schema.StringAttribute{
				Description: "Job status: successful, failed, canceled or error after waiting. Without the wait it is the status at launch until a refresh records a later one.",
				Computed:    true,
			},
			"started_at": schema.StringAttribute{
				Description: "When the job started (RFC3339).",
				Computed:    true,
			},
			"finished_at": schema.StringAttribute{
				Description: "When the job finished (RFC3339).",
				Computed:    true,
			},
			"exit_code": schema.Int64Attribute{
				Description: "ansible-playbook exit code.",
				Computed:    true,
			},
			"hosts_ok": schema.Int64Attribute{
				Description: "Number of hosts with ok results.",
				Computed:    true,
			},
			"hosts_changed": schema.Int64Attribute{
				Description: "Number of hosts with changed results.",
				Computed:    true,
			},
			"hosts_failed": schema.Int64Attribute{
				Description: "Number of hosts with failed results.",
				Computed:    true,
			},
			"hosts_unreachable": schema.Int64Attribute{
				Description: "Number of unreachable hosts.",
				Computed:    true,
			},
			"source_commit": schema.StringAttribute{
				Description: "Commit of the playbook snapshot the job is bound to. Empty until the job is bound, which can be after launch when it waits for a capture, and for ad hoc jobs. It does not say that the job ran: a job canceled or refused before its play started names it too.",
				Computed:    true,
			},
			"callback_address": schema.StringAttribute{
				Description: "Address of the host whose provisioning callback started the job. Empty for any other job, and null when Stackweaver does not say.",
				Computed:    true,
			},
			"timeout_seconds": schema.Int64Attribute{
				Description: "The job's time limit in seconds, from the moment a launcher starts it. Fixed at launch.",
				Computed:    true,
			},
			"timeout_level": schema.StringAttribute{
				Description: "Where the time limit was set: job-template, project, organization or deployment, or maximum when the operator's maximum reduced it. Null when Stackweaver does not say.",
				Computed:    true,
			},
			"timed_out": schema.BoolAttribute{
				Description: "Whether the job was stopped because its time limit ran out. Nothing is rolled back, so hosts may be partly changed.",
				Computed:    true,
			},
			"timeout_phase": schema.StringAttribute{
				Description: "What had run for the whole time limit when the job was stopped: job or play. Null unless timed_out is true.",
				Computed:    true,
			},
			"launch_type": schema.StringAttribute{
				Description: "How the job was launched: manual, relaunch, scheduled, workflow, webhook or callback. A job this resource launches is manual. Null when Stackweaver does not say.",
				Computed:    true,
			},
			"workflow_job_id": schema.StringAttribute{
				Description: "ID of the workflow run the job belongs to. Null for a job that no workflow launched.",
				Computed:    true,
			},
			"placement": schema.SingleNestedAttribute{
				Description: "Where the job was placed: the driver, image and node, and the hosted pool's queue state while it waits.",
				Computed:    true,
				Attributes:  platformPlacementResourceAttributes(),
			},
			"waiting_for": schema.ListAttribute{
				Description: "What keeps the job from starting: inventory-refresh, playbook-capture, template-job, template-disabled or launcher. Empty once a launcher has claimed the job, after it ended, and on a Stackweaver API that does not report it.",
				ElementType: types.StringType,
				Computed:    true,
			},
			"artifacts": schema.StringAttribute{
				Description: "What the job's play published with set_stats for the whole run, as a JSON object string. An empty object until the job ended, when it published nothing, when artifacts_hidden is true, and when nothing of it was kept. Null on a Stackweaver that does not report it. Sensitive: Terraform hides it in its output, and stores it in the state.",
				Computed:    true,
				Sensitive:   true,
			},
			"artifacts_hidden": schema.BoolAttribute{
				Description: "Whether what the play published is not to be logged, because the play marked it so or it holds a secret value of the job. Stackweaver can pass it to later nodes of a workflow and never returns it. Null on a Stackweaver that does not report it.",
				Computed:    true,
			},
			"artifacts_dropped": schema.BoolAttribute{
				Description: "Whether the play published data that was not kept. artifacts then holds the part that was kept, if any. The job's output says why. Null on a Stackweaver that does not report it.",
				Computed:    true,
			},
		},
	}
}

func (r *resourceStackweaverAnsibleJob) client() (*stackweaver.Client, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_job resources")
	}
	return r.config.Stackweaver, nil
}

func (r *resourceStackweaverAnsibleJob) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleJob
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	extraVars, err := jsonStringToMap(plan.ExtraVars.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid extra_vars", fmt.Sprintf("extra_vars must be a JSON object: %s", err))
		return
	}

	svc := stackweaver.NewAnsibleJobsService(client)
	tflog.Debug(ctx, fmt.Sprintf("Launch ansible job from template %s", plan.JobTemplateID.ValueString()))
	job, err := svc.Launch(ctx, plan.JobTemplateID.ValueString(), extraVars)
	if err != nil {
		// The API creates the job before it answers, so only its refusal shows that nothing was launched.
		detail := err.Error()
		if !stackweaver.Refused(err) {
			detail += ". The job, or some slices of it, may have been launched all the same. Check the template's jobs in Stackweaver before you apply again, because that launches a new one."
		}
		resp.Diagnostics.AddError("Error launching ansible job", detail)
		return
	}

	if job.SliceCount > 1 {
		resp.Diagnostics.AddWarning("Only the first slice is tracked",
			fmt.Sprintf("The job template splits its hosts over %d jobs. This resource waits for and records only the first, %s; check the others in Stackweaver.", job.SliceCount, job.ID))
	}

	// The launched job is recorded whatever happens next. An error below taints the resource, so the
	// next apply launches a new job: wanted after a job that did not succeed, and named in the error
	// after a wait that ended without an outcome.
	if !plan.WaitForCompletion.ValueBool() {
		// The launch does not answer what the job waits for; only a read of the job does.
		if read, err := svc.Read(ctx, job.ID); err != nil {
			tflog.Warn(ctx, fmt.Sprintf("Reading what ansible job %s waits for failed; the next refresh records it: %s", job.ID, err))
		} else {
			job.WaitingFor = read.WaitingFor
		}
	} else {
		job, err = r.waitForTerminal(ctx, svc, job)
		switch {
		case err != nil:
			resp.Diagnostics.AddError("Error waiting for ansible job to complete",
				fmt.Sprintf("Job %s was launched and may still be running, but its outcome is unknown: %s. The next apply launches a new job. "+
					"To keep this one instead, run terraform untaint on the resource first.", job.ID, err))
		case job.Status != "successful":
			detail := fmt.Sprintf("Job %s ended with the status %s.", job.ID, job.Status)
			if job.ErrorMessage != "" {
				detail += " Stackweaver reports: " + job.ErrorMessage
			}
			resp.Diagnostics.AddError("The ansible job did not succeed", detail+" The next apply launches a new job.")
		}
	}

	m, diags := r.stateFromJob(job, plan)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *resourceStackweaverAnsibleJob) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleJob
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := r.client()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	id := state.ID.ValueString()
	tflog.Debug(ctx, fmt.Sprintf("Read ansible job %s", id))
	svc := stackweaver.NewAnsibleJobsService(client)
	job, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			// Only an import has no job template yet; there is nothing to record for an unknown job.
			if state.JobTemplateID.IsNull() {
				resp.Diagnostics.AddError("Ansible job not found", fmt.Sprintf("Stackweaver has no job %s that this token can read.", id))
				return
			}
			// The launch is history. Retention and a template's deletion remove its record, and dropping
			// the resource here would launch the playbook again on the next apply.
			tflog.Debug(ctx, fmt.Sprintf("Stackweaver no longer holds ansible job %s; keeping the recorded launch", id))
			return
		}
		resp.Diagnostics.AddError("Error reading ansible job", err.Error())
		return
	}

	// A recorded terminal job is treated as stable (trigger semantics): the
	// launch is never re-run on a refresh.
	m, diags := r.stateFromJob(job, state)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update is a no-op for the trigger. The only non-ForceNew attribute is
// wait_for_completion, which does not affect the already-launched job; changes to
// any launch input are handled by replacement, not this path.
func (r *resourceStackweaverAnsibleJob) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleJob
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var state modelStackweaverAnsibleJob
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Carry the recorded execution forward; only wait_for_completion may differ.
	state.WaitForCompletion = plan.WaitForCompletion
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Delete is a no-op: a completed job is immutable history. Destroy removes the
// resource from state without undoing the run.
func (r *resourceStackweaverAnsibleJob) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *resourceStackweaverAnsibleJob) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// waitForTerminal polls the launched job until it reaches a terminal status or ctx is done, and returns
// the job as last read. A read that fails, a 404 included, is tried again until reads have failed for
// pollErrorLimit: the job runs on without them. Nothing else bounds the wait; an interrupted apply ends it.
func (r *resourceStackweaverAnsibleJob) waitForTerminal(ctx context.Context, svc *stackweaver.AnsibleJobsService, job *stackweaver.AnsibleJob) (*stackweaver.AnsibleJob, error) {
	var failingSince time.Time
	for {
		read, err := svc.Read(ctx, job.ID)
		switch {
		case err == nil:
			job, failingSince = read, time.Time{}
			if stackweaver.IsTerminalJobStatus(job.Status) {
				return job, nil
			}
		case ctx.Err() != nil:
			return job, ctx.Err()
		case failingSince.IsZero():
			failingSince = time.Now()
			tflog.Warn(ctx, fmt.Sprintf("Reading ansible job %s failed, trying again: %s", job.ID, err))
		case time.Since(failingSince) > r.pollErrorLimit:
			return job, fmt.Errorf("its status could not be read for %s: %w", r.pollErrorLimit, err)
		default:
			tflog.Warn(ctx, fmt.Sprintf("Reading ansible job %s failed, trying again: %s", job.ID, err))
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-time.After(r.pollInterval):
		}
	}
}

// stateFromJob maps a launched job into resource state, echoing the configured
// job_template_id/extra_vars/wait_for_completion from prior (they are ForceNew /
// provider-side and not reconciled).
func (r *resourceStackweaverAnsibleJob) stateFromJob(job *stackweaver.AnsibleJob, prior modelStackweaverAnsibleJob) (modelStackweaverAnsibleJob, diag.Diagnostics) {
	placement, diags := platformPlacementObject(job.Placement)
	waits := make([]attr.Value, 0, len(job.WaitingFor))
	for _, wait := range job.WaitingFor {
		waits = append(waits, types.StringValue(wait))
	}
	waitingFor, waitDiags := types.ListValue(types.StringType, waits)
	diags.Append(waitDiags...)
	m := modelStackweaverAnsibleJob{
		ID:                types.StringValue(job.ID),
		JobTemplateID:     prior.JobTemplateID,
		ExtraVars:         planJSONState(prior.ExtraVars, job.ExtraVars),
		WaitForCompletion: prior.WaitForCompletion,
		CheckMode:         types.BoolValue(job.CheckMode),
		Status:            types.StringValue(job.Status),
		StartedAt:         stringOrNull(job.StartedAt),
		FinishedAt:        stringOrNull(job.FinishedAt),
		HostsOk:           types.Int64Value(int64(job.HostsOk)),
		HostsChanged:      types.Int64Value(int64(job.HostsChanged)),
		HostsFailed:       types.Int64Value(int64(job.HostsFailed)),
		HostsUnreachable:  types.Int64Value(int64(job.HostsUnreachable)),
		SourceCommit:      types.StringValue(job.SourceCommit),
		CallbackAddress:   types.StringPointerValue(job.CallbackAddress),
		TimeoutSeconds:    types.Int64PointerValue(job.TimeoutSeconds),
		TimeoutLevel:      stringOrNull(job.TimeoutLevel),
		TimedOut:          types.BoolPointerValue(job.TimedOut),
		TimeoutPhase:      stringOrNull(job.TimeoutPhase),
		LaunchType:        stringOrNull(job.LaunchType),
		WorkflowJobID:     stringOrNull(job.WorkflowJobID),
		Placement:         placement,
		WaitingFor:        waitingFor,
		Artifacts:         stringOrNull(job.Artifacts),
		ArtifactsHidden:   types.BoolPointerValue(job.ArtifactsHidden),
		ArtifactsDropped:  types.BoolPointerValue(job.ArtifactsDropped),
	}
	// job_template_id is echoed from prior when known; the job read also carries
	// it via the template relationship (use it when prior is unset, e.g. import).
	if prior.JobTemplateID.IsNull() || prior.JobTemplateID.IsUnknown() {
		m.JobTemplateID = stringOrNull(job.JobTemplateID)
	}
	if job.ExitCode != nil {
		m.ExitCode = types.Int64Value(int64(*job.ExitCode))
	} else {
		m.ExitCode = types.Int64Null()
	}
	// On import prior.WaitForCompletion is null; default it to true.
	if m.WaitForCompletion.IsNull() || m.WaitForCompletion.IsUnknown() {
		m.WaitForCompletion = types.BoolValue(true)
	}
	return m, diags
}
