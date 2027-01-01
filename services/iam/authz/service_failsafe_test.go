package authz_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// These tests cover design doc 6.6's fail-closed guarantee for IAM Authz
// itself (as opposed to 6.6's Node Agent fallback, which is pkg/authz's
// concern in a later phase): when both L2 (Valkey) and L3 (Postgres) are
// unreachable, every authz RPC must return an error rather than answering
// as if nothing were granted (which a caller could mistake for a legitimate
// "not authorized" business result instead of an infrastructure failure).
var errUnreachable = errors.New("connection refused")

func TestService_CheckPermission_bothCacheAndPostgresUnreachableFailsClosed(t *testing.T) {
	// Arrange: L2 (Valkey) read fails, and L3 (Postgres, via the role binding
	// repository) also fails - simulating IAM Authz's entire backing store
	// being unreachable.
	ctx := context.Background()
	cache := newFakeCache()
	cache.getErr = errUnreachable

	svc := authz.NewService(
		&fakeRoleBindings{err: errUnreachable},
		&fakeGroups{},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
		}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err == nil {
		t.Fatal("expected an error when both L2 and L3 are unreachable, so the caller fails closed")
	}
	if allowed {
		t.Fatal("expected allowed=false alongside the error")
	}
}

func TestService_CheckPermissions_bothCacheAndPostgresUnreachableFailsClosed(t *testing.T) {
	// Arrange
	ctx := context.Background()
	cache := newFakeCache()
	cache.getErr = errUnreachable

	svc := authz.NewService(
		&fakeRoleBindings{err: errUnreachable},
		&fakeGroups{},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
		}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	result, err := svc.CheckPermissions(ctx, projectA, alice, []string{"application.view"})

	// Assert
	if err == nil {
		t.Fatal("expected an error when both L2 and L3 are unreachable, so the caller fails closed")
	}
	if result != nil {
		t.Fatal("expected a nil result alongside the error, not a partial map")
	}
}

func TestService_ListEffectivePermissions_bothCacheAndPostgresUnreachableFailsClosed(t *testing.T) {
	// Arrange
	ctx := context.Background()
	cache := newFakeCache()
	cache.getErr = errUnreachable

	svc := authz.NewService(
		&fakeRoleBindings{err: errUnreachable},
		&fakeGroups{},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
		}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	keys, _, err := svc.ListEffectivePermissions(ctx, projectA, alice)

	// Assert
	if err == nil {
		t.Fatal("expected an error when both L2 and L3 are unreachable, so the caller fails closed")
	}
	if keys != nil {
		t.Fatal("expected nil keys alongside the error")
	}
}
