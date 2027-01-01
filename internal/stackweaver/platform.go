// Copyright (c) VH & Co BV.
// SPDX-License-Identifier: MPL-2.0

package stackweaver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// PlatformService reads and changes what sits above the organization: the platform
// administrators, the platform settings and the caller's declared status, and reads an
// organization's VCS connections, its work items and a run's placement record.
//
// Wire contract (all paths relative to /api/v2):
//
//	Admin lookup:  GET  /admin/users?q=<email> | ?filter[admin]=true (paged, at most 100)
//	Grant, revoke: POST /admin/users/:id/actions/grant_admin | revoke_admin
//	Account:       GET  /account/details (platform-admin-declared)
//	Settings:      GET  /platform/settings (type platform-settings)
//	VCS:           GET  /organizations/:name/vcs-connections (one page, snake_case attributes)
//	Work items:    GET  /organizations/:name/work-items (paged, newest first), GET /work-items/:id
//	Placement:     GET  /runs/:id/placement (type placements)
//
// Every admin route answers a caller without the platform administrator role with a 404 that
// carries no detail (platformadmin.Service.Require); the service maps that answer to
// ErrPlatformAdminTokenRequired. An administrator asking for an unknown user id gets a 404 with
// the detail "User not found, or client is not an administrator.", which is reported as the
// API's answer.
type PlatformService struct {
	client *Client
}

// NewPlatformService constructs the service over c.
func NewPlatformService(c *Client) *PlatformService {
	return &PlatformService{client: c}
}

// ErrPlatformAdminTokenRequired is returned when an admin route answers 404 with no detail, which
// is how the API refuses every caller that is not acting as a platform administrator.
var ErrPlatformAdminTokenRequired = errors.New("stackweaver: managing platform administrators needs a user token minted with the platform administrator checkbox; " +
	"the API refused the configured token as it refuses an organization token, a user token without the platform:admin scope " +
	"and a user who is not a platform administrator")

// ErrPlatformAdminDeclared is returned when a revoke is refused because the deployment declares
// the administrator.
var ErrPlatformAdminDeclared = errors.New("stackweaver: the platform administrator is declared by the deployment and cannot be revoked through the API")

// ErrPlatformAdminGranted is returned when a revoke is refused because the same client granted the role.
var ErrPlatformAdminGranted = errors.New("stackweaver: the platform administrator role was granted by the same provider run and is not revoked")

// platformPageSize is the page size of every paged platform listing, the largest the API allows.
const platformPageSize = 100

// PlatformAdminUser is a user as the admin users API returns it.
type PlatformAdminUser struct {
	ID       string
	Email    string
	Username string
	IsAdmin  bool
	Declared bool
}

type platformAdminUserResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		IsAdmin  bool   `json:"is-admin"`
		Declared bool   `json:"platform-admin-declared"`
	} `json:"attributes"`
}

func (r *platformAdminUserResource) toModel() *PlatformAdminUser {
	return &PlatformAdminUser{
		ID:       r.ID,
		Email:    r.Attributes.Email,
		Username: r.Attributes.Username,
		IsAdmin:  r.Attributes.IsAdmin,
		Declared: r.Attributes.Declared,
	}
}

// platformListDocument is one page of a paged listing, decoded whole for its meta.
type platformListDocument[R any] struct {
	Data []R `json:"data"`
	Meta struct {
		Pagination struct {
			NextPage *int `json:"next-page"`
		} `json:"pagination"`
	} `json:"meta"`
}

// platformCollectPages reads a paged listing from page 1 through get, following
// meta.pagination.next-page until it is null. maxPages bounds the pages read; zero reads every
// page.
func platformCollectPages[R any](c *Client, path string, query url.Values, maxPages int, get func(path string) ([]byte, error)) ([]R, error) {
	var all []R
	for page := 1; ; {
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("page[number]", strconv.Itoa(page))
		q.Set("page[size]", strconv.Itoa(platformPageSize))
		body, err := get(path + "?" + q.Encode())
		if err != nil {
			return nil, err
		}
		var doc platformListDocument[R]
		if err := c.plain.Unmarshal(body, &doc); err != nil {
			return nil, err
		}
		all = append(all, doc.Data...)

		next := doc.Meta.Pagination.NextPage
		if next == nil || (maxPages > 0 && page >= maxPages) {
			return all, nil
		}
		if *next <= page {
			return nil, fmt.Errorf("stackweaver: listing on page %d names next-page %d, which does not advance", page, *next)
		}
		page = *next
	}
}

// platformAdminDo sends a request to an admin route without a body.
func (c *Client) platformAdminDo(ctx context.Context, method, path string) ([]byte, error) {
	return c.platformAdminDoBody(ctx, method, path, nil)
}

// platformAdminDoBody sends a request to an admin route. Unlike Client.do it keeps the detail of a
// 404: an error document without detail is the refusal of a caller without the role and becomes
// ErrPlatformAdminTokenRequired, one with detail is an administrator's answer and becomes an
// *APIError carrying it.
func (c *Client) platformAdminDoBody(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	status, respBody, err := c.send(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if status >= 200 && status < 300 {
		return respBody, nil
	}
	apiErr := c.apiError(status, respBody, method, path)
	if status == http.StatusNotFound && apiErr.Detail == "" && apiErr.Title != "" {
		return nil, ErrPlatformAdminTokenRequired
	}
	return nil, apiErr
}

// AdminOrganization is an organization as the administrator routes return it. RegistryStorageLimit
// is nil when an older API omits the attribute. StorageQuota is the quota set on the organization
// itself: 0 for none, and nil when the organization follows the deployment or the API omits it.
type AdminOrganization struct {
	ID                   string
	Name                 string
	RegistryStorageLimit *int64
	StorageQuota         *int64
}

// AdminOrganizationUpdateOptions carries the attributes PATCH /admin/organizations/:name writes.
type AdminOrganizationUpdateOptions struct {
	RegistryStorageLimit *int64
	// StorageQuota sets the organization's quota; ResetStorageQuota sends null instead, which returns
	// the organization to the deployment's default.
	StorageQuota      *int64
	ResetStorageQuota bool
}

func (s *PlatformService) decodeAdminOrganization(body []byte) (*AdminOrganization, error) {
	var resource struct {
		ID         string `json:"id"`
		Attributes struct {
			Name                 string `json:"name"`
			RegistryStorageLimit *int64 `json:"registry-storage-limit"`
			StorageQuota         *int64 `json:"storage-quota"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return &AdminOrganization{
		ID:                   resource.ID,
		Name:                 resource.Attributes.Name,
		RegistryStorageLimit: resource.Attributes.RegistryStorageLimit,
		StorageQuota:         resource.Attributes.StorageQuota,
	}, nil
}

// ReadAdminOrganization reads an organization through the platform administrator route.
func (s *PlatformService) ReadAdminOrganization(ctx context.Context, name string) (*AdminOrganization, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("stackweaver: ReadAdminOrganization requires an organization name")
	}
	body, err := s.client.platformAdminDo(ctx, http.MethodGet, "/admin/organizations/"+url.PathEscape(name))
	if err != nil {
		return nil, err
	}
	return s.decodeAdminOrganization(body)
}

// UpdateAdminOrganization updates administrator-managed settings of an organization.
func (s *PlatformService) UpdateAdminOrganization(ctx context.Context, name string, opts AdminOrganizationUpdateOptions) (*AdminOrganization, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("stackweaver: UpdateAdminOrganization requires an organization name")
	}
	attrs := map[string]any{}
	if opts.RegistryStorageLimit != nil {
		attrs["registry-storage-limit"] = *opts.RegistryStorageLimit
	}
	switch {
	case opts.ResetStorageQuota:
		attrs["storage-quota"] = nil
	case opts.StorageQuota != nil:
		attrs["storage-quota"] = *opts.StorageQuota
	}
	payload, err := s.client.jsonapi.Marshal("organizations", attrs)
	if err != nil {
		return nil, err
	}
	body, err := s.client.platformAdminDoBody(ctx, http.MethodPatch, "/admin/organizations/"+url.PathEscape(name), payload)
	if err != nil {
		return nil, err
	}
	return s.decodeAdminOrganization(body)
}

// LookupAdminUser finds the user with email, which must be one full address; the API matches it
// case-insensitively. It returns nil and no error when no user has that email.
func (s *PlatformService) LookupAdminUser(ctx context.Context, email string) (*PlatformAdminUser, error) {
	if strings.TrimSpace(email) == "" {
		return nil, errors.New("stackweaver: LookupAdminUser requires an email")
	}
	query := url.Values{}
	query.Set("q", email)
	body, err := s.client.platformAdminDo(ctx, http.MethodGet, "/admin/users?"+query.Encode())
	if err != nil {
		return nil, err
	}
	var users []platformAdminUserResource
	if err := s.client.jsonapi.Unmarshal(body, &users); err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, nil
	}
	return users[0].toModel(), nil
}

// ListAdmins returns every platform administrator, reading every page.
func (s *PlatformService) ListAdmins(ctx context.Context) ([]*PlatformAdminUser, error) {
	query := url.Values{}
	query.Set("filter[admin]", "true")
	resources, err := platformCollectPages[platformAdminUserResource](s.client, "/admin/users", query, 0, func(path string) ([]byte, error) {
		return s.client.platformAdminDo(ctx, http.MethodGet, path)
	})
	if err != nil {
		return nil, err
	}
	out := make([]*PlatformAdminUser, 0, len(resources))
	for i := range resources {
		out = append(out, resources[i].toModel())
	}
	return out, nil
}

// ReadAdmin returns the platform administrator with the user id, or nil when that user is not an
// administrator. The API has no read by id, so it searches the administrators. They are paged by offset,
// and a grant, a revoke or a changed address meanwhile can hide one, so a listing that fills a page
// proves nothing about a user it lacks. Then only a lookup of email, the last known address, that answers
// the same user without the role does; otherwise ReadAdmin returns an error.
func (s *PlatformService) ReadAdmin(ctx context.Context, userID, email string) (*PlatformAdminUser, error) {
	if userID == "" {
		return nil, errors.New("stackweaver: ReadAdmin requires a user id")
	}
	admins, err := s.ListAdmins(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range admins {
		if u.ID == userID {
			return u, nil
		}
	}
	if len(admins) < platformPageSize {
		return nil, nil
	}
	u, err := s.LookupAdminUser(ctx, email)
	switch {
	case err != nil:
		return nil, err
	case u == nil || u.ID != userID:
		return nil, fmt.Errorf("stackweaver: the listing of the platform administrators lacks user %s, but it is paged and may have changed while it was read, "+
			"and no lookup shows that the user lost the role; try again, or remove the resource from state if the user is no longer an administrator", userID)
	case u.IsAdmin:
		return u, nil
	}
	return nil, nil
}

// GrantAdmin makes the user a platform administrator. A user who already is one counts as
// success.
func (s *PlatformService) GrantAdmin(ctx context.Context, userID string) error {
	s.client.grantedMu.Lock()
	defer s.client.grantedMu.Unlock()
	err := s.adminAction(ctx, userID, "grant_admin")
	if platformAPIDetail(err, http.StatusBadRequest) == "User is already an administrator." {
		err = nil
	}
	if err == nil {
		if s.client.granted == nil {
			s.client.granted = map[string]bool{}
		}
		s.client.granted[userID] = true
	}
	return err
}

// RevokeAdmin removes the user's platform administrator role. A user who is not an administrator
// counts as success; an administrator the deployment declares is ErrPlatformAdminDeclared.
//
// A user this client granted the role is ErrPlatformAdminGranted, without a request. Terraform
// configures one client per provider configuration and apply, so the revoke then belongs to an older
// object for the same user: the old half of a replacement with create_before_destroy, or a resource
// that another one took over. The user is meant to keep the role.
func (s *PlatformService) RevokeAdmin(ctx context.Context, userID string) error {
	s.client.grantedMu.Lock()
	defer s.client.grantedMu.Unlock()
	if s.client.granted[userID] {
		return ErrPlatformAdminGranted
	}
	err := s.adminAction(ctx, userID, "revoke_admin")
	if platformAPIDetail(err, http.StatusBadRequest) == "User is not an administrator." {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnprocessableEntity {
		return fmt.Errorf("%w: %s", ErrPlatformAdminDeclared, apiErr.Detail)
	}
	return err
}

func (s *PlatformService) adminAction(ctx context.Context, userID, action string) error {
	if userID == "" {
		return fmt.Errorf("stackweaver: %s requires a user id", action)
	}
	path := fmt.Sprintf("/admin/users/%s/actions/%s", url.PathEscape(userID), action)
	_, err := s.client.platformAdminDo(ctx, http.MethodPost, path)
	return err
}

// platformAPIDetail returns the detail of err when it is an *APIError with status, else "".
func platformAPIDetail(err error, status int) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == status {
		return apiErr.Detail
	}
	return ""
}

// ReadAccountPlatformAdminDeclared reports whether the deployment declares the caller a platform
// administrator (account details platform-admin-declared).
func (s *PlatformService) ReadAccountPlatformAdminDeclared(ctx context.Context) (bool, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/account/details", nil)
	if err != nil {
		return false, err
	}
	var account struct {
		Attributes struct {
			Declared bool `json:"platform-admin-declared"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &account); err != nil {
		return false, err
	}
	return account.Attributes.Declared, nil
}

// PlatformSettings is the platform-settings resource.
type PlatformSettings struct {
	OrganizationCreation string
	Deployment           PlatformDeployment
}

// PlatformDeployment is the read-only deployment block of the platform settings.
type PlatformDeployment struct {
	ImagesAllowedRegistries        []string `json:"images-allowed-registries"`
	HostedDefaultMaxConcurrentJobs int64    `json:"hosted-default-max-concurrent-jobs"`
	// ProviderLockModeDefault is nil when the API does not report it.
	ProviderLockModeDefault *string `json:"provider-lock-mode-default"`
	RunTimeoutDefault       int64   `json:"run-timeout-default"`
	SyncTimeout             int64   `json:"sync-timeout"`
	JobLogMaxBytes          int64   `json:"job-log-max-bytes"`
	CacheSizeLimit          int64   `json:"cache-size-limit"`
	// RegistryStorageLimit, RegistryMaxConcurrentPublishes and
	// RegistryMaxConcurrentPublishesPerOrganization are nil when the API does not report them.
	RegistryStorageLimit                          *int64             `json:"registry-storage-limit"`
	RegistryMaxConcurrentPublishes                *int64             `json:"registry-max-concurrent-publishes"`
	RegistryMaxConcurrentPublishesPerOrganization *int64             `json:"registry-max-concurrent-publishes-per-organization"`
	RunnerRateLimit                               PlatformRateBudget `json:"runner-rate-limit"`
	JobRateLimit                                  PlatformRateBudget `json:"job-rate-limit"`
	// StorageQuota is the default quota of an organization, 0 for none, and nil when the API does not
	// report it.
	StorageQuota *int64 `json:"storage-quota"`
	// Mirror is nil when the deployment configures no mirror.
	Mirror *PlatformMirror `json:"mirror"`
}

// PlatformRateBudget is a request budget of the runner control plane.
type PlatformRateBudget struct {
	RPS   int64 `json:"rps"`
	Burst int64 `json:"burst"`
}

// PlatformMirror is the deployment's mirror block as the API returns it: URLs without user
// information, and secrets only as whether they are set.
type PlatformMirror struct {
	TofuReleasesURL       string                 `json:"tofu-releases-url"`
	TofuVersionIndexURL   string                 `json:"tofu-version-index-url"`
	ProviderNetworkMirror string                 `json:"provider-network-mirror"`
	GalaxyServers         []PlatformGalaxyServer `json:"galaxy-servers"`
	PipIndexURL           string                 `json:"pip-index-url"`
	PipTrustedHost        string                 `json:"pip-trusted-host"`
	HTTPProxy             string                 `json:"http-proxy"`
	HTTPSProxy            string                 `json:"https-proxy"`
	NoProxy               string                 `json:"no-proxy"`
	HasCACertificates     bool                   `json:"has-ca-certificates"`
}

// PlatformGalaxyServer is one Galaxy server of the mirror block, without its token.
type PlatformGalaxyServer struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	HasToken bool   `json:"has-token"`
}

// ReadSettings returns the platform settings.
func (s *PlatformService) ReadSettings(ctx context.Context) (*PlatformSettings, error) {
	body, err := s.client.do(ctx, http.MethodGet, "/platform/settings", nil)
	if err != nil {
		return nil, err
	}
	var resource struct {
		Attributes struct {
			OrganizationCreation string             `json:"organization-creation"`
			Deployment           PlatformDeployment `json:"deployment"`
		} `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return &PlatformSettings{
		OrganizationCreation: resource.Attributes.OrganizationCreation,
		Deployment:           resource.Attributes.Deployment,
	}, nil
}

// PlatformVCSConnection is one VCS connection of an organization.
type PlatformVCSConnection struct {
	ID             string
	Provider       string
	AccountName    string
	AccountType    string
	InstallationID string
	// HealthStatus is nil when the API does not report it.
	HealthStatus *string
	// Capabilities is nil when the API does not report them.
	Capabilities []string
	// URL, PublicKey and VerifiedAt are set for a Generic Git connection only.
	URL        string
	PublicKey  string
	VerifiedAt *string
	// OrganizationScoped is nil when the API does not report it.
	OrganizationScoped *bool
	// ProjectIDs is nil when the API does not report allowed-projects. Callers without VCS
	// management permission receive only the allowed projects they can read, which may be fewer
	// than the relationship's meta.total.
	ProjectIDs []string
}

// ListVCSConnections returns every VCS connection of organization; the API sends them on one page.
func (s *PlatformService) ListVCSConnections(ctx context.Context, organization string) ([]*PlatformVCSConnection, error) {
	if organization == "" {
		return nil, errors.New("stackweaver: ListVCSConnections requires an organization")
	}
	body, err := s.client.do(ctx, http.MethodGet, fmt.Sprintf("/organizations/%s/vcs-connections", url.PathEscape(organization)), nil)
	if err != nil {
		return nil, err
	}
	var resources []struct {
		ID         string `json:"id"`
		Attributes struct {
			Provider           string   `json:"provider"`
			AccountName        string   `json:"account_name"`
			AccountType        string   `json:"account_type"`
			InstallationID     string   `json:"installation_id"`
			HealthStatus       *string  `json:"health-status"`
			Capabilities       []string `json:"capabilities"`
			URL                string   `json:"url"`
			PublicKey          string   `json:"public-key"`
			VerifiedAt         *string  `json:"verified-at"`
			OrganizationScoped *bool    `json:"organization-scoped"`
		} `json:"attributes"`
		Relationships struct {
			AllowedProjects *jsonAPIToMany `json:"allowed-projects"`
		} `json:"relationships"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &resources); err != nil {
		return nil, err
	}
	out := make([]*PlatformVCSConnection, 0, len(resources))
	for i := range resources {
		r := &resources[i]
		out = append(out, &PlatformVCSConnection{
			ID:                 r.ID,
			Provider:           r.Attributes.Provider,
			AccountName:        r.Attributes.AccountName,
			AccountType:        r.Attributes.AccountType,
			InstallationID:     r.Attributes.InstallationID,
			HealthStatus:       r.Attributes.HealthStatus,
			Capabilities:       r.Attributes.Capabilities,
			URL:                r.Attributes.URL,
			PublicKey:          r.Attributes.PublicKey,
			VerifiedAt:         r.Attributes.VerifiedAt,
			OrganizationScoped: r.Attributes.OrganizationScoped,
			ProjectIDs:         allowedProjectIDs(r.Relationships.AllowedProjects),
		})
	}
	return out, nil
}

// VCSConnectionHealth is how calls to the VCS provider go for one connection. The pointer members
// are null on the wire until they are known.
type VCSConnectionHealth struct {
	Status          string  `json:"status"`
	RateLimit       *int64  `json:"rate-limit"`
	RateRemaining   *int64  `json:"rate-remaining"`
	RateResetAt     *string `json:"rate-reset-at"`
	RateObservedAt  *string `json:"rate-observed-at"`
	LastSuccessAt   *string `json:"last-success-at"`
	LastErrorClass  *string `json:"last-error-class"`
	LastErrorStatus *int64  `json:"last-error-status"`
	LastErrorAt     *string `json:"last-error-at"`
	LastWebhookAt   *string `json:"last-webhook-at"`
	LastPollAt      *string `json:"last-poll-at"`
	PollingEnabled  bool    `json:"polling-enabled"`
	PollTargetCount int64   `json:"poll-target-count"`
}

// ReadVCSConnectionHealth returns the health of the VCS connection.
func (s *PlatformService) ReadVCSConnectionHealth(ctx context.Context, connectionID string) (*VCSConnectionHealth, error) {
	if connectionID == "" {
		return nil, errors.New("stackweaver: ReadVCSConnectionHealth requires a connection id")
	}
	body, err := s.client.do(ctx, http.MethodGet, fmt.Sprintf("/vcs-connections/%s/health", url.PathEscape(connectionID)), nil)
	if err != nil {
		return nil, err
	}
	var resource struct {
		Attributes VCSConnectionHealth `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return &resource.Attributes, nil
}

// PlacementRecord is where a run, an Ansible job or a work item ran. The pointer members are null
// on the wire when unset: QueueCap, QueueInFlight and QueuePosition off a hosted pool or when the
// work is not queued, where a present QueueCap of 0 means unlimited.
type PlacementRecord struct {
	Attempt           int64   `json:"attempt"`
	Driver            string  `json:"driver"`
	PlacementID       string  `json:"placement-id"`
	Image             string  `json:"image"`
	ImageDigest       string  `json:"image-digest"`
	ImageLevel        string  `json:"image-level"`
	IdentityBindingID *string `json:"identity-binding-id"`
	Node              string  `json:"node"`
	QueueReason       string  `json:"queue-reason"`
	QueueCap          *int64  `json:"queue-cap"`
	QueueInFlight     *int64  `json:"queue-in-flight"`
	QueuePosition     *int64  `json:"queue-position"`
}

// WorkItem is a sync of the platform's control plane. Output is set only by the single read; the
// timestamps are nil until set; a relationship id is empty when the relationship is absent.
type WorkItem struct {
	ID                string
	Kind              string
	Status            string
	TriggeredBy       string
	Image             string
	ImageLevel        string
	TimeoutSeconds    int64
	Commit            string
	ErrorMessage      string
	Output            *string
	QueuedAt          *string
	StartedAt         *string
	FinishedAt        *string
	CreatedAt         string
	Placement         PlacementRecord
	OrganizationID    string
	AgentPoolID       string
	PlaybookID        string
	InventoryID       string
	InventorySourceID string
	RunID             string
}

type workItemResource struct {
	ID         string `json:"id"`
	Attributes struct {
		Kind           string          `json:"kind"`
		Status         string          `json:"status"`
		TriggeredBy    string          `json:"triggered-by"`
		Image          string          `json:"image"`
		ImageLevel     string          `json:"image-level"`
		TimeoutSeconds int64           `json:"timeout-seconds"`
		Commit         string          `json:"commit"`
		ErrorMessage   string          `json:"error-message"`
		Output         *string         `json:"output"`
		QueuedAt       *string         `json:"queued-at"`
		StartedAt      *string         `json:"started-at"`
		FinishedAt     *string         `json:"finished-at"`
		CreatedAt      string          `json:"created-at"`
		Placement      PlacementRecord `json:"placement"`
	} `json:"attributes"`
	Relationships struct {
		Organization    jsonAPIRelationship `json:"organization"`
		AgentPool       jsonAPIRelationship `json:"agent-pool"`
		Playbook        jsonAPIRelationship `json:"playbook"`
		Inventory       jsonAPIRelationship `json:"inventory"`
		InventorySource jsonAPIRelationship `json:"inventory-source"`
		Run             jsonAPIRelationship `json:"run"`
	} `json:"relationships"`
}

func workItemRelationshipID(rel jsonAPIRelationship) string {
	if rel.Data == nil {
		return ""
	}
	return rel.Data.ID
}

func (r *workItemResource) toModel() *WorkItem {
	a := &r.Attributes
	rel := &r.Relationships
	return &WorkItem{
		ID:                r.ID,
		Kind:              a.Kind,
		Status:            a.Status,
		TriggeredBy:       a.TriggeredBy,
		Image:             a.Image,
		ImageLevel:        a.ImageLevel,
		TimeoutSeconds:    a.TimeoutSeconds,
		Commit:            a.Commit,
		ErrorMessage:      a.ErrorMessage,
		Output:            a.Output,
		QueuedAt:          a.QueuedAt,
		StartedAt:         a.StartedAt,
		FinishedAt:        a.FinishedAt,
		CreatedAt:         a.CreatedAt,
		Placement:         a.Placement,
		OrganizationID:    workItemRelationshipID(rel.Organization),
		AgentPoolID:       workItemRelationshipID(rel.AgentPool),
		PlaybookID:        workItemRelationshipID(rel.Playbook),
		InventoryID:       workItemRelationshipID(rel.Inventory),
		InventorySourceID: workItemRelationshipID(rel.InventorySource),
		RunID:             workItemRelationshipID(rel.Run),
	}
}

// WorkItemListOptions are the options of ListWorkItems. Limit is the window of newest items read,
// from 1 to 1000; Kind filters within that window.
type WorkItemListOptions struct {
	Organization string
	Kind         string
	Limit        int
}

// WorkItemListMaxLimit is the largest window ListWorkItems reads.
const WorkItemListMaxLimit = 1000

// ListWorkItems reads the newest Limit work items of the organization, never more than
// ceil(Limit/100) pages, drops an item a later page repeats (an item created between two page
// reads shifts the offsets), and returns those of Kind within that window. The page bound wins:
// the window holds at most Limit items and fewer when an item arrived during the read.
func (s *PlatformService) ListWorkItems(ctx context.Context, options WorkItemListOptions) ([]*WorkItem, error) {
	if options.Organization == "" {
		return nil, errors.New("stackweaver: ListWorkItems requires an organization")
	}
	if options.Limit < 1 || options.Limit > WorkItemListMaxLimit {
		return nil, fmt.Errorf("stackweaver: ListWorkItems limit %d is outside 1 to %d", options.Limit, WorkItemListMaxLimit)
	}
	maxPages := (options.Limit + platformPageSize - 1) / platformPageSize
	path := fmt.Sprintf("/organizations/%s/work-items", url.PathEscape(options.Organization))
	resources, err := platformCollectPages[workItemResource](s.client, path, nil, maxPages, func(p string) ([]byte, error) {
		return s.client.do(ctx, http.MethodGet, p, nil)
	})
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool, len(resources))
	window := 0
	var out []*WorkItem
	for i := range resources {
		if window == options.Limit {
			break
		}
		r := &resources[i]
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		window++
		if options.Kind != "" && r.Attributes.Kind != options.Kind {
			continue
		}
		out = append(out, r.toModel())
	}
	return out, nil
}

// ReadWorkItem returns the work item with id, with its output.
func (s *PlatformService) ReadWorkItem(ctx context.Context, id string) (*WorkItem, error) {
	if id == "" {
		return nil, errors.New("stackweaver: ReadWorkItem requires an id")
	}
	body, err := s.client.do(ctx, http.MethodGet, "/work-items/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	var resource workItemResource
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return resource.toModel(), nil
}

// ReadRunPlacement returns where the run's latest attempt ran.
func (s *PlatformService) ReadRunPlacement(ctx context.Context, runID string) (*PlacementRecord, error) {
	if runID == "" {
		return nil, errors.New("stackweaver: ReadRunPlacement requires a run id")
	}
	body, err := s.client.do(ctx, http.MethodGet, fmt.Sprintf("/runs/%s/placement", url.PathEscape(runID)), nil)
	if err != nil {
		return nil, err
	}
	var resource struct {
		Attributes PlacementRecord `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return &resource.Attributes, nil
}

// RunProviderLock is the provider lock record of a run. LockFilePresent is nil when Stackweaver could
// not tell, and a phase is nil until it reported.
type RunProviderLock struct {
	Mode            string                `json:"mode"`
	Level           string                `json:"level"`
	LockFileSHA256  string                `json:"lock-file-sha256"`
	LockFilePresent *bool                 `json:"lock-file-present"`
	Plan            *RunProviderLockPhase `json:"plan"`
	Apply           *RunProviderLockPhase `json:"apply"`
}

// RunProviderLockPhase is what a plan or an apply reported. Covered is nil when it is not known
// whether the committed lock file covered every provider.
type RunProviderLockPhase struct {
	Covered   *bool                     `json:"covered"`
	Providers []RunProviderLockProvider `json:"providers"`
}

// RunProviderLockProvider is one provider of a phase.
type RunProviderLockProvider struct {
	SourceAddress    string   `json:"source-address"`
	Version          string   `json:"version"`
	Hashes           []string `json:"hashes"`
	Installed        bool     `json:"installed"`
	ConfiguredSource string   `json:"configured-source"`
	InCommittedLock  bool     `json:"in-committed-lock"`
}

// ReadRunProviderLock returns the provider lock record of the run, or nil when it has none: before
// its plan started, on a run older than the feature, and against a server without it.
func (s *PlatformService) ReadRunProviderLock(ctx context.Context, runID string) (*RunProviderLock, error) {
	if runID == "" {
		return nil, errors.New("stackweaver: ReadRunProviderLock requires a run id")
	}
	body, err := s.client.do(ctx, http.MethodGet, fmt.Sprintf("/runs/%s/provider-lock", url.PathEscape(runID)), nil)
	if errors.Is(err, ErrNotFound) {
		return nil, nil //nolint:nilnil // a run without a record is no error
	}
	if err != nil {
		return nil, err
	}
	var resource struct {
		Attributes RunProviderLock `json:"attributes"`
	}
	if err := s.client.jsonapi.Unmarshal(body, &resource); err != nil {
		return nil, err
	}
	return &resource.Attributes, nil
}
