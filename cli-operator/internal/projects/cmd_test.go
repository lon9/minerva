package projects_test

import (
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestState_PrintsDeletedFlagAndCluster(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{state: &projectv1.GetProjectStateResponse{Deleted: true, ClusterId: "cluster-a"}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "state", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotState.GetProjectId() != "proj-1" {
		t.Errorf("project_id = %q, want proj-1", admin.gotState.GetProjectId())
	}
	for _, want := range []string{"DELETED", "CLUSTER_ID", "true", "cluster-a"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestMissing_SendsBothIDListsAndPrintsMissingOnes(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{missing: &projectv1.FindMissingResourcesResponse{MissingProjectIds: []string{"proj-9"}, MissingEnvironmentIds: []string{"env-9"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "missing", "--project", "proj-1", "--project", "proj-9", "--environment", "env-9")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if len(admin.gotMissing.GetProjectIds()) != 2 || admin.gotMissing.GetEnvironmentIds()[0] != "env-9" {
		t.Errorf("request = %v", admin.gotMissing)
	}
	if !strings.Contains(stdout.String(), "proj-9") || !strings.Contains(stdout.String(), "env-9") {
		t.Errorf("output = %q, want the missing ids", stdout.String())
	}
}

func TestOrganizations_SendsIDsAndPrintsOwner(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{orgs: &projectv1.GetProjectOrganizationsResponse{OrganizationIds: map[string]string{"proj-1": "org-7"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "organizations", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotOrgs.GetProjectIds()[0] != "proj-1" {
		t.Errorf("project_ids = %v", admin.gotOrgs.GetProjectIds())
	}
	if !strings.Contains(stdout.String(), "org-7") {
		t.Errorf("output = %q, want org-7", stdout.String())
	}
}

func TestAlertsList_PrintsTheFiringAlerts(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{alerts: []*projectv1.FiringAlert{{Name: "ProjectDeletionStuck", Severity: "warning", Summary: "stuck"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "alerts", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	for _, want := range []string{"ProjectDeletionStuck", "warning", "stuck"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestQuotaReserve_SendsProjectKindAndDelta(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "projects", "quota", "reserve", "--project", "proj-1", "--kind", "application", "--delta", "-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotQuota
	if got.GetProjectId() != "proj-1" || got.GetKind() != "application" || got.GetDelta() != -1 {
		t.Errorf("request = %v", got)
	}
}
