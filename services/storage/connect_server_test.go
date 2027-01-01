package storage_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/connecterr"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/storage"
)

// fakeBucketOps records what the Connect handler forwards.
type fakeBucketOps struct {
	b    *paasv1beta1.Bucket
	list []paasv1beta1.Bucket
	next string
	err  error

	calls                                 int
	gotProject, gotName, gotEnvRef, gotTk string
	gotPageSize                           int
	gotLabels                             map[string]string
	gotEtag                               string
}

func (f *fakeBucketOps) CreateBucket(_ context.Context, projectID, name, envRef string, labels map[string]string, _ string) (*paasv1beta1.Bucket, error) {
	f.calls++
	f.gotProject, f.gotName, f.gotEnvRef, f.gotLabels = projectID, name, envRef, labels
	return f.b, f.err
}

func (f *fakeBucketOps) UpdateBucketLabels(_ context.Context, projectID, name string, labels map[string]string, tag string) (*paasv1beta1.Bucket, error) {
	f.calls++
	f.gotProject, f.gotName, f.gotLabels, f.gotEtag = projectID, name, labels, tag
	return f.b, f.err
}

func (f *fakeBucketOps) GetBucket(_ context.Context, projectID, name string) (*paasv1beta1.Bucket, error) {
	f.calls++
	f.gotProject, f.gotName = projectID, name
	return f.b, f.err
}

func (f *fakeBucketOps) GetLimits(_ context.Context, projectID string) ([]storage.ResourceLimit, error) {
	f.calls++
	f.gotProject = projectID
	return []storage.ResourceLimit{{Resource: "buckets", Limit: 50, Used: 12}}, f.err
}

func (f *fakeBucketOps) ListBuckets(_ context.Context, projectID string, pageSize int, token string) ([]paasv1beta1.Bucket, string, error) {
	f.calls++
	f.gotProject, f.gotPageSize, f.gotTk = projectID, pageSize, token
	return f.list, f.next, f.err
}

func (f *fakeBucketOps) DeleteBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error) {
	return f.GetBucket(ctx, projectID, name)
}

func (f *fakeBucketOps) RestoreBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error) {
	return f.GetBucket(ctx, projectID, name)
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleBucket() *paasv1beta1.Bucket {
	b := existingBucket("assets", testProject)
	b.CreationTimestamp = metav1.NewTime(time.Unix(7000, 0))
	b.Spec.EnvironmentRef = "env-1"
	at := metav1.NewTime(time.Unix(7100, 0))
	b.Spec.DeletionRequestedAt = &at
	b.Status = paasv1beta1.BucketStatus{
		PhysicalName: "bkt-uid", VersioningEnabled: true,
		Conditions: []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Done", Message: "ok"}},
	}
	return b
}

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func TestServer_CreateBucket_TranslatesRequestAndResponse(t *testing.T) {
	ops := &fakeBucketOps{b: sampleBucket()}
	authz := authztest.NewAllowAllPermissionChecker()
	s := storage.NewServer(ops, authz)

	resp, err := s.CreateBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.CreateBucketRequest{
		ProjectId: testProject, Name: "assets", EnvironmentRef: "env-1",
	})))

	require.NoError(t, err)
	require.Equal(t, "storage.buckets.create", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	require.Equal(t, []string{testProject, "assets", "env-1"}, []string{ops.gotProject, ops.gotName, ops.gotEnvRef})
	got := resp
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, "assets", got.GetName())
	require.Equal(t, "env-1", got.GetEnvironmentRef())
	require.Equal(t, "bkt-uid", got.GetPhysicalName())
	require.True(t, got.GetVersioningEnabled())
	require.Equal(t, int64(7100), got.GetDeleteRequestTime().GetSeconds())
	require.Equal(t, "Done", got.GetConditions()[0].GetReason())
	require.Equal(t, int64(7000), got.GetCreateTime().GetSeconds())
}

func TestServer_LiveBucketHasNoDeletionRequestedAt(t *testing.T) {
	b := sampleBucket()
	b.Spec.DeletionRequestedAt = nil
	s := storage.NewServer(&fakeBucketOps{b: b}, authztest.NewAllowAllPermissionChecker())

	resp, err := s.GetBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.GetBucketRequest{ProjectId: testProject, BucketName: "assets"})))

	require.NoError(t, err)
	require.Nil(t, resp.GetDeleteRequestTime())
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*storage.Server) error
	}{
		{"CreateBucket", "storage.buckets.create", func(s *storage.Server) error {
			_, err := s.CreateBucket(connecttest.WithRequest(t, ctx, withCaller(&storagev1.CreateBucketRequest{ProjectId: testProject})))
			return err
		}},
		{"GetBucket", "storage.buckets.read", func(s *storage.Server) error {
			_, err := s.GetBucket(connecttest.WithRequest(t, ctx, withCaller(&storagev1.GetBucketRequest{ProjectId: testProject})))
			return err
		}},
		{"GetLimits", "storage.buckets.read", func(s *storage.Server) error {
			_, err := s.GetLimits(connecttest.WithRequest(t, ctx, withCaller(&storagev1.GetLimitsRequest{ProjectId: testProject})))
			return err
		}},
		{"ListBuckets", "storage.buckets.read", func(s *storage.Server) error {
			_, err := s.ListBuckets(connecttest.WithRequest(t, ctx, withCaller(&storagev1.ListBucketsRequest{ProjectId: testProject})))
			return err
		}},
		{"DeleteBucket", "storage.buckets.delete", func(s *storage.Server) error {
			_, err := s.DeleteBucket(connecttest.WithRequest(t, ctx, withCaller(&storagev1.DeleteBucketRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateBucket", "storage.buckets.update", func(s *storage.Server) error {
			_, err := s.UpdateBucket(connecttest.WithRequest(t, ctx, withCaller(&storagev1.UpdateBucketRequest{ProjectId: testProject})))
			return err
		}},
		{"RestoreBucket", "storage.buckets.update", func(s *storage.Server) error {
			_, err := s.RestoreBucket(connecttest.WithRequest(t, ctx, withCaller(&storagev1.RestoreBucketRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakeBucketOps{b: sampleBucket()}
			authz := authztest.NewDenyAllPermissionChecker()

			err := tc.call(storage.NewServer(ops, authz))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	ops := &fakeBucketOps{b: sampleBucket()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	_, err := storage.NewServer(ops, authz).GetBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.GetBucketRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"not found", storage.ErrBucketNotFound, connect.CodeNotFound},
		{"already exists", storage.ErrBucketAlreadyExists, connect.CodeAlreadyExists},
		{"bucket quota exceeded", storage.ErrBucketQuotaExceeded, connect.CodeResourceExhausted},
		{"invalid argument", storage.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := storage.NewServer(&fakeBucketOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			_, err := s.GetBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.GetBucketRequest{ProjectId: testProject})))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_BucketQuotaExceededCarriesTheQuotaReason(t *testing.T) {
	// Arrange
	s := storage.NewServer(&fakeBucketOps{err: storage.ErrBucketQuotaExceeded}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.GetBucketRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connecterr.ReasonQuotaExceeded, connecterr.ReasonOf(err))
}

func TestServer_InternalErrorDoesNotLeakItsText(t *testing.T) {
	s := storage.NewServer(&fakeBucketOps{err: errors.New("secret detail")}, authztest.NewAllowAllPermissionChecker())

	_, err := s.GetBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.GetBucketRequest{ProjectId: testProject})))

	require.NotContains(t, err.Error(), "secret detail")
}

func TestServer_ListBuckets_TranslatesRequestAndResponse(t *testing.T) {
	ops := &fakeBucketOps{list: []paasv1beta1.Bucket{*sampleBucket()}, next: "tok"}
	s := storage.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	resp, err := s.ListBuckets(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.ListBucketsRequest{ProjectId: testProject, PageSize: 7, PageToken: "p"})))

	require.NoError(t, err)
	require.Equal(t, 7, ops.gotPageSize)
	require.Equal(t, "p", ops.gotTk)
	require.Len(t, resp.GetBuckets(), 1)
	require.Equal(t, "tok", resp.GetNextPageToken())
}

func TestServer_RecordsAuditEventsForSuccessfulMutations(t *testing.T) {
	cases := []struct {
		name   string
		action string
		call   func(*storage.Server) error
	}{
		{"create", "storage.buckets.create", func(s *storage.Server) error {
			_, err := s.CreateBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.CreateBucketRequest{ProjectId: testProject, Name: "assets"})))
			return err
		}},
		{"delete", "storage.buckets.delete", func(s *storage.Server) error {
			_, err := s.DeleteBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.DeleteBucketRequest{ProjectId: testProject, BucketName: "assets"})))
			return err
		}},
		{"restore", "storage.buckets.restore", func(s *storage.Server) error {
			_, err := s.RestoreBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.RestoreBucketRequest{ProjectId: testProject, BucketName: "assets"})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &captureRecorder{}
			s := storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewAllowAllPermissionChecker(), storage.WithAuditRecorder(rec))

			require.NoError(t, tc.call(s))

			require.Len(t, rec.events, 1)
			e := rec.events[0]
			require.Equal(t, tc.action, e.Action)
			require.Equal(t, "bucket", e.ResourceType)
			require.Equal(t, "assets", e.ResourceID)
			require.Equal(t, testProject, e.ProjectID)
			require.Equal(t, "user-1", e.ActorID)
			require.Equal(t, auditlog.ActorUser, e.ActorType)
			require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
			var meta map[string]any
			require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
		})
	}
}

func TestServer_DoesNotRecordSuccessAuditEventForReadsOrFailures(t *testing.T) {
	rec := &captureRecorder{}
	failing := storage.NewServer(&fakeBucketOps{err: errors.New("boom")}, authztest.NewAllowAllPermissionChecker(), storage.WithAuditRecorder(rec))
	reader := storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewAllowAllPermissionChecker(), storage.WithAuditRecorder(rec))

	_, e2 := failing.CreateBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.CreateBucketRequest{ProjectId: testProject, Name: "assets"})))
	_, e3 := reader.GetBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.GetBucketRequest{ProjectId: testProject, BucketName: "assets"})))

	require.Error(t, e2)
	require.NoError(t, e3)
	require.Empty(t, rec.events)
}

func TestServer_RecordsDeniedAuditEventWhenPermissionIsRefused(t *testing.T) {
	rec := &captureRecorder{}
	denied := storage.NewServer(&fakeBucketOps{b: sampleBucket()}, authztest.NewDenyAllPermissionChecker(), storage.WithAuditRecorder(rec))

	_, err := denied.CreateBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.CreateBucketRequest{ProjectId: testProject, Name: "assets"})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Len(t, rec.events, 1)
	require.Equal(t, auditlog.OutcomeDenied, rec.events[0].Outcome)
	require.Equal(t, testProject, rec.events[0].ProjectID)
}

func trustedRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SucceedsForTrustedCaller(t *testing.T) {
	_, err := storage.NewServiceOperatorServer(&fakeProjectBucketPurger{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	require.NoError(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RequiresTrustedSystemService(t *testing.T) {
	_, err := storage.NewServiceOperatorServer(&fakeProjectBucketPurger{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), withCaller(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	require.Error(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RejectsEmptyProjectID(t *testing.T) {
	_, err := storage.NewServiceOperatorServer(&fakeProjectBucketPurger{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPermissionsRoleAndOptInLifecycle(t *testing.T) {
	resp, err := storage.NewServiceOperatorServer(&fakeProjectBucketPurger{}).DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	keys := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		keys[p.GetKey()] = p.GetTier()
	}
	require.Len(t, keys, 10)
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER, keys["storage.objects.read"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER, keys["storage.objects.write"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER, keys["storage.notifications.receive"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER, keys["storage.buckets.read"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER, keys["storage.data.read"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER, keys["storage.buckets.create"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER, keys["storage.buckets.update"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER, keys["storage.data.write"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER, keys["storage.buckets.delete"])
	require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER, keys["storage.data.delete"])
	roles := map[string][]string{}
	for _, r := range resp.GetPredefinedRoles() {
		roles[r.GetName()] = r.GetPermissionKeys()
	}
	require.Len(t, roles, 2)
	require.Equal(t, []string{"storage.data.write"}, roles["storage.data.writer"])
	// Audit Log Service binds this to itself to verify an archive bucket
	// exists; it must not carry any data-plane permission.
	require.Equal(t, []string{"storage.buckets.read"}, roles["storage.buckets.reader"])
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, resp.GetLifecycle().GetEnablement())
	require.NotEmpty(t, resp.GetLifecycle().GetDescription(), "the service must declare the description the Services page shows")
	require.Empty(t, resp.GetLifecycle().GetDependsOn(), "design: depends_on is empty")
	require.True(t, resp.GetLifecycle().GetHandlesProjectDeletion())
}

func TestServiceOperatorServer_DescribeCatalog_RequiresOperatorOrTrustedSystemService(t *testing.T) {
	_, err := storage.NewServiceOperatorServer(&fakeProjectBucketPurger{}).DescribeCatalog(connecttest.WithRequest(t, context.Background(), withCaller(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.Error(t, err)
}

func TestAllPermissionKeys_listsEverySpecKeyExceptTheNotificationOnlyOne(t *testing.T) {
	var fromSpecs []string
	for _, s := range storage.PermissionSpecs {
		if s.Key != storage.PermissionNotificationsReceive {
			fromSpecs = append(fromSpecs, s.Key)
		}
	}
	require.ElementsMatch(t, fromSpecs, storage.AllPermissionKeys)
}

func TestServer_GetLimits_ReturnsTheLimitsTheServiceReports(t *testing.T) {
	// Arrange
	ops := &fakeBucketOps{}
	s := storage.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetLimits(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.GetLimitsRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetLimits(), 1)
	require.Equal(t, "buckets", resp.GetLimits()[0].GetResource())
	require.Equal(t, int32(50), resp.GetLimits()[0].GetLimit())
	require.Equal(t, int32(12), resp.GetLimits()[0].GetUsed())
	require.Equal(t, testProject, ops.gotProject)
}

func (*fakeProjectBucketPurger) PurgeTask(context.Context, string, string) (int, error) {
	return 0, nil
}
