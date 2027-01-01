// Package secret implements Secret Service (docs/design/secret-service-design.md,
// ADR-0153): tenant secrets with immutable versions, stored in Postgres sealed
// with pkg/secretbox. Only AccessSecretVersion returns a value.
package secret

import (
	"slices"

	"github.com/lon9/minerva/pkg/rbac"
)

// Secret Service's permission_keys (design doc 4). They reach IAM's catalog
// through ServiceOperatorService.DescribeCatalog (ADR-0029). Permissions are per
// Project: there is no per-secret restriction.
const (
	PermissionSecretsRead   = "secret.secrets.read"
	PermissionSecretsCreate = "secret.secrets.create"
	PermissionSecretsUpdate = "secret.secrets.update"
	// PermissionSecretsDelete also guards RestoreSecret.
	PermissionSecretsDelete   = "secret.secrets.delete"
	PermissionVersionsCreate  = "secret.versions.create"
	PermissionVersionsUpdate  = "secret.versions.update"
	PermissionVersionsDestroy = "secret.versions.destroy"
	// PermissionVersionsAccess reads values. It is admin tier, so only Owners
	// (strategos) hold it through a basic role; workloads get it from
	// AccessorRole (ADR-0153 Decision 5).
	PermissionVersionsAccess = "secret.versions.access"
)

// AccessorRole is the predefined role for workloads: it reads values and
// nothing else.
const AccessorRole = "secret.accessor"

// ReadPermissionKeys view metadata only.
var ReadPermissionKeys = []string{PermissionSecretsRead}

// WritePermissionKeys change secrets without being able to read them.
var WritePermissionKeys = []string{
	PermissionSecretsCreate, PermissionSecretsUpdate, PermissionSecretsDelete,
	PermissionVersionsCreate, PermissionVersionsUpdate, PermissionVersionsDestroy,
}

// AllPermissionKeys lists every key a SecretService RPC checks.
var AllPermissionKeys = slices.Concat(ReadPermissionKeys, WritePermissionKeys, []string{PermissionVersionsAccess})

// PermissionSpecs is the catalog declaration.
var PermissionSpecs = slices.Concat(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter),
	rbac.PermissionSpecsAtTier([]string{PermissionVersionsAccess}, rbac.TierAdmin),
)

// PredefinedRoleSpecs are the roles DescribeCatalog registers.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{Name: AccessorRole, PermissionKeys: []string{PermissionVersionsAccess}},
}
