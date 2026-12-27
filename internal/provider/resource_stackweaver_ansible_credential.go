// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-provider-tfe/internal/stackweaver"
)

// Native resource - no terraform-provider-tfe equivalent. Served by the native
// internal/stackweaver client and registered only under its primary
// "stackweaver_ansible_credential" name (native resources get NO tfe_ alias).
//
// Secret material is accepted on write and never echoed by credential reads, so
// Read never overwrites the secret attributes: Terraform keeps them in state as
// sensitive values, except the write-only ssh_passphrase, and presence is tracked
// via the computed has_* booleans.
var (
	_ resource.Resource                = &resourceStackweaverAnsibleCredential{}
	_ resource.ResourceWithConfigure   = &resourceStackweaverAnsibleCredential{}
	_ resource.ResourceWithImportState = &resourceStackweaverAnsibleCredential{}
	_ resource.ResourceWithModifyPlan  = &resourceStackweaverAnsibleCredential{}

	_ resource.ResourceWithValidateConfig = &resourceStackweaverAnsibleCredential{}
	_ resource.ResourceWithUpgradeState   = &resourceStackweaverAnsibleCredential{}
)

// NewAnsibleCredentialResource is the factory registered in frameworkResources.
func NewAnsibleCredentialResource() resource.Resource {
	return &resourceStackweaverAnsibleCredential{}
}

type resourceStackweaverAnsibleCredential struct {
	config ConfiguredClient
}

// modelStackweaverAnsibleCredential maps the resource schema to a struct.
type modelStackweaverAnsibleCredential struct {
	ID                  types.String `tfsdk:"id"`
	Organization        types.String `tfsdk:"organization"`
	ProjectID           types.String `tfsdk:"project_id"`
	OrganizationWide    types.Bool   `tfsdk:"organization_wide"`
	Name                types.String `tfsdk:"name"`
	Description         types.String `tfsdk:"description"`
	CredentialType      types.String `tfsdk:"credential_type"`
	Username            types.String `tfsdk:"username"`
	AzureTenantID       types.String `tfsdk:"azure_tenant_id"`
	AzureClientID       types.String `tfsdk:"azure_client_id"`
	AzureSubscriptionID types.String `tfsdk:"azure_subscription_id"`
	SSHPort             types.Int64  `tfsdk:"ssh_port"`
	SSHBecomeUser       types.String `tfsdk:"ssh_become_user"`
	BecomeMethod        types.String `tfsdk:"become_method"`
	VaultID             types.String `tfsdk:"vault_id"`

	// SSHPassphrase is write-only: only the configuration holds it, never a plan or state.
	SSHPassphrase        types.String `tfsdk:"ssh_passphrase"`
	SSHPassphraseVersion types.Int64  `tfsdk:"ssh_passphrase_version"`

	// Secrets kept in state as sensitive values; credential reads never return them.
	SSHPrivateKey      types.String `tfsdk:"ssh_private_key"`
	Password           types.String `tfsdk:"password"`
	VaultPassword      types.String `tfsdk:"vault_password"`
	BecomePassword     types.String `tfsdk:"become_password"`
	AWSAccessKeyID     types.String `tfsdk:"aws_access_key_id"`
	AWSSecretAccessKey types.String `tfsdk:"aws_secret_access_key"`
	AzureClientSecret  types.String `tfsdk:"azure_client_secret"`
	GCPServiceAccount  types.String `tfsdk:"gcp_service_account"`

	// The type and the values of a custom credential. SecretInputs is write-only: only the configuration
	// holds it, never a plan or state.
	CredentialTypeID    types.String `tfsdk:"credential_type_id"`
	Inputs              types.Map    `tfsdk:"inputs"`
	SecretInputs        types.Map    `tfsdk:"secret_inputs"`
	SecretInputsVersion types.Int64  `tfsdk:"secret_inputs_version"`

	// Presence readbacks for the five secrets the API reports on.
	HasSSHPrivateKey  types.Bool `tfsdk:"has_ssh_private_key"`
	HasSSHPassphrase  types.Bool `tfsdk:"has_ssh_passphrase"`
	HasPassword       types.Bool `tfsdk:"has_password"`
	HasVaultPassword  types.Bool `tfsdk:"has_vault_password"`
	HasBecomePassword types.Bool `tfsdk:"has_become_password"`
}

// applyReadable overlays the server-returned readable fields onto the model,
// leaving the secrets and organization untouched (the API cannot return those), and
// the scope to applyScope and Read.
func (m *modelStackweaverAnsibleCredential) applyReadable(c *stackweaver.AnsibleCredential) {
	m.ID = types.StringValue(c.ID)
	m.Name = types.StringValue(c.Name)
	m.Description = types.StringValue(c.Description)
	m.CredentialType = types.StringValue(c.Type)
	m.Username = types.StringValue(c.Username)
	m.AzureTenantID = types.StringValue(c.AzureTenantID)
	m.AzureClientID = types.StringValue(c.AzureClientID)
	m.AzureSubscriptionID = types.StringValue(c.AzureSubscriptionID)
	m.SSHPort = types.Int64Null()
	if c.SSHPort != 0 {
		m.SSHPort = types.Int64Value(c.SSHPort)
	}
	m.SSHBecomeUser = settingValue(c.SSHBecomeUser)
	m.BecomeMethod = settingValue(c.BecomeMethod)
	m.VaultID = settingValue(c.VaultID)
	m.HasSSHPrivateKey = types.BoolValue(c.HasSSHPrivateKey)
	m.HasSSHPassphrase = types.BoolValue(c.HasSSHPassphrase)
	m.HasPassword = types.BoolValue(c.HasPassword)
	m.HasVaultPassword = types.BoolValue(c.HasVaultPassword)
	m.HasBecomePassword = types.BoolValue(c.HasBecomePassword)
}

// vaultIDValidators hold a vault ID to Stackweaver's rule. An @ ends the label in --vault-id, and a semicolon
// ends it in the header of an encrypted file, which is ASCII text.
func vaultIDValidators() []validator.String {
	return []validator.String{
		stringvalidator.LengthBetween(1, 100),
		stringvalidator.RegexMatches(regexp.MustCompile(`^[^@;]*$`), "must not contain @ or a semicolon"),
		stringvalidator.RegexMatches(regexp.MustCompile(`^[[:print:]]*$`), "must contain only ASCII characters and no control character"),
		stringvalidator.RegexMatches(regexp.MustCompile(`^[^ ](.*[^ ])?$`), "must not start or end with white space"),
	}
}

// settingValue is a connection setting or a vault ID read from the API, whose empty value means that it is not set.
func settingValue(value string) types.String {
	if value == "" {
		return types.StringNull()
	}
	return types.StringValue(value)
}

// setConnection puts into options what an update changes of the connection settings, the key and the
// passphrase, and nothing for the rest. passphrase is the configuration's: a plan holds none. It goes
// with a new key, empty when that key has none, and when its version changed.
func (m *modelStackweaverAnsibleCredential) setConnection(options *stackweaver.AnsibleCredentialUpdateOptions, state *modelStackweaverAnsibleCredential, passphrase types.String) {
	// Another type has none of the settings, and the API refuses an attempt to clear one.
	if isMachineCredential(m.CredentialType) {
		if !m.SSHPort.Equal(state.SSHPort) {
			options.SSHPort = m.SSHPort.ValueInt64Pointer()
			if m.SSHPort.IsNull() {
				options.SSHPort = new(int64)
			}
		}
		for _, setting := range []struct {
			planned, stored types.String
			option          **string
		}{
			{m.SSHBecomeUser, state.SSHBecomeUser, &options.SSHBecomeUser},
			{m.BecomeMethod, state.BecomeMethod, &options.BecomeMethod},
		} {
			if !setting.planned.Equal(setting.stored) {
				value := setting.planned.ValueString()
				*setting.option = &value
			}
		}
	}
	newKey := m.SSHPrivateKey.ValueString() != "" && !m.SSHPrivateKey.Equal(state.SSHPrivateKey)
	if newKey {
		options.SSHPrivateKey = m.SSHPrivateKey.ValueStringPointer()
	}
	if newKey || !m.SSHPassphraseVersion.IsNull() && !m.SSHPassphraseVersion.Equal(state.SSHPassphraseVersion) {
		value := passphrase.ValueString()
		options.SSHPassphrase = &value
	}
}

// becomePasswordUpdate is what an update sends of the become password: a planned one, an empty value
// that removes the one this configuration stored, or nil. One stored elsewhere is not in state and stays.
func becomePasswordUpdate(planned, stored types.String) *string {
	if planned.ValueString() == "" && stored.ValueString() == "" {
		return nil
	}
	value := planned.ValueString()
	return &value
}

// machineCredentialTypes are the types a job connects to its hosts with.
var machineCredentialTypes = []string{"ssh", "machine-ssh"}

func isMachineCredential(credentialType types.String) bool {
	return slices.Contains(machineCredentialTypes, credentialType.ValueString())
}

// becomeMethods are the privilege escalation methods the API accepts.
var becomeMethods = []string{"sudo", "su", "pbrun", "pfexec", "dzdo", "pmrun", "runas", "enable", "doas", "ksu", "machinectl"}

// applyScope fills in, after a write, the scope attributes the plan left unknown.
func (m *modelStackweaverAnsibleCredential) applyScope(c *stackweaver.AnsibleCredential) {
	if m.ProjectID.IsUnknown() {
		m.ProjectID = types.StringNull()
		if c.ProjectID != "" {
			m.ProjectID = types.StringValue(c.ProjectID)
		}
	}
	if m.OrganizationWide.IsUnknown() {
		m.OrganizationWide = types.BoolValue(c.ProjectKnown && c.ProjectID == "")
	}
}

// scopeConflict reports whether the credential is asked to serve one project and the whole organization.
func (m *modelStackweaverAnsibleCredential) scopeConflict() bool {
	return m.ProjectID.ValueString() != "" && m.OrganizationWide.ValueBool()
}

// checkScope refuses, before a write, a scope that only became known at apply.
func (m *modelStackweaverAnsibleCredential) checkScope() diag.Diagnostics {
	var diags diag.Diagnostics
	if m.scopeConflict() {
		diags.AddAttributeError(path.Root("organization_wide"), scopeConflictTitle, scopeConflictDetail)
	}
	if m.ProjectID.Equal(types.StringValue("")) {
		diags.AddAttributeError(path.Root("project_id"), "Empty project_id", "Leave project_id out, or set it to the ID of a project.")
	}
	return diags
}

const (
	scopeConflictTitle  = "Conflicting credential scope"
	scopeConflictDetail = "A credential serves one project or the whole organization. Set project_id or organization_wide = true, not both."
)

// Configure implements resource.ResourceWithConfigure.
func (r *resourceStackweaverAnsibleCredential) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *resourceStackweaverAnsibleCredential) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ansible_credential"
}

// Schema implements resource.Resource.
func (r *resourceStackweaverAnsibleCredential) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// Version 1 took ssh_passphrase out of state.
		Version:     1,
		Description: "Manages an Ansible credential: a named, typed secret bundle scoped to an organization (optionally a project) for host access, SCM access, vault decryption, or cloud-inventory auth. Secret material is accepted on write and never returned by credential reads; Terraform keeps it in state as sensitive values.",
		// An optional and computed attribute without a default keeps its prior value when it is removed
		// from the configuration, so every such attribute has one. The connection settings are not
		// computed: left out, they are null, as the API's empty value is read.
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Service-generated identifier for the credential.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"organization": schema.StringAttribute{
				Description: "Name of the owning organization. Changing this forces a new credential.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"project_id": schema.StringAttribute{
				Description: "ID of the project the credential serves. Left out, a new credential goes to the organization's default project and an existing one stays where it is. Conflicts with organization_wide = true.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"organization_wide": schema.BoolAttribute{
				Description: "Whether every project of the organization can use the credential, instead of the one in project_id. Left out, an existing credential stays as it is. Setting it needs the organization-level permission to manage Ansible.",
				Optional:    true,
				Computed:    true,
			},
			"name": schema.StringAttribute{
				Description: "Name of the credential, unique within the organization.",
				Required:    true,
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the credential.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"credential_type": schema.StringAttribute{
				Description: "Credential type: one of ssh, vault, machine-ssh, aws, azure, gcp, vmware, registry, custom. A custom credential is one of the type in credential_type_id. A registry credential holds a container registry username and a password or token in `password`; launchers pull run images with it and it never reaches a job. Immutable: changing it forces a new credential.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"username": schema.StringAttribute{
				Description: "Username for host/SCM access (readable).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"azure_tenant_id": schema.StringAttribute{
				Description: "Azure tenant ID (readable, not a secret).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"azure_client_id": schema.StringAttribute{
				Description: "Azure client ID (readable, not a secret).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"azure_subscription_id": schema.StringAttribute{
				Description: "Azure subscription ID (readable, not a secret). Jobs receive it as AZURE_SUBSCRIPTION_ID and ARM_SUBSCRIPTION_ID, so tasks can omit subscription_id.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"ssh_port": schema.Int64Attribute{
				Description: "SSH port of the hosts that name no port of their own, for a credential of type ssh or machine-ssh. Left out, the credential sets none, and Ansible's default or the repository's ansible.cfg decides.",
				Optional:    true,
				Validators:  []validator.Int64{int64validator.Between(1, 65535)},
			},
			"become_method": schema.StringAttribute{
				Description: "How a play becomes another user when it names no method of its own, for a credential of type ssh or machine-ssh: one of " + strings.Join(becomeMethods, ", ") + ". It does not switch become on. Left out, the credential sets none.",
				Optional:    true,
				Validators:  []validator.String{stringvalidator.OneOf(becomeMethods...)},
			},
			"ssh_become_user": schema.StringAttribute{
				Description: "User that a play becomes when it escalates and names no user of its own, for a credential of type ssh or machine-ssh. It does not switch become on. Left out, the credential sets none, and Ansible's default or the repository's ansible.cfg decides.",
				Optional:    true,
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"vault_id": schema.StringAttribute{
				Description: "The label of the vault, as in --vault-id, for a credential of type vault. A job template can hold several vault credentials when their vault IDs differ; one without a vault ID counts as default. Not a secret. Immutable: changing it, or removing it, forces a new credential.",
				Optional:    true,
				Validators:  vaultIDValidators(),
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"ssh_private_key": schema.StringAttribute{
				Description: "SSH private key. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it.",
				Optional:    true,
				Sensitive:   true,
			},
			"ssh_passphrase": schema.StringAttribute{
				Description: "Passphrase that opens the SSH private key. Write-only: it is in no plan and no state, and Stackweaver stores it encrypted. It is sent with a new ssh_private_key and when ssh_passphrase_version changes. Needs Terraform or OpenTofu 1.11 or later.",
				Optional:    true,
				Sensitive:   true,
				WriteOnly:   true,
			},
			"ssh_passphrase_version": schema.Int64Attribute{
				Description: "A number to raise when ssh_passphrase changes without a new key, which Terraform cannot see. Every change of it sends the passphrase again.",
				Optional:    true,
			},
			"password": schema.StringAttribute{
				Description: "Password for host or VMware access, or the password or access token of a registry credential. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it, and authorized launchers receive a registry credential's password to pull run images.",
				Optional:    true,
				Sensitive:   true,
			},
			"vault_password": schema.StringAttribute{
				Description: "Ansible Vault password. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it.",
				Optional:    true,
				Sensitive:   true,
			},
			"become_password": schema.StringAttribute{
				Description: "Privilege-escalation (sudo) password. Removing it from the configuration removes the stored one. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it.",
				Optional:    true,
				Sensitive:   true,
			},
			"aws_access_key_id": schema.StringAttribute{
				Description: "AWS access key ID. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it. It has no presence attribute.",
				Optional:    true,
				Sensitive:   true,
			},
			"aws_secret_access_key": schema.StringAttribute{
				Description: "AWS secret access key. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it. It has no presence attribute.",
				Optional:    true,
				Sensitive:   true,
			},
			"azure_client_secret": schema.StringAttribute{
				Description: "Azure client secret. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it. It has no presence attribute.",
				Optional:    true,
				Sensitive:   true,
			},
			"gcp_service_account": schema.StringAttribute{
				Description: "GCP service account JSON. Sensitive: Terraform keeps it in state, and Stackweaver stores it encrypted; credential reads never return it. It has no presence attribute.",
				Optional:    true,
				Sensitive:   true,
			},
			"credential_type_id": schema.StringAttribute{
				Description: "ID of the stackweaver_ansible_credential_type of a credential of type custom. Changing this forces a new credential.",
				Optional:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"inputs": schema.MapAttribute{
				Description: "Values of a custom credential's fields that are not secret, by field ID. A field left out has its default, or no value. Terraform keeps them in state.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"secret_inputs": schema.MapAttribute{
				Description: "Values of a custom credential's secret fields, by field ID. Write-only: Terraform keeps them in no plan and no state, and needs version 1.11 or later. They are sent when the credential is created and when secret_inputs_version changes; a secret field left out is cleared then.",
				Optional:    true,
				Sensitive:   true,
				WriteOnly:   true,
				ElementType: types.StringType,
			},
			"secret_inputs_version": schema.Int64Attribute{
				Description: "Version of secret_inputs. Change it to send secret_inputs again.",
				Optional:    true,
			},
			"has_ssh_private_key": schema.BoolAttribute{
				Description: "Whether an SSH private key is stored.",
				Computed:    true,
			},
			"has_ssh_passphrase": schema.BoolAttribute{
				Description: "Whether a passphrase for the SSH private key is stored.",
				Computed:    true,
			},
			"has_password": schema.BoolAttribute{
				Description: "Whether a password is stored.",
				Computed:    true,
			},
			"has_vault_password": schema.BoolAttribute{
				Description: "Whether a vault password is stored.",
				Computed:    true,
			},
			"has_become_password": schema.BoolAttribute{
				Description: "Whether a become password is stored.",
				Computed:    true,
			},
		},
	}
}

// UpgradeState takes the passphrase out of schema version 0 state (provider 0.17.x and earlier). Terraform
// refuses every plan while state holds a value for a write-only attribute.
func (r *resourceStackweaverAnsibleCredential) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{0: {
		StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			// Every other attribute has the name and type it had, and one that is new is null.
			raw, err := req.RawState.UnmarshalWithOpts(resp.State.Schema.Type().TerraformType(ctx), tfprotov6.UnmarshalOpts{
				ValueFromJSONOpts: tftypes.ValueFromJSONOpts{IgnoreUndefinedAttributes: true},
			})
			if err != nil {
				resp.Diagnostics.AddError("Error reading the credential's earlier state", err.Error())
				return
			}
			resp.State.Raw = raw
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("ssh_passphrase"), types.StringNull())...)
		},
	}}
}

// ValidateConfig refuses, before a plan, connection settings on a credential that no job connects with and
// a vault ID on one that opens no vault.
func (r *resourceStackweaverAnsibleCredential) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config modelStackweaverAnsibleCredential
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.CredentialType.IsUnknown() {
		return
	}
	if config.VaultID.ValueString() != "" && config.CredentialType.ValueString() != "vault" {
		resp.Diagnostics.AddAttributeError(path.Root("vault_id"), "Setting of a vault credential",
			"vault_id applies only to a credential of type vault.")
	}
	config.checkCustom(&resp.Diagnostics)
	if isMachineCredential(config.CredentialType) {
		return
	}
	for _, setting := range []struct {
		name  string
		value attr.Value
	}{
		{"ssh_port", config.SSHPort},
		{"ssh_become_user", config.SSHBecomeUser},
		{"become_method", config.BecomeMethod},
		{"ssh_passphrase", config.SSHPassphrase},
		{"ssh_passphrase_version", config.SSHPassphraseVersion},
	} {
		if !setting.value.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root(setting.name), "Setting of a machine credential",
				fmt.Sprintf("%s applies only to a credential of type %s.", setting.name, strings.Join(machineCredentialTypes, " or ")))
		}
	}
}

// credentialScopePrivateKey names the private state entry in which the first plan call of a replacement hands
// the credential's scope to the second, which has no prior state.
const credentialScopePrivateKey = "scope"

// credentialScope is where a credential of organization is.
type credentialScope struct {
	Organization     string `json:"organization"`
	ProjectID        string `json:"project_id"`
	OrganizationWide bool   `json:"organization_wide"`
}

// setCredentialScope records scope. A response that a unit test builds by hand has no private state, and is
// skipped.
func setCredentialScope(ctx context.Context, private privateSetter, scope credentialScope) diag.Diagnostics {
	if v := reflect.ValueOf(private); !v.IsValid() || v.IsNil() {
		return nil
	}
	raw, err := json.Marshal(scope)
	if err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Error recording the credential's scope", err.Error())}
	}
	return private.SetKey(ctx, credentialScopePrivateKey, raw)
}

// ModifyPlan plans the credential's scope. Each argument decides the other, and with both left out an
// existing credential stays where it is. A new credential then goes to the default project, so a
// replacement that would move it there is refused: deleting a line must never let other projects use it.
func (r *resourceStackweaverAnsibleCredential) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config, prior modelStackweaverAnsibleCredential
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	exists := !req.State.Raw.IsNull()
	if exists {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	project, wide := config.ProjectID, config.OrganizationWide
	replaced := credentialScope{}
	if exists {
		resp.Diagnostics.Append(setCredentialScope(ctx, resp.Private, credentialScope{
			Organization: prior.Organization.ValueString(), ProjectID: prior.ProjectID.ValueString(), OrganizationWide: prior.OrganizationWide.ValueBool(),
		})...)
		// Another organization, type or vault ID makes a new credential, which the prior scope does not bind.
		exists = config.Organization.Equal(prior.Organization) && config.CredentialType.Equal(prior.CredentialType) && config.VaultID.Equal(prior.VaultID) && config.CredentialTypeID.Equal(prior.CredentialTypeID)
	} else if raw, diags := req.Private.GetKey(ctx, credentialScopePrivateKey); len(raw) > 0 {
		resp.Diagnostics.Append(diags...)
		if err := json.Unmarshal(raw, &replaced); err != nil {
			resp.Diagnostics.AddError("Error reading the credential's scope", err.Error())
		}
		if replaced.Organization != config.Organization.ValueString() {
			replaced = credentialScope{}
		}
	}
	switch {
	case config.scopeConflict():
		resp.Diagnostics.AddAttributeError(path.Root("organization_wide"), scopeConflictTitle, scopeConflictDetail)
		return
	case project.IsUnknown() || wide.IsUnknown():
		// Either can decide the other at apply.
		if project.IsNull() {
			project = types.StringUnknown()
		}
		if wide.IsNull() {
			wide = types.BoolUnknown()
		}
	case !project.IsNull():
		wide = types.BoolValue(false)
	case wide.ValueBool():
	case !exists:
		resp.Diagnostics.Append(r.checkReplacedScope(ctx, replaced, wide.IsNull())...)
		project = types.StringUnknown()
		if wide.IsNull() {
			wide = types.BoolUnknown()
		}
	case wide.IsNull():
		project, wide = prior.ProjectID, prior.OrganizationWide
	case prior.OrganizationWide.ValueBool():
		resp.Diagnostics.AddAttributeError(path.Root("project_id"), "Name the credential's project",
			"The credential serves the whole organization and organization_wide = false ends that. Set project_id to the project it should serve.")
		return
	default:
		project = prior.ProjectID
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("project_id"), project)...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("organization_wide"), wide)...)
}

// checkReplacedScope refuses a replacement whose configuration names no project when the replaced credential
// served another project than the default one, or the whole organization and unset says that nothing asks
// to end that.
func (r *resourceStackweaverAnsibleCredential) checkReplacedScope(ctx context.Context, replaced credentialScope, unset bool) diag.Diagnostics {
	var diags diag.Diagnostics
	const title = "Set the scope of the new credential"
	switch {
	case replaced.OrganizationWide && unset:
		diags.AddAttributeError(path.Root("organization_wide"), title,
			"This plan replaces a credential of the whole organization, and the new one would serve only the default project. Set organization_wide = true to keep the scope, or project_id to choose a project.")
	case replaced.ProjectID != "" && r.config.Stackweaver != nil:
		// Only the default project may take the new credential without being named.
		isDefault, err := stackweaver.NewAnsibleCredentialsService(r.config.Stackweaver).IsDefaultProject(ctx, replaced.ProjectID)
		if err != nil {
			diags.AddError("Error reading the credential's project", err.Error())
		} else if !isDefault {
			diags.AddAttributeError(path.Root("project_id"), title,
				fmt.Sprintf("This plan replaces a credential of project %s, and the new one would serve the default project instead. Set project_id = %q to keep the scope, or name another one.", replaced.ProjectID, replaced.ProjectID))
		}
	}
	return diags
}

// service returns the native credentials service, or an error diagnostic when
// the provider was configured without a hostname/token.
func (r *resourceStackweaverAnsibleCredential) service() (*stackweaver.AnsibleCredentialsService, error) {
	if r.config.Stackweaver == nil {
		return nil, errors.New("the provider must be configured with a hostname and token to manage stackweaver_ansible_credential resources")
	}
	return stackweaver.NewAnsibleCredentialsService(r.config.Stackweaver), nil
}

// Create implements resource.Resource.
func (r *resourceStackweaverAnsibleCredential) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelStackweaverAnsibleCredential
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The plan could not check the two when one was unknown.
	resp.Diagnostics.Append(plan.checkScope()...)
	if resp.Diagnostics.HasError() {
		return
	}

	svc, err := r.service()
	if err != nil {
		resp.Diagnostics.AddError("Provider not configured", err.Error())
		return
	}

	// A write-only value is in the configuration alone.
	var passphrase types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("ssh_passphrase"), &passphrase)...)
	if resp.Diagnostics.HasError() {
		return
	}

	options := stackweaver.AnsibleCredentialCreateOptions{
		Organization:        plan.Organization.ValueString(),
		ProjectID:           plan.ProjectID.ValueString(),
		OrganizationWide:    plan.OrganizationWide.ValueBool(),
		Name:                plan.Name.ValueString(),
		Description:         plan.Description.ValueString(),
		Type:                plan.CredentialType.ValueString(),
		Username:            plan.Username.ValueString(),
		AzureTenantID:       plan.AzureTenantID.ValueString(),
		AzureClientID:       plan.AzureClientID.ValueString(),
		AzureSubscriptionID: plan.AzureSubscriptionID.ValueString(),
		SSHPort:             plan.SSHPort.ValueInt64(),
		SSHBecomeUser:       plan.SSHBecomeUser.ValueString(),
		BecomeMethod:        plan.BecomeMethod.ValueString(),
		VaultID:             plan.VaultID.ValueString(),
		SSHPrivateKey:       plan.SSHPrivateKey.ValueString(),
		SSHPassphrase:       passphrase.ValueString(),
		Password:            plan.Password.ValueString(),
		VaultPassword:       plan.VaultPassword.ValueString(),
		BecomePassword:      plan.BecomePassword.ValueString(),
		AWSAccessKeyID:      plan.AWSAccessKeyID.ValueString(),
		AWSSecretAccessKey:  plan.AWSSecretAccessKey.ValueString(),
		AzureClientSecret:   plan.AzureClientSecret.ValueString(),
		GCPServiceAccount:   plan.GCPServiceAccount.ValueString(),
		CredentialTypeID:    plan.CredentialTypeID.ValueString(),
	}
	secrets := configuredSecrets(ctx, req.Config, &resp.Diagnostics)
	options.Inputs, options.InputsVersion = r.customValues(ctx, &plan, nil, secrets, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Debug(ctx, fmt.Sprintf("Create ansible credential %s", options.Name))
	cred, err := svc.Create(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Error creating ansible credential", err.Error())
		return
	}

	plan.applyReadable(cred)
	if plan.OrganizationWide.ValueBool() && !cred.ProjectKnown {
		plan.OrganizationWide = types.BoolValue(false)
		addCredentialScopeUnsupported(&resp.Diagnostics)
	}
	plan.applyScope(cred)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read implements resource.Resource.
func (r *resourceStackweaverAnsibleCredential) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelStackweaverAnsibleCredential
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
	tflog.Debug(ctx, fmt.Sprintf("Read ansible credential %s", id))
	cred, err := svc.Read(ctx, id)
	if err != nil {
		if errors.Is(err, stackweaver.ErrNotFound) {
			tflog.Debug(ctx, fmt.Sprintf("Ansible credential %s no longer exists", id))
			resp.State.RemoveResource(ctx)
			// The plan that follows is a create, which must not look like a replacement.
			resp.Diagnostics.Append(setCredentialScope(ctx, resp.Private, credentialScope{})...)
			return
		}
		resp.Diagnostics.AddError("Error reading ansible credential", err.Error())
		return
	}

	// Overlay readable fields; secrets/organization are preserved from state
	// because the API does not return them.
	imported := state.Name.IsNull()
	state.applyReadable(cred)
	r.readCustom(ctx, &state, cred, imported, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	project := types.StringNull()
	switch {
	case !cred.ProjectKnown:
		// An earlier Stackweaver version has no organization-wide credentials and does not say which project.
		project = state.ProjectID
	case cred.ProjectID != "":
		project = keepIDSpelling(state.ProjectID, types.StringValue(cred.ProjectID))
	}
	state.ProjectID = project
	state.OrganizationWide = types.BoolValue(cred.ProjectKnown && cred.ProjectID == "")
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update implements resource.Resource.
func (r *resourceStackweaverAnsibleCredential) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelStackweaverAnsibleCredential
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The plan could not check the two when one was unknown.
	resp.Diagnostics.Append(plan.checkScope()...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state modelStackweaverAnsibleCredential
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
	options := stackweaver.AnsibleCredentialUpdateOptions{
		Name:                plan.Name.ValueString(),
		Description:         plan.Description.ValueString(),
		Username:            plan.Username.ValueString(),
		AzureTenantID:       plan.AzureTenantID.ValueString(),
		AzureClientID:       plan.AzureClientID.ValueString(),
		AzureSubscriptionID: plan.AzureSubscriptionID.ValueString(),
		Password:            plan.Password.ValueString(),
		VaultPassword:       plan.VaultPassword.ValueString(),
		BecomePassword:      becomePasswordUpdate(plan.BecomePassword, state.BecomePassword),
		AWSAccessKeyID:      plan.AWSAccessKeyID.ValueString(),
		AWSSecretAccessKey:  plan.AWSSecretAccessKey.ValueString(),
		AzureClientSecret:   plan.AzureClientSecret.ValueString(),
		GCPServiceAccount:   plan.GCPServiceAccount.ValueString(),
	}

	var passphrase types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("ssh_passphrase"), &passphrase)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.setConnection(&options, &state, passphrase)
	secrets := configuredSecrets(ctx, req.Config, &resp.Diagnostics)
	options.Inputs, options.InputsVersion = r.customValues(ctx, &plan, &state, secrets, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// The scope is sent only when it changes, so any other edit leaves a credential where someone put it.
	// State that an earlier provider wrote does not say whether the credential is organization-wide, so
	// there a configured project is sent.
	switch {
	case plan.OrganizationWide.ValueBool():
		options.OrganizationWide = !state.OrganizationWide.ValueBool()
	case idChanged(plan.ProjectID, state.ProjectID) || state.OrganizationWide.IsNull():
		options.ProjectID = plan.ProjectID.ValueString()
	}

	tflog.Debug(ctx, fmt.Sprintf("Update ansible credential %s", id))
	cred, err := svc.Update(ctx, id, options)
	if err != nil {
		resp.Diagnostics.AddError("Error updating ansible credential", err.Error())
		return
	}

	plan.applyReadable(cred)
	if options.OrganizationWide && !cred.ProjectKnown {
		plan.ProjectID, plan.OrganizationWide = state.ProjectID, types.BoolValue(false)
		addCredentialScopeUnsupported(&resp.Diagnostics)
	}
	plan.applyScope(cred)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete implements resource.Resource.
func (r *resourceStackweaverAnsibleCredential) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelStackweaverAnsibleCredential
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
	tflog.Debug(ctx, fmt.Sprintf("Delete ansible credential %s", id))
	err = svc.Delete(ctx, id)
	if err != nil && !errors.Is(err, stackweaver.ErrNotFound) {
		resp.Diagnostics.AddError("Error deleting ansible credential", err.Error())
		return
	}
}

// ImportState implements resource.ResourceWithImportState (import by id). Secret
// attributes cannot be imported (the API never returns them); set them in
// configuration after import.
func (r *resourceStackweaverAnsibleCredential) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAnsibleOrganization(ctx, req, resp, r.config.Organization)
}

// addCredentialScopeUnsupported reports an answer that does not name the credential's scope after a write
// that made it organization-wide.
func addCredentialScopeUnsupported(diags *diag.Diagnostics) {
	diags.AddAttributeError(path.Root("organization_wide"), "Organization-wide credentials are not supported",
		"This Stackweaver version has no organization-wide credentials, so the credential serves one project. Upgrade Stackweaver, or set project_id instead.")
}
