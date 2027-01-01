package kv_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/services/kv"
)

// fakeOps records the calls the Connect handler forwards.
type fakeOps struct {
	kv *paasv1beta1.KVStore
	// referers is what ReferencingConfigRevisions returns; refErr makes it fail.
	referers []string
	refErr   error
	info     kv.ConnectionInfo
	creds    kv.Credentials
	err      error
	calls    int
	got      kv.CreateInput
}

func (f *fakeOps) CreateKVStore(_ context.Context, in kv.CreateInput) (*paasv1beta1.KVStore, error) {
	f.calls++
	f.got = in
	return f.kv, f.err
}
func (f *fakeOps) GetKVStore(context.Context, string, string, string) (*paasv1beta1.KVStore, error) {
	f.calls++
	return f.kv, f.err
}
func (f *fakeOps) ListKVStores(context.Context, string, string, string, int, string) ([]paasv1beta1.KVStore, string, error) {
	f.calls++
	return nil, "", f.err
}
func (f *fakeOps) UpdateKVStore(context.Context, kv.UpdateInput) (*paasv1beta1.KVStore, error) {
	f.calls++
	return f.kv, f.err
}
func (f *fakeOps) DeleteKVStore(context.Context, string, string, string) error {
	f.calls++
	return f.err
}
func (f *fakeOps) StopKVStore(context.Context, string, string, string) (*paasv1beta1.KVStore, error) {
	f.calls++
	return f.kv, f.err
}
func (f *fakeOps) StartKVStore(context.Context, string, string, string) (*paasv1beta1.KVStore, error) {
	f.calls++
	return f.kv, f.err
}

func (f *fakeOps) ReferencingConfigRevisions(context.Context, string, string, string) ([]string, error) {
	return f.referers, f.refErr
}
func (f *fakeOps) GetConnectionInfo(context.Context, string, string, string) (kv.ConnectionInfo, error) {
	f.calls++
	return f.info, f.err
}
func (f *fakeOps) ReadKVCredentials(context.Context, string, string, string) (kv.Credentials, error) {
	f.calls++
	return f.creds, f.err
}
func (f *fakeOps) RotateKVCredentials(context.Context, string, string, string) error {
	f.calls++
	return f.err
}

// TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService is the
// first test on purpose: Project Service and IAM Admin once shipped RPCs with no check at all.
func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*kv.Server) error
	}{
		{"CreateKVStore", "kv.stores.create", func(s *kv.Server) error {
			_, err := s.CreateKVStore(connecttest.WithRequest(t, ctx, withCaller(&kvv1.CreateKVStoreRequest{ProjectId: testProject})))
			return err
		}},
		{"GetKVStore", "kv.stores.read", func(s *kv.Server) error {
			_, err := s.GetKVStore(connecttest.WithRequest(t, ctx, withCaller(&kvv1.GetKVStoreRequest{ProjectId: testProject})))
			return err
		}},
		{"ListKVStores", "kv.stores.read", func(s *kv.Server) error {
			_, err := s.ListKVStores(connecttest.WithRequest(t, ctx, withCaller(&kvv1.ListKVStoresRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateKVStore", "kv.stores.update", func(s *kv.Server) error {
			_, err := s.UpdateKVStore(connecttest.WithRequest(t, ctx, withCaller(&kvv1.UpdateKVStoreRequest{
				ProjectId: testProject, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
			})))
			return err
		}},
		{"DeleteKVStore", "kv.stores.delete", func(s *kv.Server) error {
			_, err := s.DeleteKVStore(connecttest.WithRequest(t, ctx, withCaller(&kvv1.DeleteKVStoreRequest{ProjectId: testProject})))
			return err
		}},
		{"StopKVStore", "kv.stores.stop", func(s *kv.Server) error {
			_, err := s.StopKVStore(connecttest.WithRequest(t, ctx, withCaller(&kvv1.StopKVStoreRequest{ProjectId: testProject})))
			return err
		}},
		{"StartKVStore", "kv.stores.start", func(s *kv.Server) error {
			_, err := s.StartKVStore(connecttest.WithRequest(t, ctx, withCaller(&kvv1.StartKVStoreRequest{ProjectId: testProject})))
			return err
		}},
		{"GetConnectionInfo", "kv.stores.read", func(s *kv.Server) error {
			_, err := s.GetConnectionInfo(connecttest.WithRequest(t, ctx, withCaller(&kvv1.GetConnectionInfoRequest{ProjectId: testProject})))
			return err
		}},
		{"ReadKVCredentials", "kv.credentials.read", func(s *kv.Server) error {
			_, err := s.ReadKVCredentials(connecttest.WithRequest(t, ctx, withCaller(&kvv1.ReadKVCredentialsRequest{ProjectId: testProject})))
			return err
		}},
		{"RotateKVCredentials", "kv.credentials.rotate", func(s *kv.Server) error {
			_, err := s.RotateKVCredentials(connecttest.WithRequest(t, ctx, withCaller(&kvv1.RotateKVCredentialsRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name+" is denied without the permission", func(t *testing.T) {
			// Arrange
			ops := &fakeOps{kv: existingKV(1, "cache")}
			authz := authztest.NewDenyAllPermissionChecker()

			// Act
			err := tc.call(kv.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls, "the service must not run for a caller without the permission")
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID, "authorisation is on the request's project_id")
		})
		t.Run(tc.name+" is denied when the permission check itself fails", func(t *testing.T) {
			// Arrange: fail closed when IAM Authz is unreachable.
			ops := &fakeOps{kv: existingKV(1, "cache")}
			authz := &authztest.FakePermissionChecker{Err: errors.New("iam down")}

			// Act
			err := tc.call(kv.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls)
		})
	}
}

func TestServer_RequestsWithoutACallerAreUnauthenticated(t *testing.T) {
	// Arrange
	ops := &fakeOps{kv: existingKV(1, "cache")}
	s := kv.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetKVStore(connecttest.WithRequest(t, context.Background(), &kvv1.GetKVStoreRequest{ProjectId: testProject}))

	// Assert
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_GetMapsTheKVStoreToProto(t *testing.T) {
	// Arrange
	stored := existingKV(1, "cache", func(k *paasv1beta1.KVStore) {
		k.Status = paasv1beta1.KVStoreStatus{
			Phase:    paasv1beta1.KVPhaseReady,
			Endpoint: &paasv1beta1.KVEndpoint{Host: "cache.env-env-uuid-1.svc", Port: 6379},
		}
	})
	s := kv.NewServer(&fakeOps{kv: stored}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetKVStore(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.GetKVStoreRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	got := resp
	require.Equal(t, kvID(1), got.KvStoreId)
	require.Equal(t, "cache", got.Name)
	require.Equal(t, kvv1.KVPlan_KV_PLAN_SMALL, got.Plan)
	require.Equal(t, kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_ALLKEYS_LRU, got.EvictionPolicy)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, got.Status.Phase)
	require.Equal(t, "cache.env-env-uuid-1.svc", got.Status.Endpoint.Host)
}

func TestServer_ServiceErrorsMapToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"not found", kv.ErrKVStoreNotFound, connect.CodeNotFound},
		{"invalid", kv.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"duplicate", kv.ErrDuplicateName, connect.CodeAlreadyExists},
		{"quota", kv.ErrQuotaExceeded, connect.CodeResourceExhausted},
		{"limit", kv.ErrLimitExceeded, connect.CodeResourceExhausted},
		{"deleting", kv.ErrKVStoreDeleting, connect.CodeFailedPrecondition},
		{"project not active", kv.ErrProjectNotActive, connect.CodeFailedPrecondition},
		{"credentials unavailable", kv.ErrCredentialsUnavailable, connect.CodeFailedPrecondition},
		{"conflict", kv.ErrConflict, connect.CodeAborted},
		{"etag", etag.ErrMismatch, connect.CodeAborted},
		{"etag missing", etag.ErrRequired, connect.CodeInvalidArgument},
		{"namespace not ready", &envensure.NamespaceNotReadyError{}, connect.CodeUnavailable},
		{"unexpected", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := kv.NewServer(&fakeOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetKVStore(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.GetKVStoreRequest{ProjectId: testProject})))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}
