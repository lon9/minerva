package function_test

import "testing"

func TestDeploy_GitCredentialAloneSelectsTheGitSourceAndLeavesTheURLEmpty(t *testing.T) {
	// Arrange
	srv := &sourceServer{}
	f, stdout := newTestFactory(t, srv)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1",
		"--git-credential", "gcr-1", "--runtime", "nodejs", "--entry-point", "hello")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	git := srv.deployed.GetSource().GetGit()
	if git == nil || git.GetUrl() != "" || git.GetCredentialRef() != "gcr-1" {
		t.Errorf("source = %+v, want a git source with an empty url and credential gcr-1", srv.deployed.GetSource())
	}
}
