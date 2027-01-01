package project

import "github.com/lon9/minerva/pkg/rbac"

// Project Service's own permission_keys (docs/todo/project-service-implementation-todo.md's
// "known gap": GetProject/DeleteProject/CreateEnvironment/ListEnvironments/
// DeleteEnvironment called no CheckPermission at all, so any authenticated
// caller could act on any Project regardless of RoleBinding). These are
// registered into IAM's shared permission catalog via
// ServiceOperatorService.DescribeCatalog (PermissionSpecs below) - IAM pulls
// this catalog itself via InitializeServiceCatalog (ADR-0029) rather than
// cmd/iam-admin importing this package, and each key's tier (not a
// hand-maintained per-role list) determines which basic roles carry it.
//
// CreateProject and ListProjects are deliberately excluded:
//   - CreateProject grants the creator Admin via ADR-0025's self-granting
//     GrantProjectAdminRole, which by construction runs before any
//     RoleBinding (and therefore any permission) can exist for the new
//     project_id - there is nothing to check yet.
//   - ListProjects is unfiltered by design (project-service-design.md 5章,
//     8章: "全件返却、UI側でIAMのCheckPermissionエラーに委ねる" - the caller
//     sees every Project and IAM's CheckPermission is the enforcement point
//     for any operation performed on one of them).
//
// Environment has no permission scope of its own (design doc 1章: "Project
// の権限がそのままEnvironmentにも及ぶ"), so its keys are still granted
// per-Project like Project's own - there is no separate "environment
// project" to scope them to.
const (
	// PermissionProjectRead/Delete name the "project" resource explicitly
	// (rather than collapsing to "project.read") so the key stays a fixed
	// service.resource.action triple, matching GCP IAM's convention
	// (docs/design/iam-service-design.md 9.1節) even though service and resource
	// share the same word here.
	PermissionProjectRead   = "project.projects.read"
	PermissionProjectDelete = "project.projects.delete"
	PermissionProjectUpdate = "project.projects.update"

	PermissionEnvironmentCreate = "project.environments.create"
	PermissionEnvironmentRead   = "project.environments.read"
	PermissionEnvironmentDelete = "project.environments.delete"
	PermissionEnvironmentUpdate = "project.environments.update"

	// Task permissions (ADR-0157). Closing a Task, and creating an Environment a
	// Task owns, also need PermissionEnvironmentDelete.
	PermissionTaskCreate = "project.tasks.create"
	PermissionTaskRead   = "project.tasks.read"
	PermissionTaskUpdate = "project.tasks.update"
	PermissionTaskDelete = "project.tasks.delete"

	// PermissionServiceEnable/Disable/Read back EnableService/DisableService/
	// ListEnabledServices (ADR-0030). Enable/Disable are writer-tier (a
	// project's Writer or Admin may toggle a service), Read is reader-tier.
	PermissionServiceEnable  = "project.services.enable"
	PermissionServiceDisable = "project.services.disable"
	PermissionServiceRead    = "project.services.read"
)

// PermissionProjectNotificationsReceive is the notification-only
// permission_key notification-service-design.md 4.2節 prescribes
// (<service>.notifications.receive at tier=reader): notification-worker's
// PROJECT-scoped fan-out checks it to decide who receives Project Service's
// own events (project.created/project.deleted - services/project/notification.go).
// It is deliberately excluded from ReadPermissionKeys/WritePermissionKeys/
// AllPermissionKeys above: unlike those, it is never passed to
// requirePermission by any RPC in this package, so it isn't one of "this
// service's own RPC guards" those slices enumerate - only PermissionSpecs
// (below) needs to carry it, for IAM's catalog to learn about it at all.
const PermissionProjectNotificationsReceive = "project.notifications.receive"

// ReadPermissionKeys are the permission_keys above that only view state.
var ReadPermissionKeys = []string{
	PermissionProjectRead,
	PermissionEnvironmentRead,
	PermissionServiceRead,
	PermissionTaskRead,
}

// WritePermissionKeys are the permission_keys above that create/modify/
// delete state.
var WritePermissionKeys = []string{
	PermissionProjectDelete,
	PermissionProjectUpdate,
	PermissionEnvironmentCreate,
	PermissionEnvironmentUpdate,
	PermissionEnvironmentDelete,
	PermissionServiceEnable,
	PermissionServiceDisable,
	PermissionTaskCreate,
	PermissionTaskUpdate,
	PermissionTaskDelete,
}

// AllPermissionKeys lists every permission_key above (ReadPermissionKeys
// then WritePermissionKeys).
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is Project Service's catalog declaration (ADR-0029):
// ReadPermissionKeys at tier=reader, WritePermissionKeys at tier=writer.
// ServiceOperatorService.DescribeCatalog (service_operator_server.go)
// returns this verbatim (translated to wire form) so IAM can register it
// via InitializeServiceCatalog without ever importing this package.
var PermissionSpecs = append(
	append(
		rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
		rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter)...,
	),
	rbac.PermissionSpec{Key: PermissionProjectNotificationsReceive, Tier: rbac.TierReader},
)

// PredefinedRoleSpecs curates Project Service's permission_keys into a
// narrower bundle than the reader/writer basic tiers give a principal: a
// role scoped to only toggling which services a Project has enabled
// (ADR-0030), without the rest of Project Service's writer-tier keys
// (ProjectDelete/ProjectUpdate/EnvironmentCreate/EnvironmentUpdate/
// EnvironmentDelete).
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{
		Name:           "project.services.operator",
		PermissionKeys: []string{PermissionServiceEnable, PermissionServiceDisable, PermissionServiceRead},
	},
	// project.environments.reader lets Application Service (a trusted system
	// service) confirm an environment exists under a project before it
	// ensures the Environment CRD (ADR-0059 Decision 2). It is self-granted
	// on OnProjectServiceEnabled and deliberately carries nothing else.
	{
		Name:           "project.environments.reader",
		PermissionKeys: []string{PermissionEnvironmentRead},
	},
	// project.projects.reader lets Routing Service (a trusted system service)
	// resolve a Project's workload cluster through GetProject (ADR-0097). It is
	// self-granted on OnProjectServiceEnabled and deliberately carries nothing else.
	{
		Name:           "project.projects.reader",
		PermissionKeys: []string{PermissionProjectRead},
	},
}
