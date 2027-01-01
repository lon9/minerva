package organizations_test

import (
	"strings"
	"testing"
)

func TestCheckMembership_SendsIDsAndPrintsResult(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{isMember: true, role: "owner"}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "organizations", "check-membership", "--organization", "org-1", "--principal", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotCheck.GetOrganizationId() != "org-1" || admin.gotCheck.GetPrincipalId() != "user-1" {
		t.Errorf("request = %v", admin.gotCheck)
	}
	if !strings.Contains(stdout.String(), "true owner") {
		t.Errorf("output = %q, want the membership result", stdout.String())
	}
}

func TestListForPrincipal_PrintsOrganizationIDs(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{orgIDs: []string{"org-1", "org-2"}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "organizations", "list-for-principal", "--principal", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotForPrin.GetPrincipalId() != "user-1" {
		t.Errorf("principal_id = %q", admin.gotForPrin.GetPrincipalId())
	}
	if !strings.Contains(stdout.String(), "org-1") || !strings.Contains(stdout.String(), "org-2") {
		t.Errorf("output = %q, want both organizations", stdout.String())
	}
}

func TestMembers_PrintsMemberPrincipalIDs(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{memberIDs: []string{"user-1", "user-2"}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "organizations", "members", "--organization", "org-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if len(admin.gotMembers) == 0 || admin.gotMembers[0].GetOrganizationId() != "org-1" {
		t.Errorf("requests = %v", admin.gotMembers)
	}
	if !strings.Contains(stdout.String(), "user-2") {
		t.Errorf("output = %q, want the member principals", stdout.String())
	}
}

func TestEnsurePlatformMembership_SendsPrincipal(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "organizations", "ensure-platform-membership", "--principal", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotEnsure.GetPrincipalId() != "user-1" {
		t.Errorf("principal_id = %q", admin.gotEnsure.GetPrincipalId())
	}
}
