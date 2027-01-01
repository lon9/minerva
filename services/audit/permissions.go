package audit

import "github.com/lon9/minerva/pkg/rbac"

// AuditService's permission_keys (audit-log-design.md 5章). They are registered
// in IAM's permission catalog by IAM pulling PermissionSpecs through
// ServiceOperatorService.DescribeCatalog (ADR-0029), never by cmd/iam-admin
// importing this package.
//
// There is deliberately no audit.events.write: recording is authenticated by
// service-to-service identity (3.1節), and no archive permission exists
// (ADR-0051).
const (
	// PermissionAuditRead guards ListAuditEvents and GetAuditEvent (reader
	// tier). Named audit.events.read (not audit.read) to keep every
	// permission_key a fixed service.resource.action triple, matching GCP
	// IAM's convention (docs/design/iam-service-design.md 9.1節): the resource is
	// the audit event itself.
	PermissionAuditRead = "audit.events.read"

	// These guard GetRetentionPolicy and UpdateRetentionPolicy. Both are writer
	// tier: a reader of the Project does not see its retention settings.
	PermissionRetentionPolicyRead   = "audit.retentionpolicies.read"
	PermissionRetentionPolicyUpdate = "audit.retentionpolicies.update"
)

// PermissionSpecs is Audit Log Service's catalog declaration (ADR-0029): each
// key at the tier that decides which basic roles carry it.
// audit.events.read is reader-tier, so every project member who can read
// anything can read the audit log; the retention policy keys are writer-tier.
var PermissionSpecs = []rbac.PermissionSpec{
	{Key: PermissionAuditRead, Tier: rbac.TierReader},
	{Key: PermissionRetentionPolicyRead, Tier: rbac.TierWriter},
	{Key: PermissionRetentionPolicyUpdate, Tier: rbac.TierWriter},
}

// PredefinedRoleSpecs is empty on purpose: the keys are fully served by the
// reader/writer basic tiers, and the archive-writer role belongs to the storage
// service, which owns the write/delete permission split (ADR-0051).
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{}
