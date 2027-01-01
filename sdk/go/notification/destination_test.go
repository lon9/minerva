package notification_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// destinationServer records the last request of each destination RPC.
type destinationServer struct {
	notificationv1.UnimplementedNotificationServiceServer
	created *notificationv1.CreateDestinationRequest
	listed  *notificationv1.ListDestinationsRequest
	got     *notificationv1.GetDestinationRequest
	updated *notificationv1.UpdateDestinationRequest
	deleted *notificationv1.DeleteDestinationRequest
	tested  *notificationv1.TestDestinationRequest
	testErr error
}

func (s *destinationServer) CreateDestination(_ context.Context, r *notificationv1.CreateDestinationRequest) (*notificationv1.CreateDestinationResponse, error) {
	s.created = r
	return &notificationv1.CreateDestinationResponse{Destination: &notificationv1.Destination{DestinationId: "d1", Name: r.Name}}, nil
}

func (s *destinationServer) ListDestinations(_ context.Context, r *notificationv1.ListDestinationsRequest) (*notificationv1.ListDestinationsResponse, error) {
	s.listed = r
	return &notificationv1.ListDestinationsResponse{Destinations: []*notificationv1.Destination{{DestinationId: "d1"}, {DestinationId: "d2"}}}, nil
}

func (s *destinationServer) GetDestination(_ context.Context, r *notificationv1.GetDestinationRequest) (*notificationv1.GetDestinationResponse, error) {
	s.got = r
	return &notificationv1.GetDestinationResponse{Destination: &notificationv1.Destination{DestinationId: r.DestinationId}}, nil
}

func (s *destinationServer) UpdateDestination(_ context.Context, r *notificationv1.UpdateDestinationRequest) (*notificationv1.UpdateDestinationResponse, error) {
	s.updated = r
	return &notificationv1.UpdateDestinationResponse{Destination: &notificationv1.Destination{DestinationId: r.DestinationId}}, nil
}

func (s *destinationServer) DeleteDestination(_ context.Context, r *notificationv1.DeleteDestinationRequest) (*notificationv1.DeleteDestinationResponse, error) {
	s.deleted = r
	return &notificationv1.DeleteDestinationResponse{}, nil
}

func (s *destinationServer) TestDestination(_ context.Context, r *notificationv1.TestDestinationRequest) (*notificationv1.TestDestinationResponse, error) {
	s.tested = r
	if s.testErr != nil {
		return nil, s.testErr
	}
	return &notificationv1.TestDestinationResponse{Delivered: true, HttpStatus: 204}, nil
}

func TestCreateDestination_SendsRequestAndReturnsDestination(t *testing.T) {
	// Arrange
	srv := &destinationServer{}
	client := newTestClient(t, srv)

	// Act
	got, err := client.CreateDestination(context.Background(), &notificationv1.CreateDestinationRequest{
		ProjectId: "p1", Name: "ops", Channel: notificationv1.DestinationChannel_DESTINATION_CHANNEL_SLACK,
		WebhookUrl: "https://hooks.slack.com/services/T/B/x",
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateDestination: %v", err)
	}
	if got.DestinationId != "d1" || got.Name != "ops" {
		t.Errorf("destination = %v", got)
	}
	if srv.created.ProjectId != "p1" || srv.created.WebhookUrl == "" {
		t.Errorf("request = %v", srv.created)
	}
}

func TestListDestinations_ReturnsEveryDestinationOfTheProject(t *testing.T) {
	// Arrange
	srv := &destinationServer{}
	client := newTestClient(t, srv)

	// Act
	got, err := client.ListDestinations(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("ListDestinations: %v", err)
	}
	if len(got) != 2 || srv.listed.ProjectId != "p1" {
		t.Errorf("got %d destinations, request %v", len(got), srv.listed)
	}
}

func TestGetUpdateDeleteDestination_SendTheProjectAndDestinationID(t *testing.T) {
	// Arrange
	srv := &destinationServer{}
	client := newTestClient(t, srv)
	ctx := context.Background()
	name := "renamed"

	// Act
	_, errGet := client.GetDestination(ctx, "p1", "d1")
	_, errUpdate := client.UpdateDestination(ctx, &notificationv1.UpdateDestinationRequest{ProjectId: "p1", DestinationId: "d1", Resource: &notificationv1.Destination{Name: name}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}}})
	errDelete := client.DeleteDestination(ctx, "p1", "d1")

	// Assert
	for _, err := range []error{errGet, errUpdate, errDelete} {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if srv.got.DestinationId != "d1" || srv.got.ProjectId != "p1" {
		t.Errorf("get request = %v", srv.got)
	}
	if srv.updated.GetResource().GetName() != "renamed" {
		t.Errorf("update request = %v", srv.updated)
	}
	if srv.deleted.DestinationId != "d1" || srv.deleted.ProjectId != "p1" {
		t.Errorf("delete request = %v", srv.deleted)
	}
}

func TestTestDestination_ReturnsTheDeliveryResult(t *testing.T) {
	// Arrange
	srv := &destinationServer{}
	client := newTestClient(t, srv)

	// Act
	res, err := client.TestDestination(context.Background(), "p1", "d1")

	// Assert
	if err != nil {
		t.Fatalf("TestDestination: %v", err)
	}
	if !res.Delivered || res.HttpStatus != 204 {
		t.Errorf("result = %v", res)
	}
}

func TestTestDestination_PropagatesRPCErrors(t *testing.T) {
	// Arrange
	srv := &destinationServer{testErr: status.Error(codes.NotFound, "no such destination")}
	client := newTestClient(t, srv)

	// Act
	_, err := client.TestDestination(context.Background(), "p1", "missing")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Errorf("err = %v, want NotFound", err)
	}
}
