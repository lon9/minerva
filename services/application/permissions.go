package application

import "github.com/lon9/minerva/pkg/rbac"

// Application Service's permission_keys (docs/design/application-execution-design.md
// 6章). They reach IAM's shared catalog through ServiceOperatorService.
// DescribeCatalog (ADR-0029); each key's tier decides which basic roles carry it.
const (
	PermissionApplicationsRead   = "application.applications.read"
	PermissionApplicationsCreate = "application.applications.create"
	// PermissionApplicationsUpdate also guards suspending, resuming, rotating the
	// webhook secret and setting auto-activate.
	PermissionApplicationsUpdate = "application.applications.update"
	PermissionApplicationsDelete = "application.applications.delete"

	// Job permissions guard JobService, which application-admin also serves (ADR-0085).
	PermissionJobsRead   = "application.jobs.read"
	PermissionJobsCreate = "application.jobs.create"
	PermissionJobsUpdate = "application.jobs.update"
	PermissionJobsRun    = "application.jobs.run"
	PermissionJobsDelete = "application.jobs.delete"

	// Volume permissions guard VolumeService (ADR-0176). Mount is checked by Create/UpdateApplication
	// and Create/UpdateJob when the request carries volumes: attaching a Volume to a workload
	// exposes its data to that workload's code, which is more than being able to create the Volume.
	PermissionVolumesRead   = "application.volumes.read"
	PermissionVolumesCreate = "application.volumes.create"
	PermissionVolumesUpdate = "application.volumes.update"
	PermissionVolumesDelete = "application.volumes.delete"
	PermissionVolumesMount  = "application.volumes.mount"

	// Git credential permissions guard GitCredentialService (ADR-0121), including
	// linking and unlinking a GitHub App installation.
	PermissionGitCredentialsRead   = "application.gitcredentials.read"
	PermissionGitCredentialsCreate = "application.gitcredentials.create"
	PermissionGitCredentialsDelete = "application.gitcredentials.delete"

	// PermissionInvoke guards calls to an Application's public endpoint in IAM
	// mode (ADR-0122). workload-auth checks it; no RPC does, so it is in
	// PermissionSpecs but not in AllPermissionKeys.
	PermissionInvoke = "application.applications.invoke"

	// PermissionOrchestratorNotificationsReceive only decides who receives the events the
	// Orchestrator publishes: release.rollout_*, function.deployed/failed and database.*.
	// notification-worker's PROJECT-scope fan-out derives the key from the authenticated sender
	// (<source_service>.notifications.receive, notification-service-design.md 4.2節), and that
	// sender is "orchestrator" for all of them, so this one key covers every workload kind. It is
	// writer-tier: those who can change workloads are those worth notifying. No RPC checks it, so
	// it is in PermissionSpecs but not in AllPermissionKeys.
	PermissionOrchestratorNotificationsReceive = "orchestrator.notifications.receive"
)

// InvokerRoleName is the predefined role that may call an Application's
// endpoint and do nothing else (ADR-0122).
const InvokerRoleName = "application.invoker"

// ReadPermissionKeys only view state.
var ReadPermissionKeys = []string{PermissionApplicationsRead, PermissionJobsRead, PermissionVolumesRead, PermissionGitCredentialsRead}

// WritePermissionKeys create, modify or delete state.
var WritePermissionKeys = []string{
	PermissionApplicationsCreate, PermissionApplicationsUpdate, PermissionApplicationsDelete,
	PermissionJobsCreate, PermissionJobsUpdate, PermissionJobsRun, PermissionJobsDelete,
	PermissionVolumesCreate, PermissionVolumesUpdate, PermissionVolumesDelete, PermissionVolumesMount,
	PermissionGitCredentialsCreate, PermissionGitCredentialsDelete,
}

// AllPermissionKeys lists every permission_key above (reads then writes), for
// cmd/iam-admin's seed-iam-permissions.
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes and the
// notification-only key at tier=writer.
var PermissionSpecs = append(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	append(rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter),
		rbac.PermissionSpec{Key: PermissionOrchestratorNotificationsReceive, Tier: rbac.TierWriter},
		rbac.PermissionSpec{Key: PermissionInvoke, Tier: rbac.TierWriter})...,
)

// PredefinedRoleSpecs: the invoker role carries only application.applications.invoke, so a
// principal holding it can call the endpoint but cannot read or change anything.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{Name: InvokerRoleName, PermissionKeys: []string{PermissionInvoke}},
}
