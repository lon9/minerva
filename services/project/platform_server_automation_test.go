package project_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

// These tests pin the automation widening of ADR-0023: the Operator RPCs that
// platform automation needs (a trusted system service account driving the SDK)
// admit it alongside a human Operator.

func TestPlatformServer_EnableCoreServicesForInternalProject_AdmitsATrustedSystemService(t *testing.T) {
	// Arrange
	enabler := &fakeInternalProjectEnabler{}
	srv, err := project.NewPlatformServer(enabler, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	req := withHeaders(&projectv1.EnableCoreServicesForInternalProjectRequest{}, trustedSystemServiceHeaders)

	// Act
	_, err = srv.EnableCoreServicesForInternalProject(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("EnableCoreServicesForInternalProject: %v", err)
	}
	if enabler.calls != 1 {
		t.Errorf("enabler calls = %d, want 1", enabler.calls)
	}
}

func TestPlatformServer_ListProjectDeletions_AdmitsATrustedSystemService(t *testing.T) {
	// Arrange
	lister := &fakeDeletionSummaryLister{}
	srv := newDeletionListServer(t, lister)

	// Act
	_, err := srv.ListProjectDeletions(connecttest.WithRequest(t, context.Background(), listDeletionsRequest(&projectv1.ListProjectDeletionsRequest{}, trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("ListProjectDeletions: %v", err)
	}
}

func TestPlatformServer_GetProjectDeletion_AdmitsATrustedSystemService(t *testing.T) {
	// Arrange
	states := &fakeProjectStates{projects: map[string]projectrepo.Project{
		testProjectUUID: {ID: testProjectUUID, State: projectrepo.StateDeleting},
	}}
	srv := newDeletionStatusServer(t, states, &fakeDeletionTaskLister{}, &fakeServiceRegistry{})
	req := withHeaders(&projectv1.GetProjectDeletionRequest{ProjectId: testProjectUUID}, trustedSystemServiceHeaders)

	// Act
	_, err := srv.GetProjectDeletion(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GetProjectDeletion: %v", err)
	}
}

func TestPlatformServer_DeletionTaskRPCs_AdmitATrustedSystemServiceAndAuditItAsAServiceAccount(t *testing.T) {
	// Arrange
	ops, rec := &fakeDeletionTaskOperator{}, &fakeAuditRecorder{}
	srv := newDeletionTaskServer(t, ops, rec)
	trusted := trustedSystemServiceHeaders

	// Act
	_, retryErr := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build"}, trusted)))
	_, skipErr := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.SkipProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build", Reason: "stuck"}, trusted)))

	// Assert
	if retryErr != nil || skipErr != nil {
		t.Fatalf("retry=%v skip=%v, want both admitted", retryErr, skipErr)
	}
	if len(ops.retried) != 1 || len(ops.skipped) != 1 {
		t.Fatalf("retried=%d skipped=%d, want 1 each", len(ops.retried), len(ops.skipped))
	}
	if len(rec.Events) != 2 {
		t.Fatalf("audit events = %d, want 2", len(rec.Events))
	}
	for _, e := range rec.Events {
		if e.ActorType != auditlog.ActorServiceAccount || e.ActorID != "application-sa" {
			t.Errorf("event %s actor = %s/%s, want service_account/application-sa (never recorded as an Operator)", e.Action, e.ActorType, e.ActorID)
		}
	}
}

// The read-only platform lookups (ADR-0127) admit a human Operator as well as
// a trusted system service: none of them uses the caller's identity, so there
// is nothing a human cannot supply.

func TestPlatformServer_ReadOnlyLookups_AdmitAnOperator(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	op := operatorHeaders()

	t.Run("GetProjectState", func(t *testing.T) {
		// Arrange
		states := &fakeProjectStates{}
		srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, states)
		if err != nil {
			t.Fatalf("NewPlatformServer: %v", err)
		}

		// Act
		_, _ = srv.GetProjectState(connecttest.WithRequest(t, context.Background(), newGetProjectStateRequest(id, op)))

		// Assert: it got past the guard to the lookup
		if states.calls != 1 {
			t.Errorf("GetProject calls = %d, want 1", states.calls)
		}
	})
	t.Run("ListClusters", func(t *testing.T) {
		// Arrange
		lister := &fakeClusterLister{}
		srv := newClustersServer(t, lister)

		// Act
		_, err := srv.ListClusters(connecttest.WithRequest(t, context.Background(), newListClustersRequest(op)))

		// Assert
		if err != nil || lister.calls != 1 {
			t.Errorf("err = %v, calls = %d, want admitted and 1 call", err, lister.calls)
		}
	})
	t.Run("FindMissingResources", func(t *testing.T) {
		// Arrange
		existence := &fakeResourceExistence{}
		srv := newFindMissingServer(t, existence)

		// Act
		_, err := srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), newFindMissingRequest([]string{id}, nil, op)))

		// Assert
		if err != nil || existence.projectCalls != 1 {
			t.Errorf("err = %v, calls = %d, want admitted and 1 call", err, existence.projectCalls)
		}
	})
	t.Run("GetProjectOrganizations", func(t *testing.T) {
		// Arrange
		reader := &fakeProjectOrganizations{}
		srv := newOrganizationsServer(t, reader)

		// Act
		_, err := srv.GetProjectOrganizations(connecttest.WithRequest(t, context.Background(), newOrganizationsRequest([]string{id}, op)))

		// Assert
		if err != nil || reader.calls != 1 {
			t.Errorf("err = %v, calls = %d, want admitted and 1 call", err, reader.calls)
		}
	})
}
