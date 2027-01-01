package build

import "github.com/lon9/minerva/pkg/rbac"

// Build Service's permission_keys (docs/design/application-execution-design.md 6章).
// They reach IAM's shared catalog through ServiceOperatorService.
// DescribeCatalog (ADR-0029); each key's tier decides which basic roles carry it.
const (
	PermissionBuildsRead = "build.builds.read"
	// PermissionBuildsCreate guards TriggerBuild and the source upload before it.
	PermissionBuildsCreate = "build.builds.create"
	PermissionBuildsCancel = "build.builds.cancel"

	// PermissionNotificationsReceive is the notification-only permission_key
	// notification-worker's PROJECT-scope fan-out checks to decide who receives
	// build.succeeded / build.failed (build_notify.go). tier=reader: anyone who
	// can see Builds should hear how they ended. No RPC passes it to a
	// permission guard; it exists only so IAM's catalog learns it.
	PermissionNotificationsReceive = "build.notifications.receive"
)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = []rbac.PermissionSpec{
	{Key: PermissionBuildsRead, Tier: rbac.TierReader},
	{Key: PermissionNotificationsReceive, Tier: rbac.TierReader},
	{Key: PermissionBuildsCreate, Tier: rbac.TierWriter},
	{Key: PermissionBuildsCancel, Tier: rbac.TierWriter},
}
