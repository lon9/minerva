package kv_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/kv"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

type goneServerKVStore struct {
	kvv1.UnimplementedKVServiceServer
	deleting string
}

func (s *goneServerKVStore) DeleteKVStore(context.Context, *kvv1.DeleteKVStoreRequest) (*kvv1.DeleteKVStoreResponse, error) {
	return &kvv1.DeleteKVStoreResponse{}, nil
}

func (s *goneServerKVStore) GetKVStore(context.Context, *kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
	if s.deleting != "" {
		return &kvv1.KVStore{Status: &kvv1.KVStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: s.deleting}}, nil
	}
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestKVStoreDelete_Wait(t *testing.T) {
	for _, tc := range []struct {
		deleting string
		wantErr  bool
	}{{"", false}, {"DeletionBlocked", true}} {
		// Arrange
		server := &goneServerKVStore{deleting: tc.deleting}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { kvv1.RegisterKVServiceServer(s, server) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(kv.NewCommand(f)), stdout, "kv", "delete", "33333333-3333-3333-3333-333333333333", "--yes", "--project", "11111111-1111-1111-1111-111111111111", "--environment", "22222222-2222-2222-2222-222222222222", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("deleting=%q: err = %v\noutput:\n%s", tc.deleting, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "DeletionBlocked") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
