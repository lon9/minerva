package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeGroupMembershipRepo is an in-memory double for the subset of
// *repo.GroupRepository admin.GroupMembershipService needs, so the
// cache-invalidation hook (design doc 6.5) can be unit tested without a
// database.
type fakeGroupMembershipRepo struct {
	addedGroupID   string
	addedMember    rbac.Principal
	addErr         error
	removedGroupID string
	removedMember  rbac.Principal
	removeErr      error

	affectedProjectIDs map[string][]string
	affectedErr        error

	members    map[string][]rbac.Principal
	membersErr error
}

func (f *fakeGroupMembershipRepo) AddMember(_ context.Context, groupID string, member rbac.Principal) error {
	if f.addErr != nil {
		return f.addErr
	}
	f.addedGroupID = groupID
	f.addedMember = member
	return nil
}

func (f *fakeGroupMembershipRepo) RemoveMember(_ context.Context, groupID string, member rbac.Principal) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	f.removedGroupID = groupID
	f.removedMember = member
	return nil
}

func (f *fakeGroupMembershipRepo) AffectedProjectIDs(_ context.Context, groupID string) ([]string, error) {
	if f.affectedErr != nil {
		return nil, f.affectedErr
	}
	return f.affectedProjectIDs[groupID], nil
}

func (f *fakeGroupMembershipRepo) ListMembers(_ context.Context, groupID string) ([]rbac.Principal, error) {
	if f.membersErr != nil {
		return nil, f.membersErr
	}
	return f.members[groupID], nil
}

func TestGroupMembershipService_AddMemberInvalidatesEveryAffectedProject(t *testing.T) {
	// Arrange: groupID's membership change can ripple into more than one
	// project when nested groups span projects (design doc 6.5 + db/repo's
	// AffectedProjectIDs).
	repo := &fakeGroupMembershipRepo{
		affectedProjectIDs: map[string][]string{"group-1": {"project-a", "project-b"}},
	}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupMembershipService(repo, cache)
	member := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}

	// Act
	err := svc.AddMember(context.Background(), "group-1", member)

	// Assert
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if repo.addedGroupID != "group-1" || repo.addedMember != member {
		t.Fatalf("unexpected write: group=%q member=%+v", repo.addedGroupID, repo.addedMember)
	}
	if len(cache.invalidated) != 2 {
		t.Fatalf("expected both affected projects to be invalidated, got %v", cache.invalidated)
	}
	invalidatedSet := map[string]bool{}
	for _, p := range cache.invalidated {
		invalidatedSet[p] = true
	}
	if !invalidatedSet["project-a"] || !invalidatedSet["project-b"] {
		t.Fatalf("expected project-a and project-b to both be invalidated, got %v", cache.invalidated)
	}
}

func TestGroupMembershipService_AddMemberPropagatesRepositoryErrorWithoutTouchingCache(t *testing.T) {
	// Arrange
	wantErr := errors.New("would create a cycle")
	repo := &fakeGroupMembershipRepo{addErr: wantErr}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupMembershipService(repo, cache)

	// Act
	err := svc.AddMember(context.Background(), "group-1", rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"})

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if len(cache.invalidated) != 0 {
		t.Fatalf("expected no cache invalidation after a failed write, got %v", cache.invalidated)
	}
}

func TestGroupMembershipService_AddMemberReturnsErrorWhenResolvingAffectedProjectsFails(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unreachable")
	repo := &fakeGroupMembershipRepo{affectedErr: wantErr}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupMembershipService(repo, cache)

	// Act
	err := svc.AddMember(context.Background(), "group-1", rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"})

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestGroupMembershipService_AddMemberAttemptsEveryProjectEvenIfOneInvalidationFails(t *testing.T) {
	// Arrange: a Valkey failure on one affected project must not prevent the
	// hook from still attempting to invalidate the others - each is an
	// independent cache entry.
	repo := &fakeGroupMembershipRepo{
		affectedProjectIDs: map[string][]string{"group-1": {"project-a", "project-b"}},
	}
	cache := newFakeCacheInvalidator()
	cache.errFor["project-a"] = errors.New("valkey down")
	svc := admin.NewGroupMembershipService(repo, cache)

	// Act
	err := svc.AddMember(context.Background(), "group-1", rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"})

	// Assert
	if err == nil {
		t.Fatal("expected the cache invalidation failure to be surfaced")
	}
	if len(cache.invalidated) != 2 {
		t.Fatalf("expected both project-a and project-b to be attempted despite project-a failing, got %v", cache.invalidated)
	}
}

func TestGroupMembershipService_RemoveMemberInvalidatesEveryAffectedProject(t *testing.T) {
	// Arrange
	repo := &fakeGroupMembershipRepo{
		affectedProjectIDs: map[string][]string{"group-1": {"project-a"}},
	}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupMembershipService(repo, cache)
	member := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}

	// Act
	err := svc.RemoveMember(context.Background(), "group-1", member)

	// Assert
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if repo.removedGroupID != "group-1" || repo.removedMember != member {
		t.Fatalf("unexpected write: group=%q member=%+v", repo.removedGroupID, repo.removedMember)
	}
	if len(cache.invalidated) != 1 || cache.invalidated[0] != "project-a" {
		t.Fatalf("expected project-a to be invalidated exactly once, got %v", cache.invalidated)
	}
}

func TestGroupMembershipService_RemoveMemberPropagatesRepositoryErrorWithoutTouchingCache(t *testing.T) {
	// Arrange
	wantErr := errors.New("not found")
	repo := &fakeGroupMembershipRepo{removeErr: wantErr}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupMembershipService(repo, cache)

	// Act
	err := svc.RemoveMember(context.Background(), "group-1", rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"})

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if len(cache.invalidated) != 0 {
		t.Fatalf("expected no cache invalidation after a failed remove, got %v", cache.invalidated)
	}
}

func TestGroupMembershipService_ListMembersPaginatesOverTheFullRepositoryResult(t *testing.T) {
	// Arrange: repo.GroupRepository.ListMembers has no page_size/page_token
	// of its own (design doc 2 scope - group membership lists are not
	// expected to grow large enough to need repository-level keyset
	// pagination, YAGNI), so ListGroupMembersRequest's pagination is
	// implemented here as an offset over the repository's full result.
	all := []rbac.Principal{
		{Type: rbac.PrincipalUser, ID: "alice"},
		{Type: rbac.PrincipalUser, ID: "bob"},
		{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
	}
	repo := &fakeGroupMembershipRepo{members: map[string][]rbac.Principal{"group-1": all}}
	svc := admin.NewGroupMembershipService(repo, newFakeCacheInvalidator())

	// Act: first page of 2
	page1, token1, err := svc.ListMembers(context.Background(), "group-1", 2, "")
	if err != nil {
		t.Fatalf("ListMembers page 1: %v", err)
	}
	// Assert
	if len(page1) != 2 || page1[0] != all[0] || page1[1] != all[1] {
		t.Fatalf("page1 = %+v, want first 2 of %+v", page1, all)
	}
	if token1 == "" {
		t.Fatal("expected a non-empty next_page_token since more members remain")
	}

	// Act: second page via the returned token
	page2, token2, err := svc.ListMembers(context.Background(), "group-1", 2, token1)
	if err != nil {
		t.Fatalf("ListMembers page 2: %v", err)
	}
	// Assert
	if len(page2) != 1 || page2[0] != all[2] {
		t.Fatalf("page2 = %+v, want %+v", page2, all[2:])
	}
	if token2 != "" {
		t.Fatalf("expected an empty next_page_token once exhausted, got %q", token2)
	}
}

func TestGroupMembershipService_ListMembersPropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unreachable")
	repo := &fakeGroupMembershipRepo{membersErr: wantErr}
	svc := admin.NewGroupMembershipService(repo, newFakeCacheInvalidator())

	// Act
	_, _, err := svc.ListMembers(context.Background(), "group-1", 50, "")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestGroupMembershipService_ListMembersRejectsAnInvalidPageToken(t *testing.T) {
	// Arrange
	repo := &fakeGroupMembershipRepo{members: map[string][]rbac.Principal{"group-1": {{Type: rbac.PrincipalUser, ID: "alice"}}}}
	svc := admin.NewGroupMembershipService(repo, newFakeCacheInvalidator())

	// Act
	_, _, err := svc.ListMembers(context.Background(), "group-1", 50, "not-a-valid-token")

	// Assert
	if err == nil {
		t.Fatal("expected an error for a malformed page_token")
	}
}
