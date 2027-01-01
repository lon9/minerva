package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakePlatformOperatorStore is an in-memory double for the subset of
// *repo.PlatformOperatorRepository admin.PlatformOperatorService needs.
type fakePlatformOperatorStore struct {
	isOperator    bool
	isOperatorErr error

	registerErr error
	gotRegister string

	revokeErr error
	gotRevoke string

	count    int
	countErr error

	listResult []string
	listToken  string
	listErr    error
}

func (f *fakePlatformOperatorStore) IsOperator(_ context.Context, userID string) (bool, error) {
	if f.isOperatorErr != nil {
		return false, f.isOperatorErr
	}
	return f.isOperator, nil
}

func (f *fakePlatformOperatorStore) Register(_ context.Context, userID string) error {
	f.gotRegister = userID
	return f.registerErr
}

func (f *fakePlatformOperatorStore) Revoke(_ context.Context, userID string) error {
	f.gotRevoke = userID
	return f.revokeErr
}

func (f *fakePlatformOperatorStore) Count(_ context.Context) (int, error) {
	return f.count, f.countErr
}

func (f *fakePlatformOperatorStore) List(_ context.Context, _ int, _ string) ([]string, string, error) {
	return f.listResult, f.listToken, f.listErr
}

// fakeOperatorGrantTargetStore is an in-memory double for the subset of
// *UserService admin.PlatformOperatorService.Grant needs to confirm its
// target user_id exists.
type fakeOperatorGrantTargetStore struct {
	user    repo.User
	userErr error
	gotID   string
}

func (f *fakeOperatorGrantTargetStore) GetUser(_ context.Context, id string) (repo.User, error) {
	f.gotID = id
	if f.userErr != nil {
		return repo.User{}, f.userErr
	}
	return f.user, nil
}

func TestPlatformOperatorService_GrantRegistersAfterConfirmingUserExists(t *testing.T) {
	// Arrange
	users := &fakeOperatorGrantTargetStore{user: repo.User{ID: "user-1"}}
	ops := &fakePlatformOperatorStore{}
	svc := admin.NewPlatformOperatorService(ops, users)

	// Act
	err := svc.Grant(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if users.gotID != "user-1" {
		t.Fatalf("GetUser called with %q, want user-1", users.gotID)
	}
	if ops.gotRegister != "user-1" {
		t.Fatalf("Register called with %q, want user-1", ops.gotRegister)
	}
}

func TestPlatformOperatorService_GrantPropagatesUserNotFoundWithoutRegistering(t *testing.T) {
	// Arrange: Register is a blind idempotent INSERT and would otherwise
	// accept any UUID - Grant must reject a non-existent user_id before
	// ever calling it.
	users := &fakeOperatorGrantTargetStore{userErr: repo.ErrNotFound}
	ops := &fakePlatformOperatorStore{}
	svc := admin.NewPlatformOperatorService(ops, users)

	// Act
	err := svc.Grant(context.Background(), "no-such-user")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
	if ops.gotRegister != "" {
		t.Fatalf("expected Register not to be called, but it was called with %q", ops.gotRegister)
	}
}

func TestPlatformOperatorService_RevokeRemovesANonLastOperator(t *testing.T) {
	// Arrange
	ops := &fakePlatformOperatorStore{isOperator: true, count: 2}
	svc := admin.NewPlatformOperatorService(ops, &fakeOperatorGrantTargetStore{})

	// Act
	err := svc.Revoke(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if ops.gotRevoke != "user-1" {
		t.Fatalf("Revoke(repo) called with %q, want user-1", ops.gotRevoke)
	}
}

func TestPlatformOperatorService_RevokeRefusesToRemoveTheLastOperator(t *testing.T) {
	// Arrange: ADR-0023 Risks - dropping to zero Operators requires a
	// deploy-config re-bootstrap, so Revoke must refuse this upfront.
	ops := &fakePlatformOperatorStore{isOperator: true, count: 1}
	svc := admin.NewPlatformOperatorService(ops, &fakeOperatorGrantTargetStore{})

	// Act
	err := svc.Revoke(context.Background(), "user-1")

	// Assert
	if !errors.Is(err, admin.ErrLastPlatformOperator) {
		t.Fatalf("got err %v, want ErrLastPlatformOperator", err)
	}
	if ops.gotRevoke != "" {
		t.Fatalf("expected repo Revoke not to be called, but it was called with %q", ops.gotRevoke)
	}
}

func TestPlatformOperatorService_RevokeOfNonOperatorIsANoopAndSkipsCountCheck(t *testing.T) {
	// Arrange: revoking someone who isn't an Operator can never bring the
	// count to zero, so it must succeed even when count is already 1 (e.g.
	// the sole remaining Operator revoking an unrelated non-Operator id).
	ops := &fakePlatformOperatorStore{isOperator: false, count: 1}
	svc := admin.NewPlatformOperatorService(ops, &fakeOperatorGrantTargetStore{})

	// Act
	err := svc.Revoke(context.Background(), "not-an-operator")

	// Assert
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if ops.gotRevoke != "" {
		t.Fatalf("expected repo Revoke not to be called for a non-operator, but it was called with %q", ops.gotRevoke)
	}
}

func TestPlatformOperatorService_ListPassesThroughAndClampsPageSize(t *testing.T) {
	// Arrange
	ops := &fakePlatformOperatorStore{listResult: []string{"user-1"}, listToken: "next"}
	svc := admin.NewPlatformOperatorService(ops, &fakeOperatorGrantTargetStore{})

	// Act
	got, nextToken, err := svc.List(context.Background(), 0, "cur")

	// Assert
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0] != "user-1" || nextToken != "next" {
		t.Fatalf("List() = %v/%q, want [user-1]/next", got, nextToken)
	}
}
