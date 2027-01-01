package cache_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/pkg/rbac"
)

// newFaultInjectableValkey starts an in-process fake Redis-protocol server
// (miniredis - RESP-level, so a valkey-go client can talk to it, ADR-0032),
// used only where a test needs to force a Valkey command to fail
// deterministically (server.SetError) - something a real Valkey instance
// cannot be asked to do on demand. DisableCache is required because
// miniredis does not answer HELLO 3, so valkey-go falls back to RESP2 -
// without DisableCache that fallback is treated as an error (ErrNoCache).
// All other tests in this file exercise a real Valkey instance via
// dbtest.NewValkey (testcontainers), which does support RESP3 and needs no
// such override.
func newFaultInjectableValkey(t *testing.T) (valkeycompat.Cmdable, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	rawClient, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{server.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("newFaultInjectableValkey: %v", err)
	}
	t.Cleanup(rawClient.Close)
	return valkeycompat.NewAdapter(rawClient), server
}

func TestEffectivePermissionsCache_GetMissReturnsNotOK(t *testing.T) {
	// Arrange
	client := dbtest.NewValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}

	// Act
	_, ok, err := c.Get(context.Background(), "project-a", principal)

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if ok {
		t.Fatal("expected a miss for a key that was never set")
	}
}

func TestEffectivePermissionsCache_SetThenGetRoundTripsTheBitmask(t *testing.T) {
	// Arrange
	client := dbtest.NewValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	want := rbac.NewPermissionSet().WithBit(0).WithBit(9)

	// Act
	if err := c.Set(context.Background(), "project-a", principal, rbac.Effective{Granted: want}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := c.Get(context.Background(), "project-a", principal)

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("expected a hit after Set")
	}
	if !got.Granted.HasBit(0) || !got.Granted.HasBit(9) || got.Granted.HasBit(1) {
		t.Fatalf("round-tripped bitmask does not match what was set: %+v", got)
	}
}

func TestEffectivePermissionsCache_KeysAreScopedByProjectAndPrincipal(t *testing.T) {
	// Arrange: writing for one project/principal must not be visible under a
	// different project_id or principal_id (design doc 6.1 key format:
	// effective_perms:{project_id}:{principal_type}:{principal_id}).
	client := dbtest.NewValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	bob := rbac.Principal{Type: rbac.PrincipalUser, ID: "bob"}
	ctx := context.Background()

	if err := c.Set(ctx, "project-a", alice, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Act
	_, okOtherProject, err := c.Get(ctx, "project-b", alice)
	if err != nil {
		t.Fatalf("Get(project-b, alice): %v", err)
	}
	_, okOtherPrincipal, err := c.Get(ctx, "project-a", bob)
	if err != nil {
		t.Fatalf("Get(project-a, bob): %v", err)
	}

	// Assert
	if okOtherProject {
		t.Fatal("expected no hit for a different project_id")
	}
	if okOtherPrincipal {
		t.Fatal("expected no hit for a different principal_id")
	}
}

func TestEffectivePermissionsCache_DifferentPrincipalTypesDoNotCollide(t *testing.T) {
	// Arrange: same principal_id, different principal_type (e.g. a user and a
	// service_account happening to share an id) must not collide.
	client := dbtest.NewValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: "shared-id"}
	svcAccount := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "shared-id"}
	ctx := context.Background()

	if err := c.Set(ctx, "project-a", user, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Act
	_, ok, err := c.Get(ctx, "project-a", svcAccount)

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if ok {
		t.Fatal("expected no hit for a different principal_type sharing the same principal_id")
	}
}

func TestEffectivePermissionsCache_GroupPrincipalTypeKeyIsDistinctFromUser(t *testing.T) {
	// Arrange: exercises the PrincipalGroup branch of the internal
	// principal_type -> Valkey key mapping, in addition to the
	// user/service_account cases already covered above.
	client := dbtest.NewValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: "shared-id"}
	group := rbac.Principal{Type: rbac.PrincipalGroup, ID: "shared-id"}
	ctx := context.Background()

	if err := c.Set(ctx, "project-a", group, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(3)}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Act
	got, ok, err := c.Get(ctx, "project-a", group)
	_, userHit, userErr := c.Get(ctx, "project-a", user)

	// Assert
	if err != nil {
		t.Fatalf("Get(group): %v", err)
	}
	if !ok || !got.Granted.HasBit(3) {
		t.Fatal("expected the group's own entry to be readable")
	}
	if userErr != nil {
		t.Fatalf("Get(user): %v", userErr)
	}
	if userHit {
		t.Fatal("expected no hit for a user sharing the same principal_id as the group")
	}
}

func TestEffectivePermissionsCache_GetPropagatesValkeyErrors(t *testing.T) {
	// Arrange: force the underlying Valkey command to fail, so Get's non-Nil
	// error path (as opposed to a plain cache miss) is exercised.
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	server.SetError("simulated valkey failure")

	// Act
	_, ok, err := c.Get(context.Background(), "project-a", principal)

	// Assert
	if err == nil {
		t.Fatal("expected the injected Valkey error to propagate")
	}
	if ok {
		t.Fatal("expected ok=false alongside the error")
	}
}

func TestEffectivePermissionsCache_SetPropagatesValkeyErrors(t *testing.T) {
	// Arrange: force the underlying Valkey command to fail, so Set's error
	// path is exercised.
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	server.SetError("simulated valkey failure")

	// Act
	err := c.Set(context.Background(), "project-a", principal, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{})

	// Assert
	if err == nil {
		t.Fatal("expected the injected Valkey error to propagate")
	}
}

func TestEffectivePermissionsCache_InvalidateProjectDeletesAllEntriesForThatProjectOnly(t *testing.T) {
	// Arrange: design doc 6.5 - a RoleBinding/group_members change bulk-
	// deletes iam:effective_perms:{project_id}:* for the affected project,
	// regardless of principal_type/principal_id, without touching other
	// projects' entries.
	//
	// Uses miniredis (not dbtest.NewValkey's testcontainers) because Docker
	// is unreachable in this environment right now (WSL2 integration not
	// active) - the same environment constraint already documented in
	// the iam-phase4-l2-redis-cache record (git history). SCAN/DEL semantics are
	// standard Valkey behavior miniredis faithfully reproduces; swap back to
	// dbtest.NewValkey once Docker is available again, as that report's
	// REFACTOR step did.
	client, _ := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	ctx := context.Background()
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	bob := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "bob"}
	engineering := rbac.Principal{Type: rbac.PrincipalGroup, ID: "engineering"}
	carol := rbac.Principal{Type: rbac.PrincipalUser, ID: "carol"}

	if err := c.Set(ctx, "project-a", alice, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set(project-a, alice): %v", err)
	}
	if err := c.Set(ctx, "project-a", bob, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(1)}, cache.Generation{}); err != nil {
		t.Fatalf("Set(project-a, bob): %v", err)
	}
	if err := c.Set(ctx, "project-a", engineering, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(2)}, cache.Generation{}); err != nil {
		t.Fatalf("Set(project-a, engineering): %v", err)
	}
	if err := c.Set(ctx, "project-b", carol, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set(project-b, carol): %v", err)
	}

	// Act
	if err := c.InvalidateProject(ctx, "project-a"); err != nil {
		t.Fatalf("InvalidateProject: %v", err)
	}

	// Assert
	for _, tc := range []struct {
		name      string
		projectID string
		principal rbac.Principal
	}{
		{"alice", "project-a", alice},
		{"bob", "project-a", bob},
		{"engineering", "project-a", engineering},
	} {
		if _, ok, err := c.Get(ctx, tc.projectID, tc.principal); err != nil {
			t.Fatalf("Get(%s) after invalidate: %v", tc.name, err)
		} else if ok {
			t.Fatalf("expected %s's entry in project-a to be gone after InvalidateProject", tc.name)
		}
	}
	if _, ok, err := c.Get(ctx, "project-b", carol); err != nil {
		t.Fatalf("Get(project-b, carol) after invalidate: %v", err)
	} else if !ok {
		t.Fatal("expected project-b's entry to survive invalidating project-a")
	}
}

func TestEffectivePermissionsCache_InvalidateProjectWithNoEntriesIsANoOp(t *testing.T) {
	// Arrange: see the miniredis note on
	// TestEffectivePermissionsCache_InvalidateProjectDeletesAllEntriesForThatProjectOnly.
	client, _ := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)

	// Act
	err := c.InvalidateProject(context.Background(), "project-with-nothing-cached")

	// Assert
	if err != nil {
		t.Fatalf("expected invalidating a project with no cached entries to be a no-op, got: %v", err)
	}
}

func TestEffectivePermissionsCache_InvalidateAllDeletesEntriesAcrossEveryProject(t *testing.T) {
	// Arrange: a basic role's (admin/writer/reader) permission_bitmask change
	// affects every RoleBinding pointing at it, across every project - unlike
	// InvalidateProject, InvalidateAll cannot be scoped to one project_id.
	client, _ := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	ctx := context.Background()
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	carol := rbac.Principal{Type: rbac.PrincipalUser, ID: "carol"}

	if err := c.Set(ctx, "project-a", alice, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set(project-a, alice): %v", err)
	}
	if err := c.Set(ctx, "project-b", carol, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set(project-b, carol): %v", err)
	}

	// Act
	if err := c.InvalidateAll(ctx); err != nil {
		t.Fatalf("InvalidateAll: %v", err)
	}

	// Assert
	if _, ok, err := c.Get(ctx, "project-a", alice); err != nil {
		t.Fatalf("Get(project-a, alice) after invalidate: %v", err)
	} else if ok {
		t.Fatal("expected project-a's entry to be gone after InvalidateAll")
	}
	if _, ok, err := c.Get(ctx, "project-b", carol); err != nil {
		t.Fatalf("Get(project-b, carol) after invalidate: %v", err)
	} else if ok {
		t.Fatal("expected project-b's entry to be gone after InvalidateAll too")
	}
}

func TestEffectivePermissionsCache_InvalidateAllWithNoEntriesIsANoOp(t *testing.T) {
	client, _ := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)

	// Act
	err := c.InvalidateAll(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("expected invalidating an empty cache to be a no-op, got: %v", err)
	}
}

func TestEffectivePermissionsCache_InvalidateAllPropagatesValkeyErrors(t *testing.T) {
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	server.SetError("simulated valkey failure")

	// Act
	err := c.InvalidateAll(context.Background())

	// Assert
	if err == nil {
		t.Fatal("expected the injected Valkey error to propagate")
	}
}

func TestEffectivePermissionsCache_InvalidateProjectPropagatesValkeyErrors(t *testing.T) {
	// Arrange: force the underlying Valkey command to fail, so
	// InvalidateProject's error path is exercised.
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	server.SetError("simulated valkey failure")

	// Act
	err := c.InvalidateProject(context.Background(), "project-a")

	// Assert
	if err == nil {
		t.Fatal("expected the injected Valkey error to propagate")
	}
}

func TestEffectivePermissionsCache_SetThenGetRoundTripsTheServiceDisabledSetSeparately(t *testing.T) {
	// Arrange: ADR-0100 - an entry carries the permissions the principal may
	// use and, apart from them, the ones masked because their service is off.
	client := dbtest.NewValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	want := rbac.Effective{
		Granted:         rbac.NewPermissionSet().WithBit(2),
		ServiceDisabled: rbac.NewPermissionSet().WithBit(0).WithBit(17),
	}

	// Act
	if err := c.Set(context.Background(), "project-a", principal, want, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := c.Get(context.Background(), "project-a", principal)

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("expected a hit after Set")
	}
	if !got.Granted.HasBit(2) || got.Granted.HasBit(0) || got.Granted.HasBit(17) {
		t.Errorf("Granted = %v, want only bit 2", got.Granted.Bytes())
	}
	if !got.ServiceDisabled.HasBit(0) || !got.ServiceDisabled.HasBit(17) || got.ServiceDisabled.HasBit(2) {
		t.Errorf("ServiceDisabled = %v, want bits 0 and 17 only", got.ServiceDisabled.Bytes())
	}
}

func TestEffectivePermissionsCache_SetThenGetRoundTripsAnEmptyGrantedSetWithAServiceDisabledSet(t *testing.T) {
	// Arrange: a principal whose every permission is masked has nothing granted.
	client := dbtest.NewValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	want := rbac.Effective{ServiceDisabled: rbac.NewPermissionSet().WithBit(5)}

	// Act
	if err := c.Set(context.Background(), "project-a", principal, want, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := c.Get(context.Background(), "project-a", principal)

	// Assert
	if err != nil || !ok {
		t.Fatalf("Get = (_, %v, %v), want a hit", ok, err)
	}
	if !got.Granted.IsEmpty() || !got.ServiceDisabled.HasBit(5) {
		t.Errorf("got Granted=%v ServiceDisabled=%v, want empty / bit 5", got.Granted.Bytes(), got.ServiceDisabled.Bytes())
	}
}

func TestEffectivePermissionsCache_GetTreatsACorruptEntryAsAnError(t *testing.T) {
	// Arrange: an entry whose length prefix overruns the payload must not be
	// read as a (possibly over-permissive) set; Service falls back to L3 on error.
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	if err := server.Set("iam:effective_perms:project-a:user:alice", "\xff\xff\xff\xff\x01"); err != nil {
		t.Fatalf("seed corrupt entry: %v", err)
	}

	// Act
	_, ok, err := c.Get(context.Background(), "project-a", principal)

	// Assert
	if err == nil || ok {
		t.Fatalf("Get = (_, %v, %v), want an error and no hit", ok, err)
	}
}

func TestEffectivePermissionsCache_SetExpiresEntriesSoAMissedInvalidationSelfCorrects(t *testing.T) {
	// Arrange
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}

	// Act
	if err := c.Set(context.Background(), "project-a", principal, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Assert: the entry carries the default TTL, and is gone once it passes.
	key := "iam:effective_perms:project-a:user:alice"
	if got := server.TTL(key); got != cache.DefaultEffectivePermissionsTTL {
		t.Fatalf("TTL = %v, want %v", got, cache.DefaultEffectivePermissionsTTL)
	}
	server.FastForward(cache.DefaultEffectivePermissionsTTL + time.Second)
	_, ok, err := c.Get(context.Background(), "project-a", principal)
	if err != nil || ok {
		t.Fatalf("Get after TTL = ok %v, err %v; want a clean miss", ok, err)
	}
}

func TestEffectivePermissionsCache_WithTTLOverridesTheDefault(t *testing.T) {
	// Arrange
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client, cache.WithEffectivePermissionsTTL(5*time.Minute))
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "bob"}

	// Act
	if err := c.Set(context.Background(), "project-a", principal, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Assert
	if got := server.TTL("iam:effective_perms:project-a:user:bob"); got != 5*time.Minute {
		t.Fatalf("TTL = %v, want 5m", got)
	}
}

func TestEffectivePermissionsCache_SetIndexesTheKeyUnderItsProject(t *testing.T) {
	// Arrange: invalidation reads a per-project index instead of SCANning the
	// whole keyspace, so Set must record every key it writes.
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}

	// Act
	if err := c.Set(context.Background(), "project-a", alice, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Assert
	members, err := server.SMembers("iam:effective_perms_idx:project-a")
	if err != nil || len(members) != 1 || members[0] != "iam:effective_perms:project-a:user:alice" {
		t.Fatalf("index members = %v, err %v; want the written key", members, err)
	}
	if got := server.TTL("iam:effective_perms_idx:project-a"); got != 2*cache.DefaultEffectivePermissionsTTL {
		t.Fatalf("index TTL = %v, want twice the entry TTL so it outlives its entries", got)
	}
}

func TestEffectivePermissionsCache_InvalidateProjectRemovesTheIndexAndKeepsOtherProjects(t *testing.T) {
	// Arrange
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	ctx := context.Background()
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	eff := rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}
	if err := c.Set(ctx, "project-a", alice, eff, cache.Generation{}); err != nil {
		t.Fatal(err)
	}
	if err := c.Set(ctx, "project-b", alice, eff, cache.Generation{}); err != nil {
		t.Fatal(err)
	}

	// Act
	if err := c.InvalidateProject(ctx, "project-a"); err != nil {
		t.Fatalf("InvalidateProject: %v", err)
	}

	// Assert
	if server.Exists("iam:effective_perms_idx:project-a") {
		t.Fatal("expected project-a's index to be removed")
	}
	if !server.Exists("iam:effective_perms_idx:project-b") {
		t.Fatal("expected project-b's index to survive")
	}
}

func TestEffectivePermissionsCache_InvalidateProjectNeverScansTheKeyspace(t *testing.T) {
	// Arrange: an entry written without an index (as if from before this
	// layout) is not found by a keyspace scan; invalidation is index-driven.
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	ctx := context.Background()
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	if err := c.Set(ctx, "project-a", alice, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, cache.Generation{}); err != nil {
		t.Fatal(err)
	}
	server.Del("iam:effective_perms_idx:project-a")

	// Act
	if err := c.InvalidateProject(ctx, "project-a"); err != nil {
		t.Fatalf("InvalidateProject: %v", err)
	}

	// Assert
	if !server.Exists("iam:effective_perms:project-a:user:alice") {
		t.Fatal("expected the unindexed key to remain (it expires by TTL); invalidation must not SCAN")
	}
	// The epoch still moved, so the leftover key is never served.
	if _, ok, _ := c.Get(ctx, "project-a", alice); ok {
		t.Fatal("expected the leftover entry to read as a miss after the epoch moved")
	}
}

func TestEffectivePermissionsCache_InvalidateProjectRetriesATransientValkeyFailure(t *testing.T) {
	// Arrange: an entry exists, then Valkey fails briefly and recovers while
	// InvalidateProject is still retrying.
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client, cache.WithInvalidateRetry(10, 20*time.Millisecond))
	ctx := context.Background()
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "u1"}
	if err := c.Set(ctx, "project-a", principal, rbac.Effective{}, cache.Generation{}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	server.SetError("simulated valkey failure")
	time.AfterFunc(50*time.Millisecond, func() { server.SetError("") })

	// Act
	err := c.InvalidateProject(ctx, "project-a")

	// Assert
	if err != nil {
		t.Fatalf("expected the retry to outlast the transient failure, got %v", err)
	}
	if _, ok, _ := c.Get(ctx, "project-a", principal); ok {
		t.Fatal("entry must be gone after a successful retried invalidation")
	}
}

func TestEffectivePermissionsCache_InvalidateProjectGivesUpAfterTheConfiguredAttempts(t *testing.T) {
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client, cache.WithInvalidateRetry(3, time.Millisecond))
	server.SetError("simulated valkey failure")

	err := c.InvalidateProject(context.Background(), "project-a")

	if err == nil {
		t.Fatal("expected the persistent failure to be returned once attempts are exhausted")
	}
}

func TestEffectivePermissionsCache_InvalidateProjectStopsRetryingWhenTheContextIsCancelled(t *testing.T) {
	client, server := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client, cache.WithInvalidateRetry(1000, time.Second))
	server.SetError("simulated valkey failure")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()

	err := c.InvalidateProject(ctx, "project-a")

	if err == nil {
		t.Fatal("expected an error")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("retry ignored context cancellation: took %v", elapsed)
	}
}

// A reader computes from L3, a RoleBinding change commits and invalidates
// while it is still computing, then the reader's Set lands. The stale value
// must not be served (CF-12).
func TestEffectivePermissionsCache_SetAfterAConcurrentInvalidationIsNotServed(t *testing.T) {
	// Arrange
	client, _ := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	ctx := context.Background()
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	before, err := c.Generation(ctx, "project-a")
	if err != nil {
		t.Fatalf("Generation: %v", err)
	}

	// Act: the invalidation runs between the L3 read and the Set; no entry
	// exists yet, so there is nothing for it to delete.
	if err := c.InvalidateProject(ctx, "project-a"); err != nil {
		t.Fatalf("InvalidateProject: %v", err)
	}
	stale := rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}
	if err := c.Set(ctx, "project-a", alice, stale, before); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Assert
	if _, ok, err := c.Get(ctx, "project-a", alice); err != nil || ok {
		t.Fatalf("Get = ok %v, err %v; want a miss for an entry computed before the invalidation", ok, err)
	}
}

func TestEffectivePermissionsCache_SetUnderTheCurrentGenerationIsServed(t *testing.T) {
	// Arrange
	client, _ := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	ctx := context.Background()
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	if err := c.InvalidateProject(ctx, "project-a"); err != nil {
		t.Fatalf("InvalidateProject: %v", err)
	}
	gen, err := c.Generation(ctx, "project-a")
	if err != nil {
		t.Fatalf("Generation: %v", err)
	}

	// Act
	if err := c.Set(ctx, "project-a", alice, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(3)}, gen); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Assert
	got, ok, err := c.Get(ctx, "project-a", alice)
	if err != nil || !ok || !got.Granted.HasBit(3) {
		t.Fatalf("Get = %+v, ok %v, err %v; want the entry written under the current generation", got, ok, err)
	}
}

func TestEffectivePermissionsCache_InvalidateAllRejectsAnInFlightSetOfAProjectWithNoEntries(t *testing.T) {
	// Arrange
	client, _ := newFaultInjectableValkey(t)
	c := cache.NewEffectivePermissionsCache(client)
	ctx := context.Background()
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	before, err := c.Generation(ctx, "project-a")
	if err != nil {
		t.Fatalf("Generation: %v", err)
	}

	// Act: project-a is not in the registry yet, so only the global epoch can
	// reject its in-flight Set.
	if err := c.InvalidateAll(ctx); err != nil {
		t.Fatalf("InvalidateAll: %v", err)
	}
	if err := c.Set(ctx, "project-a", alice, rbac.Effective{Granted: rbac.NewPermissionSet().WithBit(0)}, before); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Assert
	if _, ok, _ := c.Get(ctx, "project-a", alice); ok {
		t.Fatal("expected a miss after InvalidateAll overtook the Set")
	}
}

func TestEffectivePermissionsCache_RoleFingerprintIsEmptyUntilSetAndSurvivesInvalidateAll(t *testing.T) {
	// Arrange
	ctx := context.Background()
	c := cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))
	before, err := c.RoleFingerprint(ctx, "role-1")
	if err != nil {
		t.Fatalf("RoleFingerprint: %v", err)
	}

	// Act
	if err := c.SetRoleFingerprint(ctx, "role-1", "abc"); err != nil {
		t.Fatalf("SetRoleFingerprint: %v", err)
	}
	if err := c.InvalidateAll(ctx); err != nil {
		t.Fatalf("InvalidateAll: %v", err)
	}
	after, err := c.RoleFingerprint(ctx, "role-1")

	// Assert
	if err != nil || before != "" || after != "abc" {
		t.Fatalf("before = %q, after = %q, err = %v; want \"\", \"abc\", nil", before, after, err)
	}
}
