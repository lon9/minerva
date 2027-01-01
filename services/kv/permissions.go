// Package kv implements KV Service (docs/design/kv-service-design.md): the gRPC surface over the
// KVStore CRD. The Orchestrator's KVStoreReconciler turns each KVStore into a Valkey Deployment;
// this package never touches Valkey itself. It does write the connection and server Secrets
// (pkg/kvsecret), as database-admin handles a Database's credentials.
package kv

import "github.com/lon9/minerva/pkg/rbac"

// KV Service's permission_keys. They reach IAM's shared catalog through
// ServiceOperatorService.DescribeCatalog (ADR-0029); each key's tier decides which basic roles
// carry it. Only the keys an RPC checks are declared.
const (
	PermissionCreate = "kv.stores.create"
	PermissionRead   = "kv.stores.read"
	PermissionUpdate = "kv.stores.update"
	// PermissionStop and PermissionStart are separate from PermissionUpdate so a role can
	// operate a KVStore without being able to change its spec.
	PermissionStop   = "kv.stores.stop"
	PermissionStart  = "kv.stores.start"
	PermissionDelete = "kv.stores.delete"
	// PermissionCredentialsRead guards ReadKVCredentials, the only RPC that returns the password.
	// It is a writer-tier key so the reader tier cannot read the password.
	PermissionCredentialsRead = "kv.credentials.read"
	// PermissionCredentialsRotate guards RotateKVCredentials, which empties the store.
	PermissionCredentialsRotate = "kv.credentials.rotate"
)

// ReadPermissionKeys only view state.
var ReadPermissionKeys = []string{PermissionRead}

// WritePermissionKeys create, modify or delete state.
var WritePermissionKeys = []string{PermissionCreate, PermissionUpdate, PermissionDelete, PermissionStop, PermissionStart, PermissionCredentialsRead, PermissionCredentialsRotate}

// AllPermissionKeys lists the keys a KVService RPC passes to requirePermission.
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = append(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter)...,
)
