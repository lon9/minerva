package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// IAM's own permission_keys (design doc 9): both the mutating RPCs that
// change who holds what within a project - the ones a privilege-escalation
// attacker would target (docs/todo/iam-implementation-todo.md "IAM Admin自身の
// RPCに認可チェックが一つも存在しない") - and the *Read keys covering every
// Get*/List* RPC that exposes a project's IAM resources (groups, custom
// roles, role bindings, service accounts). Each is registered via
// RegisterPermission at tier=admin (ADR-0029): IAM's own management RPCs
// must stay Admin-only, since granting e.g. iam.rolebindings.create to
// Writer/Reader would let that principal bind themselves (or anyone) to
// Admin directly, defeating the guard this permission_key exists to
// enforce.
//
// GetRole/ListRoles stay ungated for basic/predefined (global, ProjectID
// nil) roles and an unscoped ListRoles call - that data carries no Tenant
// Project secrets. RegisterPermission/RegisterPredefinedRole (the catalog
// itself) and the read-only User RPCs remain a separate, still-open
// concern: see docs/todo/iam-implementation-todo.md.
const (
	iamServiceName = "iam"

	PermissionRoleBindingCreate = "iam.rolebindings.create"
	PermissionRoleBindingDelete = "iam.rolebindings.delete"
	PermissionRoleBindingRead   = "iam.rolebindings.read"

	PermissionGroupCreate = "iam.groups.create"
	PermissionGroupDelete = "iam.groups.delete"
	PermissionGroupRead   = "iam.groups.read"

	// PermissionGroupMemberCreate/Delete name the resource "groupmember" (not
	// "group.member") so the key stays a fixed service.resource.action
	// triple, matching GCP IAM's convention (docs/design/iam-service-design.md
	// 9.1節) instead of nesting a fourth segment under group.
	PermissionGroupMemberCreate = "iam.groupmembers.create"
	PermissionGroupMemberDelete = "iam.groupmembers.delete"

	PermissionRoleCreate = "iam.roles.create"
	PermissionRoleUpdate = "iam.roles.update"
	PermissionRoleDelete = "iam.roles.delete"
	PermissionRoleRead   = "iam.roles.read"

	PermissionServiceAccountCreate    = "iam.serviceaccounts.create"
	PermissionServiceAccountDelete    = "iam.serviceaccounts.delete"
	PermissionServiceAccountRotateKey = "iam.serviceaccounts.rotateKey"
	PermissionServiceAccountRead      = "iam.serviceaccounts.read"

	// "workloadidentitybinding" is one word, keeping the key a fixed
	// service.resource.action triple like iam.groupmembers.create.
	PermissionWorkloadIdentityBindingCreate = "iam.workloadidentitybindings.create"
	PermissionWorkloadIdentityBindingDelete = "iam.workloadidentitybindings.delete"
	PermissionWorkloadIdentityBindingRead   = "iam.workloadidentitybindings.read"
)

// AllPermissionKeys lists every permission_key above, in registration
// order.
var AllPermissionKeys = []string{
	PermissionRoleBindingCreate,
	PermissionRoleBindingDelete,
	PermissionRoleBindingRead,
	PermissionGroupCreate,
	PermissionGroupDelete,
	PermissionGroupMemberCreate,
	PermissionGroupMemberDelete,
	PermissionGroupRead,
	PermissionRoleCreate,
	PermissionRoleUpdate,
	PermissionRoleDelete,
	PermissionRoleRead,
	PermissionServiceAccountCreate,
	PermissionServiceAccountDelete,
	PermissionServiceAccountRotateKey,
	PermissionServiceAccountRead,
	PermissionWorkloadIdentityBindingCreate,
	PermissionWorkloadIdentityBindingDelete,
	PermissionWorkloadIdentityBindingRead,
}

// PermissionIAMNotificationsReceive is the notification-only permission_key
// notification-service-design.md 4.2節 prescribes (<service>.notifications.receive),
// mirroring services/project's PermissionProjectNotificationsReceive - but
// registered at tier=admin rather than project's tier=reader (2026-09-24
// decision): IAM's own PROJECT-scoped events (access_request.created,
// service_account.key_rotated/deleted, notification_events.go) should reach
// only Owner/Admin-tier role holders, the people who can actually act on
// them, not every project viewer a tier=reader key would include. It is
// deliberately excluded from AllPermissionKeys: like
// project.notifications.receive, it is never passed to requirePermission by
// any RPC in this package - only PermissionSpecs (below) needs to carry it,
// for IAM's catalog to learn about it at all.
const PermissionIAMNotificationsReceive = "iam.notifications.receive"

// PermissionSpecs is IAM's own catalog declaration (ADR-0029's standardized
// per-service shape): every key in AllPermissionKeys at tier=admin, plus the
// notification-only key above (also tier=admin). Unlike every other service,
// IAM never needs to serve this over ServiceOperatorService.DescribeCatalog
// to itself - SeedIAMPermissions registers it in-process directly.
var PermissionSpecs = append(
	rbac.PermissionSpecsAtTier(AllPermissionKeys, rbac.TierAdmin),
	rbac.PermissionSpec{Key: PermissionIAMNotificationsReceive, Tier: rbac.TierAdmin},
)

// PredefinedRoleSpecs curates IAM's own permission_keys (all of them
// tier=admin above) into narrower, per-function bundles - the middle ground
// between the "strategos" basic role (everything, every service) and a
// hand-assembled custom role that GCP's own IAM-specific predefined roles
// fill (roles/iam.securityAdmin, roles/iam.securityReviewer,
// roles/iam.serviceAccountAdmin, roles/iam.roleAdmin): a principal can be
// delegated e.g. group management without full IAM Admin. Registered by
// SeedIAMPermissions alongside PermissionSpecs.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{
		Name:           "iam.groups.admin",
		PermissionKeys: []string{PermissionGroupCreate, PermissionGroupDelete, PermissionGroupMemberCreate, PermissionGroupMemberDelete, PermissionGroupRead},
	},
	{
		Name:           "iam.rolebindings.admin",
		PermissionKeys: []string{PermissionRoleBindingCreate, PermissionRoleBindingDelete, PermissionRoleBindingRead},
	},
	{
		Name:           "iam.roles.admin",
		PermissionKeys: []string{PermissionRoleCreate, PermissionRoleUpdate, PermissionRoleDelete, PermissionRoleRead},
	},
	{
		// rotateKey hands out a ServiceAccount's client_secret and
		// workloadidentitybinding.create lets a workload act as one, so both
		// need every permission the account holds in its own Project
		// (requireCallerHoldsServiceAccount). Permissions another Project
		// granted to the account are not compared.
		Name:           "iam.serviceaccounts.admin",
		PermissionKeys: []string{PermissionServiceAccountCreate, PermissionServiceAccountDelete, PermissionServiceAccountRotateKey, PermissionServiceAccountRead, PermissionWorkloadIdentityBindingCreate, PermissionWorkloadIdentityBindingDelete, PermissionWorkloadIdentityBindingRead},
	},
	{
		// Mirrors GCP's roles/iam.securityReviewer: view-only across every
		// IAM resource, no mutating permission_key.
		Name:           "iam.security.reviewer",
		PermissionKeys: []string{PermissionRoleBindingRead, PermissionGroupRead, PermissionRoleRead, PermissionServiceAccountRead, PermissionWorkloadIdentityBindingRead},
	},
}

// basicRoleRegistrar is the subset of *CatalogService SeedIAMPermissions
// needs.
type basicRoleRegistrar interface {
	RegisterCatalog(ctx context.Context, service string, specs []rbac.PermissionSpec, predefinedRoles []rbac.PredefinedRoleSpec) error
	GetRoleByName(ctx context.Context, name string) (repo.Role, error)
}

// SeedIAMPermissions idempotently registers every permission_key in
// PermissionSpecs plus every bundle in PredefinedRoleSpecs (design doc 9's
// "デプロイパイプライン上の明示的なマイグレーション/シードジョブ" pattern -
// RegisterPermission is never called automatically at service startup) and
// returns the resulting
// "strategos" basic role (ADR-0028's migration-seeded role, renamed by a
// later ADR) for operational visibility only - cmd/project-admin no longer
// needs this id itself (ADR-0031's GrantProjectAdminRole resolves it
// server-side via catalog.GetRoleByName("strategos"), the same lookup this
// function uses below).
//
// This must run at least once in any environment before requirePermission's
// fail-closed CheckPermission guard will allow anyone, including a
// legitimate Admin, to call IAM Admin's mutating RPCs - otherwise every one
// of these permission_keys is unrecognized and every call is denied
// (docs/todo/iam-implementation-todo.md "IAM Admin自身のRPCに認可チェックが一つも
// 存在しない").
//
// Writer/Reader are populated as a side effect of RegisterPermission's
// per-call recompute (ADR-0029: CatalogService.recomputeBasicRolePermissions
// derives all three basic roles' permission sets from the full catalog's
// tiers every time any permission is (re-)registered), so this function no
// longer needs its own separate Writer/Reader registration step, nor an
// additionalReadPermissionKeys/additionalWritePermissionKeys parameter for
// other services' keys to ride along on - each service now registers its
// own catalog independently via InitializeServiceCatalog, in any order,
// without stepping on IAM's own registration here.
func SeedIAMPermissions(ctx context.Context, catalog basicRoleRegistrar) (repo.Role, error) {
	if err := catalog.RegisterCatalog(ctx, iamServiceName, PermissionSpecs, PredefinedRoleSpecs); err != nil {
		return repo.Role{}, fmt.Errorf("admin: seed iam permissions: %w", err)
	}
	adminRole, err := catalog.GetRoleByName(ctx, "strategos")
	if err != nil {
		return repo.Role{}, fmt.Errorf("admin: seed iam permissions: get admin role: %w", err)
	}
	return adminRole, nil
}
