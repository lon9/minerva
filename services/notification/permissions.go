package notification

import "github.com/lon9/minerva/pkg/rbac"

// PermissionNotificationsReceive is Notification Service's own
// "<service>.notifications.receive" permission_key
// (notification-service-design.md 4.2節, mirrors
// services/project.PermissionProjectNotificationsReceive). Every other
// source service registers this key for itself; Notification Service never
// needed one because it never authored events of its own - only ingested
// other services' events (service_operator_server.go's former
// DescribeCatalog doc comment). SendNotification makes Notification Service
// a source too (source_service "notification", cmd/notification-admin's
// platformevents.SenderConfig), so it now registers this key exactly the
// same way, at tier=reader so every project member with any RoleBinding
// receives an Operator-authored PROJECT-scope notification without a
// per-project grant step.
const PermissionNotificationsReceive = "notification.notifications.receive"

// Permissions guarding a Project's notification destinations (ADR-0135
// Decision 3). Changing one writes a webhook secret, so that is writer tier;
// reading shows only the host and a fingerprint.
const (
	PermissionDestinationsCreate = "notification.destinations.create"
	// PermissionDestinationsUpdate also guards TestDestination.
	PermissionDestinationsUpdate = "notification.destinations.update"
	PermissionDestinationsDelete = "notification.destinations.delete"
	PermissionDestinationsRead   = "notification.destinations.read"
)

// PermissionSpecs is Notification Service's catalog declaration (ADR-0029),
// returned verbatim (translated to wire form) by
// ServiceOperatorServer.DescribeCatalog.
var PermissionSpecs = []rbac.PermissionSpec{
	{Key: PermissionNotificationsReceive, Tier: rbac.TierReader},
	{Key: PermissionDestinationsCreate, Tier: rbac.TierWriter},
	{Key: PermissionDestinationsUpdate, Tier: rbac.TierWriter},
	{Key: PermissionDestinationsDelete, Tier: rbac.TierWriter},
	{Key: PermissionDestinationsRead, Tier: rbac.TierReader},
}
