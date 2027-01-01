package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeProjectDataDeleter struct {
	deleted []string
	err     error
}

func (f *fakeProjectDataDeleter) DeleteProjectData(_ context.Context, projectID string) error {
	f.deleted = append(f.deleted, projectID)
	return f.err
}

func onProjectDeletedRequest(projectID string) *serviceoperatorv1.OnProjectDeletedRequest {
	return &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID}
}

func TestServiceOperatorServer_OnProjectDeleted_DeletesTheProjectDataAndAnswersDone(t *testing.T) {
	// Arrange
	deleter := &fakeProjectDataDeleter{}
	server := admin.NewServiceOperatorServer(deleter)

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(onProjectDeletedRequest("p1"), "project-sa")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v", err)
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		t.Errorf("status = %v, want DONE", resp.GetStatus())
	}
	if len(deleter.deleted) != 1 || deleter.deleted[0] != "p1" {
		t.Errorf("deleted projects = %v, want [p1]", deleter.deleted)
	}
}

func TestServiceOperatorServer_OnProjectDeleted_AnswersFailedWithAReasonWhenTheDeletionFails(t *testing.T) {
	// Arrange (the cascade retries a FAILED answer with backoff, so this is not an RPC error)
	deleter := &fakeProjectDataDeleter{err: errors.New("hydra unavailable")}
	server := admin.NewServiceOperatorServer(deleter)

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(onProjectDeletedRequest("p1"), "project-sa")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v", err)
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED {
		t.Errorf("status = %v, want FAILED", resp.GetStatus())
	}
	if resp.GetReason() == "" {
		t.Error("reason is empty, want the failure reason")
	}
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	deleter := &fakeProjectDataDeleter{}
	server := admin.NewServiceOperatorServer(deleter)

	// Act
	_, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(onProjectDeletedRequest(""), "project-sa")))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v (%v), want InvalidArgument", connect.CodeOf(err), err)
	}
	if len(deleter.deleted) != 0 {
		t.Errorf("deleted %v for an empty project id", deleter.deleted)
	}
}

func TestServiceOperatorServer_OnProjectDeleted_DeniesEveryCallerButATrustedSystemService(t *testing.T) {
	cases := map[string]*serviceoperatorv1.OnProjectDeletedRequest{
		"operator":     withOperatorCallerHeaders(onProjectDeletedRequest("p1")),
		"plain user":   withNonOperatorCallerHeaders(onProjectDeletedRequest("p1")),
		"no principal": onProjectDeletedRequest("p1"),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			deleter := &fakeProjectDataDeleter{}
			server := admin.NewServiceOperatorServer(deleter)

			// Act
			_, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if err == nil {
				t.Fatal("OnProjectDeleted = nil error, want a denial")
			}
			if len(deleter.deleted) != 0 {
				t.Errorf("deleted %v for a denied caller", deleter.deleted)
			}
		})
	}
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresIAMsPermissionsAndLifecycle(t *testing.T) {
	// Arrange
	server := admin.NewServiceOperatorServer(&fakeProjectDataDeleter{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	if got, want := len(resp.GetPermissions()), len(admin.PermissionSpecs); got != want {
		t.Errorf("permissions = %d, want %d", got, want)
	}
	if got, want := len(resp.GetPredefinedRoles()), len(admin.PredefinedRoleSpecs); got != want {
		t.Errorf("predefined roles = %d, want %d", got, want)
	}
	lifecycle := resp.GetLifecycle()
	if lifecycle.GetDescription() == "" {
		t.Error("the service must declare the description the Services page shows")
	}
	if lifecycle.GetEnablement() != serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON {
		t.Errorf("enablement = %v, want ALWAYS_ON", lifecycle.GetEnablement())
	}
	if len(lifecycle.GetDependsOn()) != 0 {
		t.Errorf("depends_on = %v, want none (IAM is the graph's sink, ADR-0075 Decision 5)", lifecycle.GetDependsOn())
	}
	if !lifecycle.GetHandlesProjectDeletion() {
		t.Error("handles_project_deletion = false, want true")
	}
}

func TestServiceOperatorServer_DescribeCatalog_AllowsATrustedSystemServiceAndDeniesOthers(t *testing.T) {
	// Arrange
	server := admin.NewServiceOperatorServer(&fakeProjectDataDeleter{})

	// Act
	_, trustedErr := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&serviceoperatorv1.DescribeCatalogRequest{}, "project-sa")))
	_, plainErr := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	if trustedErr != nil {
		t.Errorf("trusted system service: %v", trustedErr)
	}
	if connect.CodeOf(plainErr) != connect.CodePermissionDenied {
		t.Errorf("plain user code = %v (%v), want PermissionDenied", connect.CodeOf(plainErr), plainErr)
	}
}
