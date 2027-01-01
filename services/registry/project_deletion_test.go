package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// fakePurger answers OnProjectDeleted with canned results.
type fakePurger struct {
	remaining int
	err       error
	gotID     string
	calls     int
}

func (f *fakePurger) PurgeProject(_ context.Context, projectID string) (int, error) {
	f.calls++
	f.gotID = projectID
	return f.remaining, f.err
}

// memZot is a stateful zotOps: repository name (project-relative) -> tags per project.
type memZot struct {
	repos map[string]map[string][]string // project -> repo -> tags
	// stuck repos keep their tags when deleted (a push raced the purge, or zot refused).
	stuck map[string]bool
	// failList / failDelete inject errors.
	failList   error
	failDelete map[string]error
	deletes    []string
}

func (m *memZot) ListRepositories(_ context.Context, projectID string) ([]string, error) {
	if m.failList != nil {
		return nil, m.failList
	}
	var names []string
	for name := range m.repos[projectID] {
		names = append(names, name)
	}
	return names, nil
}

func (m *memZot) ListTags(_ context.Context, projectID, repository string) ([]string, error) {
	tags, ok := m.repos[projectID][repository]
	if !ok {
		return nil, ErrRepositoryNotFound
	}
	return tags, nil
}

func (m *memZot) DeleteRepository(_ context.Context, projectID, repository string) (int, error) {
	if err := m.failDelete[repository]; err != nil {
		if errors.Is(err, ErrRepositoryNotFound) {
			delete(m.repos[projectID], repository) // it vanished between the listing and the delete
		}
		return 0, err
	}
	tags, ok := m.repos[projectID][repository]
	if !ok {
		return 0, ErrRepositoryNotFound
	}
	m.deletes = append(m.deletes, projectID+"/"+repository)
	if !m.stuck[repository] {
		m.repos[projectID][repository] = nil
	}
	return len(tags), nil
}

func (m *memZot) DeleteTag(context.Context, string, string, string) error { return nil }

func TestPurgeProjectDeletesEveryRepositoryOfTheProjectOnly(t *testing.T) {
	// Arrange
	zot := &memZot{repos: map[string]map[string][]string{
		testProjectID:  {"app": {"v1", "v2"}, "team/api": {"v1"}},
		otherProjectID: {"secret": {"v1"}},
	}}

	// Act
	remaining, err := NewProjectPurger(zot).PurgeProject(context.Background(), testProjectID)

	// Assert
	if err != nil {
		t.Fatalf("PurgeProject: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining = %d, want 0", remaining)
	}
	if len(zot.deletes) != 2 {
		t.Fatalf("deletes = %v, want exactly the project's two repositories", zot.deletes)
	}
	if got := zot.repos[otherProjectID]["secret"]; len(got) != 1 {
		t.Fatalf("another project's repository was touched: %v", got)
	}
}

func TestPurgeProjectCountsRepositoriesStillHoldingTagsAsRemaining(t *testing.T) {
	// Arrange
	zot := &memZot{
		repos: map[string]map[string][]string{testProjectID: {"app": {"v1"}, "worker": {"v1"}}},
		stuck: map[string]bool{"worker": true},
	}

	// Act
	remaining, err := NewProjectPurger(zot).PurgeProject(context.Background(), testProjectID)

	// Assert
	if err != nil {
		t.Fatalf("PurgeProject: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("remaining = %d, want 1", remaining)
	}
}

func TestPurgeProjectIsIdempotentAndIgnoresEmptyRepositoryShells(t *testing.T) {
	// Arrange: zot keeps a tag-less repository listed in its catalog after the tags are gone.
	zot := &memZot{repos: map[string]map[string][]string{testProjectID: {"app": {"v1"}}}}
	purger := NewProjectPurger(zot)
	if _, err := purger.PurgeProject(context.Background(), testProjectID); err != nil {
		t.Fatalf("first PurgeProject: %v", err)
	}

	// Act
	remaining, err := purger.PurgeProject(context.Background(), testProjectID)

	// Assert
	if err != nil || remaining != 0 {
		t.Fatalf("second PurgeProject = (%d, %v), want (0, nil)", remaining, err)
	}
}

func TestPurgeProjectOfAProjectWithNoRepositoriesIsDone(t *testing.T) {
	// Arrange
	zot := &memZot{repos: map[string]map[string][]string{}}

	// Act
	remaining, err := NewProjectPurger(zot).PurgeProject(context.Background(), testProjectID)

	// Assert
	if err != nil || remaining != 0 {
		t.Fatalf("PurgeProject = (%d, %v), want (0, nil)", remaining, err)
	}
}

func TestPurgeProjectToleratesARepositoryThatVanishesMidway(t *testing.T) {
	// Arrange
	zot := &memZot{
		repos:      map[string]map[string][]string{testProjectID: {"app": {"v1"}, "gone": {"v1"}}},
		failDelete: map[string]error{"gone": ErrRepositoryNotFound},
	}

	// Act
	remaining, err := NewProjectPurger(zot).PurgeProject(context.Background(), testProjectID)

	// Assert
	if err != nil {
		t.Fatalf("PurgeProject: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining = %d, want 0", remaining)
	}
	if len(zot.deletes) != 1 || zot.deletes[0] != testProjectID+"/app" {
		t.Fatalf("deletes = %v, want only app", zot.deletes)
	}
}

func TestPurgeProjectReturnsAnErrorWhenListingOrDeletingFails(t *testing.T) {
	cases := map[string]*memZot{
		"list fails": {repos: map[string]map[string][]string{}, failList: ErrZotUnavailable},
		"delete fails": {
			repos:      map[string]map[string][]string{testProjectID: {"app": {"v1"}}},
			failDelete: map[string]error{"app": ErrZotUnavailable},
		},
	}
	for name, zot := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := NewProjectPurger(zot).PurgeProject(context.Background(), testProjectID)

			// Assert
			if !errors.Is(err, ErrZotUnavailable) {
				t.Fatalf("err = %v, want ErrZotUnavailable", err)
			}
		})
	}
}

func TestPurgeProjectRejectsAMalformedProjectID(t *testing.T) {
	// Act
	_, err := NewProjectPurger(&memZot{}).PurgeProject(context.Background(), "../etc")

	// Assert
	if !errors.Is(err, ErrInvalidName) {
		t.Fatalf("err = %v, want ErrInvalidName", err)
	}
}

func deletedAs(projectID string, headers map[string]string) *serviceoperatorv1.OnProjectDeletedRequest {
	req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func TestOnProjectDeletedMapsThePurgeResultToAStatus(t *testing.T) {
	cases := map[string]struct {
		purger     *fakePurger
		wantStatus serviceoperatorv1.OnProjectDeletedResponse_Status
		wantReason bool
	}{
		"nothing remains": {&fakePurger{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, false},
		"tags remain":     {&fakePurger{remaining: 2}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, false},
		"purge fails":     {&fakePurger{err: ErrZotUnavailable}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			server := NewServiceOperatorServer(c.purger, &fakeProjectAgentGranter{})

			// Act
			resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), deletedAs(testProjectID, trustedSystemServiceHeaders)))

			// Assert
			if err != nil {
				t.Fatalf("OnProjectDeleted: %v", err)
			}
			if resp.GetStatus() != c.wantStatus {
				t.Fatalf("status = %v, want %v", resp.GetStatus(), c.wantStatus)
			}
			if (resp.GetReason() != "") != c.wantReason {
				t.Fatalf("reason = %q, wantReason = %v", resp.GetReason(), c.wantReason)
			}
			if c.purger.gotID != testProjectID {
				t.Fatalf("purged %q, want %q", c.purger.gotID, testProjectID)
			}
		})
	}
}

func TestOnProjectDeletedRejectsEmptyProjectAndUntrustedCallersWithoutPurging(t *testing.T) {
	tests := []struct {
		name    string
		project string
		headers map[string]string
		want    connect.Code
	}{
		{"empty project id", "", trustedSystemServiceHeaders, connect.CodeInvalidArgument},
		{"plain user", testProjectID, plainUserHeaders, connect.CodePermissionDenied},
		{"operator is not a trusted system service", testProjectID, operatorHeaders, connect.CodePermissionDenied},
		{"no principal", testProjectID, map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			purger := &fakePurger{}

			// Act
			_, err := NewServiceOperatorServer(purger, &fakeProjectAgentGranter{}).OnProjectDeleted(connecttest.WithRequest(t, context.Background(), deletedAs(tt.project, tt.headers)))

			// Assert
			var ce *connect.Error
			if !errors.As(err, &ce) || ce.Code() != tt.want {
				t.Fatalf("err = %v, want code %v", err, tt.want)
			}
			if purger.calls != 0 {
				t.Fatalf("purger called %d times for a refused request, want 0", purger.calls)
			}
		})
	}
}
