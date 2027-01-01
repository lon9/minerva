// Package manifest implements the manifest service (ADR-0179): it plans and
// applies declarative manifests (ADR-0130) for the Web Console and MCP
// clients. It holds no state and no rights of its own over resources: every
// read and write is made with the caller's own token, so each service
// authorises the caller as usual.
package manifest

import "github.com/lon9/minerva/pkg/rbac"

// PermissionApply lets a principal call PlanManifest and ApplyManifest. It
// grants nothing about the resources a manifest declares.
const PermissionApply = "manifest.manifests.apply"

// Permissions on the templates of a Project. Applying one needs
// PermissionTemplateRead besides PermissionApply.
const (
	PermissionTemplateRead   = "manifest.templates.read"
	PermissionTemplateCreate = "manifest.templates.create" // also adds a version
	PermissionTemplateDelete = "manifest.templates.delete"
)

// PermissionSpecs is the catalog declaration.
var PermissionSpecs = []rbac.PermissionSpec{
	{Key: PermissionApply, Tier: rbac.TierWriter},
	{Key: PermissionTemplateRead, Tier: rbac.TierReader},
	{Key: PermissionTemplateCreate, Tier: rbac.TierWriter},
	{Key: PermissionTemplateDelete, Tier: rbac.TierWriter},
}
