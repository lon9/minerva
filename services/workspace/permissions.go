// Package workspace implements Workspace Service (docs/design/workspace-design.md, ADR-0161): the
// API over the Workspace CRD and the commands and files that go into its Pod through Kubernetes
// exec. The Orchestrator's WorkspaceReconciler makes the Pod. There is no database.
package workspace

import (
	"slices"

	"github.com/lon9/minerva/pkg/rbac"
)

// Workspace Service's permission_keys (workspace-design.md ch.6).
const (
	PermissionRead   = "workspace.workspaces.read"
	PermissionCreate = "workspace.workspaces.create"
	PermissionDelete = "workspace.workspaces.delete"
	// PermissionExec runs commands and reads and writes files.
	PermissionExec = "workspace.workspaces.exec"
	// PermissionUseInternet is needed, on top of create, for a workspace with egress.
	PermissionUseInternet = "workspace.workspaces.useInternet"
	// PermissionMountVolume is needed, on top of create, to show a Volume in a workspace
	// (ADR-0176 decision 7): a writable shared area is a hole in the isolation.
	PermissionMountVolume = "workspace.workspaces.mountVolume"
	// PermissionUseApplication is needed, on top of create, to let a workspace reach Applications
	// of its Environment (ADR-0174 decision 5): a sideways move, kept apart from useInternet.
	PermissionUseApplication = "workspace.workspaces.useApplication"
)

const (
	// OperatorRole is the predefined role for whoever works in workspaces. It has no internet.
	OperatorRole = "workspace.operator"
	// InternetRole adds workspaces with internet egress to a principal that can create them.
	InternetRole = "workspace.internetUser"
)

// ReadPermissionKeys only view state.
var ReadPermissionKeys = []string{PermissionRead}

// AdminPermissionKeys run code in the project, so no basic role below admin carries them
// (ADR-0155 decision 5): grant OperatorRole and InternetRole instead.
var AdminPermissionKeys = []string{PermissionCreate, PermissionExec, PermissionUseInternet, PermissionMountVolume, PermissionUseApplication}

// AllPermissionKeys lists every key a WorkspaceService RPC checks.
var AllPermissionKeys = slices.Concat(ReadPermissionKeys, []string{PermissionDelete}, AdminPermissionKeys)

// PermissionSpecs is the catalog declaration. Delete stays at writer: it only takes away.
var PermissionSpecs = slices.Concat(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	rbac.PermissionSpecsAtTier([]string{PermissionDelete}, rbac.TierWriter),
	rbac.PermissionSpecsAtTier(AdminPermissionKeys, rbac.TierAdmin),
)

// PredefinedRoleSpecs are the roles DescribeCatalog registers.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{Name: OperatorRole, PermissionKeys: []string{PermissionRead, PermissionCreate, PermissionDelete, PermissionExec}},
	{Name: InternetRole, PermissionKeys: []string{PermissionUseInternet}},
}
