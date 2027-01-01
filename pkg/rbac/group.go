package rbac

import "fmt"

// PrincipalType mirrors group_members.member_type / role_bindings.principal_type.
type PrincipalType int

const (
	PrincipalUser PrincipalType = iota
	PrincipalServiceAccount
	PrincipalGroup
	// PrincipalProjectAgent is derived by IAM from a verified Pod token (ADR-0132);
	// its ID is the Project id. It has no stored row or credential, can hold
	// RoleBindings, and can never be a group member.
	PrincipalProjectAgent
)

// Principal identifies a User, ServiceAccount, Group, or Project agent.
type Principal struct {
	Type PrincipalType
	ID   string
}

func (p Principal) key() string {
	return fmt.Sprintf("%d:%s", int(p.Type), p.ID)
}

// GroupMembership is one row of group_members: GroupID contains Member.
type GroupMembership struct {
	GroupID string
	Member  Principal
}

// groupContainsGroup builds the adjacency of group-type memberships only:
// containerGroupID -> the group IDs it directly contains.
func groupContainsGroup(memberships []GroupMembership) map[string][]string {
	adjacency := make(map[string][]string)
	for _, m := range memberships {
		if m.Member.Type != PrincipalGroup {
			continue
		}
		adjacency[m.GroupID] = append(adjacency[m.GroupID], m.Member.ID)
	}
	return adjacency
}

// WouldCreateCycle reports whether adding "groupID contains newMemberGroupID"
// would create a cycle in the group nesting graph, given the memberships
// already recorded. Used to validate group_members writes before they
// happen (5章: "追加先Groupの祖先に自分自身が含まれていないかをチェック").
func WouldCreateCycle(existing []GroupMembership, groupID string, newMemberGroupID string) bool {
	if groupID == newMemberGroupID {
		return true
	}
	adjacency := groupContainsGroup(existing)

	visited := map[string]bool{}
	queue := []string{newMemberGroupID}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current == groupID {
			return true
		}
		if visited[current] {
			continue
		}
		visited[current] = true
		queue = append(queue, adjacency[current]...)
	}
	return false
}

// ResolveAncestorGroups returns every group ID that transitively contains
// principal (directly, or via nested groups), deduplicated. Order is
// unspecified; callers that need determinism should sort the result.
//
// The input is expected to already satisfy WouldCreateCycle's invariant
// (acyclic), but a visited set guards against hanging even if that
// invariant was somehow violated.
func ResolveAncestorGroups(memberships []GroupMembership, principal Principal) []string {
	// directContainers[memberKey] = group IDs that directly contain that member.
	directContainers := make(map[string][]string)
	for _, m := range memberships {
		key := m.Member.key()
		directContainers[key] = append(directContainers[key], m.GroupID)
	}

	visited := map[string]bool{}
	queue := directContainers[principal.key()]
	var result []string
	for len(queue) > 0 {
		groupID := queue[0]
		queue = queue[1:]
		if visited[groupID] {
			continue
		}
		visited[groupID] = true
		result = append(result, groupID)
		asGroupMember := Principal{Type: PrincipalGroup, ID: groupID}
		queue = append(queue, directContainers[asGroupMember.key()]...)
	}
	return result
}
