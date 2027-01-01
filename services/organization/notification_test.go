package organization_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/platformevents/platformeventstest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/platformevents"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/organization"
)

type fakeNotificationRecorder = platformeventstest.Recorder

func newNotifiedOrgServer(orgs *fakeOrgService, members *fakeMemberService, rec platformevents.Recorder) *organization.Server {
	return organization.NewServer(orgs, members, testInternalProjectID, organization.WithNotificationRecorder(rec))
}

func requireOneNotificationEvent(t *testing.T, rec *fakeNotificationRecorder) platformevents.Event {
	t.Helper()
	if len(rec.Events) != 1 {
		t.Fatalf("published %d notification events (%+v), want exactly 1", len(rec.Events), rec.Events)
	}
	return rec.Events[0]
}

func TestServer_CreateOrganization_PublishesOrganizationCreatedEventToTheCreator(t *testing.T) {
	// Arrange: the creator is added to organization_members as owner
	// (organization_service.go's CreateOrganization), so they are the one
	// principal the new Organization is guaranteed to already be visible to.
	rec := &fakeNotificationRecorder{}
	orgs := &fakeOrgService{createResult: organizationrepo.Organization{ID: "org-1", Name: "acme", CreatedBy: "user-1"}}
	s := newNotifiedOrgServer(orgs, &fakeMemberService{}, rec)

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	want := platformevents.Event{
		EventType:   "organization.created",
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityInfo,
		PrincipalID: "user-1",
		Payload:     `{"name":"acme"}`,
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_CreateOrganization_PublishesNothingWhenCreateFails(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	s := newNotifiedOrgServer(&fakeOrgService{err: organizationrepo.ErrNotFound}, &fakeMemberService{}, rec)

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})))

	// Assert
	if err == nil {
		t.Fatal("CreateOrganization succeeded, want the service error")
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events", rec.Events)
	}
}

func TestServer_AddMember_PublishesMemberAddedEventToTheAddedPrincipal(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	members := &fakeMemberService{addResult: organizationrepo.Member{OrganizationID: "org-1", PrincipalID: "new-member", Role: "member"}}
	s := newNotifiedOrgServer(&fakeOrgService{}, members, rec)

	// Act
	_, err := s.AddMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.AddMemberRequest{
		OrganizationId: "org-1", PrincipalId: "new-member", Role: "member",
	})))

	// Assert
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	want := platformevents.Event{
		EventType:   "organization.member_added",
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityInfo,
		PrincipalID: "new-member",
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_AddMember_PublishesNothingWhenCallerIsNotOwner(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	members := &fakeMemberService{err: organization.ErrNotOwner}
	s := newNotifiedOrgServer(&fakeOrgService{}, members, rec)

	// Act
	_, err := s.AddMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.AddMemberRequest{OrganizationId: "org-1", PrincipalId: "new-member", Role: "member"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events", rec.Events)
	}
}

func TestServer_RemoveMember_PublishesMemberRemovedEventToTheRemovedPrincipal(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	s := newNotifiedOrgServer(&fakeOrgService{}, &fakeMemberService{}, rec)

	// Act
	_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "member-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	want := platformevents.Event{
		EventType:   "organization.member_removed",
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityWarning,
		PrincipalID: "member-1",
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_RemoveMember_PublishesNothingWhenRemovingTheLastOwnerIsRejected(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	members := &fakeMemberService{err: organizationrepo.ErrLastOwner}
	s := newNotifiedOrgServer(&fakeOrgService{}, members, rec)

	// Act
	_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "owner-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v, want CodeFailedPrecondition", connect.CodeOf(err))
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events", rec.Events)
	}
}

func TestServer_ReadOperations_PublishNoNotifications(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	orgs := &fakeOrgService{getResult: organizationrepo.Organization{ID: "org-1"}}
	s := newNotifiedOrgServer(orgs, &fakeMemberService{}, rec)

	// Act
	_, getErr := s.GetOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.GetOrganizationRequest{OrganizationId: "org-1"})))
	_, listErr := s.ListOrganizations(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.ListOrganizationsRequest{})))

	// Assert
	if getErr != nil || listErr != nil {
		t.Fatalf("GetOrganization err = %v, ListOrganizations err = %v", getErr, listErr)
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events for reads", rec.Events)
	}
}

func TestNewServer_WithoutNotificationRecorderStillServes(t *testing.T) {
	// Arrange: no option, as in every existing caller and test.
	orgs := &fakeOrgService{createResult: organizationrepo.Organization{ID: "org-1", Name: "acme"}}
	s := organization.NewServer(orgs, &fakeMemberService{}, testInternalProjectID)

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization without a notification recorder: %v", err)
	}
}
