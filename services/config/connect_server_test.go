package config_test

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
	"github.com/lon9/minerva/pkg/envensure"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	"github.com/lon9/minerva/services/config"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakeConfigOps records the calls the Connect handler forwards.
type fakeConfigOps struct {
	rev  *paasv1beta1.ConfigRevision
	list []paasv1beta1.ConfigRevision
	next string
	err  error

	calls         int
	gotCreate     config.CreateInput
	gotProject    string
	gotEnv        string
	gotName       string
	gotConfigName string
	gotPageSize   int
	gotToken      string
}

func (f *fakeConfigOps) CreateConfigRevision(_ context.Context, in config.CreateInput) (*paasv1beta1.ConfigRevision, error) {
	f.calls++
	f.gotCreate = in
	return f.rev, f.err
}

func (f *fakeConfigOps) GetConfigRevision(_ context.Context, projectID, envID, name string) (*paasv1beta1.ConfigRevision, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotName = projectID, envID, name
	return f.rev, f.err
}

func (f *fakeConfigOps) ListConfigRevisions(_ context.Context, projectID, envID, configName string, pageSize int, token string) ([]paasv1beta1.ConfigRevision, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotConfigName, f.gotPageSize, f.gotToken = projectID, envID, configName, pageSize, token
	return f.list, f.next, f.err
}

func (f *fakeConfigOps) DeleteConfigRevision(_ context.Context, projectID, envID, name string) (*paasv1beta1.ConfigRevision, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotName = projectID, envID, name
	return f.rev, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleRevision() *paasv1beta1.ConfigRevision {
	r := existingRevision("app", 2)
	r.CreationTimestamp = metav1.NewTime(time.Unix(7000, 0))
	r.Spec.Data = map[string]string{"LOG_LEVEL": "info"}
	r.Spec.SecretName = "cfg-app-2"
	r.Spec.SecretRefs = []paasv1beta1.SecretRef{{Name: "API_KEY", Secret: "api-key", Version: 3}, {Name: "DB_PASSWORD", Secret: "db", Version: 1}}
	r.Spec.KVRefs = []paasv1beta1.KVRef{{Name: "CACHE_PASSWORD", KVID: "kv-b"}, {Name: "CACHE_HOST", KVID: "kv-b"}, {Name: "QUEUE_HOST", KVID: "kv-a"}}
	r.Spec.DatabaseRefs = []paasv1beta1.DatabaseRef{{Name: "DB_URL", DatabaseID: "db-a"}}
	return r
}

func TestServer_CreateConfigRevision_TranslatesRequestAndForwardsTheCallersAuthorization(t *testing.T) {
	// Arrange
	ops := &fakeConfigOps{rev: sampleRevision()}
	authz := authztest.NewAllowAllPermissionChecker()
	s := config.NewServer(ops, authz)

	// Act
	req := withCaller(&configv1.CreateConfigRevisionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ConfigName: "app",
		Data:       map[string]string{"LOG_LEVEL": "info"},
		SecretRefs: []*configv1.SecretRef{{Name: "API_KEY", Secret: "api-key", Version: 3}},
	})
	connecttest.Header(req).Set("Authorization", testAuthorization)
	resp, err := s.CreateConfigRevision(connecttest.WithRequest(t, context.Background(), req))

	// Assert: request side
	require.NoError(t, err)
	require.Equal(t, "config.configs.create", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	require.Equal(t, config.CreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, ConfigName: "app",
		Data:          map[string]string{"LOG_LEVEL": "info"},
		SecretRefs:    []paasv1beta1.SecretRef{{Name: "API_KEY", Secret: "api-key", Version: 3}},
		Authorization: testAuthorization,
	}, ops.gotCreate)
	// Assert: response side
	got := resp
	require.Equal(t, "app-2", got.GetName())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, "app", got.GetConfigName())
	require.Equal(t, int32(2), got.GetRevision())
	require.Equal(t, map[string]string{"LOG_LEVEL": "info"}, got.GetData())
	require.Len(t, got.GetSecretRefs(), 2)
	require.Equal(t, "api-key", got.GetSecretRefs()[0].GetSecret())
	require.Equal(t, int32(3), got.GetSecretRefs()[0].GetVersion())
	require.Equal(t, int64(7000), got.GetCreateTime().GetSeconds())
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*config.Server) error
	}{
		{"Create", "config.configs.create", func(s *config.Server) error {
			_, err := s.CreateConfigRevision(connecttest.WithRequest(t, ctx, withCaller(&configv1.CreateConfigRevisionRequest{ProjectId: testProject})))
			return err
		}},
		{"Get", "config.configs.read", func(s *config.Server) error {
			_, err := s.GetConfigRevision(connecttest.WithRequest(t, ctx, withCaller(&configv1.GetConfigRevisionRequest{ProjectId: testProject})))
			return err
		}},
		{"List", "config.configs.read", func(s *config.Server) error {
			_, err := s.ListConfigRevisions(connecttest.WithRequest(t, ctx, withCaller(&configv1.ListConfigRevisionsRequest{ProjectId: testProject})))
			return err
		}},
		{"Delete", "config.configs.delete", func(s *config.Server) error {
			_, err := s.DeleteConfigRevision(connecttest.WithRequest(t, ctx, withCaller(&configv1.DeleteConfigRevisionRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakeConfigOps{rev: sampleRevision()}
			authz := authztest.NewDenyAllPermissionChecker()

			err := tc.call(config.NewServer(ops, authz))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	ops := &fakeConfigOps{rev: sampleRevision()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	_, err := config.NewServer(ops, authz).GetConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(&configv1.GetConfigRevisionRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"revision not found", config.ErrConfigRevisionNotFound, connect.CodeNotFound},
		{"environment not found", envensure.ErrEnvironmentNotFound, connect.CodeNotFound},
		{"invalid argument", config.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"in use", config.ErrConfigRevisionInUse, connect.CodeFailedPrecondition},
		{"conflict", config.ErrConflict, connect.CodeAborted},
		{"namespace not ready", &envensure.NamespaceNotReadyError{Reason: "Pending", Message: "waiting"}, connect.CodeUnavailable},
		{"corrupted environment CRD", envensure.ErrProjectMismatch, connect.CodeInternal},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := config.NewServer(&fakeConfigOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			_, err := s.GetConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(&configv1.GetConfigRevisionRequest{ProjectId: testProject})))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_InternalErrorDoesNotLeakItsText(t *testing.T) {
	s := config.NewServer(&fakeConfigOps{err: errors.New("secret detail")}, authztest.NewAllowAllPermissionChecker())

	_, err := s.GetConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(&configv1.GetConfigRevisionRequest{ProjectId: testProject})))

	require.NotContains(t, err.Error(), "secret detail")
}

func TestServer_GetListDelete_TranslateRequests(t *testing.T) {
	ops := &fakeConfigOps{rev: sampleRevision(), list: []paasv1beta1.ConfigRevision{*sampleRevision()}, next: "tok"}
	s := config.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	_, err := s.GetConfigRevision(connecttest.WithRequest(t, ctx, withCaller(&configv1.GetConfigRevisionRequest{ProjectId: testProject, EnvironmentId: testEnvID, ConfigRevisionName: "app-2"})))
	require.NoError(t, err)
	require.Equal(t, []string{testProject, testEnvID, "app-2"}, []string{ops.gotProject, ops.gotEnv, ops.gotName})

	resp, err := s.ListConfigRevisions(connecttest.WithRequest(t, ctx, withCaller(&configv1.ListConfigRevisionsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ConfigName: "app", PageSize: 5, PageToken: "prev",
	})))
	require.NoError(t, err)
	require.Equal(t, "app", ops.gotConfigName)
	require.Equal(t, 5, ops.gotPageSize)
	require.Equal(t, "prev", ops.gotToken)
	require.Len(t, resp.GetConfigRevisions(), 1)
	require.Equal(t, "tok", resp.GetNextPageToken())

	ops.gotName = ""
	_, err = s.DeleteConfigRevision(connecttest.WithRequest(t, ctx, withCaller(&configv1.DeleteConfigRevisionRequest{ProjectId: testProject, EnvironmentId: testEnvID, ConfigRevisionName: "app-1"})))
	require.NoError(t, err)
	require.Equal(t, "app-1", ops.gotName)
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

func TestServer_MutationsRecordKeyNamesButNeverValuesInTheAuditEvent(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		action string
		call   func(*config.Server) error
	}{
		{"create", "config.configs.create", func(s *config.Server) error {
			_, err := s.CreateConfigRevision(connecttest.WithRequest(t, ctx, withCaller(&configv1.CreateConfigRevisionRequest{
				ProjectId: testProject, EnvironmentId: testEnvID, ConfigName: "app",
				Data: map[string]string{"LOG_LEVEL": "info"},
			})))
			return err
		}},
		{"delete", "config.configs.delete", func(s *config.Server) error {
			_, err := s.DeleteConfigRevision(connecttest.WithRequest(t, ctx, withCaller(&configv1.DeleteConfigRevisionRequest{ProjectId: testProject, EnvironmentId: testEnvID, ConfigRevisionName: "app-2"})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &captureRecorder{}
			ops := &fakeConfigOps{rev: sampleRevision()}
			s := config.NewServer(ops, authztest.NewAllowAllPermissionChecker(), config.WithAuditRecorder(rec))

			require.NoError(t, tc.call(s))

			require.Len(t, rec.events, 1)
			e := rec.events[0]
			require.Equal(t, tc.action, e.Action)
			require.Equal(t, "config", e.ResourceType)
			require.Equal(t, "app-2", e.ResourceID)
			require.Equal(t, testProject, e.ProjectID)
			require.Equal(t, "user-1", e.ActorID)
			require.Equal(t, auditlog.ActorUser, e.ActorType)
			require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
			require.NotContains(t, e.Metadata, "info", "non-secret values are not audited either: only key names")
			var meta map[string]any
			require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
			require.Equal(t, testEnvID, meta["environment_id"])
			require.Equal(t, "app", meta["config_name"])
			require.EqualValues(t, 2, meta["revision"])
			require.Equal(t, []any{"LOG_LEVEL"}, meta["data_keys"])
			require.Equal(t, []any{"API_KEY", "DB_PASSWORD"}, meta["secret_keys"])
			// The Config hands their credentials to the workload, so which ones is recorded.
			require.Equal(t, []any{"kv-a", "kv-b"}, meta["kv_ids"])
			require.Equal(t, []any{"db-a"}, meta["database_ids"])
		})
	}
}

func TestServer_ReadsAreNotAudited(t *testing.T) {
	rec := &captureRecorder{}
	s := config.NewServer(&fakeConfigOps{rev: sampleRevision()}, authztest.NewAllowAllPermissionChecker(), config.WithAuditRecorder(rec))

	_, err := s.GetConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(&configv1.GetConfigRevisionRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Empty(t, rec.events)
}

func TestServer_DoesNotRecordAuditEventForFailedOrDeniedOperations(t *testing.T) {
	deniedRec, failedRec := &captureRecorder{}, &captureRecorder{}
	denied := config.NewServer(&fakeConfigOps{rev: sampleRevision()}, authztest.NewDenyAllPermissionChecker(), config.WithAuditRecorder(deniedRec))
	failing := config.NewServer(&fakeConfigOps{err: errors.New("boom")}, authztest.NewAllowAllPermissionChecker(), config.WithAuditRecorder(failedRec))
	req := &configv1.CreateConfigRevisionRequest{ProjectId: testProject}

	_, deniedErr := denied.CreateConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(req)))
	_, failedErr := failing.CreateConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	require.Error(t, deniedErr)
	require.Error(t, failedErr)
	require.Empty(t, deniedRec.events)
	require.Empty(t, failedRec.events)
}

func TestServer_CreateConfigRevision_TranslatesDatabaseRefsBothWays(t *testing.T) {
	// Arrange
	rev := sampleRevision()
	rev.Spec.DatabaseRefs = []paasv1beta1.DatabaseRef{{Name: "DB_URL", DatabaseID: "db-0000000001", Key: paasv1beta1.DatabaseKeyURI}}
	ops := &fakeConfigOps{rev: rev}
	s := config.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(&configv1.CreateConfigRevisionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ConfigName: "app",
		DatabaseRefs: []*configv1.DatabaseRef{{Name: "DB_URL", DatabaseId: "db-0000000001", Key: "uri"}},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, rev.Spec.DatabaseRefs, ops.gotCreate.DatabaseRefs)
	require.Len(t, resp.GetDatabaseRefs(), 1)
	require.Equal(t, "db-0000000001", resp.GetDatabaseRefs()[0].GetDatabaseId())
	require.Equal(t, "uri", resp.GetDatabaseRefs()[0].GetKey())
}

func TestServer_CreateConfigRevision_TranslatesKVRefsBothWays(t *testing.T) {
	// Arrange
	rev := sampleRevision()
	rev.Spec.KVRefs = []paasv1beta1.KVRef{{Name: "REDIS_URL", KVID: "kv-0000000001", Key: paasv1beta1.KVKeyURI}}
	ops := &fakeConfigOps{rev: rev}
	s := config.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(&configv1.CreateConfigRevisionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ConfigName: "app",
		KvRefs: []*configv1.KVRef{{Name: "REDIS_URL", KvStoreId: "kv-0000000001", Key: "uri"}},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, rev.Spec.KVRefs, ops.gotCreate.KVRefs)
	require.Len(t, resp.GetKvRefs(), 1)
	require.Equal(t, "kv-0000000001", resp.GetKvRefs()[0].GetKvStoreId())
	require.Equal(t, "uri", resp.GetKvRefs()[0].GetKey())
}

func TestServer_MapsSecretRefFailuresToConnectCodes(t *testing.T) {
	cases := map[connect.Code]error{
		connect.CodePermissionDenied:   config.ErrSecretAccessDenied,
		connect.CodeUnauthenticated:    config.ErrSecretUnauthenticated,
		connect.CodeFailedPrecondition: config.ErrSecretVersionUnavailable,
		connect.CodeResourceExhausted:  config.ErrSecretRateLimited,
		connect.CodeUnavailable:        config.ErrSecretServiceUnavailable,
	}
	for want, cause := range cases {
		t.Run(want.String(), func(t *testing.T) {
			s := config.NewServer(&fakeConfigOps{err: cause}, authztest.NewAllowAllPermissionChecker())

			_, err := s.CreateConfigRevision(connecttest.WithRequest(t, context.Background(), withCaller(&configv1.CreateConfigRevisionRequest{ProjectId: testProject})))

			require.Equal(t, want, connect.CodeOf(err))
		})
	}
}
