package project_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

type fakeOrganizationProjects struct {
	ids                []string
	next               string
	err                error
	gotOrg, gotToken   string
	gotPageSize, calls int
}

func (f *fakeOrganizationProjects) ListProjectIdsByOrganization(_ context.Context, org string, pageSize int, token string) ([]string, string, error) {
	f.calls++
	f.gotOrg, f.gotPageSize, f.gotToken = org, pageSize, token
	return f.ids, f.next, f.err
}

func listByOrgServer(t *testing.T, r *fakeOrganizationProjects) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{}, project.WithOrganizationProjectLister(r))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func listByOrgRequest(org string, headers map[string]string) *projectv1.ListProjectIdsByOrganizationRequest {
	req := &projectv1.ListProjectIdsByOrganizationRequest{OrganizationId: org, PageSize: 1000, PageToken: "t"}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func TestPlatformServer_ListProjectIdsByOrganization_ReturnsIDsAndClampsThePageSize(t *testing.T) {
	// Arrange
	org := uuid.New().String()
	ids := uuids(2)
	r := &fakeOrganizationProjects{ids: ids, next: "n"}

	// Act
	resp, err := listByOrgServer(t, r).ListProjectIdsByOrganization(connecttest.WithRequest(t, context.Background(), listByOrgRequest(org, trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("ListProjectIdsByOrganization: %v", err)
	}
	if !reflect.DeepEqual(resp.GetProjectIds(), ids) || resp.GetNextPageToken() != "n" {
		t.Fatalf("response = %v", resp)
	}
	if r.gotOrg != org || r.gotToken != "t" || r.gotPageSize != 500 {
		t.Fatalf("lister got org=%q token=%q pageSize=%d, want the org, t and 500", r.gotOrg, r.gotToken, r.gotPageSize)
	}
}

func TestPlatformServer_ListProjectIdsByOrganization_RefusesOtherCallersAndBadInput(t *testing.T) {
	tests := []struct {
		name    string
		org     string
		headers map[string]string
		want    connect.Code
	}{
		{"tenant service account", uuid.New().String(), map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"no headers", uuid.New().String(), nil, connect.CodeUnauthenticated},
		{"organization id is not a UUID", "x", trustedSystemServiceHeaders, connect.CodeInvalidArgument},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeOrganizationProjects{}
			_, err := listByOrgServer(t, r).ListProjectIdsByOrganization(connecttest.WithRequest(t, context.Background(), listByOrgRequest(tc.org, tc.headers)))
			if connect.CodeOf(err) != tc.want || r.calls != 0 {
				t.Fatalf("code = %v calls=%d, want %v and no query (err: %v)", connect.CodeOf(err), r.calls, tc.want, err)
			}
		})
	}
}

func TestPlatformServer_ListProjectIdsByOrganization_FailureIsInternalAndWithoutTheListerIsUnimplemented(t *testing.T) {
	org := uuid.New().String()
	_, err := listByOrgServer(t, &fakeOrganizationProjects{err: errors.New("db")}).ListProjectIdsByOrganization(connecttest.WithRequest(t, context.Background(), listByOrgRequest(org, trustedSystemServiceHeaders)))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
	srv, _ := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	_, err = srv.ListProjectIdsByOrganization(connecttest.WithRequest(t, context.Background(), listByOrgRequest(org, trustedSystemServiceHeaders)))
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}
