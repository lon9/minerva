package registry

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
)

// fakeImageUsage answers the in-use lookup and records what it was asked.
type fakeImageUsage struct {
	usage ImageUsage
	err   error

	asked []string
}

func (f *fakeImageUsage) WorkloadsUsingImage(_ context.Context, projectID, repository, digest string) (ImageUsage, error) {
	f.asked = append(f.asked, projectID+"/"+repository+"@"+digest)
	return f.usage, f.err
}

func newInUseFixture(usage *fakeImageUsage) repoFixture {
	f := newRepoFixture(PermissionRepositoriesDelete)
	f.server = NewRepositoryServer(f.zot, f.checker, WithRepositoryAuditRecorder(f.audit),
		WithRepositoryLogger(slog.New(slog.DiscardHandler)), WithImageUsage(usage))
	return f
}

func deleteTagRequest() *registryv1.DeleteTagRequest {
	return asUser(&registryv1.DeleteTagRequest{ProjectId: testProjectID, RepositoryName: "app", TagName: "v1"})
}

func TestDeleteTagRefusesAnImageARunningWorkloadUses(t *testing.T) {
	// Arrange
	usage := &fakeImageUsage{usage: ImageUsage{Total: 3, Users: []ImageUser{{EnvironmentID: "e1", Kind: "Release", WorkloadID: "web", VersionID: "r1", Phase: "Active"}}}}
	f := newInUseFixture(usage)
	f.zot.digest = "sha256:abc"

	// Act
	_, err := f.server.DeleteTag(connecttest.WithRequest(t, context.Background(), deleteTagRequest()))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "3") || !strings.Contains(err.Error(), "web") {
		t.Fatalf("the error should say how many releases and name one: %v", err)
	}
	if strings.Join(f.zot.calls, ",") != "TagDigest "+testProjectID+"/app:v1" {
		t.Fatalf("zot calls = %v, want only the digest lookup (no delete)", f.zot.calls)
	}
	if got := usage.asked; len(got) != 1 || got[0] != testProjectID+"/app@sha256:abc" {
		t.Fatalf("asked = %v, want the tag's digest", got)
	}
	if len(f.audit.events) != 1 || f.audit.events[0].Outcome != auditlog.OutcomeDenied {
		t.Fatalf("a refused delete is recorded as denied: %+v", f.audit.events)
	}
}

func TestDeleteTagDeletesAnImageNothingUses(t *testing.T) {
	f := newInUseFixture(&fakeImageUsage{})
	f.zot.digest = "sha256:abc"

	_, err := f.server.DeleteTag(connecttest.WithRequest(t, context.Background(), deleteTagRequest()))

	if err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if got := f.zot.calls; len(got) != 2 || got[1] != "DeleteTag "+testProjectID+"/app:v1" {
		t.Fatalf("zot calls = %v", got)
	}
}

func TestDeleteTagOfAnUnknownTagSkipsTheLookupAndLetsZotAnswerNotFound(t *testing.T) {
	usage := &fakeImageUsage{}
	f := newInUseFixture(usage)
	f.zot.digestErr = ErrRepositoryNotFound
	f.zot.err = ErrRepositoryNotFound

	_, err := f.server.DeleteTag(connecttest.WithRequest(t, context.Background(), deleteTagRequest()))

	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
	if len(usage.asked) != 0 {
		t.Fatalf("nothing to protect, but the lookup ran: %v", usage.asked)
	}
}

func TestDeleteTagFailsClosedWhenTheLookupFails(t *testing.T) {
	f := newInUseFixture(&fakeImageUsage{err: errors.New("cluster b unreachable")})
	f.zot.digest = "sha256:abc"

	_, err := f.server.DeleteTag(connecttest.WithRequest(t, context.Background(), deleteTagRequest()))

	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("code = %v, want Unavailable", connect.CodeOf(err))
	}
	for _, c := range f.zot.calls {
		if strings.HasPrefix(c, "DeleteTag") {
			t.Fatalf("the tag was deleted although the lookup failed: %v", f.zot.calls)
		}
	}
	if strings.Contains(err.Error(), "cluster b") {
		t.Fatalf("the backend failure text must not reach the caller: %v", err)
	}
}

func TestDeleteRepositoryRefusesARepositoryARunningWorkloadUses(t *testing.T) {
	usage := &fakeImageUsage{usage: ImageUsage{Total: 1, Users: []ImageUser{{Kind: "Release", WorkloadID: "web", Phase: "Active"}}}}
	f := newInUseFixture(usage)

	_, err := f.server.DeleteRepository(connecttest.WithRequest(t, context.Background(), asUser(&registryv1.DeleteRepositoryRequest{ProjectId: testProjectID, RepositoryName: "app"})))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
	}
	if len(f.zot.calls) != 0 {
		t.Fatalf("zot was called: %v", f.zot.calls)
	}
	if got := usage.asked; len(got) != 1 || got[0] != testProjectID+"/app@" {
		t.Fatalf("asked = %v, want the repository with no digest", got)
	}
}

func TestDeleteWithoutALookupConfiguredDeletesAsBefore(t *testing.T) {
	f := newRepoFixture(PermissionRepositoriesDelete)

	_, err := f.server.DeleteTag(connecttest.WithRequest(t, context.Background(), deleteTagRequest()))

	if err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if got := f.zot.calls; len(got) != 1 || !strings.HasPrefix(got[0], "DeleteTag") {
		t.Fatalf("zot calls = %v, want only the delete", got)
	}
}
