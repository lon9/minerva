// Package iam implements `minerva iam ...` (docs/todo/cli-sdk-implementation-todo.md
// Phase 5): hand-written commands (design doc 6.2 章) on top of the Phase 3
// sdk/go/iam wrapper, reachable via cli/pkg/cmdutil.Factory (design doc
// 6.3 章). No other cli/pkg/<service> package depends on this one.
package iam

import (
	"fmt"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var principalTypeByName = map[string]iamv1.PrincipalType{
	"user":            iamv1.PrincipalType_PRINCIPAL_TYPE_USER,
	"service_account": iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT,
	"group":           iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP,
	"project_agent":   iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT,
}

var principalTypeNames = map[iamv1.PrincipalType]string{
	iamv1.PrincipalType_PRINCIPAL_TYPE_USER:            "user",
	iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT: "service_account",
	iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP:           "group",
	iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT:   "project_agent",
}

// parsePrincipal builds a Principal from the --principal-type/--principal-id
// flag pair shared by `minerva iam groups add-member/remove-member` and
// `minerva iam role-bindings create`.
func parsePrincipal(principalType, principalID string) (*iamv1.Principal, error) {
	pt, ok := principalTypeByName[principalType]
	if !ok {
		return nil, fmt.Errorf("unknown --principal-type %q (want user, service_account, group, or project_agent)", principalType)
	}
	return &iamv1.Principal{PrincipalType: pt, PrincipalId: principalID}, nil
}

// formatPrincipalType renders a Principal's type for table output, falling
// back to the proto enum's own String() for an unspecified/unmapped value
// rather than silently showing an empty string.
func formatPrincipalType(pt iamv1.PrincipalType) string {
	if name, ok := principalTypeNames[pt]; ok {
		return name
	}
	return pt.String()
}
