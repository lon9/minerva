// Package repo implements Postgres-backed repositories for IAM's schema
// (design doc 5): permissions, roles, role_bindings, groups, group_members.
package repo

import (
	"fmt"

	"github.com/lon9/minerva/pkg/dbquery"
	"github.com/lon9/minerva/pkg/rbac"
)

// querier is satisfied by *pgxpool.Pool and pgx.Tx, so repositories work
// standalone or inside a caller-managed transaction.
type querier = dbquery.Querier

// principalTypeToDB/principalTypeFromDB convert between rbac.PrincipalType
// and the principal_type/member_type TEXT CHECK values shared by
// role_bindings and group_members (design doc 5).
func principalTypeToDB(pt rbac.PrincipalType) (string, error) {
	switch pt {
	case rbac.PrincipalUser:
		return "user", nil
	case rbac.PrincipalServiceAccount:
		return "service_account", nil
	case rbac.PrincipalGroup:
		return "group", nil
	case rbac.PrincipalProjectAgent:
		return "project_agent", nil
	default:
		return "", fmt.Errorf("repo: unknown principal type %d", pt)
	}
}

func principalTypeFromDB(s string) (rbac.PrincipalType, error) {
	switch s {
	case "user":
		return rbac.PrincipalUser, nil
	case "service_account":
		return rbac.PrincipalServiceAccount, nil
	case "group":
		return rbac.PrincipalGroup, nil
	case "project_agent":
		return rbac.PrincipalProjectAgent, nil
	default:
		return 0, fmt.Errorf("repo: unknown principal_type %q", s)
	}
}
