package trustedsystemservices_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeLookup struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	gotName  string
	services []*iamv1.RegisteredService
}

func (f *fakeLookup) GetTrustedSystemServiceByName(_ context.Context, req *iamv1.GetTrustedSystemServiceByNameRequest) (*iamv1.TrustedSystemService, error) {
	f.gotName = req.GetServiceName()
	return &iamv1.TrustedSystemService{ServiceAccountId: "sa-1", ServiceName: req.GetServiceName(), OperatorEndpoint: "http://project:9000"}, nil
}

func (f *fakeLookup) ListRegisteredServices(_ context.Context, _ *iamv1.ListRegisteredServicesRequest) (*iamv1.ListRegisteredServicesResponse, error) {
	return &iamv1.ListRegisteredServicesResponse{Services: f.services}, nil
}

func TestLookup_PassesServiceNameAndPrintsEndpoint(t *testing.T) {
	// Arrange
	admin := &fakeLookup{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "lookup", "--service-name", "project")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotName != "project" {
		t.Errorf("GetTrustedSystemServiceByName received %q, want project", admin.gotName)
	}
	if !strings.Contains(stdout.String(), "http://project:9000") {
		t.Errorf("output %q, want the operator endpoint", stdout.String())
	}
}

func TestRegisteredServices_PrintsEveryService(t *testing.T) {
	// Arrange
	admin := &fakeLookup{services: []*iamv1.RegisteredService{
		{ServiceName: "project", OperatorEndpoint: "http://project:9000"},
		{ServiceName: "database", OperatorEndpoint: "http://database:9000"},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "registered-services")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "project") || !strings.Contains(out, "database") {
		t.Errorf("output %q, want both services", out)
	}
}
