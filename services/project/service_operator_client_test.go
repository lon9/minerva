package project_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/svcgraph"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/project"
)

type fakeIAMRegistryClient struct {
	resp *iamv1.ListRegisteredServicesResponse
	err  error
}

func (f fakeIAMRegistryClient) ListRegisteredServices(context.Context, *iamv1.ListRegisteredServicesRequest, ...grpc.CallOption) (*iamv1.ListRegisteredServicesResponse, error) {
	return f.resp, f.err
}

func TestIAMServiceRegistry_ConvertsTheRegistryToServicesWithEdges(t *testing.T) {
	// Arrange
	registry := project.NewIAMServiceRegistry(fakeIAMRegistryClient{resp: &iamv1.ListRegisteredServicesResponse{Services: []*iamv1.RegisteredService{
		{ServiceName: "iam", Lifecycle: &serviceoperatorv1.ServiceLifecycleSpec{Enablement: serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON}},
		{ServiceName: "build", Lifecycle: &serviceoperatorv1.ServiceLifecycleSpec{
			Enablement: serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
			DependsOn: []*serviceoperatorv1.ServiceDependency{
				{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
				{ServiceName: "storage", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
				{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_CLEANUP},
			},
		}},
	}}})

	// Act
	got, err := registry.ListRegisteredServices(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListRegisteredServices: %v", err)
	}
	want := []project.RegisteredService{
		{Name: "iam"},
		{Name: "build", OptIn: true, DependsOn: []svcgraph.Edge{{To: "iam", Kind: svcgraph.Hard}, {To: "storage", Kind: svcgraph.Soft}, {To: "application", Kind: svcgraph.Cleanup}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestIAMServiceRegistry_WrapsAClientError(t *testing.T) {
	boom := errors.New("unavailable")
	registry := project.NewIAMServiceRegistry(fakeIAMRegistryClient{err: boom})

	_, err := registry.ListRegisteredServices(context.Background())

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap %v", err, boom)
	}
}

// fakeDeletionClient answers OnProjectDeleted with a canned response and
// records the project it was asked about.
type fakeDeletionClient struct {
	serviceoperatorv1.ServiceOperatorServiceClient
	resp       *serviceoperatorv1.OnProjectDeletedResponse
	err        error
	gotProject string
	gotCluster string
}

func (f *fakeDeletionClient) OnProjectDeleted(_ context.Context, in *serviceoperatorv1.OnProjectDeletedRequest, _ ...grpc.CallOption) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	f.gotProject = in.GetProjectId()
	f.gotCluster = in.GetClusterId()
	return f.resp, f.err
}

func deleterWith(client serviceoperatorv1.ServiceOperatorServiceClient, dialErr error) *project.GRPCServiceOperatorNotifier {
	return project.NewGRPCServiceOperatorNotifier(func(string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
		return client, dialErr
	})
}

func TestGRPCServiceOperatorNotifier_OnProjectDeleted_MapsEachStatus(t *testing.T) {
	tests := []struct {
		name string
		resp *serviceoperatorv1.OnProjectDeletedResponse
		want project.DeletionResult
	}{
		{"done", &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}, project.DeletionResult{Status: project.DeletionDone}},
		{"in progress", &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS}, project.DeletionResult{Status: project.DeletionInProgress}},
		{"failed carries the reason", &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, Reason: "purge refused"}, project.DeletionResult{Status: project.DeletionFailed, Reason: "purge refused"}},
		{"unspecified is a failure, never a silent success", &serviceoperatorv1.OnProjectDeletedResponse{}, project.DeletionResult{Status: project.DeletionFailed, Reason: "service returned an unspecified status"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			client := &fakeDeletionClient{resp: tt.resp}

			// Act
			got, err := deleterWith(client, nil).OnProjectDeleted(context.Background(), "ep", "proj-1", "c1")

			// Assert
			if err != nil {
				t.Fatalf("OnProjectDeleted: %v", err)
			}
			if got != tt.want {
				t.Fatalf("result = %+v, want %+v", got, tt.want)
			}
			if client.gotProject != "proj-1" || client.gotCluster != "c1" {
				t.Fatalf("asked about %q on %q, want proj-1 on c1", client.gotProject, client.gotCluster)
			}
		})
	}
}

func TestGRPCServiceOperatorNotifier_OnProjectDeleted_WrapsDialAndCallErrors(t *testing.T) {
	boom := errors.New("boom")

	if _, err := deleterWith(nil, boom).OnProjectDeleted(context.Background(), "ep", "p", "c1"); !errors.Is(err, boom) {
		t.Errorf("dial error = %v, want it wrapped", err)
	}
	if _, err := deleterWith(&fakeDeletionClient{err: boom}, nil).OnProjectDeleted(context.Background(), "ep", "p", "c1"); !errors.Is(err, boom) {
		t.Errorf("call error = %v, want it wrapped", err)
	}
}

type fakeEnvironmentOperatorClient struct {
	serviceoperatorv1.ServiceOperatorServiceClient
	err error
	got *serviceoperatorv1.OnEnvironmentDeletedRequest
}

func (f *fakeEnvironmentOperatorClient) OnEnvironmentDeleted(_ context.Context, in *serviceoperatorv1.OnEnvironmentDeletedRequest, _ ...grpc.CallOption) (*serviceoperatorv1.OnEnvironmentDeletedResponse, error) {
	f.got = in
	return &serviceoperatorv1.OnEnvironmentDeletedResponse{}, f.err
}

func TestGRPCServiceOperatorNotifier_OnEnvironmentDeleted_SendsTheCluster(t *testing.T) {
	client := &fakeEnvironmentOperatorClient{}

	err := deleterWith(client, nil).NotifyEnvironmentDeleted(context.Background(), "ep", "e1", "p1", "c1")

	if err != nil {
		t.Fatalf("NotifyEnvironmentDeleted: %v", err)
	}
	if client.got.GetEnvironmentId() != "e1" || client.got.GetProjectId() != "p1" || client.got.GetClusterId() != "c1" {
		t.Errorf("request = %v", client.got)
	}
}

// A stopped cluster or service is something to retry, not a server fault. The apiserver client
// and the call to the service share a timeout, so either side may give up first.
func TestGRPCServiceOperatorNotifier_OnEnvironmentDeleted_MarksAnUnreachableBackend(t *testing.T) {
	for name, code := range map[string]codes.Code{"unavailable": codes.Unavailable, "deadline": codes.DeadlineExceeded} {
		t.Run(name, func(t *testing.T) {
			client := &fakeEnvironmentOperatorClient{err: status.Error(code, "dial tcp 10.0.0.1:6443: refused")}

			err := deleterWith(client, nil).NotifyEnvironmentDeleted(context.Background(), "ep", "e1", "p1", "c1")

			if !errors.Is(err, project.ErrEnvironmentCleanupUnavailable) {
				t.Errorf("err = %v, want ErrEnvironmentCleanupUnavailable", err)
			}
		})
	}
}

type fakeTaskOperatorClient struct {
	serviceoperatorv1.ServiceOperatorServiceClient
	got *serviceoperatorv1.OnTaskClosedRequest
}

func (f *fakeTaskOperatorClient) OnTaskClosed(_ context.Context, in *serviceoperatorv1.OnTaskClosedRequest, _ ...grpc.CallOption) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	f.got = in
	return &serviceoperatorv1.OnTaskClosedResponse{Status: serviceoperatorv1.OnTaskClosedResponse_STATUS_DONE}, nil
}

func TestGRPCServiceOperatorNotifier_OnTaskClosed_SendsTheCluster(t *testing.T) {
	client := &fakeTaskOperatorClient{}

	_, err := deleterWith(client, nil).NotifyTaskClosed(context.Background(), "ep", "p1", "t1", "c1")

	if err != nil || client.got.GetClusterId() != "c1" || client.got.GetTaskId() != "t1" {
		t.Errorf("request = %v, err = %v", client.got, err)
	}
}
