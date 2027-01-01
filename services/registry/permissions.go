package registry

import "github.com/lon9/minerva/pkg/rbac"

// Container Registry's permission_keys (docs/design/container-registry-design.md 4章).
// They reach IAM's shared catalog through ServiceOperatorService.DescribeCatalog
// (ADR-0029); each key's tier decides which basic roles carry it. Delete is a
// separate key from write and is never placed in a docker token: it is only
// reachable through registry-admin's gRPC, behind CheckPermission.
const (
	PermissionRepositoriesRead   = "registry.repositories.read"
	PermissionRepositoriesWrite  = "registry.repositories.write"
	PermissionRepositoriesDelete = "registry.repositories.delete"
)

// ReadPermissionKeys only view state or allow docker pull.
var ReadPermissionKeys = []string{PermissionRepositoriesRead}

// WritePermissionKeys create or delete state (docker push, DeleteRepository/Tag).
var WritePermissionKeys = []string{PermissionRepositoriesWrite, PermissionRepositoriesDelete}

// AllPermissionKeys lists every permission_key above (reads then writes).
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = append(
	rbac.PermissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	rbac.PermissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter)...,
)

// PublisherRoleName is the predefined role for pushing images: write plus read,
// because zot treats the HEAD checks inside a push as pull (verified against a
// real zot, 2026-10-03). It has no delete. Build's push credential takes its
// permission from it (design 4章); tenants may use it as an ordinary role.
const PublisherRoleName = "registry.repositories.publisher"

// TagCleanerRoleName is the delete-only predefined role. build-controller holds
// it to DeleteTag the tag a Build pushed once the Build is deleted. It is kept
// out of the publisher role so that role never carries delete for tenants either.
const TagCleanerRoleName = "registry.repositories.tagCleaner"

// PullerRoleName is the read-only predefined role registry-admin binds to a
// Project's own Project agent when the Project enables the registry (ADR-0132),
// so the kubelet can pull that Project's images. Another Project's owner may bind
// it to a different Project's agent to share images.
const PullerRoleName = "registry.repositories.puller"

// PredefinedRoleSpecs: the publisher carries registry.repositories.read and
// .write (pull+push, no delete); the tagCleaner only registry.repositories.delete.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{Name: PublisherRoleName, PermissionKeys: []string{PermissionRepositoriesRead, PermissionRepositoriesWrite}},
	{Name: TagCleanerRoleName, PermissionKeys: []string{PermissionRepositoriesDelete}},
	{Name: PullerRoleName, PermissionKeys: []string{PermissionRepositoriesRead}},
}
