package build_test

import "testing"

func TestBuildsTrigger_GitCredentialAloneSelectsTheGitSourceAndLeavesTheURLEmpty(t *testing.T) {
	// Arrange
	fake := &fakeBuildServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execBuildCommand(t, f, stdout, "builds", "trigger", "--project", "p-1", "--environment", "env-1",
		"--git-credential", "gcr-1", "--git-ref", "main", "--builder", "buildpacks")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	git := fake.triggered.GetSource().GetGit()
	if git == nil || git.GetUrl() != "" || git.GetCredentialRef() != "gcr-1" || git.GetRef() != "main" {
		t.Errorf("source = %+v, want a git source with an empty url and credential gcr-1", fake.triggered.GetSource())
	}
}
