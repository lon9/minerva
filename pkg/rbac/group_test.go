package rbac_test

import (
	"sort"
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func userPrincipal(id string) rbac.Principal {
	return rbac.Principal{Type: rbac.PrincipalUser, ID: id}
}

func groupPrincipal(id string) rbac.Principal {
	return rbac.Principal{Type: rbac.PrincipalGroup, ID: id}
}

func membership(groupID string, member rbac.Principal) rbac.GroupMembership {
	return rbac.GroupMembership{GroupID: groupID, Member: member}
}

// --- WouldCreateCycle ---

func TestWouldCreateCycle_noExistingMemberships_isFalse(t *testing.T) {
	// Arrange
	var existing []rbac.GroupMembership

	// Act
	got := rbac.WouldCreateCycle(existing, "A", "B")

	// Assert
	if got {
		t.Fatalf("expected no cycle when adding B to empty group graph")
	}
}

func TestWouldCreateCycle_selfReference_isTrue(t *testing.T) {
	// Arrange
	var existing []rbac.GroupMembership

	// Act: proposing that group A contains itself
	got := rbac.WouldCreateCycle(existing, "A", "A")

	// Assert
	if !got {
		t.Fatalf("expected self-reference to be detected as a cycle")
	}
}

func TestWouldCreateCycle_directTwoCycle_isTrue(t *testing.T) {
	// Arrange: A already contains B
	existing := []rbac.GroupMembership{membership("A", groupPrincipal("B"))}

	// Act: proposing that B now contains A
	got := rbac.WouldCreateCycle(existing, "B", "A")

	// Assert
	if !got {
		t.Fatalf("expected A-contains-B + B-contains-A to be detected as a cycle")
	}
}

func TestWouldCreateCycle_deeperChain_isTrue(t *testing.T) {
	// Arrange: A contains B, B contains C
	existing := []rbac.GroupMembership{
		membership("A", groupPrincipal("B")),
		membership("B", groupPrincipal("C")),
	}

	// Act: proposing that C now contains A (closes the loop A->B->C->A)
	got := rbac.WouldCreateCycle(existing, "C", "A")

	// Assert
	if !got {
		t.Fatalf("expected deep chain closure to be detected as a cycle")
	}
}

func TestWouldCreateCycle_unrelatedGroups_isFalse(t *testing.T) {
	// Arrange: A contains B, B contains C
	existing := []rbac.GroupMembership{
		membership("A", groupPrincipal("B")),
		membership("B", groupPrincipal("C")),
	}

	// Act: proposing that D contains A (D is unrelated to the A->B->C chain)
	got := rbac.WouldCreateCycle(existing, "D", "A")

	// Assert
	if got {
		t.Fatalf("expected no cycle for an unrelated group")
	}
}

func TestWouldCreateCycle_ignoresNonGroupMembers(t *testing.T) {
	// Arrange: A contains user "u1" (not a group, must not be treated as a container edge)
	existing := []rbac.GroupMembership{membership("A", userPrincipal("u1"))}

	// Act: proposing that "u1" (as if it were a group id) contains A
	got := rbac.WouldCreateCycle(existing, "u1", "A")

	// Assert
	if got {
		t.Fatalf("expected non-group memberships to not participate in cycle detection")
	}
}

// --- ResolveAncestorGroups ---

func TestResolveAncestorGroups_directMembershipOnly(t *testing.T) {
	// Arrange
	memberships := []rbac.GroupMembership{membership("A", userPrincipal("u1"))}

	// Act
	got := rbac.ResolveAncestorGroups(memberships, userPrincipal("u1"))

	// Assert
	if len(got) != 1 || got[0] != "A" {
		t.Fatalf("expected [A], got %v", got)
	}
}

func TestResolveAncestorGroups_nestedGroups(t *testing.T) {
	// Arrange: u1 is in A, A is in B
	memberships := []rbac.GroupMembership{
		membership("A", userPrincipal("u1")),
		membership("B", groupPrincipal("A")),
	}

	// Act
	got := rbac.ResolveAncestorGroups(memberships, userPrincipal("u1"))
	sort.Strings(got)

	// Assert
	want := []string{"A", "B"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestResolveAncestorGroups_principalNotInAnyGroup(t *testing.T) {
	// Arrange
	memberships := []rbac.GroupMembership{membership("A", userPrincipal("someone-else"))}

	// Act
	got := rbac.ResolveAncestorGroups(memberships, userPrincipal("u1"))

	// Assert
	if len(got) != 0 {
		t.Fatalf("expected no ancestor groups, got %v", got)
	}
}

func TestResolveAncestorGroups_diamondMembershipIsDeduplicated(t *testing.T) {
	// Arrange: u1 is in both A and B; both A and B are in C
	memberships := []rbac.GroupMembership{
		membership("A", userPrincipal("u1")),
		membership("B", userPrincipal("u1")),
		membership("C", groupPrincipal("A")),
		membership("C", groupPrincipal("B")),
	}

	// Act
	got := rbac.ResolveAncestorGroups(memberships, userPrincipal("u1"))
	sort.Strings(got)

	// Assert
	want := []string{"A", "B", "C"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
}

func TestResolveAncestorGroups_toleratesCyclicDataWithoutHanging(t *testing.T) {
	// Arrange: malformed data that should have been rejected by WouldCreateCycle
	// at write time, but the resolver must still terminate defensively.
	memberships := []rbac.GroupMembership{
		membership("A", userPrincipal("u1")),
		membership("B", groupPrincipal("A")),
		membership("A", groupPrincipal("B")),
	}

	// Act
	got := rbac.ResolveAncestorGroups(memberships, userPrincipal("u1"))
	sort.Strings(got)

	// Assert
	want := []string{"A", "B"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("expected %v, got %v", want, got)
	}
}
