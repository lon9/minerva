package project_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// fakeInternalProjectEnabler is an in-memory double for the subset of
// *project.Service PlatformServer needs.
type fakeInternalProjectEnabler struct {
	err   error
	calls int
}

func (f *fakeInternalProjectEnabler) EnableCoreServicesForInternalProject(context.Context) error {
	f.calls++
	return f.err
}

func newPlatformOperatorRequest() *projectv1.EnableCoreServicesForInternalProjectRequest {
	req := &projectv1.EnableCoreServicesForInternalProjectRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "operator-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func TestPlatformServerImplementsTheProjectPlatformAdminServiceHandler(t *testing.T) {
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	var _ projectv1connect.ProjectPlatformAdminServiceHandler = srv
}

func TestNewPlatformServer_RefusesANilEnabler(t *testing.T) {
	if _, err := project.NewPlatformServer(nil, &fakeProjectStates{}); err == nil {
		t.Fatal("NewPlatformServer(nil) succeeded, want an error")
	}
}

func TestPlatformServer_EnableCoreServicesForInternalProject_EnablesCoreServicesForAnOperator(t *testing.T) {
	// Arrange
	enabler := &fakeInternalProjectEnabler{}
	srv, err := project.NewPlatformServer(enabler, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	resp, err := srv.EnableCoreServicesForInternalProject(connecttest.WithRequest(t, context.Background(), newPlatformOperatorRequest()))

	// Assert
	if err != nil {
		t.Fatalf("EnableCoreServicesForInternalProject: %v", err)
	}
	if resp == nil {
		t.Fatal("EnableCoreServicesForInternalProject returned a nil response")
	}
	if enabler.calls != 1 {
		t.Fatalf("EnableCoreServicesForInternalProject calls = %d, want 1", enabler.calls)
	}
}

func TestPlatformServer_EnableCoreServicesForInternalProject_DeniesCallersWithoutTheOperatorClaim(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			enabler := &fakeInternalProjectEnabler{}
			srv, err := project.NewPlatformServer(enabler, &fakeProjectStates{})
			if err != nil {
				t.Fatalf("NewPlatformServer: %v", err)
			}
			req := &projectv1.EnableCoreServicesForInternalProjectRequest{}
			for k, v := range tc.headers {
				connecttest.Header(req).Set(k, v)
			}

			// Act
			_, err = srv.EnableCoreServicesForInternalProject(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if enabler.calls != 0 {
				t.Fatalf("EnableCoreServicesForInternalProject calls = %d, want 0 (denied before the enabler call)", enabler.calls)
			}
		})
	}
}

func TestPlatformServer_EnableCoreServicesForInternalProject_MapsEnablerErrorToInternal(t *testing.T) {
	// Arrange
	wantErr := errors.New("notification-worker unreachable")
	enabler := &fakeInternalProjectEnabler{err: wantErr}
	srv, err := project.NewPlatformServer(enabler, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.EnableCoreServicesForInternalProject(connecttest.WithRequest(t, context.Background(), newPlatformOperatorRequest()))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want CodeInternal", connect.CodeOf(err))
	}
	if strings.Contains(err.Error(), wantErr.Error()) {
		t.Fatalf("err = %v, want the internal detail kept off the wire", err)
	}
}
