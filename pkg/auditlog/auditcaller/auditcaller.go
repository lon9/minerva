// Package auditcaller maps an authenticated caller to the audit event's
// actor type. It lives apart from pkg/auditlog so that auditlog does not
// depend on pkg/caller.
package auditcaller

import (
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
)

// ActorType returns the audit actor type for c: Platform Operators are
// operators, service accounts are service accounts, anyone else is a user.
func ActorType(c caller.Caller) auditlog.ActorType {
	switch {
	case c.IsOperator:
		return auditlog.ActorOperator
	case c.Principal.Type == rbac.PrincipalServiceAccount:
		return auditlog.ActorServiceAccount
	}
	return auditlog.ActorUser
}
