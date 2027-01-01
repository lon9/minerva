// Package principalpb converts between rbac.Principal and the iamv1.Principal
// wire type. Every IAM subsystem that speaks the IamAdminService/
// IamAuthzService proto (admin, authz, nodeagent) previously implemented this
// same conversion itself (principalFromProto/principalToProto/
// principalTypeFromProto, one copy each) - this is the one place it lives
// now. It stays under services/iam/internal rather than pkg/rbac so that
// pkg/rbac keeps its "no external dependencies, pure functions" design
// (docs/todo/iam-implementation-todo.md Phase 1).
package principalpb

import (
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// FromProto converts p into a rbac.Principal. An unrecognized/unspecified
// principal_type defaults to PrincipalUser rather than panicking or matching
// every type.
func FromProto(p *iamv1.Principal) rbac.Principal {
	principal := rbac.Principal{ID: p.GetPrincipalId()}
	switch p.GetPrincipalType() {
	case iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT:
		principal.Type = rbac.PrincipalServiceAccount
	case iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP:
		principal.Type = rbac.PrincipalGroup
	case iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT:
		principal.Type = rbac.PrincipalProjectAgent
	default:
		principal.Type = rbac.PrincipalUser
	}
	return principal
}

// ToProto is FromProto's inverse, used whenever a response embeds a
// Principal (group members, role binding principals).
func ToProto(p rbac.Principal) *iamv1.Principal {
	principalType := iamv1.PrincipalType_PRINCIPAL_TYPE_USER
	switch p.Type {
	case rbac.PrincipalServiceAccount:
		principalType = iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT
	case rbac.PrincipalGroup:
		principalType = iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP
	case rbac.PrincipalProjectAgent:
		principalType = iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT
	}
	return &iamv1.Principal{PrincipalType: principalType, PrincipalId: p.ID}
}
