package registry

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
)

// fakeZotOps records what the handler forwards to zot.
type fakeZotOps struct {
	repos   []string
	tags    []string
	deleted int
	err     error
	calls   []string
	// digest and digestErr answer TagDigest.
	digest    string
	digestErr error
}

func (f *fakeZotOps) TagDigest(_ context.Context, projectID, repository, tag string) (string, error) {
	f.calls = append(f.calls, "TagDigest "+projectID+"/"+repository+":"+tag)
	return f.digest, f.digestErr
}

func (f *fakeZotOps) ListRepositories(_ context.Context, projectID string) ([]string, error) {
	f.calls = append(f.calls, "ListRepositories "+projectID)
	return f.repos, f.err
}

func (f *fakeZotOps) ListTags(_ context.Context, projectID, repository string) ([]string, error) {
	f.calls = append(f.calls, "ListTags "+projectID+"/"+repository)
	return f.tags, f.err
}

func (f *fakeZotOps) DeleteRepository(_ context.Context, projectID, repository string) (int, error) {
	f.calls = append(f.calls, "DeleteRepository "+projectID+"/"+repository)
	return f.deleted, f.err
}

func (f *fakeZotOps) DeleteTag(_ context.Context, projectID, repository, tag string) error {
	f.calls = append(f.calls, "DeleteTag "+projectID+"/"+repository+":"+tag)
	return f.err
}

func asUser[T any](req *T) *T {
	for k, v := range plainUserHeaders {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

type repoFixture struct {
	server  *RepositoryServer
	zot     *fakeZotOps
	checker *fakeChecker
	audit   *recordingAudit
}

func newRepoFixture(allowed ...string) repoFixture {
	allow := map[[2]string]bool{}
	for _, key := range allowed {
		allow[[2]string{testProjectID, key}] = true
	}
	zot := &fakeZotOps{}
	checker := &fakeChecker{allow: allow}
	audit := &recordingAudit{}
	server := NewRepositoryServer(zot, checker, WithRepositoryAuditRecorder(audit), WithRepositoryLogger(slog.New(slog.DiscardHandler)))
	return repoFixture{server: server, zot: zot, checker: checker, audit: audit}
}

func TestListRepositoriesReturnsTheProjectsRepositoriesWhenReadIsAllowed(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesRead)
	f.zot.repos = []string{"app", "team/api"}

	// Act
	resp, err := f.server.ListRepositories(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.ListRepositoriesRequest{ProjectId: testProjectID})))

	// Assert
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	if strings.Join(resp.GetRepositories(), ",") != "app,team/api" {
		t.Fatalf("repositories = %v", resp.GetRepositories())
	}
}

func TestListTagsReturnsTagsWhenReadIsAllowed(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesRead)
	f.zot.tags = []string{"v1", "v2"}

	// Act
	resp, err := f.server.ListTags(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.ListTagsRequest{ProjectId: testProjectID, RepositoryName: "app"})))

	// Assert
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if strings.Join(resp.GetTags(), ",") != "v1,v2" {
		t.Fatalf("tags = %v", resp.GetTags())
	}
}

func TestDeleteRepositoryDeletesAndReportsTheCountWhenDeleteIsAllowed(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesDelete)
	f.zot.deleted = 3

	// Act
	resp, err := f.server.DeleteRepository(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteRepositoryRequest{ProjectId: testProjectID, RepositoryName: "app"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteRepository: %v", err)
	}
	if resp.GetDeletedTagCount() != 3 {
		t.Fatalf("deleted_tag_count = %d, want 3", resp.GetDeletedTagCount())
	}
	if len(f.audit.events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(f.audit.events))
	}
	e := f.audit.events[0]
	if e.Action != "registry.repositories.delete" || e.ProjectID != testProjectID || e.ResourceID != "app" || e.Outcome != auditlog.OutcomeSuccess || e.ActorID != "user-1" {
		t.Fatalf("audit event = %+v", e)
	}
}

func TestDeleteTagDeletesAndAuditsTheTagWhenDeleteIsAllowed(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesDelete)

	// Act
	_, err := f.server.DeleteTag(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteTagRequest{ProjectId: testProjectID, RepositoryName: "app", TagName: "v1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if got := f.zot.calls; len(got) != 1 || got[0] != "DeleteTag "+testProjectID+"/app:v1" {
		t.Fatalf("zot calls = %v", got)
	}
	e := f.audit.events[0]
	if e.Action != "registry.tags.delete" || e.ResourceID != "app" || !strings.Contains(e.Metadata, `"tag":"v1"`) {
		t.Fatalf("audit event = %+v", e)
	}
}

func TestEveryRPCChecksTheRightPermissionBeforeTouchingZot(t *testing.T) {
	// Each RPC is attempted by a principal that holds every permission except the one it needs.
	cases := map[string]struct {
		needs string
		call  func(s *RepositoryServer) error
	}{
		"ListRepositories": {PermissionRepositoriesRead, func(s *RepositoryServer) error {
			_, err := s.ListRepositories(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.ListRepositoriesRequest{ProjectId: testProjectID})))
			return err
		}},
		"ListTags": {PermissionRepositoriesRead, func(s *RepositoryServer) error {
			_, err := s.ListTags(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.ListTagsRequest{ProjectId: testProjectID, RepositoryName: "app"})))
			return err
		}},
		"DeleteRepository": {PermissionRepositoriesDelete, func(s *RepositoryServer) error {
			_, err := s.DeleteRepository(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteRepositoryRequest{ProjectId: testProjectID, RepositoryName: "app"})))
			return err
		}},
		"DeleteTag": {PermissionRepositoriesDelete, func(s *RepositoryServer) error {
			_, err := s.DeleteTag(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteTagRequest{ProjectId: testProjectID, RepositoryName: "app", TagName: "v1"})))
			return err
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: everything but the needed key (write must not stand in for delete or read).
			var others []string
			for _, key := range AllPermissionKeys {
				if key != c.needs {
					others = append(others, key)
				}
			}
			f := newRepoFixture(others...)

			// Act
			err := c.call(f.server)

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
			}
			if f.checker.last.GetPermissionKey() != c.needs {
				t.Fatalf("checked %q, want %q", f.checker.last.GetPermissionKey(), c.needs)
			}
			if len(f.zot.calls) != 0 {
				t.Fatalf("zot calls %v after a denial, want none", f.zot.calls)
			}
			// A refused delete is audited (IMP-26); a refused read is not.
			wantEvents := 0
			if c.needs == PermissionRepositoriesDelete {
				wantEvents = 1
			}
			if len(f.audit.events) != wantEvents {
				t.Fatalf("audit events %v after a denial, want %d", f.audit.events, wantEvents)
			}
			if wantEvents == 1 {
				if e := f.audit.events[0]; e.Outcome != auditlog.OutcomeDenied || e.ProjectID != testProjectID || e.ResourceID != "app" || e.ActorID != "user-1" {
					t.Fatalf("audit event = %+v, want a denied event for app in %s", e, testProjectID)
				}
			}
		})
	}
}

func TestRepositoryRPCsDenyWhenTheCallerIsMissing(t *testing.T) {
	// Arrange
	f := newRepoFixture(AllPermissionKeys...)

	// Act: no ForwardAuth headers at all.
	_, err := f.server.ListRepositories(connecttest.WithRequest(t, context.Background(), &registryv1.ListRepositoriesRequest{ProjectId: testProjectID}))

	// Assert
	if err == nil || len(f.zot.calls) != 0 {
		t.Fatalf("err = %v, zot calls = %v, want an error and no zot call", err, f.zot.calls)
	}
}

func TestRepositoryRPCsMapZotErrorsToConnectCodes(t *testing.T) {
	cases := map[string]struct {
		err      error
		wantCode connect.Code
		leak     string
	}{
		"invalid name":     {ErrInvalidName, connect.CodeInvalidArgument, ""},
		"not found":        {ErrRepositoryNotFound, connect.CodeNotFound, ""},
		"zot unavailable":  {errors.Join(ErrZotUnavailable, errors.New("dial tcp 10.0.0.9:5000: refused")), connect.CodeUnavailable, "10.0.0.9"},
		"unexpected error": {errors.New("boom secret"), connect.CodeInternal, "secret"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newRepoFixture(PermissionRepositoriesDelete)
			f.zot.err = c.err

			// Act
			_, err := f.server.DeleteRepository(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteRepositoryRequest{ProjectId: testProjectID, RepositoryName: "app"})))

			// Assert
			if connect.CodeOf(err) != c.wantCode {
				t.Fatalf("code = %v (%v), want %v", connect.CodeOf(err), err, c.wantCode)
			}
			if c.leak != "" && strings.Contains(err.Error(), c.leak) {
				t.Fatalf("error %q leaks backend detail %q", err, c.leak)
			}
			if len(f.audit.events) != 0 {
				t.Fatalf("audit events = %v after a failed delete, want none", f.audit.events)
			}
		})
	}
}

func TestRepositoryRPCsLabelAnUnreachableZotAsBackendUnavailable(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesDelete)
	f.zot.err = errors.Join(ErrZotUnavailable, errors.New("dial tcp 10.0.0.9:5000: refused"))

	// Act
	_, err := f.server.DeleteRepository(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteRepositoryRequest{ProjectId: testProjectID, RepositoryName: "app"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnavailable || connecterr.ReasonOf(err) != connecterr.ReasonUnavailable {
		t.Fatalf("err = %v, reason = %q, want Unavailable with %s", err, connecterr.ReasonOf(err), connecterr.ReasonUnavailable)
	}
}

func TestDeleteRepositoryDenialForAnIDThatCannotBeAProjectIsNotAudited(t *testing.T) {
	// Arrange: the refused caller controls project_id, so it must not open an audit scope.
	f := newRepoFixture()

	// Act
	_, err := f.server.DeleteRepository(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteRepositoryRequest{ProjectId: "not-a-uuid", RepositoryName: "app"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied || len(f.audit.events) != 0 {
		t.Fatalf("code = %v, audit = %v, want PermissionDenied and no event", connect.CodeOf(err), f.audit.events)
	}
}

func TestListRepositoriesPagesInNameOrderWithANextPageToken(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesRead)
	f.zot.repos = []string{"a", "b", "c", "d", "e"}
	list := func(token string) *registryv1.ListRepositoriesResponse {
		resp, err := f.server.ListRepositories(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.ListRepositoriesRequest{ProjectId: testProjectID, PageSize: 2, PageToken: token})))
		if err != nil {
			t.Fatalf("ListRepositories: %v", err)
		}
		return resp
	}

	// Act
	first := list("")
	second := list(first.GetNextPageToken())
	third := list(second.GetNextPageToken())

	// Assert
	got := strings.Join(first.GetRepositories(), ",") + "|" + strings.Join(second.GetRepositories(), ",") + "|" + strings.Join(third.GetRepositories(), ",")
	if got != "a,b|c,d|e" {
		t.Fatalf("pages = %s", got)
	}
	if third.GetNextPageToken() != "" {
		t.Fatalf("last page must have no next_page_token, got %q", third.GetNextPageToken())
	}
}

func TestListTagsPagesWithANextPageToken(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesRead)
	f.zot.tags = []string{"v1", "v2", "v3"}
	list := func(token string) *registryv1.ListTagsResponse {
		resp, err := f.server.ListTags(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.ListTagsRequest{ProjectId: testProjectID, RepositoryName: "app", PageSize: 2, PageToken: token})))
		if err != nil {
			t.Fatalf("ListTags: %v", err)
		}
		return resp
	}

	// Act
	first := list("")
	second := list(first.GetNextPageToken())

	// Assert
	if strings.Join(first.GetTags(), ",") != "v1,v2" || strings.Join(second.GetTags(), ",") != "v3" || second.GetNextPageToken() != "" {
		t.Fatalf("pages = %v / %v", first, second)
	}
}

func TestListRepositoriesRejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	f := newRepoFixture(PermissionRepositoriesRead)

	// Act
	_, err := f.server.ListRepositories(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.ListRepositoriesRequest{ProjectId: testProjectID, PageToken: "***"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}
