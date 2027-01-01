package notification

import (
	"context"
	"errors"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func memoResolver(lister *fakeRoleBindingLister) *RecipientResolver {
	return NewRecipientResolver(lister, &fakeGroupMemberLister{}, &fakeOperatorLister{}, &fakePermissionChecker2{}, nil)
}

func oneBinding() *fakeRoleBindingLister {
	return &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{{Principal: &iamv1.Principal{PrincipalId: "u", PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER}}}}
}

func TestResolveProject_ResolvesOncePerProjectAndSourceWithinABatch(t *testing.T) {
	// Arrange
	lister := oneBinding()
	resolver := memoResolver(lister)
	ctx := withResolutionMemo(context.Background())

	// Act: the same pair twice, then another source.
	for _, source := range []string{"build", "build", "release"} {
		if _, err := resolver.ResolveProject(ctx, "p", source); err != nil {
			t.Fatalf("ResolveProject: %v", err)
		}
	}

	// Assert
	if lister.calls != 2 {
		t.Errorf("RoleBinding lists = %d, want 2", lister.calls)
	}
}

func TestResolveProject_ResolvesAgainInTheNextBatch(t *testing.T) {
	lister := oneBinding()
	resolver := memoResolver(lister)

	for range 2 {
		if _, err := resolver.ResolveProject(withResolutionMemo(context.Background()), "p", "build"); err != nil {
			t.Fatalf("ResolveProject: %v", err)
		}
	}

	if lister.calls != 2 {
		t.Errorf("RoleBinding lists = %d, want 2", lister.calls)
	}
}

func TestResolveProject_DoesNotKeepAFailure(t *testing.T) {
	// Arrange
	lister := oneBinding()
	lister.err = errors.New("iam is down")
	resolver := memoResolver(lister)
	ctx := withResolutionMemo(context.Background())
	if _, err := resolver.ResolveProject(ctx, "p", "build"); err == nil {
		t.Fatal("want the failure")
	}

	// Act
	lister.err = nil
	_, err := resolver.ResolveProject(ctx, "p", "build")

	// Assert
	if err != nil {
		t.Fatalf("the failure was kept: %v", err)
	}
}
