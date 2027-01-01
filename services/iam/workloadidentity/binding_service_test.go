package workloadidentity

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

type fakeBindingStore struct {
	rows        map[string]Binding
	nextID      int
	grantIDSet  map[string]string
	createErr   error
	setGrantErr error
}

func newFakeBindingStore() *fakeBindingStore {
	return &fakeBindingStore{rows: map[string]Binding{}, grantIDSet: map[string]string{}}
}

func (f *fakeBindingStore) Create(_ context.Context, serviceAccountID, issuer, subject, audience string) (Binding, error) {
	if f.createErr != nil {
		return Binding{}, f.createErr
	}
	f.nextID++
	b := Binding{ID: fmt.Sprintf("b%d", f.nextID), ServiceAccountID: serviceAccountID, Issuer: issuer, Subject: subject, Audience: audience}
	f.rows[b.ID] = b
	return b, nil
}

func (f *fakeBindingStore) GetByID(_ context.Context, id string) (Binding, error) {
	b, ok := f.rows[id]
	if !ok {
		return Binding{}, ErrBindingNotFound
	}
	return b, nil
}

func (f *fakeBindingStore) SetHydraGrantID(_ context.Context, id, grantID string) error {
	if f.setGrantErr != nil {
		return f.setGrantErr
	}
	b := f.rows[id]
	b.HydraGrantID = grantID
	f.rows[id] = b
	f.grantIDSet[id] = grantID
	return nil
}

func (f *fakeBindingStore) Delete(_ context.Context, id string) error {
	delete(f.rows, id)
	return nil
}

func (f *fakeBindingStore) ListByProject(context.Context, string) ([]Binding, error) {
	return nil, nil
}

func (f *fakeBindingStore) ListByServiceAccount(_ context.Context, serviceAccountID string) ([]Binding, error) {
	var out []Binding
	for _, b := range f.rows {
		if b.ServiceAccountID == serviceAccountID {
			out = append(out, b)
		}
	}
	return out, nil
}

type fakeTrustRegistry struct {
	trusted   []string // issuer|subject
	revoked   []string
	trustErr  error
	revokeErr error
}

func (f *fakeTrustRegistry) Trust(_ context.Context, issuer, subject string) (string, error) {
	if f.trustErr != nil {
		return "", f.trustErr
	}
	f.trusted = append(f.trusted, issuer+"|"+subject)
	return "grant-" + subject, nil
}

func (f *fakeTrustRegistry) Revoke(_ context.Context, grantID string) error {
	if f.revokeErr != nil {
		return f.revokeErr
	}
	f.revoked = append(f.revoked, grantID)
	return nil
}

// fakeClusterIssuers maps a cluster ID to its registered issuer.
type fakeClusterIssuers map[string]string

func (f fakeClusterIssuers) IssuerForCluster(_ context.Context, clusterID string) (string, error) {
	issuer, ok := f[clusterID]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownCluster, clusterID)
	}
	return issuer, nil
}

func TestBindingService_CreateBindsToTheIssuerOfTheGivenCluster(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	svc := NewBindingService(store, trust, fakeClusterIssuers{"east": "https://oidc.east", "west": "https://oidc.west"}, testAudience)

	// Act
	got, err := svc.Create(context.Background(), "sa-1", testSubject, "west")

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Issuer != "https://oidc.west" {
		t.Fatalf("issuer = %q, want the west cluster's issuer", got.Issuer)
	}
	if len(trust.trusted) != 1 || trust.trusted[0] != "https://oidc.west|"+testSubject {
		t.Fatalf("trusted = %v, want hydra trust for the west issuer only", trust.trusted)
	}
}

func TestBindingService_CreateFailsWithoutSideEffectsForAnUnknownCluster(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	svc := NewBindingService(store, trust, fakeClusterIssuers{}, testAudience)

	// Act
	_, err := svc.Create(context.Background(), "sa-1", testSubject, "nowhere")

	// Assert
	if !errors.Is(err, ErrUnknownCluster) {
		t.Fatalf("err = %v, want ErrUnknownCluster", err)
	}
	if len(store.rows) != 0 || len(trust.trusted) != 0 {
		t.Fatalf("rows=%d trusted=%v, want no side effects", len(store.rows), trust.trusted)
	}
}

func TestBindingService_CreateRegistersHydraTrustAndRecordsGrantID(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)

	// Act
	got, err := svc.Create(context.Background(), "sa-1", testSubject, "cluster-1")

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Issuer != testIssuer || got.Audience != testAudience || got.Subject != testSubject {
		t.Fatalf("binding = %+v; issuer/audience must come from platform config", got)
	}
	if len(trust.trusted) != 1 || trust.trusted[0] != testIssuer+"|"+testSubject {
		t.Fatalf("trusted = %v", trust.trusted)
	}
	if got.HydraGrantID != "grant-"+testSubject || store.grantIDSet[got.ID] != got.HydraGrantID {
		t.Fatalf("grant id not recorded: %+v", got)
	}
}

func TestBindingService_CreateRejectsEmptyInput(t *testing.T) {
	tests := []struct{ name, saID, subject string }{
		{"empty service account", "", testSubject},
		{"empty subject", "sa-1", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
			svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)

			// Act
			_, err := svc.Create(context.Background(), tc.saID, tc.subject, "cluster-1")

			// Assert
			if !errors.Is(err, ErrInvalidBinding) {
				t.Fatalf("got %v, want ErrInvalidBinding", err)
			}
			if len(store.rows) != 0 || len(trust.trusted) != 0 {
				t.Fatal("nothing must be persisted or trusted for invalid input")
			}
		})
	}
}

func TestBindingService_CreateRollsBackRowWhenHydraTrustFails(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{trustErr: errors.New("hydra down")}
	svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)

	// Act
	_, err := svc.Create(context.Background(), "sa-1", testSubject, "cluster-1")

	// Assert
	if err == nil {
		t.Fatal("expected error")
	}
	if len(store.rows) != 0 {
		t.Fatalf("row must be rolled back so no binding exists without Hydra trust: %v", store.rows)
	}
}

func TestBindingService_CreateRevokesTrustWhenRecordingGrantFails(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	store.setGrantErr = errors.New("db down")
	svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)

	// Act
	_, err := svc.Create(context.Background(), "sa-1", testSubject, "cluster-1")

	// Assert
	if err == nil {
		t.Fatal("expected error")
	}
	if len(trust.revoked) != 1 || len(store.rows) != 0 {
		t.Fatalf("revoked=%v rows=%v; the orphaned Hydra grant and row must both be cleaned up", trust.revoked, store.rows)
	}
}

func TestBindingService_DeleteRevokesTrustThenRemovesRow(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)
	b, err := svc.Create(context.Background(), "sa-1", testSubject, "cluster-1")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}

	// Act
	err = svc.Delete(context.Background(), b.ID)

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(trust.revoked) != 1 || trust.revoked[0] != b.HydraGrantID {
		t.Fatalf("revoked = %v", trust.revoked)
	}
	if len(store.rows) != 0 {
		t.Fatal("row must be removed")
	}
}

func TestBindingService_DeleteKeepsRowWhenHydraRevokeFails(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)
	b, err := svc.Create(context.Background(), "sa-1", testSubject, "cluster-1")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	trust.revokeErr = errors.New("hydra down")

	// Act
	err = svc.Delete(context.Background(), b.ID)

	// Assert
	if err == nil {
		t.Fatal("expected error")
	}
	if len(store.rows) != 1 {
		t.Fatal("row must remain so a retry can still revoke the live Hydra grant")
	}
}

func TestBindingService_GetReturnsStoredBindingOrNotFound(t *testing.T) {
	// Arrange
	store := newFakeBindingStore()
	svc := NewBindingService(store, &fakeTrustRegistry{}, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)
	created, err := svc.Create(context.Background(), "sa-1", testSubject, "cluster-1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Act
	got, getErr := svc.Get(context.Background(), created.ID)
	_, missingErr := svc.Get(context.Background(), "nope")

	// Assert
	if getErr != nil || got.ID != created.ID || got.ServiceAccountID != "sa-1" {
		t.Fatalf("Get = %+v, %v", got, getErr)
	}
	if !errors.Is(missingErr, ErrBindingNotFound) {
		t.Fatalf("missing: got %v, want ErrBindingNotFound", missingErr)
	}
}

func TestBindingService_DeleteUnknownBindingReturnsNotFound(t *testing.T) {
	// Arrange
	svc := NewBindingService(newFakeBindingStore(), &fakeTrustRegistry{}, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)

	// Act
	err := svc.Delete(context.Background(), "nope")

	// Assert
	if !errors.Is(err, ErrBindingNotFound) {
		t.Fatalf("got %v, want ErrBindingNotFound", err)
	}
}

func TestBindingService_DeleteByServiceAccountRevokesEveryGrantAndKeepsOtherAccountsBindings(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)
	for _, in := range []struct{ serviceAccountID, subject string }{{"sa-1", "subject-a"}, {"sa-1", "subject-b"}, {"sa-2", "subject-c"}} {
		if _, err := svc.Create(context.Background(), in.serviceAccountID, in.subject, "cluster-1"); err != nil {
			t.Fatalf("setup: %v", err)
		}
	}

	// Act
	err := svc.DeleteByServiceAccount(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteByServiceAccount: %v", err)
	}
	if len(trust.revoked) != 2 {
		t.Fatalf("revoked grants = %v, want the two of sa-1", trust.revoked)
	}
	remaining, _ := svc.List(context.Background(), "sa-2")
	if len(store.rows) != 1 || len(remaining) != 1 {
		t.Fatalf("rows = %v, want only sa-2's binding", store.rows)
	}
}

func TestBindingService_DeleteByServiceAccountWithoutBindingsSucceeds(t *testing.T) {
	svc := NewBindingService(newFakeBindingStore(), &fakeTrustRegistry{}, fakeClusterIssuers{}, testAudience)

	if err := svc.DeleteByServiceAccount(context.Background(), "sa-1"); err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}

func TestBindingService_DeleteByServiceAccountKeepsRowsWhenHydraRevokeFails(t *testing.T) {
	// Arrange
	store, trust := newFakeBindingStore(), &fakeTrustRegistry{}
	svc := NewBindingService(store, trust, fakeClusterIssuers{"cluster-1": testIssuer}, testAudience)
	if _, err := svc.Create(context.Background(), "sa-1", testSubject, "cluster-1"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	trust.revokeErr = errors.New("hydra down")

	// Act
	err := svc.DeleteByServiceAccount(context.Background(), "sa-1")

	// Assert: the row stays so a retry can still revoke the live grant.
	if err == nil {
		t.Fatal("expected error")
	}
	if len(store.rows) != 1 {
		t.Fatal("row must remain so a retry can still revoke the live Hydra grant")
	}
}
