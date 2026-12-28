// Copyright IBM Corp. 2018, 2025
// SPDX-License-Identifier: MPL-2.0

// NOTE: This is a legacy resource and should be migrated to the Plugin
// Framework if substantial modifications are planned. See
// docs/new-resources.md if planning to use this code as boilerplate for
// a new resource.

package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-cty/cty"
	tfe "github.com/hashicorp/go-tfe"
	"github.com/hashicorp/jsonapi"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/hashicorp/terraform-provider-tfe/internal/provider/helpers"
)

var workspaceIDRegexp = regexp.MustCompile("^ws-[a-zA-Z0-9]{16}$")

func resourceTFEWorkspace() *schema.Resource {
	r := &schema.Resource{
		// Stackweaver delta: create is a CreateContext so a refused native PATCH can be a
		// warning (see the native settings block below).
		CreateContext: resourceTFEWorkspaceCreateContext,
		Read:          resourceTFEWorkspaceRead,
		Update:        resourceTFEWorkspaceUpdate,
		Delete:        resourceTFEWorkspaceDelete,
		Importer: &schema.ResourceImporter{
			StateContext: resourceTFEWorkspaceImporter,
		},

		SchemaVersion: 1,
		StateUpgraders: []schema.StateUpgrader{
			{
				Type:    resourceTfeWorkspaceResourceV0().CoreConfigSchema().ImpliedType(),
				Upgrade: resourceTfeWorkspaceStateUpgradeV0,
				Version: 0,
			},
		},

		CustomizeDiff: func(c context.Context, d *schema.ResourceDiff, meta interface{}) error {
			if err := validateAgentExecution(c, d); err != nil {
				return err
			}

			if err := validateTagNames(c, d); err != nil {
				return err
			}

			if err := customizeDiffIfProviderDefaultOrganizationChanged(c, d, meta); err != nil {
				return err
			}

			if err := customizeDiffAutoDestroyAt(c, d); err != nil {
				return err
			}

			if err := customizeDiffAutoDestroyActivityDuration(c, d); err != nil {
				return err
			}

			if d.HasChange("name") {
				if err := d.SetNewComputed("html_url"); err != nil {
					return err
				}
			}

			// Stackweaver delta: plans a configured "" reset of a native string setting.
			if err := workspaceNativeCustomizeDiff(d); err != nil {
				return err
			}

			return nil
		},

		Identity: &schema.ResourceIdentity{
			SchemaFunc: func() map[string]*schema.Schema {
				return map[string]*schema.Schema{
					"id": {
						Type:              schema.TypeString,
						RequiredForImport: true,
					},
					"hostname": {
						Type:              schema.TypeString,
						OptionalForImport: true,
					},
				}
			},
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:     schema.TypeString,
				Required: true,
			},

			"organization": {
				Type:     schema.TypeString,
				Optional: true,
				Computed: true,
				ForceNew: true,
			},

			"description": {
				Type:     schema.TypeString,
				Computed: true,
				Optional: true,
			},

			"agent_pool_id": {
				Type:          schema.TypeString,
				Optional:      true,
				Computed:      true,
				ConflictsWith: []string{"operations"},
				Deprecated:    "Use resource tfe_workspace_settings to modify the workspace execution settings. This attribute will be removed in a future release of the provider.",
			},

			"allow_destroy_plan": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},

			"auto_apply": {
				Type:     schema.TypeBool,
				Optional: true,
				Computed: true,
			},

			"auto_apply_run_trigger": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
			},

			"auto_destroy_at": {
				Type:     schema.TypeString,
				Computed: true,
				Optional: true,
			},

			"auto_destroy_activity_duration": {
				Type:          schema.TypeString,
				Computed:      true,
				Optional:      true,
				ConflictsWith: []string{"auto_destroy_at"},
				ValidateFunc:  validation.StringMatch(regexp.MustCompile(`^\d{1,4}[dh]$`), "must be 1-4 digits followed by d or h"),
			},

			"execution_mode": {
				Type:          schema.TypeString,
				Optional:      true,
				Computed:      true,
				ConflictsWith: []string{"operations"},
				Deprecated:    "Use resource tfe_workspace_settings to modify the workspace execution settings. This attribute will be removed in a future release of the provider.",
				ValidateFunc: validation.StringInSlice(
					[]string{
						"agent",
						"local",
						"remote",
					},
					false,
				),
			},

			"file_triggers_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},

			"global_remote_state": {
				Type:       schema.TypeBool,
				Optional:   true,
				Computed:   true,
				Deprecated: "Use resource `tfe_workspace_settings` to modify the workspace `global_remote_state`. `global_remote_state` on `tfe_workspace` is no longer validated properly and will be removed in a future release of the provider.",
			},

			"inherits_project_auto_destroy": {
				Type:     schema.TypeBool,
				Optional: false,
				Computed: true,
				Required: false,
			},

			"remote_state_consumer_ids": {
				Type:       schema.TypeSet,
				Optional:   true,
				Computed:   true,
				Elem:       &schema.Schema{Type: schema.TypeString},
				Deprecated: "Use resource `tfe_workspace_settings` to modify the workspace `remote_state_consumer_ids`. `remote_state_consumer_ids` on `tfe_workspace` is no longer validated properly on this resource and This attribute will be removed in a future release of the provider.",
			},

			"assessments_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Computed: true,
			},

			"operations": {
				Type:          schema.TypeBool,
				Optional:      true,
				Computed:      true,
				Deprecated:    "Use tfe_workspace_settings to modify the workspace execution settings. This attribute will be removed in a future release of the provider.",
				ConflictsWith: []string{"execution_mode", "agent_pool_id"},
			},

			"project_id": {
				Type:     schema.TypeString,
				Optional: true,
				Computed: true,
			},

			"queue_all_runs": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},

			"source_name": {
				Type:         schema.TypeString,
				Optional:     true,
				RequiredWith: []string{"source_url"},
			},

			"source_url": {
				Type:         schema.TypeString,
				Optional:     true,
				ValidateFunc: validation.IsURLWithHTTPorHTTPS,
				RequiredWith: []string{"source_name"},
			},

			"speculative_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},

			"ssh_key_id": {
				Type:     schema.TypeString,
				Optional: true,
				Default:  "",
			},

			"structured_run_output_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
			},

			"tag_names": {
				Type:     schema.TypeSet,
				Optional: true,
				Computed: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
			},

			"ignore_additional_tag_names": {
				Type:     schema.TypeBool,
				Optional: true,
			},

			"tags": {
				Type:     schema.TypeMap,
				Optional: true,
				Computed: true,
				Elem: &schema.Schema{
					Type: schema.TypeString,
				},
			},

			"ignore_additional_tags": {
				Type:     schema.TypeBool,
				Optional: true,
			},

			"effective_tags": {
				Type:     schema.TypeMap,
				Computed: true,
				Elem: &schema.Schema{
					Type: schema.TypeString,
				},
			},

			"terraform_version": {
				Type:     schema.TypeString,
				Optional: true,
				Computed: true,
			},

			"trigger_prefixes": {
				Type:          schema.TypeList,
				Optional:      true,
				Elem:          &schema.Schema{Type: schema.TypeString},
				ConflictsWith: []string{"trigger_patterns"},
			},

			"trigger_patterns": {
				Type:          schema.TypeList,
				Optional:      true,
				Elem:          &schema.Schema{Type: schema.TypeString},
				ConflictsWith: []string{"trigger_prefixes"},
			},

			"working_directory": {
				Type:     schema.TypeString,
				Optional: true,
				Default:  "",
			},

			"vcs_repo": {
				Type:     schema.TypeList,
				Optional: true,
				MinItems: 1,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"identifier": {
							Type:     schema.TypeString,
							Required: true,
						},

						"branch": {
							Type:     schema.TypeString,
							Optional: true,
						},

						"ingress_submodules": {
							Type:     schema.TypeBool,
							Optional: true,
							Default:  false,
						},

						"oauth_token_id": {
							Type:          schema.TypeString,
							Optional:      true,
							ConflictsWith: []string{"vcs_repo.0.github_app_installation_id"},
						},

						"tags_regex": {
							Type:          schema.TypeString,
							Optional:      true,
							ConflictsWith: []string{"trigger_patterns", "trigger_prefixes"},
						},

						"github_app_installation_id": {
							Type:          schema.TypeString,
							Optional:      true,
							ConflictsWith: []string{"vcs_repo.0.oauth_token_id"},
							AtLeastOneOf:  []string{"vcs_repo.0.oauth_token_id", "vcs_repo.0.github_app_installation_id"},
						},
					},
				},
			},
			"force_delete": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
			},
			"resource_count": {
				Type:     schema.TypeInt,
				Computed: true,
			},
			"html_url": {
				Type:     schema.TypeString,
				Computed: true,
			},
			"hyok_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
			},
		},
	}

	// Stackweaver delta: the native workspace settings (see the native settings block below).
	for k, s := range workspaceNativeSchema() {
		r.Schema[k] = s
	}
	return r
}

func resourceTFEWorkspaceCreate(d *schema.ResourceData, meta interface{}) error {
	return workspaceCreate(d, meta, false)
}

// Stackweaver delta: workspaceCreate is the upstream create. With inheritExecution it leaves out
// the execution mode, the agent pool and the operations flag, so the request is the one go-tfe
// sends for a workspace that inherits its execution (setting-overwrites false); see
// workspaceCreateInheritingThenMove.
func workspaceCreate(d *schema.ResourceData, meta interface{}, inheritExecution bool) error {
	config := meta.(ConfiguredClient)

	// Get the name and organization.
	name := d.Get("name").(string)
	organization, err := config.schemaOrDefaultOrganization(d)
	if err != nil {
		return err
	}

	// Stackweaver delta: keep auto-apply flags off until a configured restrictive policy is
	// confirmed on the server.
	_, deferAutoApply, deferRunTrigger := workspaceDeferredAutoApply(d, true)
	autoApplyRunTrigger := d.Get("auto_apply_run_trigger").(bool)
	if deferRunTrigger {
		autoApplyRunTrigger = false
	}

	// Create a new options struct.
	options := tfe.WorkspaceCreateOptions{
		Name:                       tfe.String(name),
		AllowDestroyPlan:           tfe.Bool(d.Get("allow_destroy_plan").(bool)),
		AutoApplyRunTrigger:        tfe.Bool(autoApplyRunTrigger),
		FileTriggersEnabled:        tfe.Bool(d.Get("file_triggers_enabled").(bool)),
		QueueAllRuns:               tfe.Bool(d.Get("queue_all_runs").(bool)),
		SpeculativeEnabled:         tfe.Bool(d.Get("speculative_enabled").(bool)),
		StructuredRunOutputEnabled: tfe.Bool(d.Get("structured_run_output_enabled").(bool)),
		WorkingDirectory:           tfe.String(d.Get("working_directory").(string)),
	}

	// Send global_remote_state if it's set; otherwise, let it be computed.
	globalRemoteState, ok := d.GetOkExists("global_remote_state")
	if ok {
		options.GlobalRemoteState = tfe.Bool(globalRemoteState.(bool))
	}

	if v, ok := d.GetOkExists("auto_apply"); ok {
		autoApply := v.(bool)
		if deferAutoApply {
			autoApply = false
		}
		options.AutoApply = tfe.Bool(autoApply)
	}

	if v, ok := d.GetOkExists("assessments_enabled"); ok {
		options.AssessmentsEnabled = tfe.Bool(v.(bool))
	}

	if v, ok := d.GetOk("description"); ok {
		options.Description = tfe.String(v.(string))
	}

	if v, ok := d.GetOk("agent_pool_id"); ok && v.(string) != "" && !inheritExecution {
		options.AgentPoolID = tfe.String(v.(string))
		options.SettingOverwrites = &tfe.WorkspaceSettingOverwritesOptions{
			ExecutionMode: tfe.Bool(true),
			AgentPool:     tfe.Bool(true),
		}
	}

	if _, ok := d.GetOk("auto_destroy_at"); ok {
		autoDestroyAt, err := expandAutoDestroyAt(d)
		if err != nil {
			return fmt.Errorf("Error expanding auto destroy during create: %w", err)
		}
		options.AutoDestroyAt = autoDestroyAt
	}

	if v, ok := d.GetOk("auto_destroy_activity_duration"); ok {
		options.AutoDestroyActivityDuration = jsonapi.NewNullableAttrWithValue(v.(string))
	}

	if v, ok := d.GetOk("execution_mode"); ok && !inheritExecution {
		executionMode := tfe.String(v.(string))
		options.SettingOverwrites = &tfe.WorkspaceSettingOverwritesOptions{
			ExecutionMode: tfe.Bool(true),
			AgentPool:     tfe.Bool(true),
		}
		options.ExecutionMode = executionMode
	}

	if v, ok := d.GetOkExists("operations"); ok && !inheritExecution {
		options.Operations = tfe.Bool(v.(bool))
		options.SettingOverwrites = &tfe.WorkspaceSettingOverwritesOptions{
			ExecutionMode: tfe.Bool(true),
			AgentPool:     tfe.Bool(true),
		}
	}

	if options.SettingOverwrites == nil {
		options.SettingOverwrites = &tfe.WorkspaceSettingOverwritesOptions{
			ExecutionMode: tfe.Bool(false),
			AgentPool:     tfe.Bool(false),
		}
	}

	if v, ok := d.GetOk("source_url"); ok {
		options.SourceURL = tfe.String(v.(string))
	}
	if v, ok := d.GetOk("source_name"); ok {
		options.SourceName = tfe.String(v.(string))
	}

	if tagBindings, ok := d.Get("tags").(map[string]interface{}); ok {
		for key, val := range tagBindings {
			options.TagBindings = append(options.TagBindings, &tfe.TagBinding{
				Key:   key,
				Value: val.(string),
			})
		}
	}

	// Process all configured options.
	if tfVersion, ok := d.GetOk("terraform_version"); ok {
		options.TerraformVersion = tfe.String(tfVersion.(string))
	}

	if tps, ok := d.GetOk("trigger_prefixes"); ok {
		for _, tp := range tps.([]interface{}) {
			if val, ok := tp.(string); ok {
				options.TriggerPrefixes = append(options.TriggerPrefixes, val)
			}
		}
	} else {
		options.TriggerPrefixes = nil
	}

	if tps, ok := d.GetOk("trigger_patterns"); ok {
		for _, tp := range tps.([]interface{}) {
			options.TriggerPatterns = append(options.TriggerPatterns, tp.(string))
		}
	} else {
		options.TriggerPatterns = nil
	}

	if d.HasChange("project_id") {
		if v, ok := d.GetOk("project_id"); ok && v.(string) != "" {
			options.Project = &tfe.Project{ID: *tfe.String(v.(string))}
		}
	}

	// Get and assert the VCS repo configuration block.
	if v, ok := d.GetOk("vcs_repo"); ok {
		vcsRepo := v.([]interface{})[0].(map[string]interface{})

		options.VCSRepo = &tfe.VCSRepoOptions{
			Identifier:        tfe.String(vcsRepo["identifier"].(string)),
			IngressSubmodules: tfe.Bool(vcsRepo["ingress_submodules"].(bool)),
			TagsRegex:         tfe.String(vcsRepo["tags_regex"].(string)),
		}

		// Only set the oauth_token_id if it is configured.
		if oauthTokenID, ok := vcsRepo["oauth_token_id"].(string); ok && oauthTokenID != "" {
			options.VCSRepo.OAuthTokenID = tfe.String(oauthTokenID)
		}

		// Only set the github_app_installation_id if it is configured.
		if ghaInstallationID, ok := vcsRepo["github_app_installation_id"].(string); ok && ghaInstallationID != "" {
			options.VCSRepo.GHAInstallationID = tfe.String(ghaInstallationID)
		}

		// Only set the branch if one is configured.
		if branch, ok := vcsRepo["branch"].(string); ok && branch != "" {
			options.VCSRepo.Branch = tfe.String(branch)
		}
	}

	for _, tagName := range d.Get("tag_names").(*schema.Set).List() {
		name := tagName.(string)
		options.Tags = append(options.Tags, &tfe.Tag{Name: name})
	}

	log.Printf("[DEBUG] Create workspace %s for organization: %s", name, organization)
	workspace, err := config.Client.Workspaces.Create(ctx, organization, options)
	if err != nil {
		return fmt.Errorf(
			"Error creating workspace %s for organization %s: %w", name, organization, err)
	}

	d.SetId(workspace.ID)

	err = helpers.WriteTFEIdentity(d, workspace.ID, config.Client.BaseURL().Host)
	if err != nil {
		return err
	}

	if sshKeyID, ok := d.GetOk("ssh_key_id"); ok {
		_, err = config.Client.Workspaces.AssignSSHKey(ctx, workspace.ID, tfe.WorkspaceAssignSSHKeyOptions{
			SSHKeyID: tfe.String(sshKeyID.(string)),
		})
		if err != nil {
			return fmt.Errorf("Error assigning SSH key to workspace %s: %w", name, err)
		}
	}

	remoteStateConsumerIDs, ok := d.GetOk("remote_state_consumer_ids")
	if ok && !globalRemoteState.(bool) {
		options := tfe.WorkspaceAddRemoteStateConsumersOptions{}
		for _, remoteStateConsumerID := range remoteStateConsumerIDs.(*schema.Set).List() {
			options.Workspaces = append(options.Workspaces, &tfe.Workspace{ID: remoteStateConsumerID.(string)})
		}
		err = config.Client.Workspaces.AddRemoteStateConsumers(ctx, workspace.ID, options)
		if err != nil {
			return fmt.Errorf("Error adding remote state consumers to workspace %s: %w", name, err)
		}
	}

	return resourceTFEWorkspaceRead(d, meta)
}

func resourceTFEWorkspaceRead(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	id := d.Id()
	log.Printf("[DEBUG] Read configuration of workspace: %s", id)
	workspace, err := config.Client.Workspaces.ReadByIDWithOptions(ctx, id, &tfe.WorkspaceReadOptions{
		Include: []tfe.WSIncludeOpt{tfe.WSEffectiveTagBindings},
	})
	if err != nil && errors.Is(err, tfe.ErrResourceNotFound) {
		log.Printf("[DEBUG] Workspace %s no longer exists", id)
		d.SetId("")
		return nil
	}
	if err != nil && errors.Is(err, tfe.ErrInvalidIncludeValue) {
		log.Printf("[DEBUG] Workspace %s read failed due to unsupported Include; retrying without it", id)
		workspace, err = config.Client.Workspaces.ReadByID(ctx, id)
		if err != nil && errors.Is(err, tfe.ErrResourceNotFound) {
			log.Printf("[DEBUG] Workspace %s no longer exists", id)
			d.SetId("")
			return nil
		} else if err != nil {
			return fmt.Errorf("Error reading workspace %s without include: %w", id, err)
		}
	}
	if err != nil {
		return fmt.Errorf("Error reading configuration of workspace %s: %w", id, err)
	}

	err = helpers.WriteTFEIdentity(d, workspace.ID, config.Client.BaseURL().Host)
	if err != nil {
		return err
	}

	// Given this computed attribute will be null when tag bindings are not
	// supported, directly set to an empty map to avoid continuous planned
	// changes on this attribute.
	d.Set("effective_tags", map[string]interface{}{})

	tagInfo := helpers.NewTagInfo(d.Get("tags").(map[string]interface{}), workspace.EffectiveTagBindings, d.Get("ignore_additional_tags").(bool))

	// Update the config.
	d.Set("name", workspace.Name)
	d.Set("allow_destroy_plan", workspace.AllowDestroyPlan)

	// TFE (onprem) does not currently have this feature and this value won't be returned in those cases.
	// workspace.AssessmentsEnabled will default to false
	d.Set("assessments_enabled", workspace.AssessmentsEnabled)

	d.Set("auto_apply", workspace.AutoApply)
	d.Set("auto_apply_run_trigger", workspace.AutoApplyRunTrigger)
	d.Set("description", workspace.Description)
	d.Set("file_triggers_enabled", workspace.FileTriggersEnabled)
	d.Set("operations", workspace.Operations)
	d.Set("execution_mode", workspace.ExecutionMode)
	d.Set("effective_tags", tagInfo.EffectiveTags)
	d.Set("queue_all_runs", workspace.QueueAllRuns)
	d.Set("source_name", workspace.SourceName)
	d.Set("source_url", workspace.SourceURL)
	d.Set("speculative_enabled", workspace.SpeculativeEnabled)
	d.Set("structured_run_output_enabled", workspace.StructuredRunOutputEnabled)
	d.Set("tags", tagInfo.SelfTags)
	d.Set("terraform_version", workspace.TerraformVersion)
	d.Set("trigger_prefixes", workspace.TriggerPrefixes)
	d.Set("trigger_patterns", workspace.TriggerPatterns)
	d.Set("working_directory", workspace.WorkingDirectory)
	d.Set("organization", workspace.Organization.Name)
	d.Set("resource_count", workspace.ResourceCount)
	d.Set("inherits_project_auto_destroy", workspace.InheritsProjectAutoDestroy)
	d.Set("hyok_enabled", workspace.HYOKEnabled)

	if workspace.Links["self-html"] != nil {
		baseAPI := config.Client.BaseURL()
		htmlURL := url.URL{
			Scheme: baseAPI.Scheme,
			Host:   baseAPI.Host,
			Path:   workspace.Links["self-html"].(string),
		}

		d.Set("html_url", htmlURL.String())
	}

	// Project will be nil for versions of TFE that predate projects
	if workspace.Project != nil {
		d.Set("project_id", workspace.Project.ID)
	}

	var sshKeyID string
	if workspace.SSHKey != nil {
		sshKeyID = workspace.SSHKey.ID
	}
	d.Set("ssh_key_id", sshKeyID)

	var agentPoolID string
	if workspace.AgentPool != nil {
		agentPoolID = workspace.AgentPool.ID
	}
	d.Set("agent_pool_id", agentPoolID)

	autoDestroyAt, err := flattenAutoDestroyAt(workspace.AutoDestroyAt)
	if err != nil {
		return fmt.Errorf("Error flattening auto destroy during read: %w", err)
	}
	d.Set("auto_destroy_at", autoDestroyAt)

	if workspace.AutoDestroyActivityDuration.IsSpecified() {
		v, err := workspace.AutoDestroyActivityDuration.Get()
		if err != nil {
			return fmt.Errorf("Error reading auto destroy activity duration: %w", err)
		}
		d.Set("auto_destroy_activity_duration", v)
	} else {
		d.Set("auto_destroy_activity_duration", nil)
	}

	var tagNames []interface{}
	managedTags := d.Get("tag_names").(*schema.Set)
	for _, tagName := range workspace.TagNames {
		if managedTags.Contains(tagName) || !d.Get("ignore_additional_tag_names").(bool) {
			tagNames = append(tagNames, tagName)
		}
	}
	d.Set("tag_names", tagNames)

	var vcsRepo []interface{}
	if workspace.VCSRepo != nil {
		vcsConfig := map[string]interface{}{
			"identifier":                 workspace.VCSRepo.Identifier,
			"branch":                     workspace.VCSRepo.Branch,
			"ingress_submodules":         workspace.VCSRepo.IngressSubmodules,
			"oauth_token_id":             workspace.VCSRepo.OAuthTokenID,
			"github_app_installation_id": workspace.VCSRepo.GHAInstallationID,
			"tags_regex":                 workspace.VCSRepo.TagsRegex,
		}
		vcsRepo = append(vcsRepo, vcsConfig)
	}

	d.Set("vcs_repo", vcsRepo)

	if workspace.GlobalRemoteState {
		d.Set("global_remote_state", true)
	} else {
		globalRemoteState, remoteStateConsumerIDs, err := readWorkspaceStateConsumers(id, config.Client)
		if err != nil {
			return fmt.Errorf(
				"Error reading remote state consumers for workspace %s: %w", id, err)
		}

		d.Set("global_remote_state", globalRemoteState)
		d.Set("remote_state_consumer_ids", remoteStateConsumerIDs)
	}

	// Stackweaver delta: read the native workspace settings.
	return workspaceNativeRead(ctx, d, config)
}

func resourceTFEWorkspaceUpdate(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)

	projectMove := ""
	if d.HasChange("project_id") {
		projectMove = d.Get("project_id").(string)
	}

	// Stackweaver delta: when the project stays put, move the pool and binding together first.
	var moved bool
	if projectMove == "" {
		var err error
		moved, err = workspacePoolBindingMove(ctx, d, config)
		if err != nil {
			return workspaceMoveFailed(d, meta, err)
		}
	}
	return resourceTFEWorkspaceUpdateRest(d, meta, projectMove, moved)
}

// resourceTFEWorkspaceUpdateRest handles project moves, the remaining writes and the read-back.
func resourceTFEWorkspaceUpdateRest(d *schema.ResourceData, meta interface{}, projectMove string, moved bool) (err error) {
	config := meta.(ConfiguredClient)
	id := d.Id()

	// Stackweaver delta: confirm a restrictive planned auto_apply_policy before enabling either flag.
	policy, deferAutoApply, deferRunTrigger := workspaceDeferredAutoApply(d, false)
	autoApplyNeedsTFE := d.HasChange("auto_apply") && !deferAutoApply
	autoApplyRunTriggerNeedsTFE := d.HasChange("auto_apply_run_trigger") && !deferRunTrigger
	var enableAfterMove tfe.WorkspaceUpdateOptions
	tighterPolicy := ""
	if projectMove != "" {
		previous, planned := workspaceAutoApplyPolicyChange(d)
		if planned != "" {
			attrs, err := config.nativeRead(ctx, "/workspaces/"+id)
			if err != nil {
				d.Partial(true)
				return fmt.Errorf("reading auto_apply_policy before moving workspace %s: %w", id, err)
			}
			current, _ := nativeString(attrs, "auto-apply-policy")
			if current != previous {
				d.Partial(true)
				return fmt.Errorf("workspace %s auto_apply_policy changed from %q to %q since planning. Create a new plan before applying",
					id, previous, current)
			}
			tighterPolicy = workspaceTighterAutoApplyPolicy(previous, planned)
		}
	}
	tagBindings := d.Get("tags").(map[string]interface{})
	clearTagBindings := len(tagBindings) == 0 && !d.Get("ignore_additional_tags").(bool)

	moveTarget := ""
	if moved {
		moveTarget = workspaceMoveTarget(d)
	}
	defer func() {
		if err != nil && moveTarget != "" {
			err = workspaceFailedAfterMove(d, meta, moveTarget, err)
		}
	}()

	executionChanged := d.HasChanges("operations", "execution_mode", "agent_pool_id")
	otherChanged := d.HasChange("name") || d.HasChange("queue_all_runs") ||
		d.HasChange("terraform_version") || d.HasChange("working_directory") ||
		d.HasChange("vcs_repo") || d.HasChange("file_triggers_enabled") ||
		d.HasChange("trigger_prefixes") || d.HasChange("trigger_patterns") ||
		d.HasChange("allow_destroy_plan") || d.HasChange("speculative_enabled") ||
		d.HasChange("description") || d.HasChange("global_remote_state") ||
		d.HasChange("structured_run_output_enabled") || d.HasChange("assessments_enabled") ||
		hasAutoDestroyAtChange(d) || d.HasChange("auto_destroy_activity_duration") || d.HasChange("tags")
	if executionChanged || otherChanged || autoApplyNeedsTFE || autoApplyRunTriggerNeedsTFE || d.HasChange("project_id") {
		autoApplyRunTrigger := d.Get("auto_apply_run_trigger").(bool)
		if deferRunTrigger {
			autoApplyRunTrigger = false
		}
		// Create a new options struct.
		options := tfe.WorkspaceUpdateOptions{
			Name:                       tfe.String(d.Get("name").(string)),
			AllowDestroyPlan:           tfe.Bool(d.Get("allow_destroy_plan").(bool)),
			AutoApplyRunTrigger:        tfe.Bool(autoApplyRunTrigger),
			FileTriggersEnabled:        tfe.Bool(d.Get("file_triggers_enabled").(bool)),
			GlobalRemoteState:          tfe.Bool(d.Get("global_remote_state").(bool)),
			QueueAllRuns:               tfe.Bool(d.Get("queue_all_runs").(bool)),
			SpeculativeEnabled:         tfe.Bool(d.Get("speculative_enabled").(bool)),
			StructuredRunOutputEnabled: tfe.Bool(d.Get("structured_run_output_enabled").(bool)),
			WorkingDirectory:           tfe.String(d.Get("working_directory").(string)),
		}

		if projectMove != "" {
			options.Project = &tfe.Project{ID: projectMove}
		}

		if d.HasChange("assessments_enabled") {
			if v, ok := d.GetOkExists("assessments_enabled"); ok {
				options.AssessmentsEnabled = tfe.Bool(v.(bool))
			}
		}

		if autoApplyNeedsTFE {
			if v, ok := d.GetOkExists("auto_apply"); ok {
				options.AutoApply = tfe.Bool(v.(bool))
			}
		}

		if d.HasChange("description") {
			if v, ok := d.GetOk("description"); ok {
				options.Description = tfe.String(v.(string))
			}
		}

		// NOTE: since agent_pool_id and execution_mode are both deprecated on
		// tfe_workspace and we want tfe_workspace_settings to be authoritative,
		// we must not set the overwrites values to false in the checks below.
		// (Actually, I think we don't need to set them to true here either,
		// since the API understands an explicit value in an update request to
		// also result in an implicit overwrite = true.)
		if d.HasChange("agent_pool_id") {
			// Need the raw configuration value of the agent_pool_id because when the workspace's execution mode is set
			// to default, we can't know for certain what the default value of the agent pool will be. This means we can
			// only set the agent_pool_id as "NewComputed", meaning that the value returned by the ResourceData will be
			// whatever the agent_pool_id was in the state
			agentPoolID := d.GetRawConfig().GetAttr("agent_pool_id")

			// If the agent pool ID was not provided or did not change, the changes made to the execution mode will
			// be sufficient
			if !agentPoolID.IsNull() {
				options.AgentPoolID = tfe.String(agentPoolID.AsString())

				// set setting overwrites
				options.SettingOverwrites = &tfe.WorkspaceSettingOverwritesOptions{
					AgentPool: tfe.Bool(true),
				}
			}
		}

		if hasAutoDestroyAtChange(d) {
			autoDestroyAt, err := expandAutoDestroyAt(d)
			if err != nil {
				return fmt.Errorf("Error expanding auto destroy during update: %w", err)
			}
			options.AutoDestroyAt = autoDestroyAt
		}

		if d.HasChange("auto_destroy_activity_duration") {
			duration, ok := d.GetOk("auto_destroy_activity_duration")
			if !ok {
				options.AutoDestroyActivityDuration = jsonapi.NewNullNullableAttr[string]()
			} else {
				options.AutoDestroyActivityDuration = jsonapi.NewNullableAttrWithValue(duration.(string))
			}
		}

		if d.HasChange("execution_mode") {
			if v, ok := d.GetOk("execution_mode"); ok {
				options.ExecutionMode = tfe.String(v.(string))

				// set setting overwrites
				options.SettingOverwrites = &tfe.WorkspaceSettingOverwritesOptions{
					ExecutionMode: tfe.Bool(true),
				}
			}
		}

		if d.HasChange("operations") {
			if v, ok := d.GetOkExists("operations"); ok {
				options.Operations = tfe.Bool(v.(bool))
			}
		}

		for key, val := range tagBindings {
			options.TagBindings = append(options.TagBindings, &tfe.TagBinding{
				Key:   key,
				Value: val.(string),
			})
		}

		// Process all configured options.
		if tfVersion, ok := d.GetOk("terraform_version"); ok {
			options.TerraformVersion = tfe.String(tfVersion.(string))
		}

		if tps, ok := d.GetOk("trigger_prefixes"); ok {
			for _, tp := range tps.([]interface{}) {
				if val, ok := tp.(string); ok {
					options.TriggerPrefixes = append(options.TriggerPrefixes, val)
				}
			}
		} else {
			options.TriggerPrefixes = []string{}
		}

		if tps, ok := d.GetOk("trigger_patterns"); ok {
			for _, tp := range tps.([]interface{}) {
				if val, ok := tp.(string); ok {
					options.TriggerPatterns = append(options.TriggerPatterns, val)
				}
			}
		} else {
			options.TriggerPatterns = []string{}
		}

		if d.GetRawConfig().GetAttr("trigger_patterns").IsNull() {
			options.TriggerPatterns = nil
		} else if d.GetRawConfig().GetAttr("trigger_prefixes").IsNull() {
			options.TriggerPrefixes = nil
		}

		if workingDir, ok := d.GetOk("working_directory"); ok {
			options.WorkingDirectory = tfe.String(workingDir.(string))
		}

		// Get and assert the VCS repo configuration block.
		if v, ok := d.GetOk("vcs_repo"); ok {
			vcsRepo := v.([]interface{})[0].(map[string]interface{})

			options.VCSRepo = &tfe.VCSRepoOptions{
				Identifier:        tfe.String(vcsRepo["identifier"].(string)),
				Branch:            tfe.String(vcsRepo["branch"].(string)),
				IngressSubmodules: tfe.Bool(vcsRepo["ingress_submodules"].(bool)),
				OAuthTokenID:      tfe.String(vcsRepo["oauth_token_id"].(string)),
				GHAInstallationID: tfe.String(vcsRepo["github_app_installation_id"].(string)),
				TagsRegex:         tfe.String(vcsRepo["tags_regex"].(string)),
			}
		}

		clearWorkspaceSettings := func() error {
			if clearTagBindings {
				if err := config.Client.Workspaces.DeleteAllTagBindings(ctx, id); err != nil {
					return fmt.Errorf("Error removing tag bindings from workspace %s: %w", id, err)
				}
			}
			if d.HasChange("vcs_repo") && options.VCSRepo == nil {
				if _, err := config.Client.Workspaces.RemoveVCSConnectionByID(ctx, id); err != nil {
					return fmt.Errorf("Error removing VCS repo from workspace %s: %w", id, err)
				}
			}
			return nil
		}

		// Stackweaver delta: apply tighter auto-apply settings by the time the project move commits.
		combined := false
		if options.Project != nil {
			var err error
			combined, err = workspaceProjectExecutionMove(ctx, d, config, &options, tighterPolicy)
			if err != nil {
				return workspaceMoveFailed(d, meta, err)
			}
			if combined {
				moveTarget = "project " + projectMove
				moved = true
				options.Project = nil
				options.ExecutionMode = nil
				options.AgentPoolID = nil
				options.Operations = nil
				options.SettingOverwrites = nil
			} else {
				// With a go-tfe move, send newly enabled flags in a later PATCH.
				if options.AutoApply != nil && *options.AutoApply {
					enableAfterMove.AutoApply, options.AutoApply = options.AutoApply, nil
				}
				if autoApplyRunTriggerNeedsTFE && *options.AutoApplyRunTrigger {
					enableAfterMove.AutoApplyRunTrigger, options.AutoApplyRunTrigger = options.AutoApplyRunTrigger, nil
				}
			}
		}

		// Wait for the project move before clearing tags or disconnecting VCS.
		if projectMove == "" {
			if err := clearWorkspaceSettings(); err != nil {
				d.Partial(true)
				return err
			}
		}
		if !combined || otherChanged || (autoApplyNeedsTFE && options.AutoApply != nil) ||
			(autoApplyRunTriggerNeedsTFE && options.AutoApplyRunTrigger != nil) {
			log.Printf("[DEBUG] Update workspace %s", id)
			if _, err := config.Client.Workspaces.UpdateByID(ctx, id, options); err != nil {
				err = fmt.Errorf("Error updating workspace %s: %w", id, err)
				if options.Project != nil && tighterPolicy != "" {
					return workspaceMoveFailed(d, meta, err)
				}
				d.Partial(true)
				return err
			}
			if options.Project != nil {
				moveTarget = "project " + projectMove
			}
			if projectMove != "" {
				if err := clearWorkspaceSettings(); err != nil {
					return err
				}
			}
		}
	}

	if d.HasChange("ssh_key_id") {
		sshKeyID := d.Get("ssh_key_id").(string)

		if sshKeyID != "" {
			_, err := config.Client.Workspaces.AssignSSHKey(
				ctx,
				id,
				tfe.WorkspaceAssignSSHKeyOptions{
					SSHKeyID: tfe.String(sshKeyID),
				},
			)
			if err != nil {
				return fmt.Errorf("Error assigning SSH key to workspace %s: %w", id, err)
			}
		} else {
			_, err := config.Client.Workspaces.UnassignSSHKey(ctx, id)
			if err != nil {
				return fmt.Errorf("Error unassigning SSH key from workspace %s: %w", id, err)
			}
		}
	}

	if d.HasChange("tag_names") {
		oldTagNameValues, newTagNameValues := d.GetChange("tag_names")
		newTagNamesSet := newTagNameValues.(*schema.Set)
		oldTagNamesSet := oldTagNameValues.(*schema.Set)

		newTagNames := newTagNamesSet.Difference(oldTagNamesSet)
		oldTagNames := oldTagNamesSet.Difference(newTagNamesSet)

		// First add the new tags
		if newTagNames.Len() > 0 {
			var addTags []*tfe.Tag

			for _, tagName := range newTagNames.List() {
				name := tagName.(string)
				addTags = append(addTags, &tfe.Tag{Name: name})
			}

			log.Printf("[DEBUG] Adding tags to workspace: %s", d.Id())
			err := config.Client.Workspaces.AddTags(ctx, d.Id(), tfe.WorkspaceAddTagsOptions{Tags: addTags})
			if err != nil {
				return fmt.Errorf("Error adding tags to workspace %s: %w", d.Id(), err)
			}
		}

		// Then remove all the old tags
		if oldTagNames.Len() > 0 {
			var removeTags []*tfe.Tag

			for _, tagName := range oldTagNames.List() {
				removeTags = append(removeTags, &tfe.Tag{Name: tagName.(string)})
			}

			log.Printf("[DEBUG] Removing tags from workspace: %s", d.Id())
			err := config.Client.Workspaces.RemoveTags(ctx, d.Id(), tfe.WorkspaceRemoveTagsOptions{Tags: removeTags})
			if err != nil {
				return fmt.Errorf("Error removing tags from workspace %s: %w", d.Id(), err)
			}
		}
	}

	globalRemoteState := d.Get("global_remote_state").(bool)
	if !globalRemoteState && d.HasChange("remote_state_consumer_ids") {
		oldWorkspaceIDValues, newWorkspaceIDValues := d.GetChange("remote_state_consumer_ids")
		newWorkspaceIDsSet := newWorkspaceIDValues.(*schema.Set)
		oldWorkspaceIDsSet := oldWorkspaceIDValues.(*schema.Set)

		newWorkspaceIDs := newWorkspaceIDsSet.Difference(oldWorkspaceIDsSet)
		oldWorkspaceIDs := oldWorkspaceIDsSet.Difference(newWorkspaceIDsSet)

		// First add the new consumerss
		if newWorkspaceIDs.Len() > 0 {
			options := tfe.WorkspaceAddRemoteStateConsumersOptions{}

			for _, workspaceID := range newWorkspaceIDs.List() {
				options.Workspaces = append(options.Workspaces, &tfe.Workspace{ID: workspaceID.(string)})
			}

			log.Printf("[DEBUG] Adding remote state consumers to workspace: %s", d.Id())
			err := config.Client.Workspaces.AddRemoteStateConsumers(ctx, d.Id(), options)
			if err != nil {
				return fmt.Errorf("Error adding remote state consumers to workspace %s: %w", d.Id(), err)
			}
		}

		// Then remove all the old consumers.
		if oldWorkspaceIDs.Len() > 0 {
			options := tfe.WorkspaceRemoveRemoteStateConsumersOptions{}

			for _, workspaceID := range oldWorkspaceIDs.List() {
				options.Workspaces = append(options.Workspaces, &tfe.Workspace{ID: workspaceID.(string)})
			}

			log.Printf("[DEBUG] Removing remote state consumers from workspace: %s", d.Id())
			err := config.Client.Workspaces.RemoveRemoteStateConsumers(ctx, d.Id(), options)
			if err != nil {
				return fmt.Errorf("Error removing remote state consumers from workspace %s: %w", d.Id(), err)
			}
		}
	}

	// Stackweaver delta: apply the changed native settings; on update a refusal is an error,
	// returned after the workspace is read back so state holds what the server has.
	if err := workspaceNativeUpdate(ctx, d, config, moved, tighterPolicy != ""); err != nil {
		if moveTarget != "" {
			return err
		}
		if resetErr := workspaceResetToPrior(d); resetErr != nil {
			d.Partial(true)
			return fmt.Errorf("%w; restoring the prior state: %w", err, resetErr)
		}
		if readErr := resourceTFEWorkspaceRead(d, meta); readErr != nil {
			d.Partial(true)
			return fmt.Errorf("%w; reading the workspace back: %w", err, readErr)
		}
		return err
	}
	if enableAfterMove.AutoApply != nil || enableAfterMove.AutoApplyRunTrigger != nil {
		if _, err := config.Client.Workspaces.UpdateByID(ctx, id, enableAfterMove); err != nil {
			return fmt.Errorf("enabling auto-apply on workspace %s: %w", id, err)
		}
	}
	if _, err := workspaceConfirmAndEnableAutoApply(ctx, d, config, policy, deferAutoApply, deferRunTrigger); err != nil {
		if moveTarget != "" {
			return err
		}
		if resetErr := workspaceResetToPrior(d); resetErr != nil {
			d.Partial(true)
			return fmt.Errorf("%w; restoring the prior state: %w", err, resetErr)
		}
		if readErr := resourceTFEWorkspaceRead(d, meta); readErr != nil {
			d.Partial(true)
			return fmt.Errorf("%w; reading the workspace back: %w", err, readErr)
		}
		return err
	}

	return resourceTFEWorkspaceRead(d, meta)
}

func safeWorkspaceDelete(ctx context.Context, config ConfiguredClient, id string) error {
	return retry.RetryContext(ctx, time.Duration(5)*time.Minute, func() *retry.RetryError {
		err := config.Client.Workspaces.SafeDeleteByID(ctx, id)
		if errors.Is(err, tfe.ErrWorkspaceStillProcessing) {
			return retry.RetryableError(err)
		} else if err != nil {
			return retry.NonRetryableError(err)
		}
		return nil
	})
}

func resourceTFEWorkspaceDelete(d *schema.ResourceData, meta interface{}) error {
	config := meta.(ConfiguredClient)
	id := d.Id()

	log.Printf("[DEBUG] Delete workspace %s", id)

	ws, err := config.Client.Workspaces.ReadByID(ctx, id)
	if err != nil {
		if err == tfe.ErrResourceNotFound {
			return nil
		}
		return fmt.Errorf(
			"Error reading workspace %s: %w", id, err)
	}

	forceDelete := d.Get("force_delete").(bool)

	// presence of Permissions.CanForceDelete will determine if current version of TFE supports safe deletes
	if ws.Permissions.CanForceDelete == nil {
		if forceDelete {
			err = config.Client.Workspaces.DeleteByID(ctx, id)
		} else {
			return fmt.Errorf(
				"Error deleting workspace %s: This version of Terraform Enterprise does not support workspace safe-delete. Workspaces must be force deleted by setting force_delete=true", id)
		}
	} else if *ws.Permissions.CanForceDelete {
		if forceDelete {
			err = config.Client.Workspaces.DeleteByID(ctx, id)
		} else {
			err = errWorkspaceResourceCountCheck(id, ws.ResourceCount)
			if err != nil {
				return err
			}

			err = safeWorkspaceDelete(ctx, config, id)
			return errWorkspaceSafeDeleteWithPermission(id, err)
		}
	} else {
		if forceDelete {
			return fmt.Errorf(
				"Error deleting workspace %s: missing required permissions to set force delete workspaces in the organization", id)
		}
		err = errWorkspaceResourceCountCheck(id, ws.ResourceCount)
		if err != nil {
			return err
		}
		err = safeWorkspaceDelete(ctx, config, id)
	}

	if err != nil {
		if err == tfe.ErrResourceNotFound {
			return nil
		}
		return fmt.Errorf(
			"Error deleting workspace %s: %w", id, err)
	}
	return nil
}

// An agent pool can only be specified when execution_mode is set to "agent". You currently cannot specify a
// schema validation based on a different argument's value, so we do so here at plan time instead.
func validateAgentExecution(_ context.Context, d *schema.ResourceDiff) error {
	// since execution_mode and agent_pool_id are marked as Optional: true, and
	// Computed: true, unsetting the execution_mode/agent_pool_id in the config
	// after it's been set to a valid value is not detected by ResourceDiff so
	// we need to read the value from RawConfig instead
	configMap := d.GetRawConfig().AsValueMap()
	executionMode, executionModeReadOk := configMap["execution_mode"]
	agentPoolID, agentPoolIDReadOk := configMap["agent_pool_id"]
	executionModeSet := !executionMode.IsNull() && executionModeReadOk
	agentPoolIDSet := !agentPoolID.IsNull() && agentPoolIDReadOk
	if executionModeSet {
		executionModeIsAgent := executionMode.AsString() == "agent"
		if executionModeIsAgent && !agentPoolIDSet {
			return fmt.Errorf("agent_pool_id must be provided when execution_mode is 'agent'")
		} else if !executionModeIsAgent && agentPoolIDSet {
			return fmt.Errorf("execution_mode must be set to 'agent' to assign agent_pool_id")
		}
	}

	if d.HasChange("execution_mode") {
		d.SetNewComputed("operations")
	} else if d.HasChange("operations") {
		d.SetNewComputed("execution_mode")
	}

	return nil
}

func validTagName(tag string) bool {
	// Tags are re-validated here because the API will accept uppercase letters and automatically
	// downcase them, causing resource drift. It's better to catch this issue during the plan phase
	//
	//     \A            match beginning of string
	//     [a-z0-9]      match a letter or number for the first char; case insensitive
	//     (?:           start non-capture group; used to group sub-expressions; will not capture/store, interally
	//       [a-z0-9_:-]*     match 0 or more letter, number, colon, or hyphen
	//       [a-z0-9]    match a letter or number as the final character when this group is present
	//     )?            end non-capture group; ? is quantifier; matches 0 or 1 instances of the non-capture group in preceding set
	//     \z            match end of string; requires last char to match preceding subset; in this case, an alphanumeric char
	tagPattern := regexp.MustCompile(`\A[a-z0-9](?:[a-z0-9_:-]*[a-z0-9])?\z`)
	return tagPattern.MatchString(tag)
}

func validateTagNames(_ context.Context, d *schema.ResourceDiff) error {
	names, ok := d.GetOk("tag_names")
	if !ok {
		return nil
	}

	for _, t := range names.(*schema.Set).List() {
		tagName := t.(string)
		if !validTagName(tagName) {
			return fmt.Errorf("%q is not a valid tag name. Tag must be one or more characters; can include lowercase letters, numbers, colons, hyphens, and underscores; and must begin and end with a letter or number", tagName)
		}
	}
	return nil
}

func resourceTFEWorkspaceImporter(ctx context.Context, d *schema.ResourceData, meta interface{}) ([]*schema.ResourceData, error) {
	config := meta.(ConfiguredClient)

	s := strings.Split(d.Id(), "/")
	if len(s) >= 3 {
		return nil, fmt.Errorf(
			"invalid workspace input format: %s (expected <ORGANIZATION>/<WORKSPACE NAME> or <WORKSPACE ID>)",
			d.Id(),
		)
	} else if len(s) == 2 {
		workspaceID, err := fetchWorkspaceExternalID(s[0]+"/"+s[1], config.Client)
		if err != nil {
			return nil, fmt.Errorf(
				"error retrieving workspace with name %s from organization %s %w", s[1], s[0], err)
		}

		d.SetId(workspaceID)
	}

	identity, err := d.Identity()
	if err != nil {
		return nil, fmt.Errorf("error reading workspace identity: %w", err)
	}

	if externalID := identity.Get("id").(string); externalID != "" {
		// We are importing by identity
		// This only supported when using an import block, since import blocks
		// are the only way to specify an identity. Importing via TF CLI does
		// not support specifying an identity.
		d.SetId(externalID)
	}

	return []*schema.ResourceData{d}, nil
}

func errWorkspaceSafeDeleteWithPermission(workspaceID string, err error) error {
	if err != nil {
		if strings.HasPrefix(err.Error(), "conflict") {
			return fmt.Errorf("error deleting workspace %s: %w\nThis workspace may either have managed resources in state or has a latest state that's still being processed. Add force_delete = true to the resource config to delete this workspace", workspaceID, err)
		}
		return err
	}
	return nil
}

func errWorkspaceResourceCountCheck(workspaceID string, resourceCount int) error {
	if resourceCount > 0 {
		return fmt.Errorf(
			"error deleting workspace %s: This workspace has %v resources under management and must be force deleted by setting force_delete = true", workspaceID, resourceCount)
	}
	return nil
}

func customizeDiffAutoDestroyAt(_ context.Context, d *schema.ResourceDiff) error {
	config := d.GetRawConfig()

	// check if auto_destroy_activity_duration is set in config
	if !config.GetAttr("auto_destroy_activity_duration").IsNull() {
		return nil
	}

	inheritsProjectAutoDestroy, ok := d.GetOk("inherits_project_auto_destroy")
	if ok && inheritsProjectAutoDestroy.(bool) {
		return nil
	}

	// if config auto_destroy_at is unset but it exists in state, clear it out
	// required because auto_destroy_at is computed and we want to set it to null
	if _, ok := d.GetOk("auto_destroy_at"); ok && config.GetAttr("auto_destroy_at").IsNull() {
		return d.SetNew("auto_destroy_at", nil)
	}

	return nil
}

func customizeDiffAutoDestroyActivityDuration(_ context.Context, d *schema.ResourceDiff) error {
	inheritsProjectAutoDestroy, ok := d.GetOk("inherits_project_auto_destroy")
	if ok && inheritsProjectAutoDestroy.(bool) {
		return nil
	}

	if _, ok := d.GetOk("auto_destroy_activity_duration"); ok && d.GetRawConfig().GetAttr("auto_destroy_activity_duration").IsNull() {
		return d.SetNew("auto_destroy_activity_duration", nil)
	}

	return nil
}

func expandAutoDestroyAt(d *schema.ResourceData) (jsonapi.NullableAttr[time.Time], error) {
	v := d.GetRawConfig().GetAttr("auto_destroy_at")

	if v.IsNull() {
		return jsonapi.NewNullNullableAttr[time.Time](), nil
	}

	autoDestroyAt, err := time.Parse(time.RFC3339, v.AsString())
	if err != nil {
		return nil, err
	}

	return jsonapi.NewNullableAttrWithValue(autoDestroyAt), nil
}

func flattenAutoDestroyAt(a jsonapi.NullableAttr[time.Time]) (*string, error) {
	if !a.IsSpecified() {
		return nil, nil
	}

	autoDestroyTime, err := a.Get()
	if err != nil {
		return nil, err
	}

	autoDestroyAt := autoDestroyTime.Format(time.RFC3339)
	return &autoDestroyAt, nil
}

func hasAutoDestroyAtChange(d *schema.ResourceData) bool {
	state := d.GetRawState()
	if state.IsNull() {
		return d.HasChange("auto_destroy_at")
	}

	config := d.GetRawConfig()
	autoDestroyAt := config.GetAttr("auto_destroy_at")
	if !autoDestroyAt.IsNull() {
		return d.HasChange("auto_destroy_at")
	}

	return config.GetAttr("auto_destroy_at") != state.GetAttr("auto_destroy_at")
}

// ---------------------------------------------------------------------------
// Stackweaver delta: native workspace settings
// ---------------------------------------------------------------------------
//
// The six settings below are not part of the TFE API. They travel in one native
// PATCH /workspaces/:id after the go-tfe create or update (nativePatch, native_seam.go) and are
// read with a native GET after every read (nativeRead). They are Optional and Computed with no
// default, so a configuration that does not name them, a TFE configuration included, plans no
// change; removing one from the configuration keeps the server value. A configuration resets one
// to inherit from the project by setting "" or, for run_timeout, 0, and for provider_lock_mode
// "inherit". The API omits a run-timeout of 0, which reads as 0. auto_apply_policy and
// plan_expiry_hours do not inherit from the project: on create the server defaults them to
// "all-changes" and 336 hours, and plan_expiry_hours = 0 disables expiry.

// workspaceNativeSettings maps each native setting to its wire key and type.
var workspaceNativeSettings = []struct {
	key, wire string
	typ       schema.ValueType
}{
	{"run_timeout", "run-timeout", schema.TypeInt},
	{"run_image_id", "run-image-id", schema.TypeString},
	{"identity_binding_id", "identity-binding-id", schema.TypeString},
	{"provider_lock_mode", "provider-lock-mode", schema.TypeString},
	{"auto_apply_policy", "auto-apply-policy", schema.TypeString},
	{"plan_expiry_hours", "plan-expiry-hours", schema.TypeInt},
}

// workspaceNativeSchema returns the schema of the native settings.
func workspaceNativeSchema() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		"run_timeout": {
			Type:         schema.TypeInt,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.IntBetween(0, 86400),
		},
		"run_image_id": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
		},
		"identity_binding_id": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
		},
		"provider_lock_mode": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			ValidateFunc: validation.StringInSlice([]string{"inherit", "readonly"}, false),
		},
		"auto_apply_policy": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			Description:  "Plan actions that may apply automatically when auto_apply or auto_apply_run_trigger is enabled: all-changes, creates-and-updates or creates-only.",
			ValidateFunc: validation.StringInSlice([]string{"all-changes", "creates-and-updates", "creates-only"}, false),
		},
		"plan_expiry_hours": {
			Type:         schema.TypeInt,
			Optional:     true,
			Computed:     true,
			Description:  "Hours a plan may wait for confirmation before it is discarded, from 0 to 8760. 0 disables expiry.",
			ValidateFunc: validation.IntBetween(0, 8760),
		},
	}
}

// resourceTFEWorkspaceCreateContext creates the workspace with the upstream create, unchanged,
// then applies the configured native settings. A refusal is a warning naming the settings, so
// the new workspace is saved untainted with the values read back and the next plan shows them as
// an in-place update.
func resourceTFEWorkspaceCreateContext(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	if err := resourceTFEWorkspaceCreate(d, meta); err != nil {
		if workspaceInheritedBindingRefused(d, err) {
			return workspaceCreateInheritingThenMove(ctx, d, meta)
		}
		return diag.FromErr(err)
	}
	if d.Id() == "" {
		return nil
	}
	config := meta.(ConfiguredClient)
	changed, keys := workspaceNativeChanges(d, true)
	policy, deferAutoApply, deferRunTrigger := workspaceDeferredAutoApply(d, true)
	if len(changed) == 0 {
		return nil
	}
	var diags diag.Diagnostics
	if err := config.nativePatch(ctx, "/workspaces/"+d.Id(), "workspaces", changed); err != nil {
		notApplied := append([]string{}, keys...)
		if deferAutoApply {
			notApplied = append(notApplied, "auto_apply")
		}
		if deferRunTrigger {
			notApplied = append(notApplied, "auto_apply_run_trigger")
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Workspace created without its native settings",
			Detail: fmt.Sprintf("Stackweaver created workspace %s but did not apply %s: %s. "+
				"The workspace is saved with the values Stackweaver holds, and the next plan shows the settings as an in-place update.",
				d.Id(), strings.Join(notApplied, ", "), err),
		})
	} else if enableKeys, err := workspaceConfirmAndEnableAutoApply(ctx, d, config, policy, deferAutoApply, deferRunTrigger); err != nil {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Workspace created with auto-apply disabled",
			Detail: fmt.Sprintf("Stackweaver created workspace %s but did not enable %s: %s. "+
				"The workspace is saved with the values Stackweaver holds, and the next plan shows the settings as an in-place update.",
				d.Id(), strings.Join(enableKeys, ", "), err),
		})
	}
	if deferAutoApply || deferRunTrigger {
		return append(diags, diag.FromErr(resourceTFEWorkspaceRead(d, meta))...)
	}
	return append(diags, diag.FromErr(workspaceNativeRead(ctx, d, config))...)
}

// workspaceAutoApplyPolicyChange returns the prior policy and the planned policy to write.
// Terraform can retain the prior policy in the plan even when raw configuration differs.
func workspaceAutoApplyPolicyChange(d *schema.ResourceData) (previous, planned string) {
	old, _ := d.GetChange("auto_apply_policy")
	previous, _ = old.(string)
	value, _ := levelConfigured(d.GetRawPlan(), "auto_apply_policy")
	planned, _ = value.(string)
	if planned == previous {
		planned = ""
	}
	return previous, planned
}

// workspaceDeferredAutoApply reports whether auto_apply or auto_apply_run_trigger must stay
// disabled until a restrictive auto_apply_policy is confirmed on the server.
func workspaceDeferredAutoApply(d *schema.ResourceData, create bool) (policy string, deferAutoApply, deferRunTrigger bool) {
	raw := d.GetRawPlan()
	if create {
		raw = d.GetRawConfig()
	}
	value, _ := levelConfigured(raw, "auto_apply_policy")
	policy, _ = value.(string)
	if policy == "" || policy == "all-changes" {
		return "", false, false
	}
	if create {
		if v, ok := levelConfigured(raw, "auto_apply"); ok && v == true {
			deferAutoApply = true
		}
		if v, ok := levelConfigured(raw, "auto_apply_run_trigger"); ok && v == true {
			deferRunTrigger = true
		}
		return policy, deferAutoApply, deferRunTrigger
	}
	if d.HasChange("auto_apply") {
		oldAuto, newAuto := d.GetChange("auto_apply")
		if oldB, _ := oldAuto.(bool); !oldB {
			if newB, _ := newAuto.(bool); newB {
				deferAutoApply = true
			}
		}
	}
	if d.HasChange("auto_apply_run_trigger") {
		oldTrig, newTrig := d.GetChange("auto_apply_run_trigger")
		if oldB, _ := oldTrig.(bool); !oldB {
			if newB, _ := newTrig.(bool); newB {
				deferRunTrigger = true
			}
		}
	}
	return policy, deferAutoApply, deferRunTrigger
}

// workspaceConfirmAndEnableAutoApply verifies that Stackweaver holds the expected restrictive
// auto_apply_policy before enabling deferred auto_apply or auto_apply_run_trigger flags.
func workspaceConfirmAndEnableAutoApply(ctx context.Context, d *schema.ResourceData, config ConfiguredClient, policy string, deferAutoApply, deferRunTrigger bool) ([]string, error) {
	if !deferAutoApply && !deferRunTrigger {
		return nil, nil
	}
	enableAttrs := map[string]any{}
	var enableKeys []string
	if deferAutoApply {
		enableAttrs["auto-apply"] = true
		enableKeys = append(enableKeys, "auto_apply")
	}
	if deferRunTrigger {
		enableAttrs["auto-apply-run-trigger"] = true
		enableKeys = append(enableKeys, "auto_apply_run_trigger")
	}
	attrs, err := config.nativeRead(ctx, "/workspaces/"+d.Id())
	if err != nil {
		return enableKeys, fmt.Errorf("confirming auto_apply_policy %q before enabling %s: %w",
			policy, strings.Join(enableKeys, ", "), err)
	}
	if got, ok := nativeString(attrs, "auto-apply-policy"); !ok || got != policy {
		return enableKeys, fmt.Errorf("Stackweaver did not confirm auto_apply_policy %q (read %q), so %s remained disabled",
			policy, got, strings.Join(enableKeys, ", "))
	}
	if err := config.nativePatch(ctx, "/workspaces/"+d.Id(), "workspaces", enableAttrs); err != nil {
		return enableKeys, fmt.Errorf("enabling %s after confirming auto_apply_policy %q: %w",
			strings.Join(enableKeys, ", "), policy, err)
	}
	return nil, nil
}

// workspaceNativeChanges returns the native attributes to PATCH, by wire key, and the setting
// names they come from. On update, policy, identity binding and plan expiry follow the plan.
func workspaceNativeChanges(d *schema.ResourceData, create bool) (map[string]any, []string) {
	raw := d.GetRawConfig()
	changed := map[string]any{}
	var keys []string
	for _, s := range workspaceNativeSettings {
		if !create && s.key == "auto_apply_policy" {
			if _, policy := workspaceAutoApplyPolicyChange(d); policy != "" {
				changed[s.wire] = policy
				keys = append(keys, s.key)
			}
			continue
		}
		values := raw
		if !create && (s.key == "identity_binding_id" || s.key == "plan_expiry_hours") {
			values = d.GetRawPlan()
		}
		v, ok := levelConfigured(values, s.key)
		// The legacy SDK plans an explicit binding clear as unknown.
		if !ok && !create && s.key == "identity_binding_id" && !values.IsNull() && values.IsKnown() && !values.GetAttr(s.key).IsKnown() {
			v, _ = levelConfigured(raw, s.key)
			ok = v == ""
		}
		if !ok {
			continue
		}
		if !create {
			old, _ := d.GetChange(s.key)
			if fmt.Sprint(old) == fmt.Sprint(v) {
				continue
			}
		}
		changed[s.wire] = v
		keys = append(keys, s.key)
	}
	return changed, keys
}

func workspaceTighterAutoApplyPolicy(previous, policy string) string {
	policies := []string{"all-changes", "creates-and-updates", "creates-only"}
	if rank := slices.Index(policies, policy); rank > 0 && rank > slices.Index(policies, previous) {
		return policy
	}
	return ""
}

// workspaceProjectExecutionMove sends a changed binding, execution settings and tighter auto-apply
// settings with the move. When go-tfe sends the move, the native client tightens the policy first.
func workspaceProjectExecutionMove(ctx context.Context, d *schema.ResourceData, config ConfiguredClient, options *tfe.WorkspaceUpdateOptions, tighterPolicy string) (bool, error) {
	native, _ := workspaceNativeChanges(d, false)
	attrs := map[string]any{}
	if tighterPolicy != "" {
		attrs["auto-apply-policy"] = tighterPolicy
	}
	binding, ok := native["identity-binding-id"]
	if !ok {
		if err := config.nativePatch(ctx, "/workspaces/"+d.Id(), "workspaces", attrs); err != nil {
			return false, fmt.Errorf("tightening auto_apply_policy before moving workspace %s: %w", d.Id(), err)
		}
		return false, nil
	}
	attrs["identity-binding-id"] = binding
	if options.AutoApply != nil && !*options.AutoApply {
		attrs["auto-apply"] = false
		options.AutoApply = nil
	}
	if d.HasChange("auto_apply_run_trigger") && !d.Get("auto_apply_run_trigger").(bool) {
		attrs["auto-apply-run-trigger"] = false
		options.AutoApplyRunTrigger = nil
	}
	if options.AgentPoolID != nil {
		attrs["agent-pool-id"] = *options.AgentPoolID
	}
	if options.ExecutionMode != nil {
		attrs["execution-mode"] = *options.ExecutionMode
	}
	if options.Operations != nil {
		attrs["operations"] = *options.Operations
	}
	if options.SettingOverwrites != nil {
		attrs["setting-overwrites"] = options.SettingOverwrites
	}
	if config.Stackweaver == nil {
		return false, errNativeUnconfigured
	}
	project := options.Project.ID
	relationships := map[string]any{
		"project": map[string]any{"data": map[string]string{"type": "projects", "id": project}},
	}
	if err := config.Stackweaver.PatchAttributes(ctx, "/workspaces/"+d.Id(), "workspaces", attrs, relationships); err != nil {
		return false, fmt.Errorf("moving workspace %s to project %s: %w", d.Id(), project, err)
	}
	return true, nil
}

// workspacePoolBindingMove sends one native PATCH carrying the execution mode, the agent pool and
// the identity binding when an update changes the workspace's binding together with its agent pool,
// or together with a move out of agent mode (to remote, say), before the go-tfe update. The API
// checks the binding the workspace resolves against its pool on every save that changes either
// (checkIdentityBindingOffered), and accepts them in one request; sent apart, the pool or mode
// change would be refused while the old binding is selected (a customer binding without its pool,
// #58), or the workspace would have to give up its binding first. The go-tfe update then repeats the
// same mode and pool, which changes nothing, so its bytes stay as they were. It reports whether it
// sent the binding.
func workspacePoolBindingMove(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) (bool, error) {
	raw := d.GetRawConfig()
	attrs, ok := workspaceMoveExecution(d, raw)
	if !ok {
		return false, nil
	}
	binding, ok := levelConfigured(raw, "identity_binding_id")
	if !ok {
		return false, nil
	}
	if old, _ := d.GetChange("identity_binding_id"); fmt.Sprint(old) == fmt.Sprint(binding) {
		return false, nil
	}
	attrs["identity-binding-id"] = binding
	if err := config.nativePatch(ctx, "/workspaces/"+d.Id(), "workspaces", attrs); err != nil {
		return false, fmt.Errorf("moving workspace %s to %s: %w", d.Id(), workspaceMoveDescription(attrs), err)
	}
	return true, nil
}

// workspaceMoveExecution returns the execution attributes a move carries: the agent mode and the
// configured pool when an agent workspace's pool changes, or the configured mode when the execution
// mode changes to one other than agent (#58). It reports false when the update is neither.
func workspaceMoveExecution(d *schema.ResourceData, raw cty.Value) (map[string]any, bool) {
	if d.Get("execution_mode").(string) == "agent" {
		if !d.HasChange("agent_pool_id") {
			return nil, false
		}
		pool, ok := levelConfigured(raw, "agent_pool_id")
		if !ok || pool == "" {
			return nil, false
		}
		return map[string]any{"execution-mode": "agent", "agent-pool-id": pool}, true
	}
	mode, ok := levelConfigured(raw, "execution_mode")
	if !ok || mode == "" || mode == "agent" || !d.HasChange("execution_mode") {
		return nil, false
	}
	return map[string]any{"execution-mode": mode}, true
}

// workspaceMoveDescription names what a move PATCH sets, for its errors.
func workspaceMoveDescription(attrs map[string]any) string {
	if pool, ok := attrs["agent-pool-id"]; ok {
		return fmt.Sprintf("agent pool %v with identity binding %q", pool, fmt.Sprint(attrs["identity-binding-id"]))
	}
	return fmt.Sprintf("execution mode %v with identity binding %q", attrs["execution-mode"], fmt.Sprint(attrs["identity-binding-id"]))
}

// workspaceBindingRefusal is the sentence Stackweaver answers when the identity binding a workspace
// resolves is not offered by its pool (repository.ErrBindingNotOffered).
const workspaceBindingRefusal = "identity binding not offered by the pool"

// workspaceInheritedBindingRefused reports whether the go-tfe create was refused for the identity
// binding while the configuration selects the workspace's own binding together with an agent pool or
// an execution mode. The go-tfe create carries no binding, so Stackweaver checks the binding the
// project or organization supplies against the configured pool, and refuses a binding of another
// pool before the provider could set the workspace's own (#59).
func workspaceInheritedBindingRefused(d *schema.ResourceData, err error) bool {
	if d.Id() != "" || !strings.Contains(err.Error(), workspaceBindingRefusal) {
		return false
	}
	raw := d.GetRawConfig()
	if _, ok := levelConfigured(raw, "identity_binding_id"); !ok {
		return false
	}
	pool, poolSet := levelConfigured(raw, "agent_pool_id")
	_, modeSet := levelConfigured(raw, "execution_mode")
	return (poolSet && pool != "") || modeSet
}

// workspaceCreateInheritingThenMove creates a workspace whose go-tfe create Stackweaver refused for
// an inherited binding (workspaceInheritedBindingRefused): the go-tfe create of a workspace that
// inherits its execution, which resolves the project's or organization's pool and binding together,
// then one native PATCH carrying the configured execution mode, agent pool, identity binding and
// the other native settings, which Stackweaver checks together. A refused PATCH leaves the
// workspace inheriting; as for any native setting on create it is a warning, the workspace is saved
// with the values read back, and the next plan shows the configured values as an in-place update.
func workspaceCreateInheritingThenMove(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	if err := workspaceCreate(d, meta, true); err != nil {
		return diag.FromErr(err)
	}
	config := meta.(ConfiguredClient)
	raw := d.GetRawConfig()
	attrs, keys := workspaceNativeChanges(d, true)
	policy, deferAutoApply, deferRunTrigger := workspaceDeferredAutoApply(d, true)
	mode, modeSet := levelConfigured(raw, "execution_mode")
	pool, poolSet := levelConfigured(raw, "agent_pool_id")
	if poolSet && pool != "" {
		attrs["execution-mode"], attrs["agent-pool-id"] = "agent", pool
		keys = append(keys, "execution_mode", "agent_pool_id")
	} else if modeSet {
		attrs["execution-mode"] = mode
		keys = append(keys, "execution_mode")
	}
	var diags diag.Diagnostics
	if err := config.nativePatch(ctx, "/workspaces/"+d.Id(), "workspaces", attrs); err != nil {
		if deferAutoApply {
			keys = append(keys, "auto_apply")
		}
		if deferRunTrigger {
			keys = append(keys, "auto_apply_run_trigger")
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Workspace created without its execution and native settings",
			Detail: fmt.Sprintf("Stackweaver refused the identity binding the workspace's project or organization supplies "+
				"for the configured pool, so workspace %s was created inheriting its execution and then moved, and the move "+
				"of %s was refused: %s. The workspace is saved with the values Stackweaver holds, and the next plan shows "+
				"the settings as an in-place update.", d.Id(), strings.Join(keys, ", "), err),
		})
	} else if enableKeys, err := workspaceConfirmAndEnableAutoApply(ctx, d, config, policy, deferAutoApply, deferRunTrigger); err != nil {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Workspace created with auto-apply disabled",
			Detail: fmt.Sprintf("Stackweaver created workspace %s but did not enable %s: %s. "+
				"The workspace is saved with the values Stackweaver holds, and the next plan shows the settings as an in-place update.",
				d.Id(), strings.Join(enableKeys, ", "), err),
		})
	}
	if err := resourceTFEWorkspaceRead(d, meta); err != nil {
		return append(diags, diag.FromErr(err)...)
	}
	return diags
}

// workspaceMoveFailed reports err, a failure of the move PATCH itself. Its outcome can be unknown:
// the move may have committed and its response been lost. The workspace is read back, so the state
// holds what Stackweaver has; when that read fails too, partial mode keeps the prior state, with no
// planned value that was not applied, and the error asks for a refresh before a retry.
func workspaceMoveFailed(d *schema.ResourceData, meta interface{}, err error) error {
	d.Partial(false)
	if resetErr := workspaceResetToPrior(d); resetErr != nil {
		d.Partial(true)
		return fmt.Errorf("%w; restoring the prior state: %w", err, resetErr)
	}
	if readErr := resourceTFEWorkspaceRead(d, meta); readErr != nil {
		d.Partial(true)
		return fmt.Errorf("%w. The move may have been applied, and reading the workspace back failed (%w), so the state may not match Stackweaver: "+
			"refresh it (terraform apply -refresh-only) before retrying", err, readErr)
	}
	return err
}

// workspaceFailedAfterMove reports err, a failure after a workspace move committed, with the
// move named, and makes the saved state honest. Partial mode, which the update's go-tfe error paths
// set, keeps the whole prior state (SDKv2 ResourceData.State), which no longer matches Stackweaver,
// so it is turned off and the workspace read back: then the state holds what Stackweaver has, and a
// retry applies the remaining changes in place. When the read-back fails too, partial mode is
// restored, so the state keeps no planned value that was not applied, and the error asks for a
// refresh before a retry instead of claiming the state matches.
func workspaceFailedAfterMove(d *schema.ResourceData, meta interface{}, target string, err error) error {
	moved := fmt.Sprintf("Stackweaver had already moved workspace %s to %s", d.Id(), target)
	d.Partial(false)
	if resetErr := workspaceResetToPrior(d); resetErr != nil {
		d.Partial(true)
		return fmt.Errorf("%w. %s; restoring the prior state failed (%w), so refresh it (terraform apply -refresh-only) before retrying", err, moved, resetErr)
	}
	if readErr := resourceTFEWorkspaceRead(d, meta); readErr != nil {
		d.Partial(true)
		return fmt.Errorf("%w. %s, and reading the workspace back failed (%w), so the state may not match Stackweaver: "+
			"refresh it (terraform apply -refresh-only) before retrying", err, moved, readErr)
	}
	return fmt.Errorf("%w. %s; the state holds what Stackweaver has, and a retry applies the remaining changes", err, moved)
}

// workspaceResetToPrior sets every attribute to its prior state value. A recovery read-back then
// overlays only the values Stackweaver confirms, and SDKv2, which otherwise takes a value the read
// does not set from the planned diff (ResourceData.State), saves no planned value that was not
// applied: a planned force_delete = true, which the read never sets, stays at its prior value, so a
// later destroy still takes the safe path.
func workspaceResetToPrior(d *schema.ResourceData) error {
	for k := range resourceTFEWorkspace().Schema {
		old, _ := d.GetChange(k)
		if err := d.Set(k, old); err != nil {
			return fmt.Errorf("restoring %s: %w", k, err)
		}
	}
	return nil
}

// workspaceMoveTarget describes the configured move workspacePoolBindingMove sent.
func workspaceMoveTarget(d *schema.ResourceData) string {
	raw := d.GetRawConfig()
	attrs, _ := workspaceMoveExecution(d, raw)
	if attrs == nil {
		attrs = map[string]any{}
	}
	attrs["identity-binding-id"], _ = levelConfigured(raw, "identity_binding_id")
	return workspaceMoveDescription(attrs)
}

// workspaceNativeUpdate applies native settings that the move has yet to send.
func workspaceNativeUpdate(ctx context.Context, d *schema.ResourceData, config ConfiguredClient, bindingSent, policySent bool) error {
	changed, keys := workspaceNativeChanges(d, false)
	if bindingSent {
		delete(changed, "identity-binding-id")
	}
	if policySent {
		delete(changed, "auto-apply-policy")
	}
	keys = slices.DeleteFunc(keys, func(k string) bool {
		return (bindingSent && k == "identity_binding_id") || (policySent && k == "auto_apply_policy")
	})
	if err := config.nativePatch(ctx, "/workspaces/"+d.Id(), "workspaces", changed); err != nil {
		return fmt.Errorf("updating the native settings %s of workspace %s: %w", strings.Join(keys, ", "), d.Id(), err)
	}
	return nil
}

// workspaceNativeRead reads the native settings of the workspace into state. A null run image or
// binding id reads as "", an absent run timeout as 0.
func workspaceNativeRead(ctx context.Context, d *schema.ResourceData, config ConfiguredClient) error {
	if d.Id() == "" {
		return nil
	}
	attrs, err := config.nativeRead(ctx, "/workspaces/"+d.Id())
	if err != nil {
		return fmt.Errorf("reading the native settings of workspace %s: %w", d.Id(), err)
	}
	for _, s := range workspaceNativeSettings {
		var v any
		if s.typ == schema.TypeString {
			v, _ = nativeString(attrs, s.wire)
		} else {
			n, _ := nativeInt(attrs, s.wire)
			v = int(n)
		}
		if err := d.Set(s.key, v); err != nil {
			return err
		}
	}
	return nil
}

// workspaceNativeCustomizeDiff plans a configured "" for a native string setting whose state is
// not empty. The legacy SDK otherwise reads a configured "" over a set Computed string as unset
// and plans nothing; with SetNew the plan shows an in-place update known after apply.
func workspaceNativeCustomizeDiff(diff *schema.ResourceDiff) error {
	if diff.Id() == "" {
		return nil
	}
	raw := diff.GetRawConfig()
	for _, s := range workspaceNativeSettings {
		if s.typ != schema.TypeString {
			continue
		}
		v, ok := levelConfigured(raw, s.key)
		if !ok || v != "" {
			continue
		}
		if old, _ := diff.GetChange(s.key); old == "" {
			continue
		}
		if err := diff.SetNew(s.key, ""); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// End of the Stackweaver delta
// ---------------------------------------------------------------------------
