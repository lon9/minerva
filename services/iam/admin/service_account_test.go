package admin_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// fakeServiceAccountStore is an in-memory double for the subset of
// *repo.ServiceAccountRepository admin.ServiceAccountService needs.
type fakeServiceAccountStore struct {
	byID map[string]repo.ServiceAccount

	createErr error
	nextID    string

	getErr error

	listAccounts []repo.ServiceAccount
	listToken    string
	listErr      error
	listCalls    []fakeServiceAccountListCall

	deleteErr   error
	deleteCalls []string

	setHydraClientIDErr   error
	setHydraClientIDCalls []fakeSetHydraClientIDCall

	provisioning     map[string]bool
	staleErr         error
	staleBeforeCalls []time.Time
}

type fakeServiceAccountListCall struct {
	projectID string
	pageSize  int
	pageToken string
}

type fakeSetHydraClientIDCall struct {
	id            string
	hydraClientID string
}

func newFakeServiceAccountStore() *fakeServiceAccountStore {
	return &fakeServiceAccountStore{byID: map[string]repo.ServiceAccount{}}
}

func (f *fakeServiceAccountStore) Create(_ context.Context, projectID, name string) (string, error) {
	if f.createErr != nil {
		return "", f.createErr
	}
	id := f.nextID
	if id == "" {
		id = "sa-1"
	}
	f.byID[id] = repo.ServiceAccount{ID: id, ProjectID: projectID, Name: name}
	return id, nil
}

// CreateProvisioning is Create for an account whose Hydra client is about to be
// provisioned: the row is flagged until SetHydraClientID lands.
func (f *fakeServiceAccountStore) CreateWithLabels(ctx context.Context, projectID, name string, labels map[string]string) (string, error) {
	id, err := f.Create(ctx, projectID, name)
	if err != nil {
		return "", err
	}
	account := f.byID[id]
	account.Labels = labels
	f.byID[id] = account
	return id, nil
}

func (f *fakeServiceAccountStore) CreateProvisioning(ctx context.Context, projectID, name string) (string, error) {
	id, err := f.Create(ctx, projectID, name)
	if err != nil {
		return "", err
	}
	if f.provisioning == nil {
		f.provisioning = map[string]bool{}
	}
	f.provisioning[id] = true
	return id, nil
}

func (f *fakeServiceAccountStore) ListStaleProvisioning(_ context.Context, before time.Time, _ int) ([]repo.ServiceAccount, error) {
	f.staleBeforeCalls = append(f.staleBeforeCalls, before)
	if f.staleErr != nil {
		return nil, f.staleErr
	}
	var out []repo.ServiceAccount
	for id, flagged := range f.provisioning {
		if flagged {
			out = append(out, f.byID[id])
		}
	}
	return out, nil
}

func (f *fakeServiceAccountStore) GetByID(_ context.Context, id string) (repo.ServiceAccount, error) {
	if f.getErr != nil {
		return repo.ServiceAccount{}, f.getErr
	}
	a, ok := f.byID[id]
	if !ok {
		return repo.ServiceAccount{}, repo.ErrNotFound
	}
	return a, nil
}

func (f *fakeServiceAccountStore) List(_ context.Context, projectID string, pageSize int, pageToken string) ([]repo.ServiceAccount, string, error) {
	f.listCalls = append(f.listCalls, fakeServiceAccountListCall{projectID: projectID, pageSize: pageSize, pageToken: pageToken})
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listAccounts, f.listToken, nil
}

func (f *fakeServiceAccountStore) Delete(_ context.Context, id string) error {
	f.deleteCalls = append(f.deleteCalls, id)
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.byID, id)
	return nil
}

func (f *fakeServiceAccountStore) SetHydraClientID(_ context.Context, id, hydraClientID string) error {
	f.setHydraClientIDCalls = append(f.setHydraClientIDCalls, fakeSetHydraClientIDCall{id: id, hydraClientID: hydraClientID})
	if f.setHydraClientIDErr != nil {
		return f.setHydraClientIDErr
	}
	a := f.byID[id]
	a.HydraClientID = &hydraClientID
	f.byID[id] = a
	delete(f.provisioning, id)
	return nil
}

// fakeHydraClients is an in-memory double for the Hydra Admin API calls
// admin.ServiceAccountService needs, standing in for Phase 6's real Hydra
// integration.
type fakeHydraClients struct {
	createClientID     string
	createClientSecret string
	createErr          error
	createCalls        []string
	createClientIDs    []string

	rotateSecret string
	rotateErr    error
	rotateCalls  []string

	deleteErr   error
	deleteCalls []string
}

func (f *fakeHydraClients) CreateClient(_ context.Context, clientID, name string) (string, string, error) {
	f.createCalls = append(f.createCalls, name)
	f.createClientIDs = append(f.createClientIDs, clientID)
	if f.createErr != nil {
		return "", "", f.createErr
	}
	return f.createClientID, f.createClientSecret, nil
}

func (f *fakeHydraClients) RotateSecret(_ context.Context, clientID string) (string, error) {
	f.rotateCalls = append(f.rotateCalls, clientID)
	if f.rotateErr != nil {
		return "", f.rotateErr
	}
	return f.rotateSecret, nil
}

func (f *fakeHydraClients) DeleteClient(_ context.Context, clientID string) error {
	f.deleteCalls = append(f.deleteCalls, clientID)
	return f.deleteErr
}

func TestServiceAccountService_CreateProvisionsAHydraClientAndPersistsItsID(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	store.nextID = "sa-1"
	hydra := &fakeHydraClients{createClientID: "hydra-client-1", createClientSecret: "s3cr3t"}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	account, clientID, clientSecret, err := svc.Create(context.Background(), "project-1", "ci-deployer")

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if clientID != "hydra-client-1" || clientSecret != "s3cr3t" {
		t.Fatalf("got clientID=%q clientSecret=%q, want hydra-client-1/s3cr3t", clientID, clientSecret)
	}
	if account.ID != "sa-1" || account.HydraClientID == nil || *account.HydraClientID != "hydra-client-1" {
		t.Fatalf("unexpected account: %+v", account)
	}
	if len(hydra.createCalls) != 1 || hydra.createCalls[0] != "ci-deployer" {
		t.Fatalf("expected exactly one CreateClient(ci-deployer) call, got %+v", hydra.createCalls)
	}
	if len(store.setHydraClientIDCalls) != 1 || store.setHydraClientIDCalls[0] != (fakeSetHydraClientIDCall{id: "sa-1", hydraClientID: "hydra-client-1"}) {
		t.Fatalf("expected SetHydraClientID(sa-1, hydra-client-1), got %+v", store.setHydraClientIDCalls)
	}
}

func TestServiceAccountService_CreateDeletesTheRowWhenHydraProvisioningFails(t *testing.T) {
	// Arrange: a Hydra Admin API failure after the local row is inserted
	// must not leave an orphaned ServiceAccount with no Hydra client behind
	// it, so Create rolls the row back before returning the error.
	store := newFakeServiceAccountStore()
	store.nextID = "sa-1"
	wantErr := errors.New("hydra unreachable")
	hydra := &fakeHydraClients{createErr: wantErr}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	_, _, _, err := svc.Create(context.Background(), "project-1", "ci-deployer")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want wrapping %v", err, wantErr)
	}
	if len(store.deleteCalls) != 1 || store.deleteCalls[0] != "sa-1" {
		t.Fatalf("expected the orphaned row sa-1 to be deleted, got deleteCalls=%v", store.deleteCalls)
	}
}

func TestServiceAccountService_CreateWithoutCredentialsInsertsTheRowAndNeverTouchesHydra(t *testing.T) {
	// Arrange: a Workload Identity-only ServiceAccount (ADR-0063 Decision 4)
	// has no static client_credentials client at all.
	store := newFakeServiceAccountStore()
	store.nextID = "sa-1"
	hydra := &fakeHydraClients{createClientID: "hydra-client-1", createClientSecret: "s3cr3t"}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	account, err := svc.CreateWithoutCredentials(context.Background(), "project-1", "wi-only", nil)

	// Assert
	if err != nil {
		t.Fatalf("CreateWithoutCredentials: %v", err)
	}
	if account.ID != "sa-1" || account.ProjectID != "project-1" || account.Name != "wi-only" || account.HydraClientID != nil {
		t.Fatalf("unexpected account: %+v", account)
	}
	if len(hydra.createCalls) != 0 {
		t.Fatalf("expected no CreateClient call, got %+v", hydra.createCalls)
	}
	if len(store.setHydraClientIDCalls) != 0 {
		t.Fatalf("expected no SetHydraClientID call, got %+v", store.setHydraClientIDCalls)
	}
}

func TestServiceAccountService_CreateWithoutCredentialsPropagatesStoreErrors(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	wantErr := errors.New("duplicate name")
	store.createErr = wantErr
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	_, err := svc.CreateWithoutCredentials(context.Background(), "project-1", "wi-only", nil)

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want wrapping %v", err, wantErr)
	}
}

func TestServiceAccountService_DeleteSkipsHydraForAnAccountWithoutAClient(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	store.byID["sa-1"] = repo.ServiceAccount{ID: "sa-1", HydraClientID: nil}
	hydra := &fakeHydraClients{}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	err := svc.Delete(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(hydra.deleteCalls) != 0 {
		t.Fatalf("expected no DeleteClient call, got %+v", hydra.deleteCalls)
	}
	if len(store.deleteCalls) != 1 || store.deleteCalls[0] != "sa-1" {
		t.Fatalf("expected the row sa-1 to be deleted, got %v", store.deleteCalls)
	}
}

func TestServiceAccountService_GetReturnsTheRepositoryAccount(t *testing.T) {
	// Arrange
	want := repo.ServiceAccount{ID: "sa-1", ProjectID: "project-1", Name: "ci-deployer"}
	store := newFakeServiceAccountStore()
	store.byID["sa-1"] = want
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	got, err := svc.Get(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestServiceAccountService_GetPropagatesNotFound(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	_, err := svc.Get(context.Background(), "missing")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestServiceAccountService_ListAppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	// Arrange: ListServiceAccountsRequest.page_size is optional (proto3
	// int32 default 0), so an unspecified/non-positive page_size must fall
	// back to a server-chosen default (AIP-158).
	store := newFakeServiceAccountStore()
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	if _, _, err := svc.List(context.Background(), "project-1", 0, ""); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if len(store.listCalls) != 1 {
		t.Fatalf("expected exactly one repository call, got %d", len(store.listCalls))
	}
	if store.listCalls[0].pageSize <= 0 {
		t.Fatalf("expected a positive default page size, got %d", store.listCalls[0].pageSize)
	}
}

func TestServiceAccountService_ListClampsExcessivePageSizeToServerMax(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	if _, _, err := svc.List(context.Background(), "project-1", 1_000_000, ""); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if got := store.listCalls[0].pageSize; got <= 0 || got >= 1_000_000 {
		t.Fatalf("expected the oversized page size to be clamped, got %d", got)
	}
}

func TestServiceAccountService_ListPassesThroughProjectIDPageSizeAndToken(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	if _, _, err := svc.List(context.Background(), "project-1", 10, "page-token-1"); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	got := store.listCalls[0]
	if got.projectID != "project-1" || got.pageSize != 10 || got.pageToken != "page-token-1" {
		t.Fatalf("unexpected repository call: %+v", got)
	}
}

func TestServiceAccountService_ListReturnsResultsAndNextPageToken(t *testing.T) {
	// Arrange
	want := []repo.ServiceAccount{{ID: "sa-1"}, {ID: "sa-2"}}
	store := newFakeServiceAccountStore()
	store.listAccounts = want
	store.listToken = "next-token"
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	got, nextPageToken, err := svc.List(context.Background(), "project-1", 10, "")

	// Assert
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if nextPageToken != "next-token" {
		t.Fatalf("got next_page_token %q, want next-token", nextPageToken)
	}
}

func TestServiceAccountService_ListPropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("query failed")
	store := newFakeServiceAccountStore()
	store.listErr = wantErr
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	_, _, err := svc.List(context.Background(), "project-1", 10, "")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestServiceAccountService_DeleteRemovesTheHydraClientThenTheRow(t *testing.T) {
	// Arrange
	hydraClientID := "hydra-client-1"
	store := newFakeServiceAccountStore()
	store.byID["sa-1"] = repo.ServiceAccount{ID: "sa-1", HydraClientID: &hydraClientID}
	hydra := &fakeHydraClients{}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	err := svc.Delete(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(hydra.deleteCalls) != 1 || hydra.deleteCalls[0] != "hydra-client-1" {
		t.Fatalf("expected DeleteClient(hydra-client-1), got %+v", hydra.deleteCalls)
	}
	if len(store.deleteCalls) != 1 || store.deleteCalls[0] != "sa-1" {
		t.Fatalf("expected repository Delete(sa-1), got %+v", store.deleteCalls)
	}
}

func TestServiceAccountService_DeleteSkipsHydraWhenNoClientWasProvisioned(t *testing.T) {
	// Arrange: a ServiceAccount whose Hydra provisioning never completed
	// (hydra_client_id still NULL) has nothing to delete on the Hydra side.
	store := newFakeServiceAccountStore()
	store.byID["sa-1"] = repo.ServiceAccount{ID: "sa-1", HydraClientID: nil}
	hydra := &fakeHydraClients{}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	err := svc.Delete(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(hydra.deleteCalls) != 0 {
		t.Fatalf("expected no Hydra DeleteClient call, got %+v", hydra.deleteCalls)
	}
}

func TestServiceAccountService_DeleteDoesNotRemoveTheRowWhenHydraDeleteFails(t *testing.T) {
	// Arrange: if the Hydra client survives, so should the local row -
	// otherwise the Hydra client is orphaned with no ServiceAccount pointing
	// at it.
	hydraClientID := "hydra-client-1"
	store := newFakeServiceAccountStore()
	store.byID["sa-1"] = repo.ServiceAccount{ID: "sa-1", HydraClientID: &hydraClientID}
	wantErr := errors.New("hydra unreachable")
	hydra := &fakeHydraClients{deleteErr: wantErr}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	err := svc.Delete(context.Background(), "sa-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want wrapping %v", err, wantErr)
	}
	if len(store.deleteCalls) != 0 {
		t.Fatalf("expected the row to be kept when hydra delete fails, got deleteCalls=%v", store.deleteCalls)
	}
}

func TestServiceAccountService_RotateKeyReturnsANewSecretForTheExistingClient(t *testing.T) {
	// Arrange
	hydraClientID := "hydra-client-1"
	store := newFakeServiceAccountStore()
	store.byID["sa-1"] = repo.ServiceAccount{ID: "sa-1", HydraClientID: &hydraClientID}
	hydra := &fakeHydraClients{rotateSecret: "new-s3cr3t"}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	clientID, newSecret, err := svc.RotateKey(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if clientID != "hydra-client-1" || newSecret != "new-s3cr3t" {
		t.Fatalf("got clientID=%q newSecret=%q, want hydra-client-1/new-s3cr3t", clientID, newSecret)
	}
	if len(hydra.rotateCalls) != 1 || hydra.rotateCalls[0] != "hydra-client-1" {
		t.Fatalf("expected RotateSecret(hydra-client-1), got %+v", hydra.rotateCalls)
	}
}

func TestServiceAccountService_RotateKeyErrorsWhenNoHydraClientWasProvisioned(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	store.byID["sa-1"] = repo.ServiceAccount{ID: "sa-1", HydraClientID: nil}
	hydra := &fakeHydraClients{}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	_, _, err := svc.RotateKey(context.Background(), "sa-1")

	// Assert
	if !errors.Is(err, admin.ErrNoClientCredentials) {
		t.Fatalf("got err %v, want admin.ErrNoClientCredentials", err)
	}
	if len(hydra.rotateCalls) != 0 {
		t.Fatalf("expected no RotateSecret call, got %+v", hydra.rotateCalls)
	}
}

func TestServiceAccountService_RotateKeyPropagatesNotFound(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{})

	// Act
	_, _, err := svc.RotateKey(context.Background(), "missing")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

// orderedSteps records the order in which Delete touches its collaborators.
type orderedSteps struct{ steps []string }

type fakeBindingRevoker struct {
	log *orderedSteps
	err error
}

func (f *fakeBindingRevoker) DeleteByServiceAccount(_ context.Context, serviceAccountID string) error {
	f.log.steps = append(f.log.steps, "revoke-bindings:"+serviceAccountID)
	return f.err
}

type fakeProjectCacheInvalidator struct {
	log *orderedSteps
	err error
}

func (f *fakeProjectCacheInvalidator) InvalidateProject(_ context.Context, projectID string) error {
	f.log.steps = append(f.log.steps, "invalidate:"+projectID)
	return f.err
}

type loggingStore struct {
	*fakeServiceAccountStore
	log *orderedSteps
}

func (s loggingStore) Delete(ctx context.Context, id string) error {
	s.log.steps = append(s.log.steps, "delete-row:"+id)
	return s.fakeServiceAccountStore.Delete(ctx, id)
}

type loggingHydra struct {
	*fakeHydraClients
	log *orderedSteps
}

func (h loggingHydra) DeleteClient(ctx context.Context, clientID string) error {
	h.log.steps = append(h.log.steps, "delete-hydra-client:"+clientID)
	return h.fakeHydraClients.DeleteClient(ctx, clientID)
}

func newDeleteFixture(t *testing.T, revokeErr, invalidateErr error) (*admin.ServiceAccountService, *fakeServiceAccountStore, *orderedSteps) {
	t.Helper()
	log := &orderedSteps{}
	store := newFakeServiceAccountStore()
	clientID := "hydra-client-1"
	store.byID["sa-1"] = repo.ServiceAccount{ID: "sa-1", ProjectID: "project-1", HydraClientID: &clientID}
	svc := admin.NewServiceAccountService(loggingStore{store, log}, loggingHydra{&fakeHydraClients{}, log},
		admin.WithBindingRevoker(&fakeBindingRevoker{log: log, err: revokeErr}),
		admin.WithProjectCacheInvalidation(&fakeProjectCacheInvalidator{log: log, err: invalidateErr}))
	return svc, store, log
}

func TestServiceAccountService_DeleteRevokesBindingsBeforeTheClientAndRowThenInvalidatesTheProjectCache(t *testing.T) {
	// Arrange
	svc, _, log := newDeleteFixture(t, nil, nil)

	// Act
	err := svc.Delete(context.Background(), "sa-1")

	// Assert: the Hydra grants of the account's bindings are revoked while the
	// bindings still exist to be listed, and the cache is invalidated only after
	// the role bindings are gone with the row.
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	want := []string{"revoke-bindings:sa-1", "delete-hydra-client:hydra-client-1", "delete-row:sa-1", "invalidate:project-1"}
	if !slices.Equal(log.steps, want) {
		t.Fatalf("steps = %v, want %v", log.steps, want)
	}
}

func TestServiceAccountService_DeleteKeepsTheAccountWhenBindingRevocationFails(t *testing.T) {
	// Arrange
	svc, store, log := newDeleteFixture(t, errors.New("hydra down"), nil)

	// Act
	err := svc.Delete(context.Background(), "sa-1")

	// Assert: nothing is deleted, so a retry can revoke the live grants.
	if err == nil {
		t.Fatal("expected error")
	}
	if len(store.deleteCalls) != 0 || !slices.Equal(log.steps, []string{"revoke-bindings:sa-1"}) {
		t.Fatalf("steps = %v, row deletes = %v; want only the failed revocation", log.steps, store.deleteCalls)
	}
}

func TestServiceAccountService_DeleteReportsAFailedCacheInvalidationAfterTheRowIsGone(t *testing.T) {
	// Arrange
	invalidateErr := errors.New("valkey down")
	svc, store, _ := newDeleteFixture(t, nil, invalidateErr)

	// Act
	err := svc.Delete(context.Background(), "sa-1")

	// Assert: a stale L2 entry would keep granting the deleted account's roles,
	// so the failure is surfaced rather than swallowed.
	if !errors.Is(err, invalidateErr) {
		t.Fatalf("got %v, want wrapping %v", err, invalidateErr)
	}
	if len(store.deleteCalls) != 1 {
		t.Fatalf("row deletes = %v, want the row removed", store.deleteCalls)
	}
}

func TestServiceAccountService_CreateRemovesTheClientAndRowWhenPersistingTheClientIDFails(t *testing.T) {
	// Arrange: without the client id on the row the account could never be rotated or revoked,
	// and the secret was never returned, so nothing may be left behind (REL-016).
	store := newFakeServiceAccountStore()
	store.nextID = "sa-1"
	store.setHydraClientIDErr = errors.New("db down")
	hydra := &fakeHydraClients{createClientID: "hydra-client-1", createClientSecret: "s3cr3t"}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	_, _, _, err := svc.Create(context.Background(), "project-1", "ci-deployer")

	// Assert
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(hydra.deleteCalls) != 1 || hydra.deleteCalls[0] != "hydra-client-1" {
		t.Fatalf("expected the Hydra client to be deleted, got %v", hydra.deleteCalls)
	}
	if len(store.deleteCalls) != 1 || store.deleteCalls[0] != "sa-1" {
		t.Fatalf("expected the row to be deleted, got %v", store.deleteCalls)
	}
}

func TestServiceAccountService_Create_asksHydraForAClientIDDerivedFromTheAccountID(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	store.nextID = "11111111-1111-1111-1111-111111111111"
	hydra := &fakeHydraClients{createClientID: "sa-11111111-1111-1111-1111-111111111111", createClientSecret: "s"}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	_, _, _, err := svc.Create(context.Background(), "p1", "ci")

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if want := admin.ServiceAccountClientID(store.nextID); len(hydra.createClientIDs) != 1 || hydra.createClientIDs[0] != want {
		t.Fatalf("CreateClient client ids = %v, want [%s]", hydra.createClientIDs, want)
	}
	if store.provisioning[store.nextID] {
		t.Fatalf("account is still flagged as provisioning after SetHydraClientID")
	}
}

func TestServiceAccountService_Create_leavesTheAccountFlaggedWhenTheProcessStopsBeforeSetHydraClientID(t *testing.T) {
	// Arrange: a stop is modelled by SetHydraClientID never completing; the flag stays.
	store := newFakeServiceAccountStore()
	store.nextID = "acct-1"
	store.setHydraClientIDErr = errors.New("process stopped")
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{createClientID: "c", createClientSecret: "s"})

	// Act
	_, _, _, _ = svc.Create(context.Background(), "p1", "ci")

	// Assert: cleanup removed the row in the in-process failure path; a hard stop cannot
	// run it, so what matters is that the row was flagged before Hydra was called.
	if _, ok := store.provisioning["acct-1"]; !ok {
		t.Fatalf("account was never flagged as provisioning")
	}
}

func TestServiceAccountService_ReapStaleProvisioning_removesTheHydraClientAndTheRow(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	store.byID["acct-1"] = repo.ServiceAccount{ID: "acct-1", ProjectID: "p1", Name: "ci"}
	store.provisioning = map[string]bool{"acct-1": true}
	hydra := &fakeHydraClients{}
	svc := admin.NewServiceAccountService(store, hydra)
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

	// Act
	n, err := svc.ReapStaleProvisioning(context.Background(), now, 10*time.Minute)

	// Assert
	if err != nil || n != 1 {
		t.Fatalf("ReapStaleProvisioning = %d, %v; want 1, nil", n, err)
	}
	if want := []string{admin.ServiceAccountClientID("acct-1")}; !slices.Equal(hydra.deleteCalls, want) {
		t.Fatalf("hydra delete calls = %v, want %v", hydra.deleteCalls, want)
	}
	if !slices.Equal(store.deleteCalls, []string{"acct-1"}) {
		t.Fatalf("row delete calls = %v", store.deleteCalls)
	}
	if got, want := store.staleBeforeCalls[0], now.Add(-10*time.Minute); !got.Equal(want) {
		t.Fatalf("stale cutoff = %v, want %v", got, want)
	}
}

func TestServiceAccountService_ReapStaleProvisioning_treatsAnUnknownHydraClientAsAlreadyGone(t *testing.T) {
	// Arrange: the process stopped before Hydra was even called.
	store := newFakeServiceAccountStore()
	store.byID["acct-1"] = repo.ServiceAccount{ID: "acct-1"}
	store.provisioning = map[string]bool{"acct-1": true}
	hydra := &fakeHydraClients{deleteErr: hydralogin.ErrClientNotFound}
	svc := admin.NewServiceAccountService(store, hydra)

	// Act
	n, err := svc.ReapStaleProvisioning(context.Background(), time.Now(), time.Minute)

	// Assert
	if err != nil || n != 1 || !slices.Equal(store.deleteCalls, []string{"acct-1"}) {
		t.Fatalf("got n=%d err=%v deletes=%v; want the row removed", n, err, store.deleteCalls)
	}
}

func TestServiceAccountService_ReapStaleProvisioning_keepsTheRowWhenHydraDeletionFails(t *testing.T) {
	// Arrange
	store := newFakeServiceAccountStore()
	store.byID["acct-1"] = repo.ServiceAccount{ID: "acct-1"}
	store.provisioning = map[string]bool{"acct-1": true}
	svc := admin.NewServiceAccountService(store, &fakeHydraClients{deleteErr: errors.New("hydra down")})

	// Act
	n, err := svc.ReapStaleProvisioning(context.Background(), time.Now(), time.Minute)

	// Assert: retried on the next sweep instead of orphaning the client
	if err == nil || n != 0 || len(store.deleteCalls) != 0 {
		t.Fatalf("got n=%d err=%v deletes=%v; want an error and the row kept", n, err, store.deleteCalls)
	}
}
