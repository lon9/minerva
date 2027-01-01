package application_test

import "testing"

func TestApplicationsUpdate_GitCredentialAndBranchWithoutURLSendsAutoBuildForTheServerToResolve(t *testing.T) {
	// Arrange
	fake := &fakeApplicationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "update", appID, "--project", "p-1", "--environment", "env-1",
		"--git-credential", "gcr-1", "--git-branch", "main")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.updated.GetResource().GetAutoBuild()
	if got.GetUrl() != "" || got.GetCredentialRef() != "gcr-1" || got.GetBranch() != "main" || !got.GetEnabled() {
		t.Errorf("auto_build = %v, want an empty url with credential gcr-1 on main", got)
	}
}
