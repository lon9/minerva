package workloadidentity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
)

type fakeBindingRepo struct {
	row       repo.WorkloadIdentityBinding
	err       error
	listed    []repo.WorkloadIdentityBinding
	deleteErr error
}

func (f *fakeBindingRepo) Create(context.Context, string, string, string, string) (repo.WorkloadIdentityBinding, error) {
	return f.row, f.err
}
func (f *fakeBindingRepo) GetByID(context.Context, string) (repo.WorkloadIdentityBinding, error) {
	return f.row, f.err
}
func (f *fakeBindingRepo) GetByIssuerSubject(context.Context, string, string) (repo.WorkloadIdentityBinding, error) {
	return f.row, f.err
}
func (f *fakeBindingRepo) ListByProject(context.Context, string) ([]repo.WorkloadIdentityBinding, error) {
	return nil, nil
}

func (f *fakeBindingRepo) ListByServiceAccount(context.Context, string) ([]repo.WorkloadIdentityBinding, error) {
	return f.listed, f.err
}
func (f *fakeBindingRepo) ListByIssuer(context.Context, string) ([]repo.WorkloadIdentityBinding, error) {
	return f.listed, f.err
}
func (f *fakeBindingRepo) SetHydraGrantID(context.Context, string, string) error { return f.err }
func (f *fakeBindingRepo) Delete(context.Context, string) error                  { return f.deleteErr }

func TestPostgresStore_ConvertsRowIncludingNullGrantID(t *testing.T) {
	// Arrange
	grant := "g1"
	withGrantStore := NewPostgresStore(&fakeBindingRepo{row: repo.WorkloadIdentityBinding{
		ID: "b1", ServiceAccountID: "sa", Issuer: "i", Subject: "s", Audience: "a", HydraGrantID: &grant, CreatedAt: time.Now(),
	}})
	withoutGrantStore := NewPostgresStore(&fakeBindingRepo{row: repo.WorkloadIdentityBinding{ID: "b2"}})

	// Act
	withGrant, err := withGrantStore.GetByID(context.Background(), "b1")
	withoutGrant, err2 := withoutGrantStore.GetByID(context.Background(), "b2")

	// Assert
	if err != nil || err2 != nil {
		t.Fatalf("GetByID: %v / %v", err, err2)
	}
	want := Binding{ID: "b1", ServiceAccountID: "sa", Issuer: "i", Subject: "s", Audience: "a", HydraGrantID: "g1"}
	if withGrant != want {
		t.Fatalf("got %+v, want %+v", withGrant, want)
	}
	if withoutGrant.HydraGrantID != "" {
		t.Fatalf("a NULL grant id must read as empty, got %q", withoutGrant.HydraGrantID)
	}
}

func TestPostgresStore_MapsRepoErrorsToDomainErrors(t *testing.T) {
	tests := []struct {
		name string
		call func(s *PostgresStore) error
		err  error
		want error
	}{
		{"get by id not found", func(s *PostgresStore) error { _, err := s.GetByID(context.Background(), "x"); return err }, repo.ErrNotFound, ErrBindingNotFound},
		{"get by issuer/subject not found", func(s *PostgresStore) error {
			_, err := s.GetByIssuerSubject(context.Background(), "i", "s")
			return err
		}, repo.ErrNotFound, ErrBindingNotFound},
		{"create duplicate", func(s *PostgresStore) error {
			_, err := s.Create(context.Background(), "sa", "i", "s", "a")
			return err
		}, repo.ErrWorkloadIdentityBindingAlreadyExists, ErrBindingAlreadyExists},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			store := NewPostgresStore(&fakeBindingRepo{err: tc.err})

			// Act
			err := tc.call(store)

			// Assert
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPostgresStore_DeleteMapsNotFoundAndOtherErrorsPassThrough(t *testing.T) {
	// Arrange
	boom := errors.New("db down")

	// Act
	notFound := NewPostgresStore(&fakeBindingRepo{deleteErr: repo.ErrNotFound}).Delete(context.Background(), "x")
	other := NewPostgresStore(&fakeBindingRepo{deleteErr: boom}).Delete(context.Background(), "x")

	// Assert
	if !errors.Is(notFound, ErrBindingNotFound) {
		t.Fatalf("got %v, want ErrBindingNotFound", notFound)
	}
	if !errors.Is(other, boom) {
		t.Fatalf("got %v, want the underlying error", other)
	}
}

func TestPostgresStore_ListConvertsEveryRow(t *testing.T) {
	// Arrange
	store := NewPostgresStore(&fakeBindingRepo{listed: []repo.WorkloadIdentityBinding{{ID: "a"}, {ID: "b"}}})

	// Act
	got, err := store.ListByServiceAccount(context.Background(), "sa")

	// Assert
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("got %+v", got)
	}
}

func TestPostgresStore_ListByIssuerConvertsEveryRow(t *testing.T) {
	// Arrange
	store := NewPostgresStore(&fakeBindingRepo{listed: []repo.WorkloadIdentityBinding{{ID: "a"}, {ID: "b"}}})

	// Act
	got, err := store.ListByIssuer(context.Background(), "i")

	// Assert
	if err != nil {
		t.Fatalf("ListByIssuer: %v", err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("got %+v", got)
	}
}
