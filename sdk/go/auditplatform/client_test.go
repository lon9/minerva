package auditplatform_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/sdk/go/auditplatform"
)

type fakeAdmin struct {
	auditv1.UnimplementedAuditPlatformAdminServiceServer
	actors []string
}

func (f *fakeAdmin) ListPlatformAuditEvents(_ context.Context, r *auditv1.ListPlatformAuditEventsRequest) (*auditv1.ListPlatformAuditEventsResponse, error) {
	f.actors = append(f.actors, r.GetActorId())
	if r.GetPageToken() == "" {
		return &auditv1.ListPlatformAuditEventsResponse{Events: []*auditv1.AuditEvent{{AuditEventId: "a"}}, NextPageToken: "t2"}, nil
	}
	return &auditv1.ListPlatformAuditEventsResponse{Events: []*auditv1.AuditEvent{{AuditEventId: "b"}}}, nil
}

func (f *fakeAdmin) GetPlatformAuditEvent(_ context.Context, r *auditv1.GetPlatformAuditEventRequest) (*auditv1.AuditEvent, error) {
	return &auditv1.AuditEvent{AuditEventId: r.GetAuditEventId()}, nil
}

func (f *fakeAdmin) ListArchiveBuckets(context.Context, *auditv1.ListArchiveBucketsRequest) (*auditv1.ListArchiveBucketsResponse, error) {
	return &auditv1.ListArchiveBucketsResponse{Buckets: []*auditv1.ArchiveBucket{{ProjectId: "p1", BucketName: "archive"}}}, nil
}

func newClient(t *testing.T, admin auditv1.AuditPlatformAdminServiceServer) *auditplatform.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	auditv1.RegisterAuditPlatformAdminServiceServer(srv, admin)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return auditplatform.NewClient(conn)
}

func TestListPlatformAuditEvents_FollowsPagesAndKeepsTheFilter(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	c := newClient(t, admin)

	// Act
	var ids []string
	for ev, err := range c.ListPlatformAuditEvents(context.Background(), &auditv1.ListPlatformAuditEventsRequest{ActorId: "u1"}) {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ev.GetAuditEventId())
	}

	// Assert
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Fatalf("ids = %v, want [a b]", ids)
	}
	if len(admin.actors) != 2 || admin.actors[1] != "u1" {
		t.Fatalf("filter not kept across pages: %v", admin.actors)
	}
}

func TestGetPlatformAuditEvent_ReturnsTheEvent(t *testing.T) {
	// Arrange
	c := newClient(t, &fakeAdmin{})

	// Act
	ev, err := c.GetPlatformAuditEvent(context.Background(), "e9")

	// Assert
	if err != nil || ev.GetAuditEventId() != "e9" {
		t.Fatalf("got %v, %v", ev, err)
	}
}

func TestListArchiveBuckets_ReturnsTheBuckets(t *testing.T) {
	// Arrange
	c := newClient(t, &fakeAdmin{})

	// Act
	buckets, err := c.ListArchiveBuckets(context.Background())

	// Assert
	if err != nil || len(buckets) != 1 || buckets[0].GetProjectId() != "p1" || buckets[0].GetBucketName() != "archive" {
		t.Fatalf("got %v, %v", buckets, err)
	}
}
