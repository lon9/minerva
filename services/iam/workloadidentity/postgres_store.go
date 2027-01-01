package workloadidentity

import (
	"context"
	"errors"

	"github.com/lon9/minerva/db/repo"
)

// bindingRepo is the subset of *repo.WorkloadIdentityBindingRepository that
// PostgresStore needs.
type bindingRepo interface {
	Create(ctx context.Context, serviceAccountID, issuer, subject, audience string) (repo.WorkloadIdentityBinding, error)
	GetByID(ctx context.Context, id string) (repo.WorkloadIdentityBinding, error)
	GetByIssuerSubject(ctx context.Context, issuer, subject string) (repo.WorkloadIdentityBinding, error)
	ListByServiceAccount(ctx context.Context, serviceAccountID string) ([]repo.WorkloadIdentityBinding, error)
	ListByProject(ctx context.Context, projectID string) ([]repo.WorkloadIdentityBinding, error)
	ListByIssuer(ctx context.Context, issuer string) ([]repo.WorkloadIdentityBinding, error)
	SetHydraGrantID(ctx context.Context, id, grantID string) error
	Delete(ctx context.Context, id string) error
}

// PostgresStore adapts the Postgres repository to the domain types and
// errors used by ExchangeService and BindingService, so db/repo never
// depends on this package.
type PostgresStore struct {
	repo bindingRepo
}

func NewPostgresStore(r bindingRepo) *PostgresStore { return &PostgresStore{repo: r} }

func toBinding(r repo.WorkloadIdentityBinding) Binding {
	b := Binding{ID: r.ID, ServiceAccountID: r.ServiceAccountID, Issuer: r.Issuer, Subject: r.Subject, Audience: r.Audience}
	if r.HydraGrantID != nil {
		b.HydraGrantID = *r.HydraGrantID
	}
	return b
}

func mapRepoError(err error) error {
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return ErrBindingNotFound
	case errors.Is(err, repo.ErrWorkloadIdentityBindingAlreadyExists):
		return ErrBindingAlreadyExists
	default:
		return err
	}
}

func (s *PostgresStore) Create(ctx context.Context, serviceAccountID, issuer, subject, audience string) (Binding, error) {
	row, err := s.repo.Create(ctx, serviceAccountID, issuer, subject, audience)
	if err != nil {
		return Binding{}, mapRepoError(err)
	}
	return toBinding(row), nil
}

func (s *PostgresStore) GetByID(ctx context.Context, id string) (Binding, error) {
	row, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return Binding{}, mapRepoError(err)
	}
	return toBinding(row), nil
}

func (s *PostgresStore) GetByIssuerSubject(ctx context.Context, issuer, subject string) (Binding, error) {
	row, err := s.repo.GetByIssuerSubject(ctx, issuer, subject)
	if err != nil {
		return Binding{}, mapRepoError(err)
	}
	return toBinding(row), nil
}

func (s *PostgresStore) ListByServiceAccount(ctx context.Context, serviceAccountID string) ([]Binding, error) {
	return toBindings(s.repo.ListByServiceAccount(ctx, serviceAccountID))
}

func (s *PostgresStore) ListByProject(ctx context.Context, projectID string) ([]Binding, error) {
	return toBindings(s.repo.ListByProject(ctx, projectID))
}

func (s *PostgresStore) ListByIssuer(ctx context.Context, issuer string) ([]Binding, error) {
	return toBindings(s.repo.ListByIssuer(ctx, issuer))
}

func toBindings(rows []repo.WorkloadIdentityBinding, err error) ([]Binding, error) {
	if err != nil {
		return nil, mapRepoError(err)
	}
	out := make([]Binding, len(rows))
	for i, r := range rows {
		out[i] = toBinding(r)
	}
	return out, nil
}

func (s *PostgresStore) SetHydraGrantID(ctx context.Context, id, grantID string) error {
	return mapRepoError(s.repo.SetHydraGrantID(ctx, id, grantID))
}

func (s *PostgresStore) Delete(ctx context.Context, id string) error {
	return mapRepoError(s.repo.Delete(ctx, id))
}
