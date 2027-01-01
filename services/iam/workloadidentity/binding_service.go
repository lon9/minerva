package workloadidentity

import (
	"context"
	"fmt"
)

type bindingStore interface {
	Create(ctx context.Context, serviceAccountID, issuer, subject, audience string) (Binding, error)
	GetByID(ctx context.Context, id string) (Binding, error)
	SetHydraGrantID(ctx context.Context, id, grantID string) error
	Delete(ctx context.Context, id string) error
	ListByServiceAccount(ctx context.Context, serviceAccountID string) ([]Binding, error)
	ListByProject(ctx context.Context, projectID string) ([]Binding, error)
}

// trustRegistry keeps Hydra's JWT Bearer trust relationships in step with
// bindings (ADR-0067).
type trustRegistry interface {
	Trust(ctx context.Context, issuer, subject string) (grantID string, err error)
	Revoke(ctx context.Context, grantID string) error
}

// clusterIssuers resolves a workload cluster to its OIDC issuer (ADR-0097),
// returning ErrUnknownCluster for a cluster that is not registered.
type clusterIssuers interface {
	IssuerForCluster(ctx context.Context, clusterID string) (string, error)
}

// BindingService manages WorkloadIdentityBindings and their Hydra trust.
// The issuer and audience are platform facts, not caller input: the issuer is
// that of the cluster the Application runs on and the audience is
// platform-wide, so a project admin only chooses which workload subject acts
// as which ServiceAccount.
type BindingService struct {
	store    bindingStore
	trust    trustRegistry
	issuers  clusterIssuers
	audience string
}

func NewBindingService(store bindingStore, trust trustRegistry, issuers clusterIssuers, audience string) *BindingService {
	return &BindingService{store: store, trust: trust, issuers: issuers, audience: audience}
}

// Create binds subject, as issued by clusterID's issuer, to serviceAccountID
// and registers the Hydra trust relationship. If either later step fails, the
// earlier ones are undone so a binding never exists without trust and Hydra
// never trusts an unrecorded subject.
func (s *BindingService) Create(ctx context.Context, serviceAccountID, subject, clusterID string) (Binding, error) {
	if serviceAccountID == "" || subject == "" || clusterID == "" {
		return Binding{}, fmt.Errorf("%w: service account, subject and cluster are required", ErrInvalidBinding)
	}
	issuer, err := s.issuers.IssuerForCluster(ctx, clusterID)
	if err != nil {
		return Binding{}, err
	}

	binding, err := s.store.Create(ctx, serviceAccountID, issuer, subject, s.audience)
	if err != nil {
		return Binding{}, err
	}

	grantID, err := s.trust.Trust(ctx, issuer, subject)
	if err != nil {
		_ = s.store.Delete(ctx, binding.ID)
		return Binding{}, fmt.Errorf("workloadidentity: register hydra trust: %w", err)
	}

	if err := s.store.SetHydraGrantID(ctx, binding.ID, grantID); err != nil {
		_ = s.trust.Revoke(ctx, grantID)
		_ = s.store.Delete(ctx, binding.ID)
		return Binding{}, fmt.Errorf("workloadidentity: record hydra grant id: %w", err)
	}

	binding.HydraGrantID = grantID
	return binding, nil
}

// Delete revokes the Hydra trust first and then removes the row: if Hydra is
// unreachable the row stays, so a retry can still revoke the live grant
// instead of orphaning it.
func (s *BindingService) Delete(ctx context.Context, id string) error {
	binding, err := s.store.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if binding.HydraGrantID != "" {
		if err := s.trust.Revoke(ctx, binding.HydraGrantID); err != nil {
			return fmt.Errorf("workloadidentity: revoke hydra trust: %w", err)
		}
	}
	return s.store.Delete(ctx, id)
}

// DeleteByServiceAccount deletes every binding of serviceAccountID, each the
// way Delete does (Hydra trust first, then the row), for a ServiceAccount that
// is going away: its rows would be removed by the foreign key, but nothing
// would revoke their Hydra grants. It stops at the first failure and leaves
// the remaining rows, so a retry resumes from them.
func (s *BindingService) DeleteByServiceAccount(ctx context.Context, serviceAccountID string) error {
	bindings, err := s.store.ListByServiceAccount(ctx, serviceAccountID)
	if err != nil {
		return fmt.Errorf("workloadidentity: list bindings of service account %s: %w", serviceAccountID, err)
	}
	for _, b := range bindings {
		if err := s.Delete(ctx, b.ID); err != nil {
			return err
		}
	}
	return nil
}

// Get returns one binding, so a caller can resolve which ServiceAccount (and
// so which Project) it belongs to before authorising a change to it.
func (s *BindingService) Get(ctx context.Context, id string) (Binding, error) {
	return s.store.GetByID(ctx, id)
}

func (s *BindingService) List(ctx context.Context, serviceAccountID string) ([]Binding, error) {
	return s.store.ListByServiceAccount(ctx, serviceAccountID)
}

// ListByProject returns every binding of the Project's ServiceAccounts.
func (s *BindingService) ListByProject(ctx context.Context, projectID string) ([]Binding, error) {
	return s.store.ListByProject(ctx, projectID)
}
