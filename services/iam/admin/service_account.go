package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// defaultServiceAccountPageSize/maxServiceAccountPageSize follow the same
// AIP-158 fallback/clamp policy as UserService's page size constants.
const (
	defaultServiceAccountPageSize = 50
	maxServiceAccountPageSize     = 200
)

// serviceAccountStore is the subset of *repo.ServiceAccountRepository
// ServiceAccountService needs.
type serviceAccountStore interface {
	Create(ctx context.Context, projectID, name string) (string, error)
	// CreateWithLabels is Create for an account that carries labels.
	CreateWithLabels(ctx context.Context, projectID, name string, labels map[string]string) (string, error)
	GetByID(ctx context.Context, id string) (repo.ServiceAccount, error)
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ServiceAccount, string, error)
	Delete(ctx context.Context, id string) error
	SetHydraClientID(ctx context.Context, id, hydraClientID string) error
	// CreateProvisioning is Create for an account whose Hydra client is about to
	// be provisioned; the row stays flagged until SetHydraClientID.
	CreateProvisioning(ctx context.Context, projectID, name string) (string, error)
	ListStaleProvisioning(ctx context.Context, before time.Time, limit int) ([]repo.ServiceAccount, error)
}

// hydraClients is IAM Admin's abstraction over the Hydra Admin API calls
// ServiceAccount CRUD needs (design doc 7, "ServiceAccount(Client
// Credentials)とHydraの対応"). The real Hydra Admin API integration lands in
// Phase 6; ServiceAccountService depends only on this interface so the CRUD
// surface can be built and tested ahead of that.
type hydraClients interface {
	// CreateClient provisions a grant_types=[client_credentials] OAuth2
	// client named name, with client_id clientID, and returns its
	// client_id/client_secret.
	CreateClient(ctx context.Context, clientID, name string) (string, string, error)
	// RotateSecret regenerates clientID's secret without recreating the
	// client itself.
	RotateSecret(ctx context.Context, clientID string) (newSecret string, err error)
	DeleteClient(ctx context.Context, clientID string) error
}

// ErrNoClientCredentials means the ServiceAccount has no static Hydra
// client_credentials binding (it was created with credentials skipped and
// authenticates only through WorkloadIdentityBindings, ADR-0063 Decision 4),
// so there is no secret to rotate.
var ErrNoClientCredentials = errors.New("admin: service account has no client credentials")

// bindingRevoker revokes the WorkloadIdentityBindings of a ServiceAccount that
// is going away (*workloadidentity.BindingService).
type bindingRevoker interface {
	DeleteByServiceAccount(ctx context.Context, serviceAccountID string) error
}

// ServiceAccountService implements IAM Admin's ServiceAccount RPCs
// (iam_admin.proto): CreateServiceAccount, GetServiceAccount,
// ListServiceAccounts, DeleteServiceAccount, RotateServiceAccountKey.
type ServiceAccountService struct {
	accounts serviceAccountStore
	hydra    hydraClients
	bindings bindingRevoker
	cache    effectivePermissionsInvalidator
}

// ServiceAccountOption configures optional ServiceAccountService collaborators.
type ServiceAccountOption func(*ServiceAccountService)

// WithBindingRevoker makes Delete revoke the account's WorkloadIdentityBindings
// (and so their Hydra JWT Bearer grants) first. Without it Delete leaves the
// grants, which is only right while workload identity is not configured.
func WithBindingRevoker(b bindingRevoker) ServiceAccountOption {
	return func(s *ServiceAccountService) { s.bindings = b }
}

// WithProjectCacheInvalidation makes Delete invalidate the project's L2
// effective-permissions entries once the account's RoleBindings and group
// memberships are gone with it (design doc 6.5).
func WithProjectCacheInvalidation(c effectivePermissionsInvalidator) ServiceAccountOption {
	return func(s *ServiceAccountService) { s.cache = c }
}

func NewServiceAccountService(accounts serviceAccountStore, hydra hydraClients, opts ...ServiceAccountOption) *ServiceAccountService {
	s := &ServiceAccountService{accounts: accounts, hydra: hydra}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Create inserts a ServiceAccount row scoped to projectID and then
// provisions its Hydra client_credentials client (design doc 7). The
// returned client_secret is the only copy the caller will ever see - IAM
// never stores it, only the client_id (via SetHydraClientID).
//
// If Hydra provisioning fails after the row is inserted, Create deletes the
// row rather than leaving a ServiceAccount with no backing Hydra client.
func (s *ServiceAccountService) Create(ctx context.Context, projectID, name string) (repo.ServiceAccount, string, string, error) {
	id, err := s.accounts.CreateProvisioning(ctx, projectID, name)
	if err != nil {
		return repo.ServiceAccount{}, "", "", err
	}

	clientID, clientSecret, err := s.hydra.CreateClient(ctx, ServiceAccountClientID(id), name)
	if err != nil {
		_ = s.accounts.Delete(ctx, id)
		return repo.ServiceAccount{}, "", "", fmt.Errorf("admin: create service account: provision hydra client: %w", err)
	}

	if err := s.accounts.SetHydraClientID(ctx, id, clientID); err != nil {
		// The secret is never returned on this path, so the client is unusable: remove both
		// rather than leaving an account that can be neither rotated nor revoked. Best effort;
		// a failure here is reported with the original error.
		cleanup := context.WithoutCancel(ctx)
		if delErr := s.hydra.DeleteClient(cleanup, clientID); delErr != nil {
			return repo.ServiceAccount{}, "", "", fmt.Errorf("admin: service account %s: persisting client id failed (%w) and deleting the hydra client also failed: %w", id, err, delErr)
		}
		if delErr := s.accounts.Delete(cleanup, id); delErr != nil {
			return repo.ServiceAccount{}, "", "", fmt.Errorf("admin: service account %s: persisting client id failed (%w) and deleting the row also failed: %w", id, err, delErr)
		}
		return repo.ServiceAccount{}, "", "", fmt.Errorf("admin: service account %s hydra client provisioned but persisting client id failed: %w", id, err)
	}

	account, err := s.accounts.GetByID(ctx, id)
	if err != nil {
		return repo.ServiceAccount{}, "", "", err
	}
	return account, clientID, clientSecret, nil
}

// CreateWithoutCredentials inserts a ServiceAccount row without provisioning
// a Hydra client_credentials client, for workloads that authenticate only
// through a WorkloadIdentityBinding (ADR-0063 Decision 4). Only Create issues
// a client, so an account made here stays without one.
// ServiceAccountClientID is the Hydra client_id of a ServiceAccount's
// client_credentials client. It is derived from the row id so a row whose
// provisioning was cut short can still be matched to its client and cleaned up.
func ServiceAccountClientID(serviceAccountID string) string { return "sa-" + serviceAccountID }

// reapBatchSize bounds one ReapStaleProvisioning sweep.
const reapBatchSize = 100

// ReapStaleProvisioning removes ServiceAccounts whose Hydra provisioning started
// more than grace before now and never finished (the process stopped between
// creating the client and storing its id, so no caller ever received the
// secret): the Hydra client, if it was created, and then the row. A Hydra
// failure keeps the row for the next sweep. It returns how many were removed.
func (s *ServiceAccountService) ReapStaleProvisioning(ctx context.Context, now time.Time, grace time.Duration) (int, error) {
	stale, err := s.accounts.ListStaleProvisioning(ctx, now.Add(-grace), reapBatchSize)
	if err != nil {
		return 0, fmt.Errorf("admin: list stale service accounts: %w", err)
	}
	reaped := 0
	var errs []error
	for _, account := range stale {
		if err := s.hydra.DeleteClient(ctx, ServiceAccountClientID(account.ID)); err != nil && !errors.Is(err, hydralogin.ErrClientNotFound) {
			errs = append(errs, fmt.Errorf("admin: reap service account %s: delete hydra client: %w", account.ID, err))
			continue
		}
		if err := s.accounts.Delete(ctx, account.ID); err != nil && !errors.Is(err, repo.ErrNotFound) {
			errs = append(errs, fmt.Errorf("admin: reap service account %s: %w", account.ID, err))
			continue
		}
		reaped++
	}
	return reaped, errors.Join(errs...)
}

func (s *ServiceAccountService) CreateWithoutCredentials(ctx context.Context, projectID, name string, labels map[string]string) (repo.ServiceAccount, error) {
	id, err := s.accounts.CreateWithLabels(ctx, projectID, name, labels)
	if err != nil {
		return repo.ServiceAccount{}, err
	}
	return s.accounts.GetByID(ctx, id)
}

func (s *ServiceAccountService) Get(ctx context.Context, id string) (repo.ServiceAccount, error) {
	return s.accounts.GetByID(ctx, id)
}

// List clamps pageSize into [1, maxServiceAccountPageSize] before delegating
// to the repository's project-scoped keyset pagination.
func (s *ServiceAccountService) List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ServiceAccount, string, error) {
	pageSize = clampPageSize(pageSize, defaultServiceAccountPageSize, maxServiceAccountPageSize)
	return s.accounts.List(ctx, projectID, pageSize, pageToken)
}

// Delete removes the ServiceAccount and what only it referred to: its
// WorkloadIdentityBindings with their Hydra grants, its Hydra client (design
// doc 7, "ServiceAccount削除時はHydra側のクライアントも合わせて削除する"), and,
// with the row, its RoleBindings and group memberships (the repository removes
// them in the same statement, since they reference it without a foreign key).
// Hydra state goes first: if that fails, the local row is left intact rather
// than orphaning a live grant or client with no ServiceAccount pointing at it.
//
// The L2 cache is invalidated last. A failure there is returned although the
// account is already gone, because a stale entry would keep granting its roles.
func (s *ServiceAccountService) Delete(ctx context.Context, id string) error {
	account, err := s.accounts.GetByID(ctx, id)
	if err != nil {
		return err
	}

	if s.bindings != nil {
		if err := s.bindings.DeleteByServiceAccount(ctx, id); err != nil {
			return fmt.Errorf("admin: delete service account %s: revoke workload identity bindings: %w", id, err)
		}
	}

	if account.HydraClientID != nil {
		if err := s.hydra.DeleteClient(ctx, *account.HydraClientID); err != nil {
			return fmt.Errorf("admin: delete service account %s: delete hydra client: %w", id, err)
		}
	}

	if err := s.accounts.Delete(ctx, id); err != nil {
		return err
	}
	if s.cache != nil {
		if err := s.cache.InvalidateProject(ctx, account.ProjectID); err != nil {
			return fmt.Errorf("admin: service account %s deleted but invalidating cache for project %s failed: %w", id, account.ProjectID, err)
		}
	}
	return nil
}

// RotateKey regenerates id's Hydra client_credentials secret without
// recreating the ServiceAccount itself (design doc 7).
func (s *ServiceAccountService) RotateKey(ctx context.Context, id string) (clientID, newSecret string, err error) {
	account, err := s.accounts.GetByID(ctx, id)
	if err != nil {
		return "", "", err
	}
	if account.HydraClientID == nil {
		return "", "", fmt.Errorf("rotate key of service account %s: %w", id, ErrNoClientCredentials)
	}

	newSecret, err = s.hydra.RotateSecret(ctx, *account.HydraClientID)
	if err != nil {
		return "", "", err
	}
	return *account.HydraClientID, newSecret, nil
}
