package ai

import "github.com/lon9/minerva/pkg/rbac"

// AI Service's permission_keys (docs/design/ai-service-design.md 5). They reach IAM's
// shared catalog through ServiceOperatorService.DescribeCatalog (ADR-0029);
// each key's tier decides which basic roles carry it.
const (
	// The credentials.* keys guard the BYOK API key. They are tier=admin, so only
	// the admin basic role carries them; a custom role must not include them.
	PermissionCredentialsRead   = "ai.credentials.read"
	PermissionCredentialsCreate = "ai.credentials.create"
	// PermissionCredentialsUpdate also guards enabling and verifying a credential.
	PermissionCredentialsUpdate = "ai.credentials.update"
	PermissionCredentialsDelete = "ai.credentials.delete"
	// PermissionUse runs an AI feature (AnalyzeFailure, chat). It spends the
	// credential's budget, so it is a write; the organization key needs no
	// organization permission to be used.
	PermissionUse = "ai.models.use"
	// PermissionUsageRead views token usage.
	PermissionUsageRead = "ai.usage.read"
)

// AllPermissionKeys lists every permission_key above, for cmd/iam-admin's
// seed-iam-permissions.
var AllPermissionKeys = []string{
	PermissionCredentialsRead, PermissionCredentialsCreate, PermissionCredentialsUpdate, PermissionCredentialsDelete,
	PermissionUse, PermissionUsageRead,
}

// PermissionSpecs is the catalog declaration.
var PermissionSpecs = []rbac.PermissionSpec{
	{Key: PermissionCredentialsRead, Tier: rbac.TierAdmin},
	{Key: PermissionCredentialsCreate, Tier: rbac.TierAdmin},
	{Key: PermissionCredentialsUpdate, Tier: rbac.TierAdmin},
	{Key: PermissionCredentialsDelete, Tier: rbac.TierAdmin},
	{Key: PermissionUse, Tier: rbac.TierWriter},
	{Key: PermissionUsageRead, Tier: rbac.TierReader},
}
