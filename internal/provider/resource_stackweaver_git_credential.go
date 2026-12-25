// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. A Git credential is what OpenTofu runs
// fetch private Git module sources with, granted to the whole organization, to projects or to
// workspaces. Registered only as stackweaver_git_credential. The forked tfe_ssh_key covers the TFE
// ssh-keys routes over the same records.
var (
	_ resource.Resource                   = &resourceStackweaverGitCredential{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverGitCredential{}
	_ resource.ResourceWithImportState    = &resourceStackweaverGitCredential{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverGitCredential{}
	_ resource.ResourceWithModifyPlan     = &resourceStackweaverGitCredential{}
)

// NewGitCredentialResource is the factory registered in frameworkResources.
func NewGitCredentialResource() resource.Resource {
	return &resourceStackweaverGitCredential{}
}

type resourceStackweaverGitCredential struct {
	config ConfiguredClient
}

type modelStackweaverGitCredential struct {
	ID              types.String `tfsdk:"id"`
	Organization    types.String `tfsdk:"organization"`
	Name            types.String `tfsdk:"name"`
	Kind            types.String `tfsdk:"kind"`
	Host            types.String `tfsdk:"host"`
	PathPrefix      types.String `tfsdk:"path_prefix"`
	Username        types.String `tfsdk:"username"`
	Token           types.String `tfsdk:"token"`
	PrivateKey      types.String `tfsdk:"private_key"`
	KnownHosts      types.String `tfsdk:"known_hosts"`
	Global          types.Bool   `tfsdk:"global"`
	VCSConnectionID types.String `tfsdk:"vcs_connection_id"`
	WorkspaceIDs    types.Set    `tfsdk:"workspace_ids"`
	ProjectIDs      types.Set    `tfsdk:"project_ids"`
	SecretSet       types.Bool   `tfsdk:"secret_set"`
}

// gitCredentialDefaultHost is the host the API stores for a kind when none is configured.
func gitCredentialDefaultHost(kind string) types.String {
	if kind == stackweaver.GitCredentialKindGitHubApp {
		return types.StringValue("github.com")
	}
	return types.StringNull()
}

// gitCredentialDefaultUsername is the username the API stores for a kind when none is configured.
func gitCredentialDefaultUsername(kind string) types.String {
	if kind == stackweaver.GitCredentialKindHTTPSToken {
		return types.StringValue("git")
	}
	return types.StringNull()
}

// applyServer stores credential g. The token and private key are never read back, so they keep
// their prior value. Empty strings read as null, and an empty grant list keeps a configured empty
// set.
func (m *modelStackweaverGitCredential) applyServer(g *stackweaver.GitCredential) {
	m.ID = types.StringValue(g.ID)
	if g.Organization != "" {
		m.Organization = types.StringValue(g.Organization)
	}
	m.Name = types.StringValue(g.Name)
	m.Kind = types.StringValue(g.Kind)
	m.Host = stringOrNull(g.Host)
	m.PathPrefix = stringOrNull(g.PathPrefix)
	m.Username = stringOrNull(g.Username)
	m.KnownHosts = stringOrNull(g.KnownHosts)
	m.Global = types.BoolValue(g.Global)
	m.VCSConnectionID = stringOrNull(g.VCSConnectionID)
	m.WorkspaceIDs = gitCredentialIDSet(g.WorkspaceIDs, m.WorkspaceIDs)
	m.ProjectIDs = gitCredentialIDSet(g.ProjectIDs, m.ProjectIDs)
	m.SecretSet = types.BoolValue(g.SecretSet)
}

// gitCredentialIDSet is ids as a set; no ids read as null unless prior is a known empty set.
func gitCredentialIDSet(ids []string, prior types.Set) types.Set {
	if len(ids) == 0 && (prior.IsNull() || prior.IsUnknown()) {
		return types.SetNull(types.StringType)
	}
	elems := make([]attr.Value, 0, len(ids))
	for _, id := range ids {
		elems = append(elems, types.StringValue(id))
	}
	return types.SetValueMust(types.StringType, elems)
}

// setStrings returns the known string elements of s; null or unknown is empty.
func setStrings(s types.Set) []string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	var out []string
	for _, e := range s.Elements() {
		if v, ok := e.(types.String); ok && !v.IsNull() && !v.IsUnknown() {
			out = append(out, v.ValueString())
		}
	}
	return out
}

// setDiff returns the elements of want that are not in have, sorted.
func setDiff(want, have []string) []string {
	seen := make(map[string]bool, len(have))
	for _, h := range have {
		seen[h] = true
	}
	var out []string
	for _, w := range want {
		if !seen[w] {
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

// gitCredentialCreateOptions are what a create sends: every configured value and the grants.
func gitCredentialCreateOptions(plan modelStackweaverGitCredential) stackweaver.GitCredentialOptions {
	o := stackweaver.GitCredentialOptions{
		Name:            plan.Name.ValueStringPointer(),
		Kind:            plan.Kind.ValueStringPointer(),
		Host:            knownString(plan.Host),
		PathPrefix:      knownString(plan.PathPrefix),
		Username:        knownString(plan.Username),
		Token:           knownString(plan.Token),
		PrivateKey:      knownString(plan.PrivateKey),
		KnownHosts:      knownString(plan.KnownHosts),
		Global:          knownBool(plan.Global),
		VCSConnectionID: knownString(plan.VCSConnectionID),
	}
	if ws := setStrings(plan.WorkspaceIDs); len(ws) > 0 {
		sort.Strings(ws)
		o.WorkspaceIDs = ws
	}
	if ps := setStrings(plan.ProjectIDs); len(ps) > 0 {
		sort.Strings(ps)
		o.ProjectIDs = ps
	}
	return o
}

// gitCredentialUpdateOptions are what an update sends: only what changed. A removed optional value
// sends "", which clears it, and a removed connection sends a null relationship. A token or
// private key is sent only when its configured value changed; removing one from the configuration
// keeps the stored secret, which the API cannot clear.
func gitCredentialUpdateOptions(plan, state modelStackweaverGitCredential) stackweaver.GitCredentialOptions {
	o := stackweaver.GitCredentialOptions{
		Name:            diffString(plan.Name, state.Name),
		Host:            diffString(plan.Host, state.Host),
		PathPrefix:      diffString(plan.PathPrefix, state.PathPrefix),
		Username:        diffString(plan.Username, state.Username),
		KnownHosts:      diffString(plan.KnownHosts, state.KnownHosts),
		Global:          changedBool(plan.Global, state.Global),
		VCSConnectionID: diffString(plan.VCSConnectionID, state.VCSConnectionID),
	}
	if !plan.Token.IsNull() && !plan.Token.IsUnknown() && !plan.Token.Equal(state.Token) {
		o.Token = plan.Token.ValueStringPointer()
	}
	if !plan.PrivateKey.IsNull() && !plan.PrivateKey.IsUnknown() && !plan.PrivateKey.Equal(state.PrivateKey) {
		o.PrivateKey = plan.PrivateKey.ValueStringPointer()
	}
	return o
}

// gitCredentialOptionsEmpty reports whether o changes nothing.
func gitCredentialOptionsEmpty(o stackweaver.GitCredentialOptions) bool {
	return o.Name == nil && o.Host == nil && o.PathPrefix == nil && o.Username == nil && o.Token == nil &&
		o.PrivateKey == nil && o.KnownHosts == nil && o.Global == nil && o.VCSConnectionID == nil
}

// gitCredentialGrantChanges are the grant writes an update sends.
type gitCredentialGrantChanges struct {
	addWorkspaces, removeWorkspaces, addProjects, removeProjects []string
}

func gitCredentialGrantDiff(plan, state modelStackweaverGitCredential) gitCredentialGrantChanges {
	pw, sw := setStrings(plan.WorkspaceIDs), setStrings(state.WorkspaceIDs)
	pp, sp := setStrings(plan.ProjectIDs), setStrings(state.ProjectIDs)
	return gitCredentialGrantChanges{
		addWorkspaces:    setDiff(pw, sw),
		removeWorkspaces: setDiff(sw, pw),
		addProjects:      setDiff(pp, sp),
		removeProjects:   setDiff(sp, pp),
	}
}

// gitCredentialAttribute maps an API validation pointer, such as data.attributes.path-prefix, to the
// attribute it names, or returns false.
func gitCredentialAttribute(err error) (path.Path, bool) {
	var apiErr *stackweaver.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 422 {
		return path.Empty(), false
	}
	pointer, _, ok := strings.Cut(apiErr.Detail, ":")
	if !ok {
		return path.Empty(), false
	}
	names := map[string]string{
		"data.attributes.name": "name", "data.attributes.kind": "kind", "data.attributes.host": "host",
		"data.attributes.path-prefix": "path_prefix", "data.attributes.username": "username",
		"data.attributes.token": "token", "data.attributes.private-key": "private_key",
		"data.attributes.known-hosts": "known_hosts", "data.attributes.global": "global",
		"data.relationships.vcs-connection": "vcs_connection_id",
	}
	name, ok := names[strings.TrimSpace(pointer)]
	if !ok {
		return path.Empty(), false
	}
	return path.Root(name), true
}

// addGitCredentialError reports err under summary, on the attribute an API validation error names.
func addGitCredentialError(diags *diag.Diagnostics, summary string, err error) {
	if p, ok := gitCredentialAttribute(err); ok {
		diags.AddAttributeError(p, summary, err.Error())
		return
	}
	diags.AddError(summary, err.Error())
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverGitCredential) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// Metadata implements resource.Resource.
func (r *resourceStackweaverGitCredential) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_git_credential"
}

// gitHostPattern accepts a value the API stores unchanged: no upper-case letters, whitespace, scheme,
// path or user.
var gitHostPattern = regexp.MustCompile(`^[^A-Z\s/@]+$`)

// gitPathPrefixPattern accepts a value the API stores unchanged: no surrounding slashes or whitespace.
var gitPathPrefixPattern = regexp.MustCompile(`^[^/\s](.*[^/\s])?$`)

// Schema implements resource.Resource.
func (r *resourceStackweaverGitCredential) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Git credential: what OpenTofu runs fetch private Git module sources with, granted to the organization, projects or workspaces.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The Git credential's id.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"organization": schema.StringAttribute{
				Description:   "The name of the organization the credential belongs to. Changing it replaces the credential.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{trimmedValue()},
			},
			"name": schema.StringAttribute{
				Description: "The credential's name, unique within the organization.",
				Required:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"kind": schema.StringAttribute{
				Description: "The kind of credential: github-app, https-token or ssh-key. Changing it replaces the credential.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{stringvalidator.OneOf(
					stackweaver.GitCredentialKindGitHubApp, stackweaver.GitCredentialKindHTTPSToken, stackweaver.GitCredentialKindSSHKey)},
			},
			"host": schema.StringAttribute{
				Description: "The lower-case host, with an optional port, the credential serves. Required for https-token; github.com for github-app; optional for ssh-key, where it is unset to serve any host whose key is pinned.",
				Optional:    true,
				Computed:    true,
				Validators: []validator.String{stringvalidator.RegexMatches(gitHostPattern,
					"must be a lower-case host with an optional port, such as git.example.com or git.example.com:8443")},
			},
			"path_prefix": schema.StringAttribute{
				Description: "The repository path the credential is limited to, in whole segments, such as acme or acme/modules.",
				Optional:    true,
				Validators: []validator.String{stringvalidator.RegexMatches(gitPathPrefixPattern,
					"must not be empty or start or end with a slash or whitespace, because Stackweaver trims them")},
			},
			"username": schema.StringAttribute{
				Description: "The username an https-token credential sends with its token. Defaults to git.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"token": schema.StringAttribute{
				Description: "The token of an https-token credential. Write-only: Stackweaver never returns it, so Terraform keeps the configured value.",
				Optional:    true,
				Sensitive:   true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"private_key": schema.StringAttribute{
				Description: "The unencrypted OpenSSH or PEM private key of an ssh-key credential. Write-only: Stackweaver never returns it, so Terraform keeps the configured value.",
				Optional:    true,
				Sensitive:   true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"known_hosts": schema.StringAttribute{
				Description: "OpenSSH known_hosts lines that pin the host keys an ssh-key credential trusts.",
				Optional:    true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"global": schema.BoolAttribute{
				Description: "Whether the credential is granted to every workspace of the organization. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"vcs_connection_id": schema.StringAttribute{
				Description: "The GitHub App VCS connection a github-app credential mints its tokens with.",
				Optional:    true,
				Validators:  []validator.String{canonicalID()},
			},
			"workspace_ids": schema.SetAttribute{
				Description: "The workspaces the credential is granted to.",
				Optional:    true,
				ElementType: types.StringType,
				Validators:  []validator.Set{setvalidator.ValueStringsAre(trimmedValue())},
			},
			"project_ids": schema.SetAttribute{
				Description: "The projects the credential is granted to.",
				Optional:    true,
				ElementType: types.StringType,
				Validators:  []validator.Set{setvalidator.ValueStringsAre(canonicalID())},
			},
			"secret_set": schema.BoolAttribute{
				Description:   "Whether Stackweaver holds a token or private key for the credential.",
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// gitCredentialConfigErrors states, per attribute, what the API would refuse for a known kind. Unknown
// values are not judged.
func gitCredentialConfigErrors(m modelStackweaverGitCredential) map[string]string {
	if m.Kind.IsNull() || m.Kind.IsUnknown() {
		return nil
	}
	kind := m.Kind.ValueString()
	set := func(v attr.Value) bool { return !v.IsNull() && !v.IsUnknown() }
	missing := func(v attr.Value) bool { return v.IsNull() }
	out := map[string]string{}
	refuse := func(name string, v attr.Value, owner string) {
		if set(v) {
			out[name] = fmt.Sprintf("only %s credential has %s", gitCredentialKindPhrase[owner], name)
		}
	}
	switch kind {
	case stackweaver.GitCredentialKindHTTPSToken:
		if missing(m.Host) {
			out["host"] = "an https-token credential needs host"
		}
		if missing(m.Token) {
			out["token"] = "an https-token credential needs token"
		}
		refuse("private_key", m.PrivateKey, stackweaver.GitCredentialKindSSHKey)
		refuse("known_hosts", m.KnownHosts, stackweaver.GitCredentialKindSSHKey)
		refuse("vcs_connection_id", m.VCSConnectionID, stackweaver.GitCredentialKindGitHubApp)
	case stackweaver.GitCredentialKindSSHKey:
		if missing(m.PrivateKey) {
			out["private_key"] = "an ssh-key credential needs private_key"
		}
		if missing(m.Host) && set(m.PathPrefix) {
			out["path_prefix"] = "a path prefix needs a host"
		}
		refuse("token", m.Token, stackweaver.GitCredentialKindHTTPSToken)
		refuse("username", m.Username, stackweaver.GitCredentialKindHTTPSToken)
		refuse("vcs_connection_id", m.VCSConnectionID, stackweaver.GitCredentialKindGitHubApp)
	case stackweaver.GitCredentialKindGitHubApp:
		if missing(m.VCSConnectionID) {
			out["vcs_connection_id"] = "a github-app credential needs vcs_connection_id, a GitHub App VCS connection"
		}
		if set(m.Host) && m.Host.ValueString() != "github.com" {
			out["host"] = "a github-app credential serves only github.com"
		}
		refuse("token", m.Token, stackweaver.GitCredentialKindHTTPSToken)
		refuse("username", m.Username, stackweaver.GitCredentialKindHTTPSToken)
		refuse("private_key", m.PrivateKey, stackweaver.GitCredentialKindSSHKey)
		refuse("known_hosts", m.KnownHosts, stackweaver.GitCredentialKindSSHKey)
	}
	return out
}

// gitCredentialKindPhrase is each kind with its article.
var gitCredentialKindPhrase = map[string]string{
	stackweaver.GitCredentialKindGitHubApp:  "a github-app",
	stackweaver.GitCredentialKindHTTPSToken: "an https-token",
	stackweaver.GitCredentialKindSSHKey:     "an ssh-key",
}

// ValidateConfig refuses at plan the attributes the API refuses for the configured kind.
func (r *resourceStackweaverGitCredential) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg modelStackweaverGitCredential
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	errs := gitCredentialConfigErrors(cfg)
	names := make([]string, 0, len(errs))
	for name := range errs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid Git credential", errs[name]+".")
	}
}

// ModifyPlan plans the host and username the API stores for the kind when none is configured, so a
// removed value plans its default (or null) instead of staying unknown.
func (r *resourceStackweaverGitCredential) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var cfg modelStackweaverGitCredential
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Kind.IsNull() || cfg.Kind.IsUnknown() {
		return
	}
	kind := cfg.Kind.ValueString()
	if cfg.Host.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("host"), gitCredentialDefaultHost(kind))...)
	}
	if cfg.Username.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("username"), gitCredentialDefaultUsername(kind))...)
	}
}

func (r *resourceStackweaverGitCredential) service() (*stackweaver.GitCredentialsService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_git_credential resources")
	}
	return stackweaver.NewGitCredentialsService(r.config.Stackweaver), nil
}

// Create implements resource.Resource.
func (r *resourceStackweaverGitCredential) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverGitCredential
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	g, err := svc.Create(ctx, plan.Organization.ValueString(), gitCredentialCreateOptions(plan))
	if err != nil {
		addGitCredentialError(&resp.Diagnostics, "Error creating Git credential", err)
		return
	}
	plan.applyServer(g)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverGitCredential) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverGitCredential
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	g, err := svc.Read(ctx, state.ID.ValueString())
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading Git credential", err.Error())
		return
	}
	state.applyServer(g)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource: a PATCH of the changed attributes, then the grant writes,
// then a read of the result.
func (r *resourceStackweaverGitCredential) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state modelStackweaverGitCredential
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	id := state.ID.ValueString()
	if o := gitCredentialUpdateOptions(plan, state); !gitCredentialOptionsEmpty(o) {
		if _, err := svc.Update(ctx, id, o); err != nil {
			addGitCredentialError(&resp.Diagnostics, "Error updating Git credential", err)
			return
		}
	}
	g := gitCredentialGrantDiff(plan, state)
	for _, w := range []struct {
		what string
		ids  []string
		send func(context.Context, string, []string) error
	}{
		{"granting workspaces", g.addWorkspaces, svc.GrantWorkspaces},
		{"revoking workspaces", g.removeWorkspaces, svc.RevokeWorkspaces},
		{"granting projects", g.addProjects, svc.GrantProjects},
		{"revoking projects", g.removeProjects, svc.RevokeProjects},
	} {
		if err := w.send(ctx, id, w.ids); err != nil {
			resp.Diagnostics.AddError("Error updating Git credential grants", fmt.Sprintf("%s %s: %s", w.what, strings.Join(w.ids, ", "), err))
			return
		}
	}
	cred, err := svc.Read(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Git credential", err.Error())
		return
	}
	plan.applyServer(cred)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverGitCredential) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverGitCredential
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}
	if err := svc.Delete(ctx, state.ID.ValueString()); err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting Git credential", err.Error())
	}
}

// ImportState implements resource.ResourceWithImportState: the import ID is the credential's id, and
// the read fills the organization from the organization relationship.
func (r *resourceStackweaverGitCredential) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
