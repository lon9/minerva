package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

// nameOnlyMask is the only update_mask an UpdateProject accepts.
var nameOnlyMask = &fieldmaskpb.FieldMask{Paths: []string{"name"}}

func TestServer_UpdateProject_RenamesAndTranslatesResponse(t *testing.T) {
	// Arrange
	updated := time.Unix(7000, 0)
	projects := &fakeProjectService{updateResult: projectrepo.Project{
		ID: "proj-1", Name: "renamed", OrganizationID: "org-1", ClusterID: "cluster-1", State: projectrepo.StateActive, UpdatedAt: updated,
	}}
	s := newProjectTestServer(projects)

	// Act
	resp, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: "proj-1", Resource: &projectv1.Project{Name: "renamed", Etag: "read-etag"}, UpdateMask: nameOnlyMask})))

	// Assert
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if projects.gotUpdateEtag != "read-etag" {
		t.Fatalf("service called with etag %q, want the request's", projects.gotUpdateEtag)
	}
	if projects.gotUpdateID != "proj-1" || projects.gotUpdateName != "renamed" {
		t.Fatalf("service called with id=%q name=%q, want proj-1/renamed", projects.gotUpdateID, projects.gotUpdateName)
	}
	if resp.GetProjectId() != "proj-1" || resp.GetName() != "renamed" || resp.GetOrganizationId() != "org-1" || resp.GetClusterId() != "cluster-1" {
		t.Fatalf("resp = %+v, want id=proj-1 name=renamed organization_id=org-1 cluster_id=cluster-1", resp)
	}
	if !resp.GetUpdateTime().AsTime().Equal(updated) {
		t.Fatalf("resp.UpdatedAt = %v, want %v", resp.GetUpdateTime().AsTime(), updated)
	}
}

func TestServer_UpdateProject_ChecksUpdatePermissionAgainstRequestedProject(t *testing.T) {
	// Arrange
	authz := newAllowAllPermissionChecker()
	s := newProjectTestServerWithAuthz(&fakeProjectService{}, authz)

	// Act
	_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: "proj-1", Resource: &projectv1.Project{Name: "renamed"}, UpdateMask: nameOnlyMask})))

	// Assert
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if authz.Calls != 1 || authz.GotProjectID != "proj-1" || authz.GotPermissionKey != project.PermissionProjectUpdate {
		t.Fatalf("CheckPermission called %d times with project=%q key=%q, want 1 call with proj-1/%s", authz.Calls, authz.GotProjectID, authz.GotPermissionKey, project.PermissionProjectUpdate)
	}
}

func TestServer_UpdateProject_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{}
	s := newProjectTestServerWithAuthz(projects, newDenyAllPermissionChecker())

	// Act
	_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: "proj-1", Resource: &projectv1.Project{Name: "renamed"}, UpdateMask: nameOnlyMask})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want CodePermissionDenied", err)
	}
	if projects.updateCalls != 0 {
		t.Fatalf("service UpdateProject called %d times, want 0", projects.updateCalls)
	}
}

func TestServer_UpdateProject_RejectsEmptyOrBlankName(t *testing.T) {
	for _, name := range []string{"", "   ", "\t\n"} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			projects := &fakeProjectService{}
			s := newProjectTestServer(projects)

			// Act
			_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: "proj-1", Resource: &projectv1.Project{Name: name}, UpdateMask: nameOnlyMask})))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want CodeInvalidArgument", err)
			}
			if projects.updateCalls != 0 {
				t.Fatalf("service UpdateProject called %d times, want 0", projects.updateCalls)
			}
		})
	}
}

func TestServer_UpdateProject_MapsServiceErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode connect.Code
	}{
		{name: "unknown project", err: projectrepo.ErrNotFound, wantCode: connect.CodeNotFound},
		{name: "project pending deletion", err: projectrepo.ErrInvalidState, wantCode: connect.CodeFailedPrecondition},
		{name: "no etag", err: etag.ErrRequired, wantCode: connect.CodeInvalidArgument},
		{name: "stale etag", err: etag.ErrMismatch, wantCode: connect.CodeAborted},
		{name: "unexpected failure", err: errors.New("db down"), wantCode: connect.CodeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			s := newProjectTestServer(&fakeProjectService{updateErr: tt.err})

			// Act
			_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: "proj-1", Resource: &projectv1.Project{Name: "renamed"}, UpdateMask: nameOnlyMask})))

			// Assert
			if connect.CodeOf(err) != tt.wantCode {
				t.Fatalf("err = %v, want code %v", err, tt.wantCode)
			}
		})
	}
}

func TestServer_UpdateProject_ChecksPermissionBeforeValidatingTheName(t *testing.T) {
	// Arrange: an unauthorised caller must not learn anything from validation.
	projects := &fakeProjectService{}
	s := newProjectTestServerWithAuthz(projects, newDenyAllPermissionChecker())

	// Act
	_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: "proj-1", Resource: &projectv1.Project{Name: " "}, UpdateMask: nameOnlyMask})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want CodePermissionDenied (not InvalidArgument)", err)
	}
}

func TestServer_UpdateProject_RefusesAMaskThatIsNotJustName(t *testing.T) {
	tests := []struct {
		name string
		mask *fieldmaskpb.FieldMask
	}{
		{"no mask", nil},
		{"empty mask", &fieldmaskpb.FieldMask{}},
		{"unknown path", &fieldmaskpb.FieldMask{Paths: []string{"nme"}}},
		{"an immutable field", &fieldmaskpb.FieldMask{Paths: []string{"organization_id"}}},
		{"name together with another field", &fieldmaskpb.FieldMask{Paths: []string{"name", "organization_id"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			projects := &fakeProjectService{}
			s := newProjectTestServer(projects)

			// Act
			_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{
				ProjectId: "proj-1", Resource: &projectv1.Project{Name: "renamed"}, UpdateMask: tt.mask,
			})))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want CodeInvalidArgument", err)
			}
		})
	}
}
