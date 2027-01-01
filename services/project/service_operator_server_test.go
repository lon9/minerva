package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// newOperatorCallerRequest is a DescribeCatalog call from a Platform
// Operator: a user carrying the is_operator claim (ADR-0049).
func newOperatorCallerRequest() *serviceoperatorv1.DescribeCatalogRequest {
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "operator-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPermissionSpecs(t *testing.T) {
	// Arrange
	server := project.NewServiceOperatorServer()

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), newOperatorCallerRequest()))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	if len(resp.GetPermissions()) != len(project.PermissionSpecs) {
		t.Fatalf("got %d permissions, want %d", len(resp.GetPermissions()), len(project.PermissionSpecs))
	}
	for i, spec := range project.PermissionSpecs {
		if resp.GetPermissions()[i].GetKey() != spec.Key {
			t.Fatalf("permissions[%d].Key = %q, want %q", i, resp.GetPermissions()[i].GetKey(), spec.Key)
		}
	}
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPredefinedRoleSpecs(t *testing.T) {
	// Arrange
	server := project.NewServiceOperatorServer()

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), newOperatorCallerRequest()))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	got := resp.GetPredefinedRoles()
	if len(got) != len(project.PredefinedRoleSpecs) {
		t.Fatalf("got %d predefined roles, want %d", len(got), len(project.PredefinedRoleSpecs))
	}
	for i, role := range project.PredefinedRoleSpecs {
		if got[i].GetName() != role.Name {
			t.Fatalf("predefinedRoles[%d].Name = %q, want %q", i, got[i].GetName(), role.Name)
		}
		if len(got[i].GetPermissionKeys()) != len(role.PermissionKeys) {
			t.Fatalf("predefinedRoles[%d].PermissionKeys = %v, want %v", i, got[i].GetPermissionKeys(), role.PermissionKeys)
		}
	}
}

func TestServiceOperatorServer_DescribeCatalog_AllowsTrustedSystemServiceClaim(t *testing.T) {
	// Arrange: IAM itself calls this as a trusted system service (InitializeServiceCatalog)
	server := project.NewServiceOperatorServer()
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "iam-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")

	// Act
	_, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v, want allowed for a trusted system service", err)
	}
}

func TestServiceOperatorServer_DescribeCatalog_DeniesCallersWithoutAPlatformStatusClaim(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"service name without the trusted claim", map[string]string{
			forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa",
			forwardauth.HeaderPrincipalServiceName: "iam",
		}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			server := project.NewServiceOperatorServer()
			req := &serviceoperatorv1.DescribeCatalogRequest{}
			for k, v := range tc.headers {
				connecttest.Header(req).Set(k, v)
			}

			// Act
			_, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			var connectErr *connect.Error
			if !errors.As(err, &connectErr) || connectErr.Code() != tc.want {
				t.Fatalf("err = %v, want a connect.Error with code %v", err, tc.want)
			}
		})
	}
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresAlwaysOnLifecycleWithHardIAMDependency(t *testing.T) {
	// Arrange
	server := project.NewServiceOperatorServer()

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), newOperatorCallerRequest()))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	lifecycle := resp.GetLifecycle()
	if lifecycle.GetDescription() == "" {
		t.Error("the service must declare the description the Services page shows")
	}
	if lifecycle.GetEnablement() != serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON {
		t.Errorf("enablement = %v, want ENABLEMENT_ALWAYS_ON", lifecycle.GetEnablement())
	}
	deps := lifecycle.GetDependsOn()
	if len(deps) != 1 || deps[0].GetServiceName() != "iam" || deps[0].GetKind() != serviceoperatorv1.ServiceDependency_KIND_HARD {
		t.Errorf("depends_on = %v, want [iam HARD] (every service hard-depends on IAM, ADR-0075 Decision 5)", deps)
	}
	if lifecycle.GetHandlesProjectDeletion() {
		t.Error("handles_project_deletion = true, want false (Project Service owns the orchestration; its rows go with the project)")
	}
}
