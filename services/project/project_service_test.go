package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/services/project"
)

// fakeProjectRepo is an in-memory double for the subset of
// *projectrepo.ProjectRepository *project.Service needs.
type fakeProjectRepo struct {
	createResult                                      projectrepo.Project
	createErr                                         error
	gotCreateName, gotCreateCreatedBy, gotCreateOrgID string
	createCalls                                       int

	getResult projectrepo.Project
	getErr    error
	gotGetID  string

	listResult       []projectrepo.Project
	listNextToken    string
	listErr          error
	gotListOrgIDs    []string
	gotListPageSize  int
	gotListPageToken string

	deleteErr   error
	gotDeleteID string
	deleteCalls int

	requestDeletionErr   error
	gotRequestDeletionID string
	gotRequestedAt       time.Time
	undeleteErr          error
	gotUndeleteID        string

	// provisioning is what ListProvisioning reports; provisioned records MarkProvisioned calls.
	provisioning  []projectrepo.Project
	provisioned   []string
	markProvErr   error
	gotProvCutoff time.Time

	updateNameResult      projectrepo.Project
	updateNameErr         error
	gotUpdateNameID       string
	gotUpdateNameName     string
	gotUpdateNameExpected string
}

func (f *fakeProjectRepo) UpdateName(_ context.Context, id, name, expected string) (projectrepo.Project, error) {
	f.gotUpdateNameID, f.gotUpdateNameName = id, name
	f.gotUpdateNameExpected = expected
	if f.updateNameErr != nil {
		return projectrepo.Project{}, f.updateNameErr
	}
	return f.updateNameResult, nil
}

func (f *fakeProjectRepo) RequestDeletion(_ context.Context, id string, requestedAt time.Time) error {
	f.gotRequestDeletionID, f.gotRequestedAt = id, requestedAt
	return f.requestDeletionErr
}

func (f *fakeProjectRepo) MarkProvisioned(_ context.Context, id string) error {
	f.provisioned = append(f.provisioned, id)
	return f.markProvErr
}

func (f *fakeProjectRepo) ListProvisioning(_ context.Context, createdBefore time.Time) ([]projectrepo.Project, error) {
	f.gotProvCutoff = createdBefore
	return f.provisioning, nil
}

func (f *fakeProjectRepo) Undelete(_ context.Context, id string) error {
	f.gotUndeleteID = id
	return f.undeleteErr
}

func (f *fakeProjectRepo) Create(_ context.Context, name, createdBy, organizationID string) (projectrepo.Project, error) {
	f.createCalls++
	f.gotCreateName, f.gotCreateCreatedBy, f.gotCreateOrgID = name, createdBy, organizationID
	if f.createErr != nil {
		return projectrepo.Project{}, f.createErr
	}
	return f.createResult, nil
}

func (f *fakeProjectRepo) Get(_ context.Context, id string) (projectrepo.Project, error) {
	f.gotGetID = id
	if f.getErr != nil {
		return projectrepo.Project{}, f.getErr
	}
	return f.getResult, nil
}

func (f *fakeProjectRepo) List(_ context.Context, organizationIDs []string, pageSize int, pageToken string) ([]projectrepo.Project, string, error) {
	f.gotListOrgIDs, f.gotListPageSize, f.gotListPageToken = organizationIDs, pageSize, pageToken
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listResult, f.listNextToken, nil
}

func (f *fakeProjectRepo) Delete(_ context.Context, id string) error {
	f.deleteCalls++
	f.gotDeleteID = id
	return f.deleteErr
}

// fakeOwnerGranter is an in-memory double for project.OwnerRoleGranter -
// the interface that hides IAM Admin's CreateRoleBinding call (ADR-0020)
// behind a single domain method.
type fakeOwnerGranter struct {
	err            error
	gotProjectID   string
	gotOwnerUserID string
	calls          int
}

func (f *fakeOwnerGranter) GrantOwner(_ context.Context, projectID, ownerUserID string) error {
	f.calls++
	f.gotProjectID, f.gotOwnerUserID = projectID, ownerUserID
	return f.err
}

// fakeCoreServiceEnabler is an in-memory double for project.CoreServiceEnabler.
type fakeCoreServiceEnabler struct {
	err          error
	gotProjectID string
	calls        int
}

func (f *fakeCoreServiceEnabler) NotifyProjectCreated(_ context.Context, projectID string) error {
	f.calls++
	f.gotProjectID = projectID
	return f.err
}

// fakeOrganizationMembership is an in-memory double for the subset of
// OrganizationPlatformAdminServiceClient (services/organization Phase 3)
// *project.Service needs to enforce ADR-0058 Decision 4 (CreateProject) and
// Decision 5 (ListProjects).
type fakeOrganizationMembership struct {
	isMember                           bool
	checkErr                           error
	gotCheckOrgID, gotCheckPrincipalID string
	checkCalls                         int

	orgIDs             []string
	listErr            error
	gotListPrincipalID string
	listCalls          int
}

func (f *fakeOrganizationMembership) CheckMembership(_ context.Context, organizationID, principalID string) (bool, error) {
	f.checkCalls++
	f.gotCheckOrgID, f.gotCheckPrincipalID = organizationID, principalID
	if f.checkErr != nil {
		return false, f.checkErr
	}
	return f.isMember, nil
}

func (f *fakeOrganizationMembership) ListOrganizationIDsForPrincipal(_ context.Context, principalID string) ([]string, error) {
	f.listCalls++
	f.gotListPrincipalID = principalID
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.orgIDs, nil
}

// allowingOrganizationMembership returns a fake reporting the caller as an
// Organization member for every check - the default for tests exercising
// something other than the membership check itself.
func allowingOrganizationMembership() *fakeOrganizationMembership {
	return &fakeOrganizationMembership{isMember: true}
}

func TestService_CreateProject_GrantsOwnerAfterCreatingTheProjectRow(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app", CreatedBy: "user-1", OrganizationID: "org-1"}}
	owners := &fakeOwnerGranter{}
	enabler := &fakeCoreServiceEnabler{}
	organizations := allowingOrganizationMembership()
	svc := project.NewService(repo, owners, enabler, organizations)

	// Act
	got, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if got != repo.createResult {
		t.Fatalf("got %+v, want %+v", got, repo.createResult)
	}
	if repo.gotCreateName != "my-app" || repo.gotCreateCreatedBy != "user-1" || repo.gotCreateOrgID != "org-1" {
		t.Fatalf("Create called with name=%q createdBy=%q organizationID=%q, want my-app/user-1/org-1", repo.gotCreateName, repo.gotCreateCreatedBy, repo.gotCreateOrgID)
	}
	if organizations.checkCalls != 1 || organizations.gotCheckOrgID != "org-1" || organizations.gotCheckPrincipalID != "user-1" {
		t.Fatalf("CheckMembership called %d times with org=%q principal=%q, want 1 call with org-1/user-1", organizations.checkCalls, organizations.gotCheckOrgID, organizations.gotCheckPrincipalID)
	}
	if owners.gotProjectID != "proj-1" || owners.gotOwnerUserID != "user-1" {
		t.Fatalf("GrantOwner called with project=%q owner=%q, want proj-1/user-1", owners.gotProjectID, owners.gotOwnerUserID)
	}
	if enabler.gotProjectID != "proj-1" {
		t.Fatalf("NotifyProjectCreated called with project=%q, want proj-1", enabler.gotProjectID)
	}
	if repo.deleteCalls != 0 {
		t.Fatalf("expected no compensating delete, but Delete was called %d times", repo.deleteCalls)
	}
}

// TestService_CreateProject_DeniesWhenCallerIsNotAnOrganizationMember covers
// ADR-0058 Decision 4: CreateProject must verify the caller belongs to
// organization_id before creating the Project row.
func TestService_CreateProject_DeniesWhenCallerIsNotAnOrganizationMember(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{createResult: projectrepo.Project{ID: "proj-1"}}
	owners := &fakeOwnerGranter{}
	enabler := &fakeCoreServiceEnabler{}
	organizations := &fakeOrganizationMembership{isMember: false}
	svc := project.NewService(repo, owners, enabler, organizations)

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if !errors.Is(err, project.ErrNotOrganizationMember) {
		t.Fatalf("got err %v, want it to wrap project.ErrNotOrganizationMember", err)
	}
	if repo.createCalls != 0 {
		t.Fatalf("expected Create not to be called, but it was called %d times", repo.createCalls)
	}
	if owners.calls != 0 {
		t.Fatalf("expected GrantOwner not to be called, but it was called %d times", owners.calls)
	}
}

// TestService_CreateProject_FailsClosedWhenCheckMembershipErrors covers
// ADR-0058's 2026-09-25 追記 (fail-closed when Organization Service is
// unreachable) - an error from CheckMembership must deny, not be treated as
// membership granted.
func TestService_CreateProject_FailsClosedWhenCheckMembershipErrors(t *testing.T) {
	// Arrange
	wantErr := errors.New("organization service unreachable")
	repo := &fakeProjectRepo{createResult: projectrepo.Project{ID: "proj-1"}}
	owners := &fakeOwnerGranter{}
	enabler := &fakeCoreServiceEnabler{}
	organizations := &fakeOrganizationMembership{checkErr: wantErr}
	svc := project.NewService(repo, owners, enabler, organizations)

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
	if repo.createCalls != 0 {
		t.Fatalf("expected Create not to be called, but it was called %d times", repo.createCalls)
	}
}

func TestService_CreateProject_PropagatesRepositoryErrorWithoutGrantingOwner(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unavailable")
	repo := &fakeProjectRepo{createErr: wantErr}
	owners := &fakeOwnerGranter{}
	enabler := &fakeCoreServiceEnabler{}
	svc := project.NewService(repo, owners, enabler, allowingOrganizationMembership())

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if owners.calls != 0 {
		t.Fatalf("expected GrantOwner not to be called, but it was called %d times", owners.calls)
	}
	if enabler.calls != 0 {
		t.Fatalf("expected NotifyProjectCreated not to be called, but it was called %d times", enabler.calls)
	}
}

func TestService_CreateProject_CompensatesByDeletingTheProjectWhenGrantOwnerFails(t *testing.T) {
	// Arrange: project-service-design.md 3章 - a failed Owner grant must not
	// leave an orphaned Project with no Owner behind.
	wantGrantErr := errors.New("iam admin unreachable")
	repo := &fakeProjectRepo{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app", CreatedBy: "user-1"}}
	owners := &fakeOwnerGranter{err: wantGrantErr}
	enabler := &fakeCoreServiceEnabler{}
	svc := project.NewService(repo, owners, enabler, allowingOrganizationMembership())

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if !errors.Is(err, wantGrantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantGrantErr)
	}
	if repo.deleteCalls != 1 || repo.gotDeleteID != "proj-1" {
		t.Fatalf("expected compensating Delete(proj-1) exactly once, got %d calls with id=%q", repo.deleteCalls, repo.gotDeleteID)
	}
	if enabler.calls != 0 {
		t.Fatalf("expected NotifyProjectCreated not to be called when the Owner grant already failed, but it was called %d times", enabler.calls)
	}
}

func TestService_CreateProject_CompensatesByDeletingTheProjectWhenNotifyProjectCreatedFails(t *testing.T) {
	// Arrange: mirrors CompensatesByDeletingTheProjectWhenGrantOwnerFails - a
	// failed notification-service grant must not leave a Project behind that
	// is missing its mandatory "iam.security.reviewer" RoleBinding either.
	wantNotifyErr := errors.New("notification-worker unreachable")
	repo := &fakeProjectRepo{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app", CreatedBy: "user-1"}}
	owners := &fakeOwnerGranter{}
	enabler := &fakeCoreServiceEnabler{err: wantNotifyErr}
	svc := project.NewService(repo, owners, enabler, allowingOrganizationMembership())

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if !errors.Is(err, wantNotifyErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantNotifyErr)
	}
	if owners.calls != 1 {
		t.Fatalf("expected GrantOwner to have been called once before the notify step, got %d calls", owners.calls)
	}
	if repo.deleteCalls != 1 || repo.gotDeleteID != "proj-1" {
		t.Fatalf("expected compensating Delete(proj-1) exactly once, got %d calls with id=%q", repo.deleteCalls, repo.gotDeleteID)
	}
}

func TestService_CreateProject_ReturnsCombinedErrorWhenCompensatingDeleteAfterNotifyProjectCreatedFailureAlsoFails(t *testing.T) {
	// Arrange: mirrors ReturnsCombinedErrorWhenCompensatingDeleteAlsoFails for
	// the notify step's own compensation path.
	wantNotifyErr := errors.New("notification-worker unreachable")
	wantDeleteErr := errors.New("db unavailable")
	repo := &fakeProjectRepo{
		createResult: projectrepo.Project{ID: "proj-1"},
		deleteErr:    wantDeleteErr,
	}
	owners := &fakeOwnerGranter{}
	enabler := &fakeCoreServiceEnabler{err: wantNotifyErr}
	svc := project.NewService(repo, owners, enabler, allowingOrganizationMembership())

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if err == nil {
		t.Fatalf("expected an error")
	}
	if !errors.Is(err, wantNotifyErr) {
		t.Fatalf("got err %v, want it to wrap the notify error %v", err, wantNotifyErr)
	}
	if !errors.Is(err, wantDeleteErr) {
		t.Fatalf("got err %v, want it to wrap the compensating delete error %v", err, wantDeleteErr)
	}
}

func TestService_CreateProject_ReturnsCombinedErrorWhenCompensatingDeleteAlsoFails(t *testing.T) {
	// Arrange
	wantGrantErr := errors.New("iam admin unreachable")
	wantDeleteErr := errors.New("db unavailable")
	repo := &fakeProjectRepo{
		createResult: projectrepo.Project{ID: "proj-1"},
		deleteErr:    wantDeleteErr,
	}
	owners := &fakeOwnerGranter{err: wantGrantErr}
	svc := project.NewService(repo, owners, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	if err == nil {
		t.Fatalf("expected an error")
	}
	if !errors.Is(err, wantGrantErr) {
		t.Fatalf("got err %v, want it to wrap the grant error %v", err, wantGrantErr)
	}
	if !errors.Is(err, wantDeleteErr) {
		t.Fatalf("got err %v, want it to wrap the compensating delete error %v", err, wantDeleteErr)
	}
}

func TestService_GetProject_DelegatesToRepository(t *testing.T) {
	repo := &fakeProjectRepo{getResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	got, err := svc.GetProject(context.Background(), "proj-1")
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got != repo.getResult {
		t.Fatalf("got %+v, want %+v", got, repo.getResult)
	}
	if repo.gotGetID != "proj-1" {
		t.Fatalf("Get called with %q, want proj-1", repo.gotGetID)
	}
}

func TestService_ListProjects_FiltersByCallerOrganizationIDs(t *testing.T) {
	// Arrange: ADR-0058 Decision 5 - ListProjects resolves the caller's
	// organization_ids and passes them straight through to the repository.
	repo := &fakeProjectRepo{
		listResult:    []projectrepo.Project{{ID: "proj-1"}},
		listNextToken: "next",
	}
	organizations := &fakeOrganizationMembership{orgIDs: []string{"org-1", "org-2"}}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, organizations)

	got, next, err := svc.ListProjects(context.Background(), "user-1", "", 10, "")
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(got) != 1 || got[0].ID != "proj-1" || next != "next" {
		t.Fatalf("got %+v/%q, want 1 project proj-1/next", got, next)
	}
	if organizations.listCalls != 1 || organizations.gotListPrincipalID != "user-1" {
		t.Fatalf("ListOrganizationIDsForPrincipal called %d times with principal=%q, want 1 call with user-1", organizations.listCalls, organizations.gotListPrincipalID)
	}
	if len(repo.gotListOrgIDs) != 2 || repo.gotListOrgIDs[0] != "org-1" || repo.gotListOrgIDs[1] != "org-2" {
		t.Fatalf("List called with organizationIDs=%v, want [org-1 org-2]", repo.gotListOrgIDs)
	}
}

// TestService_ListProjects_FiltersByRequestedOrganizationIDWhenCallerIsAMember
// covers the web console's ProjectSwitcher/ProjectList: when the caller has
// a current-Organization selection, ListProjects must narrow the repository
// query to just that Organization instead of every Organization the caller
// belongs to.
func TestService_ListProjects_FiltersByRequestedOrganizationIDWhenCallerIsAMember(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{listResult: []projectrepo.Project{{ID: "proj-1"}}}
	organizations := &fakeOrganizationMembership{orgIDs: []string{"org-1", "org-2"}}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, organizations)

	// Act
	_, _, err := svc.ListProjects(context.Background(), "user-1", "org-2", 10, "")

	// Assert
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(repo.gotListOrgIDs) != 1 || repo.gotListOrgIDs[0] != "org-2" {
		t.Fatalf("List called with organizationIDs=%v, want [org-2]", repo.gotListOrgIDs)
	}
}

// TestService_ListProjects_RejectsRequestedOrganizationIDCallerIsNotAMemberOf
// mirrors CreateProject's fail-closed ErrNotOrganizationMember handling
// (ADR-0058 Decision 4): a caller must not be able to read another
// Organization's Projects merely by passing its id as a filter.
func TestService_ListProjects_RejectsRequestedOrganizationIDCallerIsNotAMemberOf(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{listResult: []projectrepo.Project{{ID: "proj-1"}}}
	organizations := &fakeOrganizationMembership{orgIDs: []string{"org-1"}}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, organizations)

	// Act
	_, _, err := svc.ListProjects(context.Background(), "user-1", "org-not-mine", 10, "")

	// Assert
	if !errors.Is(err, project.ErrNotOrganizationMember) {
		t.Fatalf("got err %v, want ErrNotOrganizationMember", err)
	}
	if repo.gotListOrgIDs != nil {
		t.Fatalf("expected repository List not to be called, but it was called with organizationIDs=%v", repo.gotListOrgIDs)
	}
}

// TestService_ListProjects_FailsClosedWhenListOrganizationIDsForPrincipalErrors
// covers ADR-0058's 2026-09-25 追記: an unreachable Organization Service must
// surface as an explicit error, never as a silently degraded empty result
// that looks like "the caller has zero Projects".
func TestService_ListProjects_FailsClosedWhenListOrganizationIDsForPrincipalErrors(t *testing.T) {
	// Arrange
	wantErr := errors.New("organization service unreachable")
	repo := &fakeProjectRepo{listResult: []projectrepo.Project{{ID: "proj-1"}}}
	organizations := &fakeOrganizationMembership{listErr: wantErr}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, organizations)

	// Act
	_, _, err := svc.ListProjects(context.Background(), "user-1", "", 10, "")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
	if repo.gotListOrgIDs != nil {
		t.Fatalf("expected repository List not to be called, but it was called with organizationIDs=%v", repo.gotListOrgIDs)
	}
}

func TestService_ListProjects_AppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	// Arrange: a proto3 ListProjectsRequest with no page_size set decodes
	// to pageSize=0 - passed straight through to the repository's SQL
	// `LIMIT $1`, an unclamped 0 would return an empty page instead of a
	// sensible default (mirrors services/iam/admin's clampPageSize policy,
	// AIP-158).
	repo := &fakeProjectRepo{}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	_, _, err := svc.ListProjects(context.Background(), "user-1", "", 0, "")

	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if repo.gotListPageSize <= 0 {
		t.Fatalf("List called with pageSize=%d, want a positive default", repo.gotListPageSize)
	}
}

func TestService_ListProjects_ClampsExcessivePageSizeToServerMax(t *testing.T) {
	repo := &fakeProjectRepo{}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	_, _, err := svc.ListProjects(context.Background(), "user-1", "", 100000, "")

	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if repo.gotListPageSize <= 0 || repo.gotListPageSize > 1000 {
		t.Fatalf("List called with pageSize=%d, want a small clamped value, not the raw 100000", repo.gotListPageSize)
	}
}

// TestService_EnableCoreServicesForInternalProject_NotifiesEveryCoreServiceWithTheFixedInternalProjectID
// covers ADR-0057's bootstrap trigger: the seeded internal Project
// (db/project/migrations 000003, ADR-0025 Decision 1) never goes through
// CreateProject, so nothing ever calls CoreServiceEnabler.NotifyProjectCreated
// for it. EnableCoreServicesForInternalProject reuses the exact same enabler
// CreateProject calls, targeting the fixed internal Project id instead of a
// freshly created one.
func TestService_EnableCoreServicesForInternalProject_NotifiesEveryCoreServiceWithTheFixedInternalProjectID(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{}
	owners := &fakeOwnerGranter{}
	enabler := &fakeCoreServiceEnabler{}
	svc := project.NewService(repo, owners, enabler, allowingOrganizationMembership())

	// Act
	err := svc.EnableCoreServicesForInternalProject(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("EnableCoreServicesForInternalProject: %v", err)
	}
	if enabler.calls != 1 {
		t.Fatalf("NotifyProjectCreated calls = %d, want 1", enabler.calls)
	}
	if enabler.gotProjectID != project.InternalProjectID {
		t.Fatalf("NotifyProjectCreated project_id = %q, want the fixed internal Project id %q", enabler.gotProjectID, project.InternalProjectID)
	}
}

func TestService_EnableCoreServicesForInternalProject_PropagatesEnablerError(t *testing.T) {
	// Arrange
	wantErr := errors.New("notification-worker unreachable")
	enabler := &fakeCoreServiceEnabler{err: wantErr}
	svc := project.NewService(&fakeProjectRepo{}, &fakeOwnerGranter{}, enabler, allowingOrganizationMembership())

	// Act
	err := svc.EnableCoreServicesForInternalProject(context.Background())

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
}

// TestService_EnableCoreServicesForInternalProject_NeverTouchesTheProjectRepository
// distinguishes this bootstrap trigger from CreateProject: there is no new
// Project row to create, no Owner to grant, and - critically - no
// compensating delete on enabler failure. The internal Project already
// exists (seeded once, at migration time); a failed re-run must never delete
// it.
func TestService_EnableCoreServicesForInternalProject_NeverTouchesTheProjectRepository(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{}
	enabler := &fakeCoreServiceEnabler{err: errors.New("notification-worker unreachable")}
	svc := project.NewService(repo, &fakeOwnerGranter{}, enabler, allowingOrganizationMembership())

	// Act
	_ = svc.EnableCoreServicesForInternalProject(context.Background())

	// Assert
	if repo.gotCreateName != "" || repo.gotCreateCreatedBy != "" {
		t.Fatalf("expected Create not to be called, but it was called with name=%q createdBy=%q", repo.gotCreateName, repo.gotCreateCreatedBy)
	}
	if repo.deleteCalls != 0 {
		t.Fatalf("expected no compensating delete, but Delete was called %d times", repo.deleteCalls)
	}
}

func TestService_DeleteProject_RequestsSoftDeletionAtTheCurrentTimeWithoutRemovingTheRow(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{}
	now := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership(), project.WithClock(func() time.Time { return now }))

	// Act
	err := svc.DeleteProject(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if repo.gotRequestDeletionID != "proj-1" || !repo.gotRequestedAt.Equal(now) {
		t.Fatalf("RequestDeletion(%q, %v), want (proj-1, %v)", repo.gotRequestDeletionID, repo.gotRequestedAt, now)
	}
	if repo.deleteCalls != 0 {
		t.Fatalf("Delete was called %d times; DeleteProject must only mark the project DELETE_REQUESTED (ADR-0074)", repo.deleteCalls)
	}
}

func TestService_DeleteProject_RefusesTheInternalProjectWithoutTouchingTheRepo(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	// Act
	err := svc.DeleteProject(context.Background(), project.InternalProjectID)

	// Assert
	if !errors.Is(err, project.ErrInternalProject) {
		t.Fatalf("DeleteProject(internal) = %v, want ErrInternalProject", err)
	}
	if repo.gotRequestDeletionID != "" {
		t.Fatalf("RequestDeletion(%q) was called for the internal project", repo.gotRequestDeletionID)
	}
}

func TestService_UndeleteProject_RestoresAndReturnsTheProject(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{getResult: projectrepo.Project{ID: "proj-1", State: projectrepo.StateActive}}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	// Act
	got, err := svc.UndeleteProject(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("UndeleteProject: %v", err)
	}
	if repo.gotUndeleteID != "proj-1" || got.ID != "proj-1" || got.State != projectrepo.StateActive {
		t.Fatalf("Undelete(%q) returned %+v, want the restored ACTIVE project", repo.gotUndeleteID, got)
	}
}

func TestService_UndeleteProject_PropagatesAnInvalidStateWithoutReturningAProject(t *testing.T) {
	repo := &fakeProjectRepo{undeleteErr: projectrepo.ErrInvalidState}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	_, err := svc.UndeleteProject(context.Background(), "proj-1")

	if !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Fatalf("UndeleteProject = %v, want ErrInvalidState", err)
	}
}

func TestService_UpdateProject_RenamesThroughTheRepository(t *testing.T) {
	// Arrange
	current := projectrepo.Project{ID: "proj-1", Name: "shop"}
	repo := &fakeProjectRepo{getResult: current, updateNameResult: projectrepo.Project{ID: "proj-1", Name: "renamed"}}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	// Act
	got, err := svc.UpdateProject(context.Background(), "proj-1", "renamed", project.ProjectETag(current))

	// Assert
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if repo.gotUpdateNameID != "proj-1" || repo.gotUpdateNameName != "renamed" || got.Name != "renamed" {
		t.Fatalf("UpdateName(%q, %q) returned %+v, want proj-1/renamed and the renamed project", repo.gotUpdateNameID, repo.gotUpdateNameName, got)
	}
	if repo.gotUpdateNameExpected != "shop" {
		t.Fatalf("UpdateName expected name = %q, want the one the etag was checked against", repo.gotUpdateNameExpected)
	}
}

func TestService_UpdateProject_RefusesAMissingOrStaleEtag(t *testing.T) {
	tests := []struct {
		name string
		tag  string
		want error
	}{
		{name: "missing", tag: "", want: etag.ErrRequired},
		{name: "stale", tag: project.ProjectETag(projectrepo.Project{Name: "older"}), want: etag.ErrMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeProjectRepo{getResult: projectrepo.Project{ID: "proj-1", Name: "shop"}}
			svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

			_, err := svc.UpdateProject(context.Background(), "proj-1", "renamed", tt.tag)

			if !errors.Is(err, tt.want) {
				t.Fatalf("UpdateProject = %v, want %v", err, tt.want)
			}
			if repo.gotUpdateNameID != "" {
				t.Fatal("UpdateName was called despite a refused etag")
			}
		})
	}
}

func TestService_UpdateProject_PropagatesRepositoryErrors(t *testing.T) {
	for _, want := range []error{projectrepo.ErrNotFound, projectrepo.ErrInvalidState, etag.ErrMismatch} {
		current := projectrepo.Project{ID: "proj-1", Name: "shop"}
		repo := &fakeProjectRepo{getResult: current, updateNameErr: want}
		svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

		_, err := svc.UpdateProject(context.Background(), "proj-1", "renamed", project.ProjectETag(current))

		if !errors.Is(err, want) {
			t.Fatalf("UpdateProject = %v, want %v", err, want)
		}
	}
}
