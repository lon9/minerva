package release

import "github.com/lon9/minerva/pkg/rbac"

// Release Service's permission_keys (docs/design/application-execution-design.md 6章).
// They reach IAM's shared catalog through ServiceOperatorService.
// DescribeCatalog (ADR-0029); each key's tier decides which basic roles carry it.
const (
	PermissionReleasesRead   = "release.releases.read"
	PermissionReleasesCreate = "release.releases.create"
	// PermissionReleasesUpdate guards PromoteRelease and RollbackRelease.
	PermissionReleasesUpdate = "release.releases.update"
)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = []rbac.PermissionSpec{
	{Key: PermissionReleasesRead, Tier: rbac.TierReader},
	{Key: PermissionReleasesCreate, Tier: rbac.TierWriter},
	{Key: PermissionReleasesUpdate, Tier: rbac.TierWriter},
}
