package project_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/clitest"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type limitsPubSub struct {
	pubsubv1.UnimplementedPubSubServiceServer
	err error
}

func (s *limitsPubSub) GetLimits(_ context.Context, req *pubsubv1.GetLimitsRequest) (*pubsubv1.GetLimitsResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &pubsubv1.GetLimitsResponse{Limits: []*commonv1.ResourceLimit{
		{Resource: "topics", Limit: 20, Used: 3}, {Resource: "subscriptions", Limit: 100, Used: 7},
	}}, nil
}

type limitsRouting struct {
	routingv1.UnimplementedRoutingServiceServer
}

func (s *limitsRouting) GetLimits(context.Context, *routingv1.GetLimitsRequest) (*routingv1.GetLimitsResponse, error) {
	return &routingv1.GetLimitsResponse{Limits: []*commonv1.ResourceLimit{{Resource: "custom_domains", Limit: 20, Used: 20}}}, nil
}

type limitsDatabase struct {
	databasev1.UnimplementedDatabaseServiceServer
}

func (s *limitsDatabase) GetLimits(context.Context, *databasev1.GetLimitsRequest) (*databasev1.GetLimitsResponse, error) {
	return &databasev1.GetLimitsResponse{Limits: []*commonv1.ResourceLimit{{Resource: "database_storage_gb", Limit: 500, Used: 40}}}, nil
}

type limitsStorage struct {
	storagev1.UnimplementedStorageServiceServer
}

func (s *limitsStorage) GetLimits(context.Context, *storagev1.GetLimitsRequest) (*storagev1.GetLimitsResponse, error) {
	return &storagev1.GetLimitsResponse{Limits: []*commonv1.ResourceLimit{{Resource: "buckets", Limit: 50, Used: 12}}}, nil
}

func TestQuota_ListsEveryServicesLimitsWithUsedAndRemaining(t *testing.T) {
	// Arrange
	f, stdout := clitest.NewFactory(t, func(s *grpc.Server) {
		projectv1.RegisterProjectServiceServer(s, projectv1.UnimplementedProjectServiceServer{})
		pubsubv1.RegisterPubSubServiceServer(s, &limitsPubSub{})
		routingv1.RegisterRoutingServiceServer(s, &limitsRouting{})
		storagev1.RegisterStorageServiceServer(s, &limitsStorage{})
		databasev1.RegisterDatabaseServiceServer(s, &limitsDatabase{})
	})

	// Act
	err := execProjectCommand(t, f, stdout, "project", "quota", "--project", envID)

	// Assert
	require.NoError(t, err)
	out := stdout.String()
	require.Contains(t, out, "RESOURCE")
	require.Regexp(t, `topics\s+3\s+20\s+17`, out)
	require.Regexp(t, `subscriptions\s+7\s+100\s+93`, out)
	require.Regexp(t, `custom_domains\s+20\s+20\s+0`, out)
	require.Regexp(t, `buckets\s+12\s+50\s+38`, out)
	require.Regexp(t, `database_storage_gb\s+40\s+500\s+460`, out)
}

func TestQuota_SkipsAServiceThatCannotAnswerAndSaysSo(t *testing.T) {
	// Arrange
	f, stdout := clitest.NewFactory(t, func(s *grpc.Server) {
		projectv1.RegisterProjectServiceServer(s, projectv1.UnimplementedProjectServiceServer{})
		pubsubv1.RegisterPubSubServiceServer(s, &limitsPubSub{err: status.Error(codes.PermissionDenied, "service pubsub is not enabled")})
		routingv1.RegisterRoutingServiceServer(s, &limitsRouting{})
		storagev1.RegisterStorageServiceServer(s, &limitsStorage{})
	})

	// Act
	err := execProjectCommand(t, f, stdout, "project", "quota", "--project", envID)

	// Assert
	require.NoError(t, err, "one service being unavailable must not hide the others")
	out := stdout.String()
	require.Regexp(t, `buckets\s+12\s+50\s+38`, out)
	require.Contains(t, out, "pubsub")
	require.Contains(t, out, "could not be read")
	require.NotRegexp(t, `topics\s+\d`, out)
}

type limitsRoutingDown struct {
	routingv1.UnimplementedRoutingServiceServer
}

func (s *limitsRoutingDown) GetLimits(context.Context, *routingv1.GetLimitsRequest) (*routingv1.GetLimitsResponse, error) {
	return nil, status.Error(codes.FailedPrecondition, "routing: service \"routing\" is not enabled")
}

type limitsStorageDown struct {
	storagev1.UnimplementedStorageServiceServer
}

func (s *limitsStorageDown) GetLimits(context.Context, *storagev1.GetLimitsRequest) (*storagev1.GetLimitsResponse, error) {
	return nil, status.Error(codes.FailedPrecondition, "storage: service \"storage\" is not enabled")
}

func TestQuota_ReportsEachFailureOnceWhenNoServiceCanAnswer(t *testing.T) {
	// Arrange
	f, stdout := clitest.NewFactory(t, func(s *grpc.Server) {
		projectv1.RegisterProjectServiceServer(s, projectv1.UnimplementedProjectServiceServer{})
		pubsubv1.RegisterPubSubServiceServer(s, &limitsPubSub{err: status.Error(codes.FailedPrecondition, "pubsub: service \"pubsub\" is not enabled")})
		routingv1.RegisterRoutingServiceServer(s, &limitsRoutingDown{})
		storagev1.RegisterStorageServiceServer(s, &limitsStorageDown{})
	})

	// Act
	err := execProjectCommand(t, f, stdout, "project", "quota", "--project", envID)

	// Assert
	require.Error(t, err)
	require.NotContains(t, err.Error(), "is not enabled",
		"the per-service reasons are already on stderr; the final error must not repeat them")
}
