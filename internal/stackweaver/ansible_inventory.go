// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// inventoryResourceType is the JSON:API `type` member for an inventory, matching
// the backend handler (handlers/ansible/inventories.go formatInventoryResponse).
const inventoryResourceType = "ansible-inventories"

// ErrInventoryNames is returned for a read of a VCS inventory from an API that names its repository,
// branch, path and connection in snake_case. The client reads only the kebab-case names, so without the
// error the inventory would look like one without a repository.
var ErrInventoryNames = errors.New("this Stackweaver is older than the provider needs to read the repository of a VCS inventory. " +
	"Upgrade Stackweaver, or go back to the provider version you used with it")

// AnsibleInventoriesService is the native service for Ansible inventories. Unlike
// the reference AnsiblePlaybooksService it is self-contained (constructed via
// NewAnsibleInventoriesService) rather than a field on Client, so registration is
// wired centrally without editing client.go. Wire contract (paths relative to
// /api/v2):
//
//	Create: POST   /organizations/:org/ansible/inventories
//	Read:   GET    /ansible/inventories/:id
//	Update: PATCH  /ansible/inventories/:id
//	Delete: DELETE /ansible/inventories/:id
//	Sync:   POST   /ansible/inventories/:id/actions/sync
//	List:   GET    /organizations/:org/ansible/inventories
//
// The envelope is JSON:API with kebab-case members (inventory-type, vcs-repository,
// input-inventory-ids); project and vcs-connection are relationships. The API refuses a member
// it does not know.
type AnsibleInventoriesService struct {
	client *Client
}

// NewAnsibleInventoriesService builds the inventories service around an existing
// native Client.
func NewAnsibleInventoriesService(c *Client) *AnsibleInventoriesService {
	return &AnsibleInventoriesService{client: c}
}

// AnsibleInventory is the native representation of an Ansible inventory, flattened
// from the JSON:API resource object into the shape the Terraform resource
// consumes. The organization name is never echoed, so the resource preserves it from prior
// state/plan.
type AnsibleInventory struct {
	ID                      string
	Name                    string
	Description             string
	Type                    string
	Source                  string
	Variables               map[string]any
	VCSConnectionID         string
	VCSRepository           string
	VCSBranch               string
	InventoryPath           string
	SourceVars              string
	ConstructedLimit        string
	ConstructedCacheTimeout int64
	// InputInventoryIDs is populated only when the response carries the
	// input-inventories member (constructed inventories via GET). It is nil
	// otherwise, so the resource can distinguish "not reported" from "empty".
	InputInventoryIDs       []string
	LastSyncAt              string
	LastSyncStatus          string
	LastSyncError           string
	LastSyncHostsDiscovered int64
	LastSyncLog             string
	CreatedAt               string
	UpdatedAt               string
	// IdentityBindingID is a VCS inventory's own identity binding; empty means it inherits.
	IdentityBindingID string
	// ProjectReported is true when the response carries the project relationship, which Stackweaver
	// 5.152.7 (API image 0.17.164) and later always do; ProjectID is then the inventory's project, or
	// empty for none. An older API leaves the member out, and the resource keeps its prior value (#84).
	ProjectReported bool
	ProjectID       string
	// SyncSchedulable reports whether an inventory_sync schedule may target the inventory; nil when the
	// API predates the attribute.
	SyncSchedulable *bool
	// UpdateOnLaunch and UpdateCacheTimeout are a VCS inventory's launch refresh; nil when the API
	// predates them.
	UpdateOnLaunch     *bool
	UpdateCacheTimeout *int64
	// RequireRefresh is whether the inventory's jobs fail when a refresh before them did not succeed;
	// nil when the API predates it.
	RequireRefresh *bool
	// CredentialReported is true when the response carries the credential relationship; CredentialID is
	// then the cloud credential a VCS inventory's file sync uses, or empty for none.
	CredentialReported bool
	CredentialID       string
	// OlderNames is true when the response names a repository, branch, path or connection as an older API
	// does. Such an API ignores the names this client sends. Every API leaves empty members out, so a
	// response without any of them says nothing about its age.
	OlderNames bool
	// olderSource is true when one of those is more than the branch, which an older API answers for an
	// inventory of every type.
	olderSource bool
}

// AnsibleInventoryCreateOptions are the fields accepted when creating an
// inventory. Organization scopes the create endpoint; ProjectID/VCSConnectionID
// are sent as JSON:API relationships, the rest as attributes.
type AnsibleInventoryCreateOptions struct {
	Organization            string
	ProjectID               string
	Name                    string
	Description             string
	Type                    string
	Source                  string
	Variables               map[string]any
	VCSConnectionID         string
	VCSRepository           string
	VCSBranch               string
	InventoryPath           string
	SourceVars              string
	ConstructedLimit        string
	ConstructedCacheTimeout int64
	InputInventoryIDs       []string
	// IdentityBindingID is sent only when non-empty; the API accepts it on vcs inventories only.
	IdentityBindingID string
	// UpdateOnLaunch and UpdateCacheTimeout (seconds) are sent only when non-nil; the API accepts true
	// and a timeout above 0 on vcs inventories only.
	UpdateOnLaunch     *bool
	UpdateCacheTimeout *int64
	// RequireRefresh is sent only when non-nil, for every inventory type.
	RequireRefresh *bool
	// CredentialID is sent only when non-empty; the API accepts it on vcs inventories only.
	CredentialID string
}

// AnsibleInventoryUpdateOptions are the fields accepted when updating an
// inventory. A nil pointer leaves the corresponding field unchanged; note that
// inventory-type is intentionally absent - the backend has no update path for it,
// so type is ForceNew.
type AnsibleInventoryUpdateOptions struct {
	Name        *string
	Description *string
	Source      *string
	Variables   map[string]any
	// VCSConnectionID replaces the connection when non-nil; "" detaches it, which the API refuses for a
	// vcs inventory.
	VCSConnectionID         *string
	VCSRepository           *string
	VCSBranch               *string
	InventoryPath           *string
	SourceVars              *string
	ConstructedLimit        *string
	ConstructedCacheTimeout *int64
	InputInventoryIDs       []string
	// IdentityBindingID sets a vcs inventory's binding when non-nil; ClearIdentityBinding sends
	// JSON null instead, which returns it to inheriting. The API refuses the key on any other
	// inventory type, null included, so callers set neither there.
	IdentityBindingID    *string
	ClearIdentityBinding bool
	UpdateOnLaunch       *bool
	UpdateCacheTimeout   *int64
	RequireRefresh       *bool
	// CredentialID replaces a vcs inventory's credential when non-nil; "" removes it.
	CredentialID *string
}

// inventoryResource mirrors the JSON:API resource object the backend returns.
type inventoryResource struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Name                    string        `json:"name"`
		Description             string        `json:"description"`
		Type                    string        `json:"inventory-type"`
		Source                  string        `json:"source"`
		Variables               jsonVariables `json:"variables"`
		VCSConnectionID         string        `json:"vcs-connection-id"`
		VCSRepository           string        `json:"vcs-repository"`
		VCSBranch               string        `json:"vcs-branch"`
		InventoryPath           string        `json:"inventory-path"`
		SourceVars              string        `json:"source-vars"`
		ConstructedLimit        string        `json:"constructed-limit"`
		ConstructedCacheTimeout int64         `json:"constructed-cache-timeout"`
		LastSyncAt              string        `json:"last-sync-at"`
		LastSyncStatus          string        `json:"last-sync-status"`
		LastSyncError           string        `json:"last-sync-error"`
		LastSyncHostsDiscovered int64         `json:"last-sync-hosts-discovered"`
		LastSyncLog             string        `json:"last-sync-log"`
		IdentityBindingID       *string       `json:"identity-binding-id"`
		SyncSchedulable         *bool         `json:"sync-schedulable"`
		UpdateOnLaunch          *bool         `json:"update-on-launch"`
		UpdateCacheTimeout      *int64        `json:"update-cache-timeout"`
		RequireRefresh          *bool         `json:"require-refresh"`
		CreatedAt               string        `json:"created-at"`
		UpdatedAt               string        `json:"updated-at"`
		// The names of an older API, read only to recognise it.
		OldVCSConnectionID *string `json:"vcs_connection_id"`
		OldVCSRepository   *string `json:"vcs_repository"`
		OldVCSBranch       *string `json:"vcs_branch"`
		OldInventoryPath   *string `json:"inventory_path"`
		InputInventories   []struct {
			ID string `json:"id"`
		} `json:"input-inventories"`
	} `json:"attributes"`
	Relationships struct {
		// Project is nil when the response leaves the member out, and has no data for an
		// inventory without a project.
		Project *jsonAPIRelationship `json:"project"`
		// Credential is nil when the response leaves the member out, and has no data for an
		// inventory without a credential.
		Credential *jsonAPIRelationship `json:"credential"`
	} `json:"relationships"`
}

// toModel flattens the wire resource into the public AnsibleInventory.
func (r *inventoryResource) toModel() *AnsibleInventory {
	inv := &AnsibleInventory{
		ID:                      r.ID,
		Name:                    r.Attributes.Name,
		Description:             r.Attributes.Description,
		Type:                    r.Attributes.Type,
		Source:                  r.Attributes.Source,
		Variables:               r.Attributes.Variables,
		VCSConnectionID:         r.Attributes.VCSConnectionID,
		VCSRepository:           r.Attributes.VCSRepository,
		VCSBranch:               r.Attributes.VCSBranch,
		InventoryPath:           r.Attributes.InventoryPath,
		SourceVars:              r.Attributes.SourceVars,
		ConstructedLimit:        r.Attributes.ConstructedLimit,
		ConstructedCacheTimeout: r.Attributes.ConstructedCacheTimeout,
		LastSyncAt:              r.Attributes.LastSyncAt,
		LastSyncStatus:          r.Attributes.LastSyncStatus,
		LastSyncError:           r.Attributes.LastSyncError,
		LastSyncHostsDiscovered: r.Attributes.LastSyncHostsDiscovered,
		LastSyncLog:             r.Attributes.LastSyncLog,
		CreatedAt:               r.Attributes.CreatedAt,
		UpdatedAt:               r.Attributes.UpdatedAt,
		IdentityBindingID:       derefString(r.Attributes.IdentityBindingID),
		SyncSchedulable:         r.Attributes.SyncSchedulable,
		UpdateOnLaunch:          r.Attributes.UpdateOnLaunch,
		UpdateCacheTimeout:      r.Attributes.UpdateCacheTimeout,
		RequireRefresh:          r.Attributes.RequireRefresh,
		olderSource:             r.Attributes.OldVCSConnectionID != nil || r.Attributes.OldVCSRepository != nil || r.Attributes.OldInventoryPath != nil,
	}
	inv.OlderNames = inv.olderSource || r.Attributes.OldVCSBranch != nil
	if p := r.Relationships.Project; p != nil {
		inv.ProjectReported = true
		if p.Data != nil {
			inv.ProjectID = p.Data.ID
		}
	}
	if c := r.Relationships.Credential; c != nil {
		inv.CredentialReported = true
		if c.Data != nil {
			inv.CredentialID = c.Data.ID
		}
	}
	if r.Attributes.InputInventories != nil {
		ids := make([]string, len(r.Attributes.InputInventories))
		for i := range r.Attributes.InputInventories {
			ids[i] = r.Attributes.InputInventories[i].ID
		}
		inv.InputInventoryIDs = ids
	}
	return inv
}

// jsonVariables is a variables object (Ansible variables of any JSON type) decoded with UseNumber, so a
// number keeps every digit Stackweaver wrote; the provider turns it into a typed Terraform value.
type jsonVariables map[string]any

// UnmarshalJSON decodes a variables object with UseNumber.
func (v *jsonVariables) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return fmt.Errorf("decoding variables: %w", err)
	}
	*v = m
	return nil
}

// setUpdateOnLaunch adds the launch refresh attributes that are set, each on its own, so a request for
// one leaves the other as it is.
func setUpdateOnLaunch(attributes map[string]any, enabled *bool, timeout *int64) {
	if enabled != nil {
		attributes["update-on-launch"] = *enabled
	}
	if timeout != nil {
		attributes["update-cache-timeout"] = *timeout
	}
}

// inventoryRelationship names the resource id of the given type, or none (null data) for "".
func inventoryRelationship(resourceType, id string) jsonAPIRelationship {
	if id == "" {
		return jsonAPIRelationship{}
	}
	return jsonAPIRelationship{Data: &jsonAPIResourceRef{Type: resourceType, ID: id}}
}

// Create creates a new inventory under options.Organization.
func (s *AnsibleInventoriesService) Create(ctx context.Context, options AnsibleInventoryCreateOptions) (*AnsibleInventory, error) {
	if options.Organization == "" {
		return nil, fmt.Errorf("stackweaver: Create requires an Organization")
	}

	attributes := map[string]any{
		"name": options.Name,
	}
	if options.Description != "" {
		attributes["description"] = options.Description
	}
	if options.Type != "" {
		attributes["inventory-type"] = options.Type
	}
	if options.Source != "" {
		attributes["source"] = options.Source
	}
	if options.Variables != nil {
		attributes["variables"] = options.Variables
	}
	if options.VCSRepository != "" {
		attributes["vcs-repository"] = options.VCSRepository
	}
	if options.VCSBranch != "" {
		attributes["vcs-branch"] = options.VCSBranch
	}
	if options.InventoryPath != "" {
		attributes["inventory-path"] = options.InventoryPath
	}
	if options.SourceVars != "" {
		attributes["source-vars"] = options.SourceVars
	}
	if options.ConstructedLimit != "" {
		attributes["constructed-limit"] = options.ConstructedLimit
	}
	if options.ConstructedCacheTimeout != 0 {
		attributes["constructed-cache-timeout"] = options.ConstructedCacheTimeout
	}
	if len(options.InputInventoryIDs) > 0 {
		attributes["input-inventory-ids"] = options.InputInventoryIDs
	}
	if options.IdentityBindingID != "" {
		attributes["identity-binding-id"] = options.IdentityBindingID
	}
	setUpdateOnLaunch(attributes, options.UpdateOnLaunch, options.UpdateCacheTimeout)
	if options.RequireRefresh != nil {
		attributes["require-refresh"] = *options.RequireRefresh
	}

	relationships := map[string]jsonAPIRelationship{}
	if options.ProjectID != "" {
		relationships["project"] = jsonAPIRelationship{
			Data: &jsonAPIResourceRef{Type: "projects", ID: options.ProjectID},
		}
	}
	if options.VCSConnectionID != "" {
		relationships["vcs-connection"] = jsonAPIRelationship{
			Data: &jsonAPIResourceRef{Type: "vcs-connections", ID: options.VCSConnectionID},
		}
	}
	if options.CredentialID != "" {
		relationships["credential"] = inventoryRelationship("ansible-credentials", options.CredentialID)
	}

	reqBody, err := s.client.plain.Marshal(inventoryRequest{
		Data: inventoryRequestData{
			Type:          inventoryResourceType,
			Attributes:    attributes,
			Relationships: relationships,
		},
	})
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/organizations/%s/ansible/inventories", url.PathEscape(options.Organization))
	respBody, err := s.client.do(ctx, http.MethodPost, path, reqBody)
	if err != nil {
		return nil, err
	}

	return s.decode(respBody)
}

// Read returns the inventory identified by id. A missing inventory surfaces as
// ErrNotFound.
func (s *AnsibleInventoriesService) Read(ctx context.Context, id string) (*AnsibleInventory, error) {
	if id == "" {
		return nil, fmt.Errorf("stackweaver: Read requires an id")
	}

	path := fmt.Sprintf("/ansible/inventories/%s", url.PathEscape(id))
	body, err := s.client.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	inv, err := s.decode(body)
	if err != nil {
		return nil, err
	}
	if inv.olderSource || inv.OlderNames && inv.Type == "vcs" {
		return nil, ErrInventoryNames
	}
	return inv, nil
}

// Update updates the inventory identified by id.
func (s *AnsibleInventoriesService) Update(ctx context.Context, id string, options AnsibleInventoryUpdateOptions) (*AnsibleInventory, error) {
	if id == "" {
		return nil, fmt.Errorf("stackweaver: Update requires an id")
	}

	attributes := map[string]any{}
	if options.Name != nil {
		attributes["name"] = *options.Name
	}
	if options.Description != nil {
		attributes["description"] = *options.Description
	}
	if options.Source != nil {
		attributes["source"] = *options.Source
	}
	if options.Variables != nil {
		attributes["variables"] = options.Variables
	}
	if options.VCSRepository != nil {
		attributes["vcs-repository"] = *options.VCSRepository
	}
	if options.VCSBranch != nil {
		attributes["vcs-branch"] = *options.VCSBranch
	}
	if options.InventoryPath != nil {
		attributes["inventory-path"] = *options.InventoryPath
	}
	if options.SourceVars != nil {
		attributes["source-vars"] = *options.SourceVars
	}
	if options.ConstructedLimit != nil {
		attributes["constructed-limit"] = *options.ConstructedLimit
	}
	if options.ConstructedCacheTimeout != nil {
		attributes["constructed-cache-timeout"] = *options.ConstructedCacheTimeout
	}
	if options.InputInventoryIDs != nil {
		attributes["input-inventory-ids"] = options.InputInventoryIDs
	}
	if options.ClearIdentityBinding {
		attributes["identity-binding-id"] = nil
	} else if options.IdentityBindingID != nil {
		attributes["identity-binding-id"] = *options.IdentityBindingID
	}
	setUpdateOnLaunch(attributes, options.UpdateOnLaunch, options.UpdateCacheTimeout)
	if options.RequireRefresh != nil {
		attributes["require-refresh"] = *options.RequireRefresh
	}

	data := inventoryRequestData{
		Type:       inventoryResourceType,
		Attributes: attributes,
	}
	relationships := map[string]jsonAPIRelationship{}
	if options.VCSConnectionID != nil {
		relationships["vcs-connection"] = inventoryRelationship("vcs-connections", *options.VCSConnectionID)
	}
	if options.CredentialID != nil {
		relationships["credential"] = inventoryRelationship("ansible-credentials", *options.CredentialID)
	}
	data.Relationships = relationships

	reqBody, err := s.client.plain.Marshal(inventoryRequest{Data: data})
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/ansible/inventories/%s", url.PathEscape(id))
	respBody, err := s.client.do(ctx, http.MethodPatch, path, reqBody)
	if err != nil {
		return nil, err
	}

	return s.decode(respBody)
}

// Delete removes the inventory identified by id.
func (s *AnsibleInventoriesService) Delete(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("stackweaver: Delete requires an id")
	}

	path := fmt.Sprintf("/ansible/inventories/%s", url.PathEscape(id))
	_, err := s.client.do(ctx, http.MethodDelete, path, nil)
	return err
}

// Sync triggers a refresh of a dynamic/VCS/constructed inventory (POST
// /ansible/inventories/:id/actions/sync).
func (s *AnsibleInventoriesService) Sync(ctx context.Context, id string) (*AnsibleInventory, error) {
	if id == "" {
		return nil, fmt.Errorf("stackweaver: Sync requires an id")
	}

	path := fmt.Sprintf("/ansible/inventories/%s/actions/sync", url.PathEscape(id))
	body, err := s.client.do(ctx, http.MethodPost, path, nil)
	if err != nil {
		return nil, err
	}

	return s.decode(body)
}

// decode unmarshals a single-inventory JSON:API response into the public model.
func (s *AnsibleInventoriesService) decode(body []byte) (*AnsibleInventory, error) {
	var resource inventoryResource
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return resource.toModel(), nil
}

// inventoryRequest is the JSON:API request envelope for create/update.
type inventoryRequest struct {
	Data inventoryRequestData `json:"data"`
}

type inventoryRequestData struct {
	Type          string                         `json:"type"`
	Attributes    map[string]any                 `json:"attributes"`
	Relationships map[string]jsonAPIRelationship `json:"relationships,omitempty"`
}
