package projects_test

import (
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/clitest"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestDeletionsList_PassesStateFilterAndPrintsCounts(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{deletions: []*projectv1.ProjectDeletionSummary{{
		ProjectId:  "proj-1",
		State:      projectv1.ProjectState_PROJECT_STATE_DELETING,
		TaskCounts: &projectv1.ProjectDeletionTaskCounts{Failed: 2},
	}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "deletions", "list", "--state", "deleting")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if len(admin.gotListFilter.GetStateFilter()) != 1 || admin.gotListFilter.GetStateFilter()[0] != projectv1.ProjectState_PROJECT_STATE_DELETING {
		t.Errorf("state_filter = %v", admin.gotListFilter.GetStateFilter())
	}
	for _, want := range []string{"proj-1", "DELETING", "2"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestDeletionsList_RejectsUnknownState(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	// Act
	err := execCommand(t, f, stdout, "projects", "deletions", "list", "--state", "bogus")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "deleting") {
		t.Fatalf("err = %v, want an error naming the valid states", err)
	}
}

func TestDeletionsGet_PrintsTasks(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{deletion: &projectv1.GetProjectDeletionResponse{
		State: projectv1.ProjectState_PROJECT_STATE_DELETING,
		Tasks: []*projectv1.ProjectDeletionTask{{ServiceName: "storage-admin", Stage: 1, State: projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_FAILED, Attempts: 3, LastError: "boom"},
			{ServiceName: "registry-admin", Stage: 1, State: projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_SKIPPED, SkippedBy: "operator-1", SkipReason: "purged by hand"}},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "deletions", "get", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotDeletion.GetProjectId() != "proj-1" {
		t.Errorf("project_id = %q", admin.gotDeletion.GetProjectId())
	}
	for _, want := range []string{"storage-admin", "FAILED", "boom", "SKIPPED", "operator-1", "purged by hand"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestDeletionsRetry_SendsProjectAndService(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "deletions", "retry", "--project", "proj-1", "--service", "storage-admin", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRetry.GetProjectId() != "proj-1" || admin.gotRetry.GetServiceName() != "storage-admin" {
		t.Errorf("request = %v", admin.gotRetry)
	}
}

func TestDeletionsSkip_SendsReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "deletions", "skip", "--project", "proj-1", "--service", "storage-admin", "--reason", "bucket already gone", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotSkip.GetReason() != "bucket already gone" || admin.gotSkip.GetServiceName() != "storage-admin" {
		t.Errorf("request = %v", admin.gotSkip)
	}
}

func TestDeletionsSkip_RequiresReasonBeforeCallingServer(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "deletions", "skip", "--project", "proj-1", "--service", "storage-admin", "--reason", "  ", "--yes")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error for a blank --reason, got nil")
	}
	if admin.gotSkip != nil {
		t.Errorf("server was called with %v; want no call", admin.gotSkip)
	}
}

func TestDeletionsGet_JSONIsOneDocument(t *testing.T) {
	f, stdout := newTestFactory(t, &fakeAdmin{deletion: &projectv1.GetProjectDeletionResponse{
		State: projectv1.ProjectState_PROJECT_STATE_DELETING,
		Tasks: []*projectv1.ProjectDeletionTask{{ServiceName: "storage-admin"}},
	}})

	if err := execCommand(t, f, stdout, "projects", "deletions", "get", "--project", "proj-1", "-o", "json"); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	doc := clitest.Document(t, stdout.String())
	if tasks, ok := doc["tasks"].([]any); !ok || len(tasks) != 1 || doc["state"] != "PROJECT_STATE_DELETING" {
		t.Errorf("document = %v", doc)
	}
}
