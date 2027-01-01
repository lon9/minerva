package config

import "github.com/lon9/minerva/pkg/rbac"

// Config Service's permission_keys (docs/design/application-execution-design.md 3.5節,
// ADR-0078). They reach IAM's shared catalog through ServiceOperatorService.
// DescribeCatalog (ADR-0029); each key's tier decides which basic roles carry it.
// There is deliberately no key that reads secret values: no RPC returns them.
const (
	PermissionConfigsRead   = "config.configs.read"
	PermissionConfigsCreate = "config.configs.create"
	PermissionConfigsDelete = "config.configs.delete"
)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes and
// deletes at tier=writer.
var PermissionSpecs = []rbac.PermissionSpec{
	{Key: PermissionConfigsRead, Tier: rbac.TierReader},
	{Key: PermissionConfigsCreate, Tier: rbac.TierWriter},
	{Key: PermissionConfigsDelete, Tier: rbac.TierWriter},
}
