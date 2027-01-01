package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/pkg/rbac"
)

// Group mirrors one row of the groups table (design doc 5).
type Group struct {
	ID        string
	ProjectID string
	Name      string
}

type GroupRepository struct {
	db querier
}

func NewGroupRepository(db querier) *GroupRepository {
	return &GroupRepository{db: db}
}

func (r *GroupRepository) Create(ctx context.Context, projectID, name string) (string, error) {
	var id string
	err := r.db.QueryRow(ctx,
		`INSERT INTO groups (project_id, name) VALUES ($1, $2) RETURNING id`,
		projectID, name,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("repo: create group: %w", err)
	}
	return id, nil
}

// EnsureByName returns the id of projectID's group called name, creating it when
// absent. Safe to call concurrently and repeatedly (ADR-0098: the service groups
// are created lazily and from several places).
func (r *GroupRepository) EnsureByName(ctx context.Context, projectID, name string) (string, error) {
	var id string
	err := r.db.QueryRow(ctx,
		`INSERT INTO groups (project_id, name) VALUES ($1, $2)
		 ON CONFLICT (project_id, name) DO UPDATE SET name = EXCLUDED.name
		 RETURNING id`,
		projectID, name,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("repo: ensure group: %w", err)
	}
	return id, nil
}

func (r *GroupRepository) GetByID(ctx context.Context, id string) (Group, error) {
	var g Group
	err := r.db.QueryRow(ctx, `SELECT id, project_id, name FROM groups WHERE id = $1`, id).
		Scan(&g.ID, &g.ProjectID, &g.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	if err != nil {
		return Group{}, fmt.Errorf("repo: get group: %w", err)
	}
	return g, nil
}

// List returns up to pageSize Groups owned by projectID, ordered by id,
// starting after pageToken (the previous page's last id, or "" for the
// first page). The returned nextPageToken is "" once the last page has been
// reached. See ServiceAccountRepository.List for why ordering is by id
// rather than created_at.
func (r *GroupRepository) List(ctx context.Context, projectID string, pageSize int, pageToken string) (groups []Group, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, project_id, name FROM groups
		 WHERE project_id = $1 AND ($3 = '' OR id > $3::uuid) ORDER BY id LIMIT $2`,
		projectID, pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list groups: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.ProjectID, &g.Name); err != nil {
			return nil, "", fmt.Errorf("repo: scan group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list groups: %w", err)
	}

	if len(groups) == pageSize && pageSize > 0 {
		nextPageToken = groups[len(groups)-1].ID
	}
	return groups, nextPageToken, nil
}

// Delete removes id's group_members rows in both directions - where id is
// the group_id (group_members.group_id has a real FK, so a naive DELETE
// FROM groups would violate it) and where id is a member_id of member_type
// 'group' (no FK enforces this, but leaving it would let
// AffectedProjectIDs/ListMembers resolve into a group that no longer
// exists) - and the role_bindings granted to it (principal_id is polymorphic,
// so no FK removes them) before deleting the groups row itself.
func (r *GroupRepository) Delete(ctx context.Context, id string) error {
	// One statement, so the cleanup and the groups row go together or not at
	// all (a pool has no surrounding transaction). The CTEs run against the
	// same snapshot; the foreign keys are checked when the statement ends.
	tag, err := r.db.Exec(ctx, `
		WITH members AS (
			DELETE FROM group_members
			WHERE group_id = $1 OR (member_type = 'group' AND member_id = $1)
		), bindings AS (
			DELETE FROM role_bindings WHERE principal_type = 'group' AND principal_id = $1
		)
		DELETE FROM groups WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("repo: delete group: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AddMember adds member to groupID; adding an existing member is a no-op. If member is itself a group, the
// nesting graph's group-only edges are fetched first and validated with
// pkg/rbac.WouldCreateCycle (design doc 5, "追加先Groupの祖先に自分自身が
// 含まれていないかをチェック") before the insert.
func (r *GroupRepository) AddMember(ctx context.Context, groupID string, member rbac.Principal) error {
	if member.Type == rbac.PrincipalProjectAgent {
		return fmt.Errorf("repo: a project agent cannot be a group member")
	}
	if member.Type == rbac.PrincipalGroup {
		existing, err := r.groupMemberships(ctx)
		if err != nil {
			return err
		}
		if rbac.WouldCreateCycle(existing, groupID, member.ID) {
			return fmt.Errorf("repo: adding group %s to group %s would create a cycle", member.ID, groupID)
		}
	}

	memberType, err := principalTypeToDB(member.Type)
	if err != nil {
		return err
	}

	_, err = r.db.Exec(ctx,
		`INSERT INTO group_members (group_id, member_type, member_id) VALUES ($1, $2, $3)
		 ON CONFLICT (group_id, member_type, member_id) DO NOTHING`,
		groupID, memberType, member.ID,
	)
	if err != nil {
		return fmt.Errorf("repo: add group member: %w", err)
	}
	return nil
}

func (r *GroupRepository) RemoveMember(ctx context.Context, groupID string, member rbac.Principal) error {
	memberType, err := principalTypeToDB(member.Type)
	if err != nil {
		return err
	}

	tag, err := r.db.Exec(ctx,
		`DELETE FROM group_members WHERE group_id = $1 AND member_type = $2 AND member_id = $3`,
		groupID, memberType, member.ID,
	)
	if err != nil {
		return fmt.Errorf("repo: remove group member: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListMembers returns groupID's direct members (not recursively resolved).
func (r *GroupRepository) ListMembers(ctx context.Context, groupID string) ([]rbac.Principal, error) {
	rows, err := r.db.Query(ctx,
		`SELECT member_type, member_id FROM group_members WHERE group_id = $1`,
		groupID,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: list group members: %w", err)
	}
	defer rows.Close()

	var members []rbac.Principal
	for rows.Next() {
		var memberType string
		var p rbac.Principal
		if err := rows.Scan(&memberType, &p.ID); err != nil {
			return nil, fmt.Errorf("repo: scan group member: %w", err)
		}
		p.Type, err = principalTypeFromDB(memberType)
		if err != nil {
			return nil, err
		}
		members = append(members, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: list group members: %w", err)
	}
	return members, nil
}

// ResolveAncestorGroupIDs returns every group that transitively contains
// principal (directly, or via nested groups), via a WITH RECURSIVE query
// (design doc 6.1: IAM Authz's L3 Postgres fallback resolves Group hierarchy
// this way). It mirrors pkg/rbac.ResolveAncestorGroups, computed in SQL
// instead of in memory.
func (r *GroupRepository) ResolveAncestorGroupIDs(ctx context.Context, principal rbac.Principal) ([]string, error) {
	memberType, err := principalTypeToDB(principal.Type)
	if err != nil {
		return nil, err
	}

	rows, err := r.db.Query(ctx, `
		WITH RECURSIVE ancestors AS (
			SELECT group_id FROM group_members WHERE member_type = $1 AND member_id = $2
			UNION
			SELECT gm.group_id FROM group_members gm
			JOIN ancestors a ON gm.member_type = 'group' AND gm.member_id = a.group_id
		)
		SELECT group_id FROM ancestors
	`, memberType, principal.ID)
	if err != nil {
		return nil, fmt.Errorf("repo: resolve ancestor groups: %w", err)
	}
	defer rows.Close()

	var groupIDs []string
	for rows.Next() {
		var groupID string
		if err := rows.Scan(&groupID); err != nil {
			return nil, fmt.Errorf("repo: scan ancestor group: %w", err)
		}
		groupIDs = append(groupIDs, groupID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: resolve ancestor groups: %w", err)
	}
	return groupIDs, nil
}

// AffectedProjectIDs returns groupID's own project_id plus every ancestor
// group's project_id, deduplicated (design doc 6.5). A role_binding on
// groupID or on any group that (transitively) contains groupID grants
// permissions to groupID's members, and nested groups are not required to
// share a project_id, so a groupID membership change can require
// invalidating more than one project's L2 cache entries.
func (r *GroupRepository) AffectedProjectIDs(ctx context.Context, groupID string) ([]string, error) {
	group, err := r.GetByID(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("repo: affected project ids: %w", err)
	}

	ancestorGroupIDs, err := r.ResolveAncestorGroupIDs(ctx, rbac.Principal{Type: rbac.PrincipalGroup, ID: groupID})
	if err != nil {
		return nil, fmt.Errorf("repo: affected project ids: %w", err)
	}

	seen := map[string]bool{group.ProjectID: true}
	projectIDs := []string{group.ProjectID}
	for _, ancestorID := range ancestorGroupIDs {
		ancestor, err := r.GetByID(ctx, ancestorID)
		if err != nil {
			return nil, fmt.Errorf("repo: affected project ids: %w", err)
		}
		if seen[ancestor.ProjectID] {
			continue
		}
		seen[ancestor.ProjectID] = true
		projectIDs = append(projectIDs, ancestor.ProjectID)
	}

	// A group is not confined to its own project: role_bindings.project_id
	// is independent of groups.project_id, so a binding in any project may
	// name groupID or an ancestor as its principal (ADR-0098: tenant
	// projects bind a service group owned by the internal project).
	bindingProjectIDs, err := r.projectIDsBindingGroups(ctx, append([]string{groupID}, ancestorGroupIDs...))
	if err != nil {
		return nil, fmt.Errorf("repo: affected project ids: %w", err)
	}
	for _, projectID := range bindingProjectIDs {
		if seen[projectID] {
			continue
		}
		seen[projectID] = true
		projectIDs = append(projectIDs, projectID)
	}
	return projectIDs, nil
}

// projectIDsBindingGroups returns the distinct project_id of every
// role_binding whose principal is one of groupIDs.
func (r *GroupRepository) projectIDsBindingGroups(ctx context.Context, groupIDs []string) ([]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT DISTINCT project_id FROM role_bindings WHERE principal_type = 'group' AND principal_id = ANY($1)`,
		groupIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("query role bindings of groups: %w", err)
	}
	defer rows.Close()

	var projectIDs []string
	for rows.Next() {
		var projectID string
		if err := rows.Scan(&projectID); err != nil {
			return nil, fmt.Errorf("scan binding project id: %w", err)
		}
		projectIDs = append(projectIDs, projectID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate binding project ids: %w", err)
	}
	return projectIDs, nil
}

// groupMemberships fetches only member_type='group' rows: the edges
// pkg/rbac.WouldCreateCycle needs to validate a new group-in-group edge.
func (r *GroupRepository) groupMemberships(ctx context.Context) ([]rbac.GroupMembership, error) {
	rows, err := r.db.Query(ctx,
		`SELECT group_id, member_id FROM group_members WHERE member_type = 'group'`,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: load group memberships: %w", err)
	}
	defer rows.Close()

	var memberships []rbac.GroupMembership
	for rows.Next() {
		var m rbac.GroupMembership
		if err := rows.Scan(&m.GroupID, &m.Member.ID); err != nil {
			return nil, fmt.Errorf("repo: scan group membership: %w", err)
		}
		m.Member.Type = rbac.PrincipalGroup
		memberships = append(memberships, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: load group memberships: %w", err)
	}
	return memberships, nil
}

// FilterInProject returns those of groupIDs that belong to projectID, in one
// query. Ids of groups in other Projects (or that do not exist) are absent.
func (r *GroupRepository) FilterInProject(ctx context.Context, projectID string, groupIDs []string) ([]string, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx,
		`SELECT id FROM groups WHERE project_id = $1 AND id = ANY($2::uuid[])`,
		projectID, groupIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: filter groups in project: %w", err)
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("repo: scan group id: %w", err)
		}
		found = append(found, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: filter groups in project: %w", err)
	}
	return found, nil
}
