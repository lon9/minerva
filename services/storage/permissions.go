package storage

import "github.com/lon9/minerva/pkg/rbac"

// Storage Service's permission_keys (docs/design/storage-service-design.md 4章). They
// reach IAM's shared catalog through ServiceOperatorService.DescribeCatalog
// (ADR-0029); each key's tier decides which basic roles carry it. Data-plane
// delete/overwrite is a separate key from write (ADR-0051 Decision 3).
const (
	PermissionBucketsRead   = "storage.buckets.read"
	PermissionBucketsCreate = "storage.buckets.create"
	// PermissionBucketsUpdate also guards RestoreBucket.
	PermissionBucketsUpdate = "storage.buckets.update"
	PermissionBucketsDelete = "storage.buckets.delete"
	PermissionDataRead      = "storage.data.read"
	PermissionDataWrite     = "storage.data.write"
	PermissionDataDelete    = "storage.data.delete"
	// PermissionObjectsRead/Write open PutObject, GetObject and ListObjects
	// (ADR-0167), which also require the matching storage.data.* key.
	PermissionObjectsRead  = "storage.objects.read"
	PermissionObjectsWrite = "storage.objects.write"
)

// PermissionNotificationsReceive is the notification-only permission_key
// notification-service-design.md 4.2節 prescribes: notification-worker's
// PROJECT-scoped fan-out checks it to decide who receives Storage's events
// (notification.go). tier=writer, not reader: the recipients worth notifying
// are those who can act on a bucket.delete_requested (RestoreBucket needs
// storage.buckets.update). Deliberately excluded from AllPermissionKeys - no
// RPC passes it to requirePermission - so only PermissionSpecs carries it,
// for IAM's catalog to learn about it.
const PermissionNotificationsReceive = "storage.notifications.receive"

// ReadPermissionKeys only view state or grant read access.
var ReadPermissionKeys = []string{PermissionBucketsRead, PermissionDataRead, PermissionObjectsRead}

// WritePermissionKeys create, modify or delete state.
var WritePermissionKeys = []string{PermissionBucketsCreate, PermissionBucketsUpdate, PermissionBucketsDelete, PermissionDataWrite, PermissionDataDelete, PermissionObjectsWrite}

// AllPermissionKeys lists every permission_key above (reads then writes), for
// cmd/iam-admin's seed-iam-permissions.
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = append(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	append(rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter),
		rbac.PermissionSpec{Key: PermissionNotificationsReceive, Tier: rbac.TierWriter})...,
)

// DataWriterRoleName is the write-only predefined role (ADR-0051 Decision 2).
// Audit Log Service's archive path is meant to self-grant it (not wired yet;
// see ADR-0098 for the intended grant RPC); tenants may use it as an ordinary
// role.
const DataWriterRoleName = "storage.data.writer"

// BucketReaderRoleName is the read-only-metadata predefined role: it carries
// storage.buckets.read and no data-plane permission. Audit Log Service binds it
// to itself so it can confirm an archive bucket exists (GetBucket) without
// being able to read, write or delete any object.
const BucketReaderRoleName = "storage.buckets.reader"

// PredefinedRoleSpecs: the writer role carries only storage.data.write, so a
// principal holding it cannot delete or overwrite data; the bucket reader role
// carries only storage.buckets.read.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{Name: DataWriterRoleName, PermissionKeys: []string{PermissionDataWrite}},
	{Name: BucketReaderRoleName, PermissionKeys: []string{PermissionBucketsRead}},
}
