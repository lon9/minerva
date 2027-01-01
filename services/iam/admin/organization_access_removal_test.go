package admin_test

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeOrgProjects serves a fixed list of project ids in pages of pageLen.
type fakeOrgProjects struct {
	ids     []string
	pageLen int
	err     error
}

func (f *fakeOrgProjects) ListProjectIdsByOrganization(_ context.Context, _ string, _ int, token string) ([]string, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	start := 0
	if token != "" {
		for i, id := range f.ids {
			if id == token {
				start = i + 1
			}
		}
	}
	end := min(start+f.pageLen, len(f.ids))
	page := f.ids[start:end]
	next := ""
	if end < len(f.ids) {
		next = f.ids[end-1]
	}
	return page, next, nil
}

type fakeAccessRemover struct {
	gotUser     string
	gotProjects []string
	withAccess  map[string]bool
	err         error
}

func (f *fakeAccessRemover) DeleteUserAccessInProjects(_ context.Context, userID string, projectIDs []string) ([]string, error) {
	f.gotUser = userID
	f.gotProjects = append(f.gotProjects, projectIDs...)
	if f.err != nil {
		return nil, f.err
	}
	var affected []string
	for _, id := range projectIDs {
		if f.withAccess[id] {
			affected = append(affected, id)
		}
	}
	return affected, nil
}

type fakeProjectInvalidator struct {
	projects []string
	err      error
}

func (f *fakeProjectInvalidator) InvalidateProject(_ context.Context, projectID string) error {
	f.projects = append(f.projects, projectID)
	return f.err
}

func TestOrganizationAccessRemovalService_Remove_PagesThroughAllProjectsAndInvalidatesOnlyTheChangedOnes(t *testing.T) {
	// Arrange
	projects := &fakeOrgProjects{ids: []string{"p1", "p2", "p3"}, pageLen: 2}
	remover := &fakeAccessRemover{withAccess: map[string]bool{"p1": true, "p3": true}}
	cache := &fakeProjectInvalidator{}
	svc := admin.NewOrganizationAccessRemovalService(projects, remover, cache)

	// Act
	count, err := svc.Remove(context.Background(), "org-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if count != 2 {
		t.Fatalf("affected = %d, want 2", count)
	}
	sort.Strings(remover.gotProjects)
	if remover.gotUser != "user-1" || !reflect.DeepEqual(remover.gotProjects, []string{"p1", "p2", "p3"}) {
		t.Fatalf("remover got user=%q projects=%v", remover.gotUser, remover.gotProjects)
	}
	sort.Strings(cache.projects)
	if !reflect.DeepEqual(cache.projects, []string{"p1", "p3"}) {
		t.Fatalf("invalidated %v, want p1 and p3", cache.projects)
	}
}

func TestOrganizationAccessRemovalService_Remove_FailuresAreReturnedSoTheCallerRetries(t *testing.T) {
	tests := []struct {
		name     string
		projects *fakeOrgProjects
		remover  *fakeAccessRemover
		cache    *fakeProjectInvalidator
	}{
		{"project listing", &fakeOrgProjects{err: errors.New("project down")}, &fakeAccessRemover{}, &fakeProjectInvalidator{}},
		{"removal", &fakeOrgProjects{ids: []string{"p1"}, pageLen: 5}, &fakeAccessRemover{err: errors.New("db down")}, &fakeProjectInvalidator{}},
		{"cache invalidation", &fakeOrgProjects{ids: []string{"p1"}, pageLen: 5}, &fakeAccessRemover{withAccess: map[string]bool{"p1": true}}, &fakeProjectInvalidator{err: errors.New("valkey down")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := admin.NewOrganizationAccessRemovalService(tc.projects, tc.remover, tc.cache)
			if _, err := svc.Remove(context.Background(), "org-1", "user-1"); err == nil {
				t.Fatal("Remove returned nil, want the failure")
			}
		})
	}
}

type fakeOrgAccessRemoval struct {
	count          int
	err            error
	org, principal string
}

func (f *fakeOrgAccessRemoval) Remove(_ context.Context, org, principal string) (int, error) {
	f.org, f.principal = org, principal
	return f.count, f.err
}

func TestPlatformServer_RemovePrincipalFromOrganization_IsForTrustedSystemServicesAndReportsTheCount(t *testing.T) {
	ctx := context.Background()
	removal := &fakeOrgAccessRemoval{count: 3}
	s := newPlatformScopeFixture().server(admin.WithPlatformOrganizationAccessRemoval(removal))
	req := func() *iamv1.RemovePrincipalFromOrganizationRequest {
		return &iamv1.RemovePrincipalFromOrganizationRequest{OrganizationId: "org-1", PrincipalId: "user-1"}
	}

	resp, err := s.RemovePrincipalFromOrganization(connecttest.WithRequest(t, ctx, trustedCaller(req())))
	if err != nil || resp.GetAffectedProjectCount() != 3 || removal.org != "org-1" || removal.principal != "user-1" {
		t.Fatalf("trusted: resp=%v err=%v removal=%+v", resp, err, removal)
	}

	removal.org = ""
	if _, err := s.RemovePrincipalFromOrganization(connecttest.WithRequest(t, ctx, withNonOperatorCallerHeaders(req()))); connect.CodeOf(err) != connect.CodePermissionDenied || removal.org != "" {
		t.Fatalf("non trusted: err = %v, want PermissionDenied and no removal", err)
	}

	empty := &iamv1.RemovePrincipalFromOrganizationRequest{OrganizationId: "org-1"}
	if _, err := s.RemovePrincipalFromOrganization(connecttest.WithRequest(t, ctx, trustedCaller(empty))); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("empty principal: err = %v, want InvalidArgument", err)
	}

	removal.err = errors.New("project down")
	if _, err := s.RemovePrincipalFromOrganization(connecttest.WithRequest(t, ctx, trustedCaller(req()))); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("failure: err = %v, want Unavailable", err)
	}

	bare := newPlatformScopeFixture().server()
	if _, err := bare.RemovePrincipalFromOrganization(connecttest.WithRequest(t, ctx, trustedCaller(req()))); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("not configured: err = %v, want Unimplemented", err)
	}
}

type fakeProjectPlatformClient struct {
	got  *projectv1.ListProjectIdsByOrganizationRequest
	resp *projectv1.ListProjectIdsByOrganizationResponse
	err  error
}

func (f *fakeProjectPlatformClient) ListProjectIdsByOrganization(_ context.Context, in *projectv1.ListProjectIdsByOrganizationRequest, _ ...grpc.CallOption) (*projectv1.ListProjectIdsByOrganizationResponse, error) {
	f.got = in
	return f.resp, f.err
}

func TestProjectOrganizationDirectory_ListProjectIdsByOrganization_PassesTheRequestThrough(t *testing.T) {
	client := &fakeProjectPlatformClient{resp: &projectv1.ListProjectIdsByOrganizationResponse{ProjectIds: []string{"p1"}, NextPageToken: "n"}}
	ids, next, err := admin.NewProjectOrganizationDirectory(client).ListProjectIdsByOrganization(context.Background(), "org-1", 10, "t")
	if err != nil || !reflect.DeepEqual(ids, []string{"p1"}) || next != "n" {
		t.Fatalf("ids=%v next=%q err=%v", ids, next, err)
	}
	if client.got.GetOrganizationId() != "org-1" || client.got.GetPageSize() != 10 || client.got.GetPageToken() != "t" {
		t.Fatalf("request = %v", client.got)
	}
	client.err = errors.New("down")
	if _, _, err := admin.NewProjectOrganizationDirectory(client).ListProjectIdsByOrganization(context.Background(), "org-1", 10, ""); err == nil {
		t.Fatal("want the client error")
	}
}
