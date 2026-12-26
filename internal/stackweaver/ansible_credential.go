// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// credentialResourceType is the JSON:API `type` member for an Ansible
// credential, matching the backend handler
// (handlers/ansible/credentials.go formatCredentialResponse).
const credentialResourceType = "ansible-credentials" //nolint:gosec // G101: a JSON:API type name, not a credential

// AnsibleCredentialsService is the native service for Ansible credentials. The
// endpoint uses the JSON:API envelope with kebab-case attribute keys and a
// `project` relationship, whose null data is a credential of the whole
// organization. An earlier Stackweaver version leaves it out of the answer.
// Wire contract (all paths relative to /api/v2):
//
//	Create: POST   /organizations/:org/ansible/credentials
//	Read:   GET    /ansible/credentials/:id
//	Update: PATCH  /ansible/credentials/:id
//	Delete: DELETE /ansible/credentials/:id
//
// This service is self-contained (built inline via NewAnsibleCredentialsService)
// so it does not depend on a field on Client.
//
// NOTE: this resource is the intended future home of tfe_ssh_key - a thin
// TFE-compatible face over the `ssh` credential type can be layered on later.
type AnsibleCredentialsService struct {
	client *Client
}

// NewAnsibleCredentialsService builds a credentials service over c.
func NewAnsibleCredentialsService(c *Client) *AnsibleCredentialsService {
	return &AnsibleCredentialsService{client: c}
}

// AnsibleCredential is the native representation of a credential, flattened from
// the JSON:API resource object. Only the readable (non-secret) attributes and
// the four `has-*` presence booleans are ever returned by the API; secret
// material is write-only and never echoed.
type AnsibleCredential struct {
	ID             string
	OrganizationID string
	// ProjectID is empty for a credential of the whole organization. ProjectKnown is false when the answer
	// names no project relationship, as an earlier Stackweaver version's does not.
	ProjectID           string
	ProjectKnown        bool
	Name                string
	Description         string
	Type                string
	Username            string
	AzureTenantID       string
	AzureClientID       string
	AzureSubscriptionID string
	// SSHPort is 0, and SSHBecomeUser and BecomeMethod are empty, for a credential without one.
	SSHPort       int64
	SSHBecomeUser string
	BecomeMethod  string
	// VaultID is empty for a credential without one.
	VaultID           string
	HasSSHPrivateKey  bool
	HasSSHPassphrase  bool
	HasPassword       bool
	HasVaultPassword  bool
	HasBecomePassword bool
	// CredentialTypeID and Inputs are the type of a custom credential and the values of its fields that are
	// not secret, by field ID: a string, or true or false.
	CredentialTypeID string
	Inputs           map[string]any
}

// AnsibleCredentialCreateOptions are the fields accepted when creating a
// credential. Organization scopes the create endpoint; ProjectID, or null for
// OrganizationWide, is sent as a JSON:API relationship, and neither leaves the
// credential to the default project; the secrets are write-only attributes.
type AnsibleCredentialCreateOptions struct {
	Organization        string
	ProjectID           string
	OrganizationWide    bool
	Name                string
	Description         string
	Type                string
	Username            string
	AzureTenantID       string
	AzureClientID       string
	AzureSubscriptionID string
	SSHPort             int64
	SSHBecomeUser       string
	BecomeMethod        string
	VaultID             string
	// Write-only secrets (accepted on write, never returned on read).
	SSHPrivateKey      string
	SSHPassphrase      string
	Password           string
	VaultPassword      string
	BecomePassword     string
	AWSAccessKeyID     string
	AWSSecretAccessKey string
	AzureClientSecret  string
	GCPServiceAccount  string
	// CredentialTypeID and Inputs are for a credential of type custom. InputsVersion is that of the type the
	// values were checked with, and the API refuses them when the type has another.
	CredentialTypeID string
	Inputs           map[string]any
	InputsVersion    string
}

// AnsibleCredentialUpdateOptions are the fields accepted when updating a
// credential. ProjectID, or null for OrganizationWide, is sent as a relationship,
// and neither leaves the credential where it is; any other secret
// is sent only when non-empty (an empty value leaves the stored secret
// unchanged - the API cannot echo it, so it is config-driven). credential-type
// is not accepted by the update handler and is therefore ForceNew, and so is vault-id,
// which the API refuses to change.
type AnsibleCredentialUpdateOptions struct {
	Name                string
	Description         string
	Username            string
	AzureTenantID       string
	AzureClientID       string
	AzureSubscriptionID string
	// Nil leaves the setting or the secret as it is; 0 and "" clear it.
	SSHPort            *int64
	SSHBecomeUser      *string
	BecomeMethod       *string
	SSHPrivateKey      *string
	SSHPassphrase      *string
	BecomePassword     *string
	ProjectID          string
	OrganizationWide   bool
	Password           string
	VaultPassword      string
	AWSAccessKeyID     string
	AWSSecretAccessKey string
	AzureClientSecret  string
	GCPServiceAccount  string
	// Inputs are the fields of a custom credential to change, and nil clears one. InputsVersion is as in a create.
	Inputs        map[string]any
	InputsVersion string
}

// credentialResource mirrors the JSON:API resource object the backend returns.
type credentialResource struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Name                string         `json:"name"`
		Description         string         `json:"description"`
		CredentialType      string         `json:"credential-type"`
		Username            string         `json:"username"`
		AzureTenantID       string         `json:"azure-tenant-id"`
		AzureClientID       string         `json:"azure-client-id"`
		AzureSubscriptionID string         `json:"azure-subscription-id"`
		SSHPort             int64          `json:"ssh-port"` // null decodes to 0
		SSHBecomeUser       string         `json:"ssh-become-user"`
		BecomeMethod        string         `json:"become-method"`
		VaultID             string         `json:"vault-id"`
		HasSSHPrivateKey    bool           `json:"has-ssh-private-key"`
		HasSSHPassphrase    bool           `json:"has-ssh-passphrase"`
		HasPassword         bool           `json:"has-password"`
		HasVaultPassword    bool           `json:"has-vault-password"`
		HasBecomePassword   bool           `json:"has-become-password"`
		Inputs              map[string]any `json:"inputs"`
	} `json:"attributes"`
	Relationships struct {
		Organization   jsonAPIRelationship  `json:"organization"`
		Project        *jsonAPIRelationship `json:"project"`
		CredentialType jsonAPIRelationship  `json:"credential-type"`
	} `json:"relationships"`
}

// credentialProject is the project relationship of a write, or none.
func credentialProject(projectID string, organizationWide bool) map[string]jsonAPIRelationship {
	switch {
	case organizationWide:
		return map[string]jsonAPIRelationship{"project": {}}
	case projectID != "":
		return map[string]jsonAPIRelationship{"project": {Data: &jsonAPIResourceRef{Type: "projects", ID: projectID}}}
	}
	return nil
}

// toModel flattens the wire resource into the public AnsibleCredential.
func (r *credentialResource) toModel() *AnsibleCredential {
	cred := &AnsibleCredential{
		ID:                  r.ID,
		Name:                r.Attributes.Name,
		Description:         r.Attributes.Description,
		Type:                r.Attributes.CredentialType,
		Username:            r.Attributes.Username,
		AzureTenantID:       r.Attributes.AzureTenantID,
		AzureClientID:       r.Attributes.AzureClientID,
		AzureSubscriptionID: r.Attributes.AzureSubscriptionID,
		SSHPort:             r.Attributes.SSHPort,
		SSHBecomeUser:       r.Attributes.SSHBecomeUser,
		BecomeMethod:        r.Attributes.BecomeMethod,
		VaultID:             r.Attributes.VaultID,
		HasSSHPrivateKey:    r.Attributes.HasSSHPrivateKey,
		HasSSHPassphrase:    r.Attributes.HasSSHPassphrase,
		HasPassword:         r.Attributes.HasPassword,
		HasVaultPassword:    r.Attributes.HasVaultPassword,
		HasBecomePassword:   r.Attributes.HasBecomePassword,
		Inputs:              r.Attributes.Inputs,
	}
	if r.Relationships.CredentialType.Data != nil {
		cred.CredentialTypeID = r.Relationships.CredentialType.Data.ID
	}
	if r.Relationships.Organization.Data != nil {
		cred.OrganizationID = r.Relationships.Organization.Data.ID
	}
	if project := r.Relationships.Project; project != nil {
		cred.ProjectKnown = true
		if project.Data != nil {
			cred.ProjectID = project.Data.ID
		}
	}
	return cred
}

// setInputs adds the values of a custom credential to a write, when there are any.
func setInputs(attributes, inputs map[string]any, version string) {
	if len(inputs) == 0 {
		return
	}
	attributes["inputs"] = inputs
	setIfNotEmpty(attributes, "inputs-version", version)
}

// Create creates a new credential under options.Organization.
func (s *AnsibleCredentialsService) Create(ctx context.Context, options AnsibleCredentialCreateOptions) (*AnsibleCredential, error) {
	if options.Organization == "" {
		return nil, fmt.Errorf("stackweaver: Create requires an Organization")
	}

	attributes := map[string]any{
		"name":            options.Name,
		"credential-type": options.Type,
	}
	setIfNotEmpty(attributes, "description", options.Description)
	setIfNotEmpty(attributes, "username", options.Username)
	setIfNotEmpty(attributes, "azure-tenant-id", options.AzureTenantID)
	setIfNotEmpty(attributes, "azure-client-id", options.AzureClientID)
	setIfNotEmpty(attributes, "azure-subscription-id", options.AzureSubscriptionID)
	setIfNotEmpty(attributes, "ssh-private-key", options.SSHPrivateKey)
	setIfNotEmpty(attributes, "ssh-passphrase", options.SSHPassphrase)
	setIfNotEmpty(attributes, "password", options.Password)
	setIfNotEmpty(attributes, "vault-password", options.VaultPassword)
	setIfNotEmpty(attributes, "become-password", options.BecomePassword)
	setIfNotEmpty(attributes, "aws-access-key-id", options.AWSAccessKeyID)
	setIfNotEmpty(attributes, "aws-secret-access-key", options.AWSSecretAccessKey)
	setIfNotEmpty(attributes, "azure-client-secret", options.AzureClientSecret)
	setIfNotEmpty(attributes, "gcp-service-account", options.GCPServiceAccount)
	if options.SSHPort > 0 {
		attributes["ssh-port"] = options.SSHPort
	}
	setIfNotEmpty(attributes, "ssh-become-user", options.SSHBecomeUser)
	setIfNotEmpty(attributes, "become-method", options.BecomeMethod)
	setIfNotEmpty(attributes, "vault-id", options.VaultID)

	setInputs(attributes, options.Inputs, options.InputsVersion)
	relationships := credentialProject(options.ProjectID, options.OrganizationWide)
	if options.CredentialTypeID != "" {
		if relationships == nil {
			relationships = map[string]jsonAPIRelationship{}
		}
		relationships["credential-type"] = jsonAPIRelationship{Data: &jsonAPIResourceRef{Type: credentialTypeResourceType, ID: options.CredentialTypeID}}
	}

	data := jsonAPIRequestData{
		Type:          credentialResourceType,
		Attributes:    attributes,
		Relationships: relationships,
	}

	reqBody, err := s.client.plain.Marshal(jsonAPIRequest{Data: data})
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/organizations/%s/ansible/credentials", url.PathEscape(options.Organization))
	respBody, err := s.client.do(ctx, http.MethodPost, path, reqBody)
	if err != nil {
		return nil, err
	}

	return s.decode(respBody)
}

// Read returns the credential identified by id. A missing credential surfaces as
// ErrNotFound.
func (s *AnsibleCredentialsService) Read(ctx context.Context, id string) (*AnsibleCredential, error) {
	if id == "" {
		return nil, fmt.Errorf("stackweaver: Read requires an id")
	}

	path := fmt.Sprintf("/ansible/credentials/%s", url.PathEscape(id))
	body, err := s.client.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	return s.decode(body)
}

// IsDefaultProject reports whether the project id is the one a credential created without a project goes to.
// A project that no longer exists is not.
func (s *AnsibleCredentialsService) IsDefaultProject(ctx context.Context, id string) (bool, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/projects/"+url.PathEscape(id), nil)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var project struct {
		Attributes struct {
			Name string `json:"name"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &project); err != nil {
		return false, err
	}
	return project.Attributes.Name == "default", nil
}

// Update updates the credential identified by id.
func (s *AnsibleCredentialsService) Update(ctx context.Context, id string, options AnsibleCredentialUpdateOptions) (*AnsibleCredential, error) {
	if id == "" {
		return nil, fmt.Errorf("stackweaver: Update requires an id")
	}

	attributes := map[string]any{
		"name":                  options.Name,
		"description":           options.Description,
		"username":              options.Username,
		"azure-tenant-id":       options.AzureTenantID,
		"azure-client-id":       options.AzureClientID,
		"azure-subscription-id": options.AzureSubscriptionID,
	}
	for attribute, value := range map[string]*string{
		"ssh-become-user": options.SSHBecomeUser,
		"become-method":   options.BecomeMethod,
		"ssh-private-key": options.SSHPrivateKey,
		"ssh-passphrase":  options.SSHPassphrase,
		"become-password": options.BecomePassword,
	} {
		if value != nil {
			attributes[attribute] = *value
		}
	}
	if options.SSHPort != nil {
		attributes["ssh-port"] = *options.SSHPort
	}
	setIfNotEmpty(attributes, "password", options.Password)
	setIfNotEmpty(attributes, "vault-password", options.VaultPassword)
	setIfNotEmpty(attributes, "aws-access-key-id", options.AWSAccessKeyID)
	setIfNotEmpty(attributes, "aws-secret-access-key", options.AWSSecretAccessKey)
	setIfNotEmpty(attributes, "azure-client-secret", options.AzureClientSecret)
	setIfNotEmpty(attributes, "gcp-service-account", options.GCPServiceAccount)

	setInputs(attributes, options.Inputs, options.InputsVersion)

	data := jsonAPIRequestData{
		Type:          credentialResourceType,
		Attributes:    attributes,
		Relationships: credentialProject(options.ProjectID, options.OrganizationWide),
	}

	reqBody, err := s.client.plain.Marshal(jsonAPIRequest{Data: data})
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/ansible/credentials/%s", url.PathEscape(id))
	respBody, err := s.client.do(ctx, http.MethodPatch, path, reqBody)
	if err != nil {
		return nil, err
	}

	return s.decode(respBody)
}

// Delete removes the credential identified by id. A 409 (still referenced by a
// job template, job, or inventory source) surfaces as an *APIError.
func (s *AnsibleCredentialsService) Delete(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("stackweaver: Delete requires an id")
	}

	path := fmt.Sprintf("/ansible/credentials/%s", url.PathEscape(id))
	_, err := s.client.do(ctx, http.MethodDelete, path, nil)
	return err
}

// decode unmarshals a single-credential JSON:API response into the public model.
func (s *AnsibleCredentialsService) decode(body []byte) (*AnsibleCredential, error) {
	var resource credentialResource
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return resource.toModel(), nil
}
