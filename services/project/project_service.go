// Package project implements Project Service's business logic
// (project-service-design.md): Project/Environment CRUD plus the Owner
// auto-grant on Project creation (ADR-0020).
package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/etag"
)

// projectRepo is the subset of *projectrepo.ProjectRepository Service
// needs.
type projectRepo interface {
	Create(ctx context.Context, name, createdBy, organizationID string) (projectrepo.Project, error)
	Get(ctx context.Context, id string) (projectrepo.Project, error)
	List(ctx context.Context, organizationIDs []string, pageSize int, pageToken string) ([]projectrepo.Project, string, error)
	UpdateName(ctx context.Context, id, name, expectedName string) (projectrepo.Project, error)
	Delete(ctx context.Context, id string) error
	RequestDeletion(ctx context.Context, id string, requestedAt time.Time) error
	Undelete(ctx context.Context, id string) error
	// MarkProvisioned and ListProvisioning back the REL-016 reconciler (provisioning.go).
	MarkProvisioned(ctx context.Context, id string) error
	ListProvisioning(ctx context.Context, createdBefore time.Time) ([]projectrepo.Project, error)
}

// organizationMembership is the subset of
// organizationv1connect.OrganizationPlatformAdminServiceClient
// (services/organization Phase 3, called through OrganizationMembershipClient)
// Service needs to enforce ADR-0058's mandatory Organization scope:
// CheckMembership guards CreateProject (Decision 4), and
// ListOrganizationIDsForPrincipal scopes ListProjects (Decision 5).
type organizationMembership interface {
	CheckMembership(ctx context.Context, organizationID, principalID string) (bool, error)
	ListOrganizationIDsForPrincipal(ctx context.Context, principalID string) ([]string, error)
}

// ErrInternalProject is returned by DeleteProject for InternalProjectID, which
// must outlive every tenant Project. connect_server.go maps it to
// CodeFailedPrecondition.
var ErrInternalProject = errors.New("project: the internal project cannot be deleted")

// ErrNotOrganizationMember is returned by CreateProject when the caller is
// not a member of the requested organization_id (ADR-0058 Decision 4).
// connect_server.go maps it to CodePermissionDenied.
var ErrNotOrganizationMember = errors.New("project: caller is not a member of the requested organization")

// OwnerRoleGranter grants ownerUserID the Owner role on projectID. It hides
// IAM Admin's CreateRoleBinding call - and the Client Credentials Grant
// authentication and ADR-0020 bootstrap condition it depends on - behind a
// single domain method, so Service's compensation logic (below) can be
// tested without any of that machinery.
type OwnerRoleGranter interface {
	GrantOwner(ctx context.Context, projectID, ownerUserID string) error
}

// InternalProjectID is the fixed id db/project/migrations/000003 seeds at
// migration time (ADR-0025 Decision 1) as the home for internal system
// ServiceAccounts. Unlike every other Project, it never goes through
// CreateProject, so EnableCoreServicesForInternalProject (ADR-0057) is the
// only way anything ever calls a CoreServiceEnabler for it.
const InternalProjectID = "00000000-0000-0000-0000-000000000000"

// CoreServiceEnabler notifies a mandatory, non-optional control-plane
// service that projectID was just created, so it can self-grant whatever
// RoleBinding it needs via IAM's GrantRoleToServiceGroup (ADR-0098)
// (ADR-0030's self-granting pattern). It is CreateProject's own call,
// distinct from the opt-in EnableService RPC (ServiceEnablementService,
// service_enablement_service.go): Notification Service is granted to every
// project at creation time and can never be individually disabled (user
// decision, 2026-09-24), so it carries no project_service_enablements row -
// unlike ServiceEnablementService.EnableService's target, a service behind
// CoreServiceEnabler has nothing for DisableService to ever delete.
type CoreServiceEnabler interface {
	NotifyProjectCreated(ctx context.Context, projectID string) error
}

// Service implements ProjectService's Project-resource RPCs.
type Service struct {
	projects      projectRepo
	owners        OwnerRoleGranter
	notifications CoreServiceEnabler
	organizations organizationMembership
	now           func() time.Time
}

// ServiceOption configures optional Service collaborators.
type ServiceOption func(*Service)

// WithClock replaces time.Now as the source of DeleteProject's request time.
func WithClock(now func() time.Time) ServiceOption {
	return func(s *Service) { s.now = now }
}

func NewService(projects projectRepo, owners OwnerRoleGranter, notifications CoreServiceEnabler, organizations organizationMembership, opts ...ServiceOption) *Service {
	s := &Service{projects: projects, owners: owners, notifications: notifications, organizations: organizations, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateProject verifies createdBy belongs to organizationID (ADR-0058
// Decision 4 - fail-closed per the 2026-09-25 追記: any CheckMembership
// error, an unreachable Organization Service included, denies rather than
// proceeding), creates a new Project row scoped to that Organization, grants
// its creator the Owner role (design doc 1章), then notifies Notification
// Service so it can self-grant its own trusted ServiceAccount the
// "iam.security.reviewer" RoleBinding this Project needs for PROJECT-scope
// fan-out (CoreServiceEnabler, replacing the former IamPlatformAdminService.
// ListRoleBindings/ListGroupMembers bypass). Either the Owner grant or the
// notify step failing compensates by deleting the just-created Project row
// (design doc 3章's "失敗時の扱い") rather than leaving a Project behind that
// is missing a mandatory grant - Project row creation and each grant cannot
// share a single DB transaction since they live in different
// services/databases.
func (s *Service) CreateProject(ctx context.Context, name, createdBy, organizationID string) (projectrepo.Project, error) {
	isMember, err := s.organizations.CheckMembership(ctx, organizationID, createdBy)
	if err != nil {
		return projectrepo.Project{}, fmt.Errorf("project: check organization membership: %w", err)
	}
	if !isMember {
		return projectrepo.Project{}, fmt.Errorf("%w: organization %s, principal %s", ErrNotOrganizationMember, organizationID, createdBy)
	}

	p, err := s.projects.Create(ctx, name, createdBy, organizationID)
	if err != nil {
		return projectrepo.Project{}, err
	}

	if err := s.owners.GrantOwner(ctx, p.ID, createdBy); err != nil {
		if delErr := s.projects.Delete(ctx, p.ID); delErr != nil {
			return projectrepo.Project{}, fmt.Errorf("project: grant owner for new project %s failed (%w) and compensating delete also failed: %w", p.ID, err, delErr)
		}
		return projectrepo.Project{}, fmt.Errorf("project: grant owner for new project %s: %w", p.ID, err)
	}

	if err := s.enableCoreServices(ctx, p.ID); err != nil {
		if delErr := s.projects.Delete(ctx, p.ID); delErr != nil {
			return projectrepo.Project{}, fmt.Errorf("project: notify notification service for new project %s failed (%w) and compensating delete also failed: %w", p.ID, err, delErr)
		}
		return projectrepo.Project{}, fmt.Errorf("project: notify notification service for new project %s: %w", p.ID, err)
	}
	// Every step ran. Failing to record that must not fail a working Project; the reconciler
	// repeats the idempotent steps and records it.
	if err := s.projects.MarkProvisioned(ctx, p.ID); err != nil {
		slog.WarnContext(ctx, "project: mark provisioned failed; the reconciler will retry", "project_id", p.ID, "error", err)
	}
	return p, nil
}

// enableCoreServices runs every wired CoreServiceEnabler (currently just
// notifications) against projectID - CreateProject's own step above, and
// EnableCoreServicesForInternalProject's whole job. Adding a second
// CoreServiceEnabler field to Service only needs a line added here to reach
// both callers.
func (s *Service) enableCoreServices(ctx context.Context, projectID string) error {
	return s.notifications.NotifyProjectCreated(ctx, projectID)
}

// EnableCoreServicesForInternalProject re-runs CreateProject's
// CoreServiceEnabler step against InternalProjectID (ADR-0057): the seeded
// internal Project never goes through CreateProject itself (ADR-0025
// Decision 1 - routing it through CreateProject would reintroduce the
// bootstrap ordering problem CreateProject's own caller-authentication
// depends on this Project resolving in the first place), so nothing else
// ever calls a CoreServiceEnabler for it. Unlike CreateProject, there is no
// Project row to create, no Owner to grant, and no compensating delete on
// failure - the internal Project already exists and must never be deleted
// by this path. Safe to call more than once: each CoreServiceEnabler's own
// grant call is idempotent (e.g. services/notification's
// OnProjectServiceEnabled treats an already-granted RoleBinding as
// success), so a repeat run (a newly added CoreServiceEnabler, an Operator
// re-running the trigger) converges rather than erroring.
func (s *Service) EnableCoreServicesForInternalProject(ctx context.Context) error {
	return s.enableCoreServices(ctx, InternalProjectID)
}

// UpdateProject renames an ACTIVE Project. Only the name is mutable:
// organization_id and cluster_id are fixed at creation (ADR-0058, ADR-0097).
// tag is the etag the caller read; see ProjectETag.
func (s *Service) UpdateProject(ctx context.Context, id, name, tag string) (projectrepo.Project, error) {
	current, err := s.projects.Get(ctx, id)
	if err != nil {
		return projectrepo.Project{}, err
	}
	if err := etag.Check(ProjectETag(current), tag); err != nil {
		return projectrepo.Project{}, err
	}
	return s.projects.UpdateName(ctx, id, name, current.Name)
}

// ProjectETag covers what UpdateProject can change. updated_at is not used: a
// lifecycle transition moves it without changing anything the caller can edit.
func ProjectETag(p projectrepo.Project) string {
	return etag.FromContent(p.Name)
}

func (s *Service) GetProject(ctx context.Context, id string) (projectrepo.Project, error) {
	return s.projects.Get(ctx, id)
}

// defaultProjectPageSize/maxProjectPageSize follow the same AIP-158
// fallback/clamp policy as services/iam/admin's clampPageSize: a proto3
// ListProjectsRequest with no page_size set decodes to 0, which would
// otherwise reach the repository's SQL `LIMIT $1` unclamped and return an
// empty page instead of a sensible default.
const (
	defaultProjectPageSize = 50
	maxProjectPageSize     = 200
)

func clampPageSize(pageSize, def, max int) int {
	return apipage.Clamp(pageSize, def, max)
}

// ListProjects returns the Projects belonging to any Organization callerID
// is a member of (ADR-0058 Decision 5, replacing the former "return every
// Project unconditionally" YAGNI placeholder - design doc 5章/8章). Resolving
// callerID's organization_ids is itself fail-closed (2026-09-25 追記): an
// error from ListOrganizationIDsForPrincipal - an unreachable Organization
// Service included - is returned as-is rather than degrading to an empty
// result, which would otherwise look identical to "the caller belongs to no
// Organization".
//
// organizationID optionally narrows the result to a single Organization -
// the web console's OrganizationSwitcher/ProjectSwitcher pairing (2026-09-25)
// needs this so the Project list reacts to the current Organization
// selection instead of always spanning every Organization the caller
// belongs to. Passed empty, behavior is unchanged from before this
// parameter existed. A non-empty organizationID the caller is not a member
// of fails closed with ErrNotOrganizationMember, mirroring CreateProject's
// membership check (ADR-0058 Decision 4), rather than silently ignoring the
// filter or leaking another Organization's Projects.
func (s *Service) ListProjects(ctx context.Context, callerID, organizationID string, pageSize int, pageToken string) ([]projectrepo.Project, string, error) {
	pageSize = clampPageSize(pageSize, defaultProjectPageSize, maxProjectPageSize)
	organizationIDs, err := s.organizations.ListOrganizationIDsForPrincipal(ctx, callerID)
	if err != nil {
		return nil, "", fmt.Errorf("project: list organization ids for principal: %w", err)
	}
	if organizationID != "" {
		if !slices.Contains(organizationIDs, organizationID) {
			return nil, "", ErrNotOrganizationMember
		}
		organizationIDs = []string{organizationID}
	}
	return s.projects.List(ctx, organizationIDs, pageSize, pageToken)
}

// DeleteProject schedules the Project for deletion (ADR-0074 Decision 1): it
// moves to DELETE_REQUESTED and nothing is removed. The grace period and the
// cleanup cascade that follow it are driven elsewhere.
func (s *Service) DeleteProject(ctx context.Context, id string) error {
	if id == InternalProjectID {
		return ErrInternalProject
	}
	return s.projects.RequestDeletion(ctx, id, s.now())
}

// UndeleteProject cancels a pending deletion and returns the restored Project.
// Once the cascade has started (DELETING) it fails with
// projectrepo.ErrInvalidState.
func (s *Service) UndeleteProject(ctx context.Context, id string) (projectrepo.Project, error) {
	if err := s.projects.Undelete(ctx, id); err != nil {
		return projectrepo.Project{}, err
	}
	return s.projects.Get(ctx, id)
}
