package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/project"
)

func TestService_CreateProject_MarksTheProjectProvisionedOnceEveryStepSucceeded(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{createResult: projectrepo.Project{ID: "proj-1", CreatedBy: "user-1"}}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"proj-1"}, repo.provisioned)
}

func TestService_CreateProject_SucceedsWhenOnlyTheProvisionedMarkFails(t *testing.T) {
	// Arrange: every step ran, so the reconciler finishes the bookkeeping; the caller must not
	// see a failure for a Project that works.
	repo := &fakeProjectRepo{createResult: projectrepo.Project{ID: "proj-1", CreatedBy: "user-1"}, markProvErr: errors.New("db down")}
	svc := project.NewService(repo, &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	// Act
	_, err := svc.CreateProject(context.Background(), "my-app", "user-1", "org-1")

	// Assert
	require.NoError(t, err)
	require.Zero(t, repo.deleteCalls)
}

func TestService_ReconcileProvisioning_FinishesAProjectLeftByAnInterruptedCreate(t *testing.T) {
	// Arrange: project-admin stopped after the row was inserted (REL-016)
	repo := &fakeProjectRepo{provisioning: []projectrepo.Project{{ID: "proj-1", CreatedBy: "user-1"}}}
	owners, enabler := &fakeOwnerGranter{}, &fakeCoreServiceEnabler{}
	svc := project.NewService(repo, owners, enabler, allowingOrganizationMembership())

	// Act
	err := svc.ReconcileProvisioning(context.Background(), 2*time.Minute)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-1", owners.gotProjectID)
	require.Equal(t, "user-1", owners.gotOwnerUserID)
	require.Equal(t, "proj-1", enabler.gotProjectID)
	require.Equal(t, []string{"proj-1"}, repo.provisioned)
	require.WithinDuration(t, time.Now().Add(-2*time.Minute), repo.gotProvCutoff, 5*time.Second, "young rows belong to a Create still in flight")
}

func TestService_ReconcileProvisioning_LeavesTheProjectProvisioningWhenAStepKeepsFailing(t *testing.T) {
	// Arrange
	repo := &fakeProjectRepo{provisioning: []projectrepo.Project{{ID: "proj-1", CreatedBy: "user-1"}, {ID: "proj-2", CreatedBy: "user-2"}}}
	owners := &fakeOwnerGranter{err: errors.New("iam down")}
	svc := project.NewService(repo, owners, &fakeCoreServiceEnabler{}, allowingOrganizationMembership())

	// Act
	err := svc.ReconcileProvisioning(context.Background(), time.Minute)

	// Assert
	require.Error(t, err)
	require.Equal(t, 2, owners.calls, "one failing Project does not stop the others")
	require.Empty(t, repo.provisioned)
}
