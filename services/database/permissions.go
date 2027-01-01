// Package database implements Database Service (docs/design/database-service-design.md): the gRPC
// surface over the Database CRD. The Orchestrator's DatabaseReconciler turns each Database
// into a CloudNativePG Cluster; this package never touches Postgres or CNPG itself.
package database

import "github.com/lon9/minerva/pkg/rbac"

// Database Service's permission_keys (docs/design/database-service-design.md 5.1). They reach IAM's
// shared catalog through ServiceOperatorService.DescribeCatalog (ADR-0029); each key's tier
// decides which basic roles carry it.
//
// Only the keys an RPC checks are declared, so no key is declared that nothing enforces.
const (
	PermissionCreate = "database.databases.create"
	PermissionRead   = "database.databases.read"
	// PermissionUpdate guards UpdateDatabase, which changes the Database's spec.
	PermissionUpdate = "database.databases.update"
	// PermissionStop, PermissionStart and PermissionBackupsCreate guard StopDatabase,
	// StartDatabase and TriggerBackup. They are separate from PermissionUpdate so a role can
	// operate a Database (stop it, start it, take a backup) without being able to change its spec.
	PermissionStop          = "database.databases.stop"
	PermissionStart         = "database.databases.start"
	PermissionBackupsCreate = "database.backups.create"
	PermissionDelete        = "database.databases.delete"
	// PermissionCredentialsRead guards ReadDatabaseCredentials, the only RPC that returns the
	// password. It is a writer-tier key: reading the password is as powerful as writing data.
	PermissionCredentialsRead = "database.credentials.read"
	// PermissionCredentialsRotate guards RotateDatabaseCredentials.
	PermissionCredentialsRotate = "database.credentials.rotate"
	// PermissionRestore is asked for in addition to PermissionCreate when CreateDatabase names a
	// restore_from: the new Database's owner gets a copy of the source's data. It is a
	// writer-tier key for that reason.
	PermissionRestore = "database.databases.restore"
)

// ReadPermissionKeys only view state.
var ReadPermissionKeys = []string{PermissionRead}

// WritePermissionKeys create, modify or delete state.
var WritePermissionKeys = []string{PermissionCreate, PermissionUpdate, PermissionDelete, PermissionStop, PermissionStart, PermissionBackupsCreate, PermissionCredentialsRead, PermissionCredentialsRotate, PermissionRestore}

// AllPermissionKeys lists the keys a DatabaseService RPC passes to requirePermission.
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = append(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter)...,
)
