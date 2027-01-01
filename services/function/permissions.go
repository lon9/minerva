// Package function implements Function Service (docs/design/function-design.md): the gRPC
// surface over the Function and FunctionVersion CRDs.
package function

import "github.com/lon9/minerva/pkg/rbac"

// Function Service's permission_keys (docs/design/function-design.md 6章). They reach
// IAM's shared catalog through ServiceOperatorService.DescribeCatalog
// (ADR-0029); each key's tier decides which basic roles carry it.
const (
	PermissionFunctionsRead   = "function.functions.read"
	PermissionFunctionsCreate = "function.functions.create"
	PermissionFunctionsUpdate = "function.functions.update"
	PermissionFunctionsDelete = "function.functions.delete"
	PermissionVersionsRead    = "function.versions.read"
	// PermissionVersionsCreate guards CreateFunctionVersion and
	// PermissionVersionsUpdate ActivateFunctionVersion. DeployFunction does both,
	// so it needs both.
	PermissionVersionsCreate = "function.versions.create"
	PermissionVersionsUpdate = "function.versions.update"
	// PermissionSourceRead guards GetFunctionSource. The inline source is the
	// code itself (and anything pasted into it), so it is writer tier rather than
	// riding on function.versions.read, which only shows a Version's state.
	PermissionSourceRead = "function.sources.read"

	// PermissionInvoke guards calls to a Function's public endpoint in IAM
	// mode (ADR-0111). workload-auth checks it, and so does InvokeFunction
	// (ADR-0113).
	PermissionInvoke = "function.functions.invoke"
)

// InvokerRoleName is the predefined role that may call a Function's endpoint
// and do nothing else (ADR-0111).
const InvokerRoleName = "function.invoker"

// ReadPermissionKeys only view state.
var ReadPermissionKeys = []string{PermissionFunctionsRead, PermissionVersionsRead}

// WritePermissionKeys create, modify or delete state, or read the source code.
var WritePermissionKeys = []string{PermissionFunctionsCreate, PermissionFunctionsUpdate, PermissionFunctionsDelete, PermissionVersionsCreate, PermissionVersionsUpdate, PermissionSourceRead}

// AllPermissionKeys lists the keys a FunctionService RPC passes to
// requirePermission (reads, writes, then invoke), for cmd/iam-admin's
// seed-iam-permissions.
var AllPermissionKeys = append(append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...), PermissionInvoke)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes and
// invoke at tier=writer. function.deployed/failed come from the Orchestrator, so
// their fan-out key is application.PermissionOrchestratorNotificationsReceive.
var PermissionSpecs = append(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	append(rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter),
		rbac.PermissionSpec{Key: PermissionInvoke, Tier: rbac.TierWriter})...,
)

// PredefinedRoleSpecs: the invoker role carries only function.functions.invoke, so a
// principal holding it can call the endpoint but cannot read or change anything.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{Name: InvokerRoleName, PermissionKeys: []string{PermissionInvoke}},
}
