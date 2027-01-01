package admin_test

import (
	"context"
	"slices"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeServiceOperatorClient answers DescribeCatalog with a canned response.
type fakeServiceOperatorClient struct {
	serviceoperatorv1.ServiceOperatorServiceClient
	resp *serviceoperatorv1.DescribeCatalogResponse
}

func (f *fakeServiceOperatorClient) DescribeCatalog(context.Context, *serviceoperatorv1.DescribeCatalogRequest, ...grpc.CallOption) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return f.resp, nil
}

func lifecycleTestServer(trusted *fakePlatformTrustedSystemServices, catalog *fakeCatalogService, resp *serviceoperatorv1.DescribeCatalogResponse) *admin.PlatformServer {
	dial := func(string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
		return &fakeServiceOperatorClient{resp: resp}, nil
	}
	return admin.NewPlatformServer(catalog, rolePermissionCatalog(), &fakePlatformAccounts{}, dial, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{})
}

func registeredBuild() repo.TrustedSystemService {
	endpoint := "build:9000"
	name := "build"
	return repo.TrustedSystemService{ServiceName: &name, OperatorEndpoint: &endpoint}
}

func hardDep(name string) *serviceoperatorv1.ServiceDependency {
	return &serviceoperatorv1.ServiceDependency{ServiceName: name, Kind: serviceoperatorv1.ServiceDependency_KIND_HARD}
}

func TestInitializeServiceCatalog_StoresTheDeclaredLifecycle(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{getByServiceNameResult: registeredBuild()}
	resp := &serviceoperatorv1.DescribeCatalogResponse{Lifecycle: &serviceoperatorv1.ServiceLifecycleSpec{
		Enablement: serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
		DependsOn: []*serviceoperatorv1.ServiceDependency{
			hardDep("iam"),
			{ServiceName: "storage", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
			{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_CLEANUP},
		},
		HandlesProjectDeletion: true,
		GrantableRoles:         []string{"registry.repositories.publisher", "project.environments.reader"},
		Description:            "Build container images from source",
	}}
	server := lifecycleTestServer(trusted, &fakeCatalogService{}, resp)

	// Act
	_, err := server.InitializeServiceCatalog(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.InitializeServiceCatalogRequest{ServiceName: "build"})))

	// Assert
	if err != nil {
		t.Fatalf("InitializeServiceCatalog: %v", err)
	}
	want := repo.ServiceLifecycle{
		Enablement:             "OPT_IN",
		DependsOn:              []repo.ServiceDependency{{ServiceName: "iam", Kind: "HARD"}, {ServiceName: "storage", Kind: "SOFT"}, {ServiceName: "application", Kind: "CLEANUP"}},
		HandlesProjectDeletion: true,
		GrantableRoles:         []string{"registry.repositories.publisher", "project.environments.reader"},
		Description:            "Build container images from source",
	}
	if trusted.gotSetLifecycleName != "build" || !lifecycleEqual(trusted.gotSetLifecycle, want) {
		t.Fatalf("SetLifecycle(%q, %+v), want (build, %+v)", trusted.gotSetLifecycleName, trusted.gotSetLifecycle, want)
	}
}

func TestInitializeServiceCatalog_RejectsALifecycleThatIntroducesACycle(t *testing.T) {
	// Arrange: storage already depends on build; build now declares a dependency on storage.
	trusted := &fakePlatformTrustedSystemServices{
		getByServiceNameResult: registeredBuild(),
		lifecycles: []repo.RegisteredService{
			{ServiceName: "storage", Lifecycle: repo.ServiceLifecycle{DependsOn: []repo.ServiceDependency{{ServiceName: "build", Kind: "HARD"}}}},
		},
	}
	resp := &serviceoperatorv1.DescribeCatalogResponse{Lifecycle: &serviceoperatorv1.ServiceLifecycleSpec{
		Enablement: serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
		DependsOn:  []*serviceoperatorv1.ServiceDependency{{ServiceName: "storage", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT}},
	}}
	catalog := &fakeCatalogService{}
	server := lifecycleTestServer(trusted, catalog, resp)

	// Act
	_, err := server.InitializeServiceCatalog(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.InitializeServiceCatalogRequest{ServiceName: "build"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
	}
	if trusted.gotSetLifecycleName != "" {
		t.Fatalf("SetLifecycle was called for %q despite the cycle", trusted.gotSetLifecycleName)
	}
}

func TestInitializeServiceCatalog_AllowsADependencyOnAnUnregisteredService(t *testing.T) {
	// Arrange (ADR-0075 Decision 2: registration order must not matter)
	trusted := &fakePlatformTrustedSystemServices{getByServiceNameResult: registeredBuild()}
	resp := &serviceoperatorv1.DescribeCatalogResponse{Lifecycle: &serviceoperatorv1.ServiceLifecycleSpec{
		Enablement: serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
		DependsOn:  []*serviceoperatorv1.ServiceDependency{hardDep("registry-not-yet-registered")},
	}}
	server := lifecycleTestServer(trusted, &fakeCatalogService{}, resp)

	// Act
	_, err := server.InitializeServiceCatalog(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.InitializeServiceCatalogRequest{ServiceName: "build"})))

	// Assert
	if err != nil {
		t.Fatalf("InitializeServiceCatalog: %v", err)
	}
}

func lifecycleEqual(a, b repo.ServiceLifecycle) bool {
	if a.Enablement != b.Enablement || a.HandlesProjectDeletion != b.HandlesProjectDeletion || a.Description != b.Description || len(a.DependsOn) != len(b.DependsOn) || !slices.Equal(a.GrantableRoles, b.GrantableRoles) {
		return false
	}
	for i := range a.DependsOn {
		if a.DependsOn[i] != b.DependsOn[i] {
			return false
		}
	}
	return true
}

func TestListRegisteredServices_ReturnsEachServiceWithItsLifecycle(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{lifecycles: []repo.RegisteredService{
		{ServiceName: "iam", OperatorEndpoint: "iam:9000", Lifecycle: repo.ServiceLifecycle{Enablement: "ALWAYS_ON", HandlesProjectDeletion: true}},
		{ServiceName: "build", OperatorEndpoint: "build:9000", Lifecycle: repo.ServiceLifecycle{
			Enablement:     "OPT_IN",
			DependsOn:      []repo.ServiceDependency{{ServiceName: "iam", Kind: "HARD"}, {ServiceName: "storage", Kind: "SOFT"}, {ServiceName: "application", Kind: "CLEANUP"}},
			GrantableRoles: []string{"registry.repositories.publisher"},
			Description:    "Build container images from source",
		}},
	}}
	server := lifecycleTestServer(trusted, &fakeCatalogService{}, nil)

	// Act
	resp, err := server.ListRegisteredServices(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&iamv1.ListRegisteredServicesRequest{}, "project-sa")))

	// Assert
	if err != nil {
		t.Fatalf("ListRegisteredServices: %v", err)
	}
	got := resp.GetServices()
	if len(got) != 2 || got[0].GetServiceName() != "iam" || got[1].GetServiceName() != "build" {
		t.Fatalf("services = %v, want [iam build]", got)
	}
	if got[0].GetLifecycle().GetEnablement() != serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON || !got[0].GetLifecycle().GetHandlesProjectDeletion() {
		t.Errorf("iam lifecycle = %v", got[0].GetLifecycle())
	}
	deps := got[1].GetLifecycle().GetDependsOn()
	if got[1].GetLifecycle().GetEnablement() != serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN ||
		len(deps) != 3 || deps[0].GetKind() != serviceoperatorv1.ServiceDependency_KIND_HARD || deps[1].GetKind() != serviceoperatorv1.ServiceDependency_KIND_SOFT || deps[2].GetKind() != serviceoperatorv1.ServiceDependency_KIND_CLEANUP {
		t.Errorf("build lifecycle = %v", got[1].GetLifecycle())
	}
	if !slices.Equal(got[1].GetLifecycle().GetGrantableRoles(), []string{"registry.repositories.publisher"}) {
		t.Errorf("build grantable_roles = %v", got[1].GetLifecycle().GetGrantableRoles())
	}
	if got[1].GetLifecycle().GetDescription() != "Build container images from source" {
		t.Errorf("build description = %q", got[1].GetLifecycle().GetDescription())
	}
	if got[1].GetOperatorEndpoint() != "build:9000" {
		t.Errorf("operator_endpoint = %q", got[1].GetOperatorEndpoint())
	}
}

func TestListRegisteredServices_OmitsTheLifecycleOfARowThatNeverDeclaredOne(t *testing.T) {
	// Arrange: a kubelet pull credential is a named row with no catalog.
	trusted := &fakePlatformTrustedSystemServices{lifecycles: []repo.RegisteredService{
		{ServiceName: "registry-kubelet-default"},
		{ServiceName: "iam", Lifecycle: repo.ServiceLifecycle{Enablement: "ALWAYS_ON"}},
	}}
	server := lifecycleTestServer(trusted, &fakeCatalogService{}, nil)

	// Act
	resp, err := server.ListRegisteredServices(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListRegisteredServicesRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("ListRegisteredServices: %v", err)
	}
	got := resp.GetServices()
	if len(got) != 2 {
		t.Fatalf("services = %v, want 2", got)
	}
	if got[0].Lifecycle != nil {
		t.Errorf("registry-kubelet-default lifecycle = %v, want nil", got[0].Lifecycle)
	}
	if got[1].Lifecycle == nil {
		t.Errorf("iam lifecycle is nil, want it kept")
	}
}

func TestListRegisteredServices_AllowsAnOperator(t *testing.T) {
	server := lifecycleTestServer(&fakePlatformTrustedSystemServices{}, &fakeCatalogService{}, nil)

	_, err := server.ListRegisteredServices(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListRegisteredServicesRequest{})))

	if err != nil {
		t.Fatalf("ListRegisteredServices as operator: %v", err)
	}
}

func TestListRegisteredServices_DeniesACallerThatIsNeitherOperatorNorTrustedSystemService(t *testing.T) {
	server := lifecycleTestServer(&fakePlatformTrustedSystemServices{}, &fakeCatalogService{}, nil)

	_, err := server.ListRegisteredServices(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.ListRegisteredServicesRequest{})))

	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
}
