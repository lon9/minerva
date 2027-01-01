package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeProjectServiceAccountProvisioner is an in-memory double for the
// subset of *admin.ServiceAccountService admin.CreateInternalServiceAccount
// needs.
type fakeProjectServiceAccountProvisioner struct {
	// listServiceAccounts/listErr drive List for single-page test cases:
	// every call, regardless of pageToken, returns this slice with no
	// nextPageToken.
	listServiceAccounts []repo.ServiceAccount
	listErr             error
	listCalls           []string // pageTokens passed to List, in call order

	// listPagesByToken, when non-nil, simulates the real store's keyset
	// pagination (service_account.go's List clamps to a bounded page size):
	// List(pageToken) returns listPagesByToken[pageToken]. Tests use this to
	// verify CreateInternalServiceAccount follows nextPageToken instead of
	// concluding "not found" after only the first page.
	listPagesByToken map[string]fakeListPage

	createErr      error
	createAccount  repo.ServiceAccount
	createClientID string
	createSecret   string
	createCalls    []createCall
}

type fakeListPage struct {
	accounts      []repo.ServiceAccount
	nextPageToken string
}

type createCall struct {
	projectID string
	name      string
}

func (f *fakeProjectServiceAccountProvisioner) List(_ context.Context, _ string, _ int, pageToken string) ([]repo.ServiceAccount, string, error) {
	f.listCalls = append(f.listCalls, pageToken)
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	if f.listPagesByToken != nil {
		page := f.listPagesByToken[pageToken]
		return page.accounts, page.nextPageToken, nil
	}
	return f.listServiceAccounts, "", nil
}

func (f *fakeProjectServiceAccountProvisioner) Create(_ context.Context, projectID, name string) (repo.ServiceAccount, string, string, error) {
	f.createCalls = append(f.createCalls, createCall{projectID: projectID, name: name})
	if f.createErr != nil {
		return repo.ServiceAccount{}, "", "", f.createErr
	}
	return f.createAccount, f.createClientID, f.createSecret, nil
}

func TestCreateInternalServiceAccount_CreatesNewServiceAccountWithGivenName(t *testing.T) {
	// Arrange
	provisioner := &fakeProjectServiceAccountProvisioner{
		createAccount: repo.ServiceAccount{
			ID:            "sa-2",
			ProjectID:     "proj-1",
			Name:          "audit-log-service",
			HydraClientID: new("client-def"),
		},
		createSecret: "s3cr3t-2",
	}

	// Act
	result, err := admin.CreateInternalServiceAccount(context.Background(), provisioner, "proj-1", "audit-log-service")

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	if result.AlreadyExisted {
		t.Fatalf("AlreadyExisted = true, want false (no existing account)")
	}
	if result.ServiceAccount.ID != "sa-2" {
		t.Fatalf("ServiceAccount.ID = %q, want sa-2", result.ServiceAccount.ID)
	}
	if result.ClientSecret != "s3cr3t-2" {
		t.Fatalf("ClientSecret = %q, want s3cr3t-2", result.ClientSecret)
	}
	if len(provisioner.createCalls) != 1 || provisioner.createCalls[0] != (createCall{projectID: "proj-1", name: "audit-log-service"}) {
		t.Fatalf("Create calls = %+v, want one call for (proj-1, audit-log-service)", provisioner.createCalls)
	}
}

func TestCreateInternalServiceAccount_FindsExistingByNameInsteadOfErroring(t *testing.T) {
	// Arrange: re-running against a project that already has this name must
	// not hit serviceAccountStore's UNIQUE(project_id, name) constraint via a
	// duplicate Create call.
	provisioner := &fakeProjectServiceAccountProvisioner{
		listServiceAccounts: []repo.ServiceAccount{
			{ID: "sa-2", ProjectID: "proj-1", Name: "audit-log-service", HydraClientID: new("client-def")},
		},
	}

	// Act
	result, err := admin.CreateInternalServiceAccount(context.Background(), provisioner, "proj-1", "audit-log-service")

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	if !result.AlreadyExisted {
		t.Fatalf("AlreadyExisted = false, want true")
	}
	if result.ServiceAccount.ID != "sa-2" {
		t.Fatalf("ServiceAccount.ID = %q, want sa-2", result.ServiceAccount.ID)
	}
	if result.ClientSecret != "" {
		t.Fatalf("ClientSecret = %q, want empty (Hydra only returns it once, at creation)", result.ClientSecret)
	}
	if len(provisioner.createCalls) != 0 {
		t.Fatalf("Create was called %d times, want 0 (already exists)", len(provisioner.createCalls))
	}
}

func TestCreateInternalServiceAccount_IgnoresServiceAccountsWithDifferentNameInSameProject(t *testing.T) {
	// Arrange
	provisioner := &fakeProjectServiceAccountProvisioner{
		listServiceAccounts: []repo.ServiceAccount{
			{ID: "sa-other", ProjectID: "proj-1", Name: "some-other-account"},
		},
		createAccount: repo.ServiceAccount{ID: "sa-2", ProjectID: "proj-1", Name: "audit-log-service"},
		createSecret:  "s3cr3t-2",
	}

	// Act
	result, err := admin.CreateInternalServiceAccount(context.Background(), provisioner, "proj-1", "audit-log-service")

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	if result.AlreadyExisted {
		t.Fatalf("AlreadyExisted = true, want false (existing account has a different name)")
	}
	if len(provisioner.createCalls) != 1 {
		t.Fatalf("Create was called %d times, want 1", len(provisioner.createCalls))
	}
}

func TestCreateInternalServiceAccount_FindsExistingAccountBeyondFirstPage(t *testing.T) {
	// Arrange: the real ServiceAccountService.List clamps to a bounded page
	// size (defaultServiceAccountPageSize=50) and orders by id, not creation
	// time, so a project with 51+ ServiceAccounts can have the target name
	// land on page 2. A re-run that only inspects page 1 would wrongly
	// conclude "not found" and call Create, hitting the store's
	// UNIQUE(project_id, name) constraint.
	existing := repo.ServiceAccount{ID: "sa-2", ProjectID: "proj-1", Name: "audit-log-service", HydraClientID: new("client-def")}
	provisioner := &fakeProjectServiceAccountProvisioner{
		listPagesByToken: map[string]fakeListPage{
			"": {
				accounts:      []repo.ServiceAccount{{ID: "sa-other", ProjectID: "proj-1", Name: "some-other-account"}},
				nextPageToken: "page-2",
			},
			"page-2": {
				accounts: []repo.ServiceAccount{existing},
			},
		},
	}

	// Act
	result, err := admin.CreateInternalServiceAccount(context.Background(), provisioner, "proj-1", "audit-log-service")

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	if !result.AlreadyExisted {
		t.Fatalf("AlreadyExisted = false, want true (existing account is on page 2)")
	}
	if result.ServiceAccount.ID != "sa-2" {
		t.Fatalf("ServiceAccount.ID = %q, want sa-2", result.ServiceAccount.ID)
	}
	if len(provisioner.createCalls) != 0 {
		t.Fatalf("Create was called %d times, want 0 (account exists on page 2)", len(provisioner.createCalls))
	}
	if len(provisioner.listCalls) != 2 {
		t.Fatalf("List was called %d times, want 2 (must follow nextPageToken to page 2)", len(provisioner.listCalls))
	}
}

func TestCreateInternalServiceAccount_PropagatesListError(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unavailable")
	provisioner := &fakeProjectServiceAccountProvisioner{listErr: wantErr}

	// Act
	_, err := admin.CreateInternalServiceAccount(context.Background(), provisioner, "proj-1", "audit-log-service")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if len(provisioner.createCalls) != 0 {
		t.Fatalf("Create was called %d times, want 0", len(provisioner.createCalls))
	}
}

func TestCreateInternalServiceAccount_PropagatesCreateError(t *testing.T) {
	// Arrange
	wantErr := errors.New("hydra unavailable")
	provisioner := &fakeProjectServiceAccountProvisioner{createErr: wantErr}

	// Act
	_, err := admin.CreateInternalServiceAccount(context.Background(), provisioner, "proj-1", "audit-log-service")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestCreateInternalServiceAccount_RejectsEmptyName(t *testing.T) {
	// Arrange
	provisioner := &fakeProjectServiceAccountProvisioner{}

	// Act
	_, err := admin.CreateInternalServiceAccount(context.Background(), provisioner, "proj-1", "")

	// Assert
	if err == nil {
		t.Fatal("CreateInternalServiceAccount: want error for empty name, got nil")
	}
	if len(provisioner.listCalls) != 0 || len(provisioner.createCalls) != 0 {
		t.Fatalf("expected no List/Create calls for an empty name, got listCalls=%v createCalls=%v", provisioner.listCalls, provisioner.createCalls)
	}
}

// fakeRotateServiceAccountSecretProvisioner is an in-memory double for the
// subset of *admin.ServiceAccountService admin.RotateServiceAccountSecret
// needs.
type fakeRotateServiceAccountSecretProvisioner struct {
	rotateErr      error
	rotateClientID string
	rotateSecret   string
	rotateCalls    []string
}

func (f *fakeRotateServiceAccountSecretProvisioner) RotateKey(_ context.Context, id string) (string, string, error) {
	f.rotateCalls = append(f.rotateCalls, id)
	if f.rotateErr != nil {
		return "", "", f.rotateErr
	}
	return f.rotateClientID, f.rotateSecret, nil
}

func TestRotateServiceAccountSecret_ReturnsTheNewSecret(t *testing.T) {
	// Arrange: recovery path for when the client_secret
	// CreateInternalServiceAccount printed at creation was lost before an
	// operator recorded it - re-running alone cannot recover it
	// (TestCreateInternalServiceAccount_FindsExistingByNameInsteadOfErroring:
	// a re-run against an existing account returns an empty ClientSecret).
	provisioner := &fakeRotateServiceAccountSecretProvisioner{
		rotateClientID: "client-abc",
		rotateSecret:   "new-s3cr3t",
	}

	// Act
	result, err := admin.RotateServiceAccountSecret(context.Background(), provisioner, "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("RotateServiceAccountSecret: %v", err)
	}
	if result.HydraClientID != "client-abc" {
		t.Fatalf("HydraClientID = %q, want client-abc", result.HydraClientID)
	}
	if result.ClientSecret != "new-s3cr3t" {
		t.Fatalf("ClientSecret = %q, want new-s3cr3t", result.ClientSecret)
	}
	if len(provisioner.rotateCalls) != 1 || provisioner.rotateCalls[0] != "sa-1" {
		t.Fatalf("RotateKey calls = %+v, want one call for sa-1", provisioner.rotateCalls)
	}
}

func TestRotateServiceAccountSecret_PropagatesRotateError(t *testing.T) {
	// Arrange
	wantErr := errors.New("hydra unavailable")
	provisioner := &fakeRotateServiceAccountSecretProvisioner{rotateErr: wantErr}

	// Act
	_, err := admin.RotateServiceAccountSecret(context.Background(), provisioner, "sa-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}
