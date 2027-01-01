package audit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/auditrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

type fakeArchiveLister struct {
	policies []auditrepo.RetentionPolicy
	err      error
	calls    int
}

func (f *fakeArchiveLister) ListArchiveEnabled(context.Context) ([]auditrepo.RetentionPolicy, error) {
	f.calls++
	return f.policies, f.err
}

func newArchiveBucketsServer(t *testing.T, lister ArchivePolicyLister) *PlatformServer {
	t.Helper()
	srv, err := NewPlatformServer(PlatformDeps{
		Events:            &fakeEventReader{},
		InternalProjectID: testInternalProject,
		ArchivePolicies:   lister,
	})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func TestListArchiveBucketsReturnsEachArchiveEnabledProjectsBucket(t *testing.T) {
	// Arrange
	lister := &fakeArchiveLister{policies: []auditrepo.RetentionPolicy{
		{ProjectID: "p-1", ArchiveEnabled: true, ArchiveBucket: "audit-a"},
		{ProjectID: "p-2", ArchiveEnabled: true, ArchiveBucket: "audit-b"},
	}}
	srv := newArchiveBucketsServer(t, lister)
	req := withOperator(&auditv1.ListArchiveBucketsRequest{}, "op-1")

	// Act
	resp, err := srv.ListArchiveBuckets(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListArchiveBuckets: %v", err)
	}
	got := resp.GetBuckets()
	if len(got) != 2 || got[0].GetProjectId() != "p-1" || got[0].GetBucketName() != "audit-a" ||
		got[1].GetProjectId() != "p-2" || got[1].GetBucketName() != "audit-b" {
		t.Errorf("buckets = %v", got)
	}
}

func TestListArchiveBucketsDeniesACallerWhoIsNotAnOperatorOrTrusted(t *testing.T) {
	lister := &fakeArchiveLister{}
	srv := newArchiveBucketsServer(t, lister)
	req := withUser(&auditv1.ListArchiveBucketsRequest{}, "user-1")

	_, err := srv.ListArchiveBuckets(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
	if lister.calls != 0 {
		t.Errorf("policies read %d times for a denied caller", lister.calls)
	}
}

func TestListArchiveBucketsHidesStoreErrors(t *testing.T) {
	srv := newArchiveBucketsServer(t, &fakeArchiveLister{err: errors.New("pq: password=secret")})
	req := withOperator(&auditv1.ListArchiveBucketsRequest{}, "op-1")

	_, err := srv.ListArchiveBuckets(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
	if err != nil && strings.Contains(err.Error(), "secret") {
		t.Errorf("store error leaked to the caller: %v", err)
	}
}

func TestListArchiveBucketsIsUnimplementedWithoutAPolicySource(t *testing.T) {
	srv := newArchiveBucketsServer(t, nil)
	req := withOperator(&auditv1.ListArchiveBucketsRequest{}, "op-1")

	_, err := srv.ListArchiveBuckets(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeUnimplemented)
}
