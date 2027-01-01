package iam_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeWorkloadIdentityBindingAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer

	created   *iamv1.CreateWorkloadIdentityBindingRequest
	listed    *iamv1.ListWorkloadIdentityBindingsRequest
	deletedID string
}

func (f *fakeWorkloadIdentityBindingAdmin) CreateWorkloadIdentityBinding(_ context.Context, req *iamv1.CreateWorkloadIdentityBindingRequest) (*iamv1.WorkloadIdentityBinding, error) {
	f.created = req
	return &iamv1.WorkloadIdentityBinding{WorkloadIdentityBindingId: "wib-1", ServiceAccountId: req.ServiceAccountId, Subject: "system:serviceaccount:env-" + req.EnvironmentId + ":" + req.ApplicationId}, nil
}

func (f *fakeWorkloadIdentityBindingAdmin) ListWorkloadIdentityBindings(_ context.Context, req *iamv1.ListWorkloadIdentityBindingsRequest) (*iamv1.ListWorkloadIdentityBindingsResponse, error) {
	f.listed = req
	return &iamv1.ListWorkloadIdentityBindingsResponse{Bindings: []*iamv1.WorkloadIdentityBinding{
		{WorkloadIdentityBindingId: "wib-1", ServiceAccountId: req.ServiceAccountId, Subject: "system:serviceaccount:env-e1:app1"},
	}}, nil
}

func (f *fakeWorkloadIdentityBindingAdmin) DeleteWorkloadIdentityBinding(_ context.Context, req *iamv1.DeleteWorkloadIdentityBindingRequest) (*iamv1.DeleteWorkloadIdentityBindingResponse, error) {
	f.deletedID = req.WorkloadIdentityBindingId
	return &iamv1.DeleteWorkloadIdentityBindingResponse{}, nil
}

func TestWorkloadIdentityBindingsCreate_SendsAllIDsAndPrintsBindingID(t *testing.T) {
	// Arrange
	fake := &fakeWorkloadIdentityBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "create",
		"--project", "p1", "--service-account", "sa1", "--environment", "e1", "--application", "app1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created
	if got == nil || got.ProjectId != "p1" || got.ServiceAccountId != "sa1" || got.EnvironmentId != "e1" || got.ApplicationId != "app1" {
		t.Errorf("CreateWorkloadIdentityBinding got %+v, want p1/sa1/e1/app1", got)
	}
	if !strings.Contains(stdout.String(), "wib-1") {
		t.Errorf("output = %q, want the new binding's id", stdout.String())
	}
}

func TestWorkloadIdentityBindingsCreate_BindsAFunctionWithTheFunctionFlag(t *testing.T) {
	// Arrange
	fake := &fakeWorkloadIdentityBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "create",
		"--project", "p1", "--service-account", "sa1", "--environment", "e1", "--function", "fn1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created
	if got == nil || got.FunctionId != "fn1" || got.ApplicationId != "" {
		t.Errorf("CreateWorkloadIdentityBinding got %+v, want function_id=fn1 and no application_id", got)
	}
}

func TestWorkloadIdentityBindingsCreate_BindsAJobWithTheJobFlag(t *testing.T) {
	// Arrange
	fake := &fakeWorkloadIdentityBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "create",
		"--project", "p1", "--service-account", "sa1", "--environment", "e1", "--job", "job1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created
	if got == nil || got.JobId != "job1" || got.ApplicationId != "" || got.FunctionId != "" {
		t.Errorf("CreateWorkloadIdentityBinding got %+v, want job_id=job1 and no application_id or function_id", got)
	}
}

func TestWorkloadIdentityBindingsCreate_RejectsJobTogetherWithAnotherWorkload(t *testing.T) {
	for _, other := range []string{"--application", "--function"} {
		t.Run(other, func(t *testing.T) {
			// Arrange
			fake := &fakeWorkloadIdentityBindingAdmin{}
			f, stdout := newTestFactory(t, fake, nil)

			// Act
			err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "create",
				"--project", "p1", "--service-account", "sa1", "--environment", "e1", "--job", "job1", other, "x1")

			// Assert
			if err == nil {
				t.Fatalf("create with --job and %s succeeded, want an error", other)
			}
			if fake.created != nil {
				t.Errorf("the RPC was called with %+v, want no call", fake.created)
			}
		})
	}
}

func TestWorkloadIdentityBindingsCreate_RejectsApplicationAndFunctionTogether(t *testing.T) {
	// Arrange
	fake := &fakeWorkloadIdentityBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "create",
		"--project", "p1", "--service-account", "sa1", "--environment", "e1", "--application", "app1", "--function", "fn1")

	// Assert
	if err == nil {
		t.Fatal("create with both --application and --function succeeded, want an error")
	}
	if fake.created != nil {
		t.Errorf("the RPC was called with %+v, want no call", fake.created)
	}
}

func TestWorkloadIdentityBindingsCreate_RequiresAllFlags(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeWorkloadIdentityBindingAdmin{}, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "create",
		"--project", "p1", "--service-account", "sa1", "--environment", "e1")

	// Assert
	if err == nil {
		t.Fatal("create without --application or --function succeeded, want a missing-flag error")
	}
}

func TestWorkloadIdentityBindingsList_ShowsSubjectForServiceAccount(t *testing.T) {
	// Arrange
	fake := &fakeWorkloadIdentityBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "list",
		"--project", "p1", "--service-account", "sa1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.listed.ProjectId != "p1" || fake.listed.ServiceAccountId != "sa1" {
		t.Errorf("server received %+v, want p1/sa1", fake.listed)
	}
	if !strings.Contains(stdout.String(), "system:serviceaccount:env-e1:app1") {
		t.Errorf("output = %q, want the binding subject", stdout.String())
	}
}

func TestWorkloadIdentityBindingsDelete_WithYesDeletesWithoutPrompt(t *testing.T) {
	// Arrange
	fake := &fakeWorkloadIdentityBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "workload-identity-bindings", "delete", "wib-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.deletedID != "wib-1" {
		t.Errorf("deleted id = %q, want wib-1", fake.deletedID)
	}
}
