package routing

import "github.com/lon9/minerva/pkg/rbac"

// Routing Service's permission_keys (docs/design/routing-service-design.md 6章). They
// reach IAM's shared catalog through ServiceOperatorService.DescribeCatalog
// (ADR-0029); each key's tier decides which basic roles carry it.
const (
	// PermissionCustomDomainCreate guards CreateCustomDomain and
	// VerifyCustomDomain: both start work (a claim, DNS lookups) on the caller's behalf.
	PermissionCustomDomainCreate = "routing.customdomains.create"
	PermissionCustomDomainRead   = "routing.customdomains.read"
	PermissionCustomDomainDelete = "routing.customdomains.delete"
	// PermissionCustomDomainUpdate guards UpdateCustomDomain, which changes only
	// the labels (ADR-0130 decision 16).
	PermissionCustomDomainUpdate = "routing.customdomains.update"
)

// ReadPermissionKeys only view state.
var ReadPermissionKeys = []string{PermissionCustomDomainRead}

// WritePermissionKeys create, modify or delete state.
var WritePermissionKeys = []string{PermissionCustomDomainCreate, PermissionCustomDomainUpdate, PermissionCustomDomainDelete}

// AllPermissionKeys lists every permission_key above (reads then writes), for
// cmd/iam-admin's seed-iam-permissions.
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = append(
	permissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	permissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter)...,
)

func permissionSpecsAtTier(keys []string, tier rbac.Tier) []rbac.PermissionSpec {
	specs := make([]rbac.PermissionSpec, len(keys))
	for i, key := range keys {
		specs[i] = rbac.PermissionSpec{Key: key, Tier: tier}
	}
	return specs
}
