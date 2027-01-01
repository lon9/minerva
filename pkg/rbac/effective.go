package rbac

// RoleBinding mirrors one row of role_bindings.
type RoleBinding struct {
	ProjectID string
	Principal Principal
	RoleID    string
}

// Effective is a principal's resolved permissions within a project, as cached
// by L2 (ADR-0100). Granted is what the principal may do. ServiceDisabled is
// what the principal holds through its RoleBindings but cannot use because the
// OPT_IN service the permission belongs to is not enabled on the project; it is
// never a subset of Granted. Keeping it lets a denial say "service not
// enabled" instead of "permission denied" - and only to a principal that would
// otherwise have been allowed.
type Effective struct {
	Granted         PermissionSet
	ServiceDisabled PermissionSet
}

// EffectivePermissions computes the union of PermissionSets granted to
// principal within projectID, by unioning every RoleBinding that targets
// either principal directly or one of ancestorGroupIDs (principal's
// transitive group memberships, e.g. from ResolveAncestorGroups).
//
// roleBitmasks maps role_id -> its PermissionSet (already resolved from
// roles.permission_bitmask by the caller). A binding referencing a role_id
// absent from roleBitmasks contributes no permissions rather than erroring,
// since that is a caller-assembly concern, not something this pure
// resolution function can validate.
func EffectivePermissions(
	bindings []RoleBinding,
	roleBitmasks map[string]PermissionSet,
	projectID string,
	principal Principal,
	ancestorGroupIDs []string,
) PermissionSet {
	matches := map[string]bool{principal.key(): true}
	for _, groupID := range ancestorGroupIDs {
		matches[Principal{Type: PrincipalGroup, ID: groupID}.key()] = true
	}

	effective := NewPermissionSet()
	for _, b := range bindings {
		if b.ProjectID != projectID {
			continue
		}
		if !matches[b.Principal.key()] {
			continue
		}
		effective = effective.Or(roleBitmasks[b.RoleID])
	}
	return effective
}
