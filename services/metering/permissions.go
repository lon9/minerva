package metering

import "github.com/lon9/minerva/pkg/rbac"

// PermissionUsageRead guards every MeteringService RPC (metering-service-design.md 7章). It is a
// reader-tier key: usage is a read-only view of what the Project consumed.
const PermissionUsageRead = "metering.usage.read"

// AllPermissionKeys lists the keys a MeteringService RPC passes to requirePermission. Only keys
// an RPC checks are declared, so no key is declared that nothing enforces.
var AllPermissionKeys = []string{PermissionUsageRead}

// PermissionSpecs is the catalog declaration, returned by ServiceOperatorService.DescribeCatalog
// (ADR-0029) so IAM's shared catalog carries the key.
var PermissionSpecs = rbac.PermissionSpecsAtTier(AllPermissionKeys, rbac.TierReader)
