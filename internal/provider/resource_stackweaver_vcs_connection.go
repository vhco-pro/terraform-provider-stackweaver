// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. A Generic Git connection: a VCS connection
// to any Git server over HTTPS or SSH. GitHub and Azure DevOps connections are made in the browser,
// so vcs_provider takes git only.
var (
	_ resource.Resource                   = &resourceStackweaverVCSConnection{}
	_ resource.ResourceWithConfigure      = &resourceStackweaverVCSConnection{}
	_ resource.ResourceWithImportState    = &resourceStackweaverVCSConnection{}
	_ resource.ResourceWithModifyPlan     = &resourceStackweaverVCSConnection{}
	_ resource.ResourceWithValidateConfig = &resourceStackweaverVCSConnection{}
)

// NewVCSConnectionResource is the factory registered in frameworkResources.
func NewVCSConnectionResource() resource.Resource {
	return &resourceStackweaverVCSConnection{}
}

type resourceStackweaverVCSConnection struct {
	config ConfiguredClient
}

type modelStackweaverVCSConnectionResource struct {
	ID                types.String `tfsdk:"id"`
	Organization      types.String `tfsdk:"organization"`
	VCSProvider       types.String `tfsdk:"vcs_provider"`
	Name              types.String `tfsdk:"name"`
	URL               types.String `tfsdk:"url"`
	AuthMethod        types.String `tfsdk:"auth_method"`
	Username          types.String `tfsdk:"username"`
	Token             types.String `tfsdk:"token"`
	PrivateKey        types.String `tfsdk:"private_key"`
	Passphrase        types.String `tfsdk:"passphrase"`
	CredentialVersion types.Int64  `tfsdk:"credential_version"`
	GenerateKey       types.Bool   `tfsdk:"generate_key"`
	KnownHosts        types.String `tfsdk:"known_hosts"`
	CACertificate     types.String `tfsdk:"ca_certificate"`
	TestRepository    types.String `tfsdk:"test_repository"`
	PublicKey         types.String `tfsdk:"public_key"`
	VerifiedAt        types.String `tfsdk:"verified_at"`
	Capabilities      types.List   `tfsdk:"capabilities"`
}

// applyServer stores connection c. A setting that the API rewrote without changing its meaning keeps
// its prior spelling, because Terraform refuses a result that differs from the configuration.
func (m *modelStackweaverVCSConnectionResource) applyServer(c *stackweaver.VCSGitConnection) {
	m.ID = types.StringValue(c.ID)
	m.VCSProvider = types.StringValue(c.Provider)
	m.Name = types.StringValue(c.Name)
	m.URL = keepSpelling(m.URL, c.URL, normalizeVCSConnectionURL)
	m.AuthMethod = types.StringValue(c.AuthMethod)
	m.Username = stringOrNull(c.Username)
	m.KnownHosts = keepSpelling(m.KnownHosts, c.KnownHosts, trustedHostKeys)
	m.CACertificate = keepSpelling(m.CACertificate, c.CACertificate, certificateBlocks)
	m.PublicKey = stringOrNull(c.PublicKey)
	m.VerifiedAt = types.StringPointerValue(c.VerifiedAt)
	m.Capabilities = capabilityList(c.Capabilities)
}

func normalizeVCSConnectionURL(url string) string {
	return strings.TrimSuffix(url, "/")
}

// keepSpelling is prior when it means the same as server under normalize, and server otherwise.
func keepSpelling(prior types.String, server string, normalize func(string) string) types.String {
	if !prior.IsNull() && !prior.IsUnknown() && normalize(prior.ValueString()) == normalize(server) {
		return prior
	}
	return stringOrNull(server)
}

// trustedHostKeys is what known_hosts lines trust and revoke, whatever their order, comments and
// spacing. The host is left out: the API accepts lines for the connection's own host only.
func trustedHostKeys(lines string) string {
	var keys []string
	for line := range strings.Lines(lines) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		marker := ""
		if strings.HasPrefix(fields[0], "@") {
			marker, fields = fields[0], fields[1:]
		}
		if len(fields) < 3 {
			keys = append(keys, strings.TrimSpace(line))
			continue
		}
		keys = append(keys, marker+" "+fields[1]+" "+fields[2])
	}
	slices.Sort(keys)
	return strings.Join(slices.Compact(keys), "\n")
}

// certificateBlocks is the certificates of a PEM bundle, without the text around them.
func certificateBlocks(bundle string) string {
	var out strings.Builder
	rest := []byte(bundle)
	for {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return out.String()
		}
		out.Write(pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes}))
	}
}

// capabilityList keeps a list the API did not send null.
func capabilityList(capabilities []string) types.List {
	list, _ := platformStringList(capabilities) // string elements cannot fail
	return list
}

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverVCSConnection) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *resourceStackweaverVCSConnection) service(diags *diag.Diagnostics) *stackweaver.VCSGitConnectionsService {
	if r.config.Stackweaver == nil {
		diags.AddError("Provider not configured", "The Stackweaver API client is not configured. Set the provider hostname and token.")
		return nil
	}
	return stackweaver.NewVCSGitConnectionsService(r.config.Stackweaver)
}

// Metadata implements resource.Resource.
func (r *resourceStackweaverVCSConnection) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vcs_connection"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverVCSConnection) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixed := func(description string, validators ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{
			Description: description + " Changing it replaces the connection.",
			Required:    true,
			Validators:  append([]validator.String{trimmedValue()}, validators...),
		}
	}
	secret := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			Description: description + " Write-only: Terraform keeps it in no plan and no state, and needs version 1.11 or later. It is sent on create and when credential_version changes.",
			Optional:    true,
			Sensitive:   true,
			WriteOnly:   true,
			Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
		}
	}
	resp.Schema = schema.Schema{
		Description: "A Generic Git connection: a VCS connection to any Git server over HTTPS or SSH.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The VCS connection's ID.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"organization": fixed("The name of the organization the connection belongs to."),
			"vcs_provider": fixed("The VCS provider: git.", stringvalidator.OneOf(stackweaver.VCSProviderGit)),
			"name":         fixed("The connection's name, unique among the organization's Generic Git connections."),
			"url":          fixed("The server's address: https://host[:port][/prefix], ssh://user@host[:port][/prefix] or user@host:[prefix]. A trailing slash is ignored."),
			"auth_method": fixed("How to authenticate: token or none with an HTTPS address, ssh_key with an SSH address.",
				stringvalidator.OneOf(stackweaver.GitAuthToken, stackweaver.GitAuthSSHKey, stackweaver.GitAuthNone)),
			"username": schema.StringAttribute{
				Description:   "The user name sent with the token. Defaults to git.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{trimmedValue()},
			},
			"token":       secret("The token or password of the token method."),
			"private_key": secret("The private key of the ssh_key method, unless generate_key is true."),
			"passphrase":  secret("The passphrase of private_key. Stackweaver decrypts the key with it once and does not store it."),
			"credential_version": schema.Int64Attribute{
				Description: "Version of the write-only credential. Change it to send token, or private_key and passphrase, again. Set it when configuring generate_key = false for an imported SSH connection.",
				Optional:    true,
			},
			"generate_key": schema.BoolAttribute{
				Description:   "Whether Stackweaver generates the SSH key, so that the private key never leaves it. Turning it on for a connection with a key of your own replaces the connection.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{generateKeyPlan{}},
			},
			"known_hosts": schema.StringAttribute{
				Description:   "OpenSSH known_hosts lines with the server's host keys. Required with an SSH address, except for github.com, gitlab.com, bitbucket.org and ssh.dev.azure.com on port 22, whose keys Stackweaver fills in.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"ca_certificate": schema.StringAttribute{
				Description: "PEM certificates of the authority that signed the certificate of an HTTPS server, trusted beside the public ones.",
				Optional:    true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"test_repository": schema.StringAttribute{
				Description: "Path of a repository that the connection can read. Required when creating without a generated key and when updating connection settings. Stackweaver tests the connection with this repository before saving it.",
				Optional:    true,
				Validators:  []validator.String{trimmedValue()},
			},
			"public_key": schema.StringAttribute{
				Description: "The public half of the SSH key, to add to the server as a read-only deploy key.",
				Computed:    true,
			},
			"verified_at": schema.StringAttribute{
				Description: "When the connection last passed a test. Null until then.",
				Computed:    true,
			},
			"capabilities": schema.ListAttribute{
				Description:   "What the connection can do, such as branch-listing.",
				Computed:      true,
				ElementType:   types.StringType,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// generateKeyPlan plans generate_key: left out it is false, but it stays null on an imported
// connection, of which nobody knows who made the key.
type generateKeyPlan struct{}

func (generateKeyPlan) Description(context.Context) string {
	return "Defaults to false on create and stays null after import when omitted."
}

func (m generateKeyPlan) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (generateKeyPlan) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.ConfigValue.IsNull() {
		resp.PlanValue = types.BoolValue(false)
		if !req.State.Raw.IsNull() && req.StateValue.IsNull() {
			resp.PlanValue = types.BoolNull()
		}
	}
}

// vcsConnectionConfigErrors states, per attribute, what the API would refuse. Unknown values are not
// judged.
func vcsConnectionConfigErrors(m modelStackweaverVCSConnectionResource) map[string]string {
	out := map[string]string{}
	if m.AuthMethod.IsNull() || m.AuthMethod.IsUnknown() || m.GenerateKey.IsUnknown() {
		return out
	}
	method, generate := m.AuthMethod.ValueString(), m.GenerateKey.ValueBool()
	refuse := func(name string, v attr.Value, why string) {
		if !v.IsNull() && !v.IsUnknown() {
			out[name] = why
		}
	}
	if method != stackweaver.GitAuthToken {
		refuse("username", m.Username, "only the token method takes username")
		refuse("token", m.Token, "only the token method takes token")
	} else if m.Token.IsNull() {
		out["token"] = "the token method needs token"
	}
	if method == stackweaver.GitAuthSSHKey {
		refuse("ca_certificate", m.CACertificate, "only an HTTPS address takes ca_certificate")
		switch {
		case generate:
			refuse("private_key", m.PrivateKey, "set either private_key or generate_key")
		case m.PrivateKey.IsNull():
			out["private_key"] = "the ssh_key method needs private_key, or generate_key set to true"
		}
		if m.PrivateKey.IsNull() {
			refuse("passphrase", m.Passphrase, "passphrase needs private_key")
		}
	} else {
		refuse("private_key", m.PrivateKey, "only the ssh_key method takes private_key")
		refuse("passphrase", m.Passphrase, "only the ssh_key method takes passphrase")
		refuse("known_hosts", m.KnownHosts, "only the ssh_key method takes known_hosts")
		if generate {
			out["generate_key"] = "only the ssh_key method takes generate_key"
		}
	}
	if !generate && m.TestRepository.IsNull() {
		out["test_repository"] = "Stackweaver tests the connection before it saves it, so name a repository that the credential can read"
	}
	if !m.URL.IsNull() && !m.URL.IsUnknown() {
		if https := strings.HasPrefix(m.URL.ValueString(), "https://"); https == (method == stackweaver.GitAuthSSHKey) {
			out["auth_method"] = "use token or none with an https:// address, and ssh_key with an SSH address"
		}
	}
	return out
}

// ValidateConfig implements resource.ResourceWithValidateConfig.
func (r *resourceStackweaverVCSConnection) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config modelStackweaverVCSConnectionResource
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, why := range vcsConnectionConfigErrors(config) {
		resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid VCS connection", why+".")
	}
}

// ModifyPlan distinguishes replacements from in-place changes that the API must test.
func (r *resourceStackweaverVCSConnection) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state, config modelStackweaverVCSConnectionResource
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, field := range []struct {
		name        string
		plan, state types.String
	}{
		{"organization", plan.Organization, state.Organization},
		{"vcs_provider", plan.VCSProvider, state.VCSProvider},
		{"name", plan.Name, state.Name},
		{"auth_method", plan.AuthMethod, state.AuthMethod},
	} {
		if !field.plan.Equal(field.state) {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root(field.name))
		}
	}
	if !plan.URL.Equal(state.URL) && normalizeVCSConnectionURL(plan.URL.ValueString()) != normalizeVCSConnectionURL(state.URL.ValueString()) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("url"))
	}
	// The API stages a generated key on update. Creating it as the active key requires replacement.
	if state.GenerateKey.Equal(types.BoolValue(false)) && plan.GenerateKey.ValueBool() {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("generate_key"))
	}
	if len(resp.RequiresReplace) != 0 {
		return
	}
	validateVCSConnectionCredentialVersion(plan, state, config, &resp.Diagnostics)
	if _, changed := vcsConnectionUpdateOptions(plan, state, config); changed && plan.TestRepository.IsNull() {
		addVCSConnectionTestRepositoryError(&resp.Diagnostics)
	}
}

func validateVCSConnectionCredentialVersion(plan, state, config modelStackweaverVCSConnectionResource, diags *diag.Diagnostics) {
	if state.GenerateKey.IsNull() && plan.GenerateKey.Equal(types.BoolValue(false)) &&
		plan.AuthMethod.ValueString() == stackweaver.GitAuthSSHKey && !config.PrivateKey.IsNull() && plan.CredentialVersion.IsNull() {
		diags.AddAttributeError(path.Root("credential_version"), "Credential version required",
			"Set credential_version to send the private key when setting generate_key to false on an imported connection.")
	}
}

func addVCSConnectionTestRepositoryError(diags *diag.Diagnostics) {
	diags.AddAttributeError(path.Root("test_repository"), "Test repository required",
		"Stackweaver tests a change before it saves it. Set test_repository to a repository that the credential can read.")
}

// vcsConnectionUpdateOptions are what an update sends: only what changed, with the repository to test
// it with. The credential is sent when its version changed, or when a key of the configuration takes
// the place of a generated one. It reports false when nothing changed at the API.
func vcsConnectionUpdateOptions(plan, state, config modelStackweaverVCSConnectionResource) (stackweaver.VCSGitConnectionOptions, bool) {
	o := stackweaver.VCSGitConnectionOptions{}
	changed := func(plan, state types.String) *string {
		if plan.IsUnknown() || plan.Equal(state) {
			return nil
		}
		v := plan.ValueString()
		return &v
	}
	o.Username = changed(plan.Username, state.Username)
	if !plan.KnownHosts.IsNull() {
		hostKeys := changed(plan.KnownHosts, state.KnownHosts)
		if hostKeys != nil && trustedHostKeys(*hostKeys) != trustedHostKeys(state.KnownHosts.ValueString()) {
			o.KnownHosts = hostKeys
		}
	}
	o.CACertificate = changed(plan.CACertificate, state.CACertificate)
	if (!plan.CredentialVersion.IsUnknown() && !plan.CredentialVersion.Equal(state.CredentialVersion)) ||
		(state.GenerateKey.ValueBool() && plan.GenerateKey.Equal(types.BoolValue(false))) {
		o.Token, o.PrivateKey, o.Passphrase = knownString(config.Token), knownString(config.PrivateKey), knownString(config.Passphrase)
	}
	if o == (stackweaver.VCSGitConnectionOptions{}) {
		return o, false
	}
	o.TestRepository = knownString(plan.TestRepository)
	return o, true
}

// addVCSConnectionWriteError removes credentials sent with a write from the API error.
func addVCSConnectionWriteError(diags *diag.Diagnostics, summary string, err error, options stackweaver.VCSGitConnectionOptions) {
	var secrets []string
	for _, secret := range []*string{options.Token, options.PrivateKey, options.Passphrase} {
		if secret == nil || *secret == "" {
			continue
		}
		secrets = append(secrets, *secret)
		if trimmed := strings.TrimSpace(*secret); trimmed != "" && trimmed != *secret {
			secrets = append(secrets, trimmed)
		}
	}
	if options.PrivateKey != nil {
		for line := range strings.Lines(*options.PrivateKey) {
			if line = strings.TrimSpace(line); line != "" {
				secrets = append(secrets, line)
			}
		}
	}
	// Match a full key before its first line, or a longer secret before one that prefixes it.
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	var replacements []string
	for _, secret := range secrets {
		replacements = append(replacements, secret, "[redacted]")
	}
	diags.AddError(summary, strings.NewReplacer(replacements...).Replace(err.Error()))
}

// Create implements resource.Resource.
func (r *resourceStackweaverVCSConnection) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config modelStackweaverVCSConnectionResource
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	o := stackweaver.VCSGitConnectionOptions{
		Name:           plan.Name.ValueStringPointer(),
		URL:            plan.URL.ValueStringPointer(),
		AuthMethod:     plan.AuthMethod.ValueStringPointer(),
		Username:       knownString(plan.Username),
		Token:          knownString(config.Token),
		PrivateKey:     knownString(config.PrivateKey),
		Passphrase:     knownString(config.Passphrase),
		GenerateKey:    plan.GenerateKey.ValueBool(),
		KnownHosts:     knownString(plan.KnownHosts),
		CACertificate:  knownString(plan.CACertificate),
		TestRepository: knownString(plan.TestRepository),
	}
	if o.GenerateKey {
		// The API refuses a test here: the server does not have the public key yet.
		o.TestRepository = nil
	}
	c, err := svc.Create(ctx, plan.Organization.ValueString(), o)
	if err != nil {
		addVCSConnectionWriteError(&resp.Diagnostics, "Error creating VCS connection", err, o)
		return
	}
	plan.applyServer(c)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverVCSConnection) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverVCSConnectionResource
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	c, err := svc.Read(ctx, state.ID.ValueString())
	if errors.Is(err, stackweaver.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading VCS connection", err.Error())
		return
	}
	if c.Provider != stackweaver.VCSProviderGit {
		resp.Diagnostics.AddError("Unsupported VCS connection",
			fmt.Sprintf("VCS connection %s is a %s connection. This resource manages Generic Git connections only; read others with the stackweaver_vcs_connection data source.", c.ID, c.Provider))
		return
	}
	state.applyServer(c)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverVCSConnection) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config modelStackweaverVCSConnectionResource
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateVCSConnectionCredentialVersion(plan, state, config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	id := state.ID.ValueString()
	var c *stackweaver.VCSGitConnection
	var err error
	o, changed := vcsConnectionUpdateOptions(plan, state, config)
	if changed {
		if o.TestRepository == nil {
			addVCSConnectionTestRepositoryError(&resp.Diagnostics)
			return
		}
		c, err = svc.Update(ctx, id, o)
	} else {
		c, err = svc.Read(ctx, id)
	}
	if err != nil {
		addVCSConnectionWriteError(&resp.Diagnostics, "Error updating VCS connection", err, o)
		return
	}
	plan.applyServer(c)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverVCSConnection) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverVCSConnectionResource
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	svc := r.service(&resp.Diagnostics)
	if svc == nil {
		return
	}
	if err := svc.Delete(ctx, state.ID.ValueString()); err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		addVCSConnectionWriteError(&resp.Diagnostics, "Error deleting VCS connection", err, stackweaver.VCSGitConnectionOptions{})
	}
}

// ImportState implements resource.ResourceWithImportState. The import ID is <organization>/<id>,
// because the API answers the organization's ID and not its name.
func (r *resourceStackweaverVCSConnection) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	organization, id, ok := strings.Cut(req.ID, "/")
	if !ok || organization == "" || id == "" {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected <organization>/<VCS connection ID>, got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), organization)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
