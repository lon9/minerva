package build_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

// These tests run the real clone script with a real git against local
// repositories, so what the Build Pod does (and reports) is observed, not assumed.

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir,
		"-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

// sourceRepo has two commits on main, a tag on the first and a feature branch.
func sourceRepo(t *testing.T) (dir, first, second string) {
	t.Helper()
	dir = t.TempDir()
	runGit(t, dir, "init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one"), 0o600))
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "one")
	first = runGit(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "tag", "v1")
	runGit(t, dir, "branch", "feature")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two"), 0o600))
	runGit(t, dir, "commit", "-q", "-am", "two")
	second = runGit(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "config", "uploadpack.allowAnySHA1InWant", "true")
	return dir, first, second
}

// cloneScript returns the clone container's script as the Pod would run it.
func cloneScript(t *testing.T, opts ...build.PodOption) (script string, env []string) {
	t.Helper()
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig(), opts...)
	require.NoError(t, err)
	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	require.Equal(t, []string{"/bin/sh", "-c"}, clone.Command[:2])
	for _, e := range clone.Env {
		if e.Name != "HOME" {
			env = append(env, e.Name+"="+e.Value)
		}
	}
	return clone.Command[2], env
}

// runClone executes the script as `sh -c script clone <url> <ref> <dir> <termination file>`.
func runClone(t *testing.T, script string, env []string, url, ref string) (src, termination string, out []byte, err error) {
	t.Helper()
	work := t.TempDir()
	src, termination = filepath.Join(work, "src"), filepath.Join(work, "termination")
	cmd := exec.Command("sh", "-c", script, "clone", url, ref, src, termination)
	cmd.Env = append(append(os.Environ(), env...), "HOME="+work, "TMPDIR="+work)
	out, err = cmd.CombinedOutput()
	return src, termination, out, err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestCloneScript_clonesABranchAndReportsItsCommit(t *testing.T) {
	requireGit(t)
	repo, _, second := sourceRepo(t)
	script, env := cloneScript(t)

	src, termination, out, err := runClone(t, script, env, "file://"+repo, "main")

	require.NoError(t, err, string(out))
	require.Equal(t, "two", readFile(t, filepath.Join(src, "a.txt")))
	require.Equal(t, second, readFile(t, termination), "the termination message is exactly the commit SHA")
}

func TestCloneScript_clonesATagAndReportsItsCommit(t *testing.T) {
	requireGit(t)
	repo, first, _ := sourceRepo(t)
	script, env := cloneScript(t)

	src, termination, out, err := runClone(t, script, env, "file://"+repo, "v1")

	require.NoError(t, err, string(out))
	require.Equal(t, "one", readFile(t, filepath.Join(src, "a.txt")))
	require.Equal(t, first, readFile(t, termination))
}

func TestCloneScript_aCommitShaPinsTheBuildToThatCommit(t *testing.T) {
	requireGit(t)
	repo, first, _ := sourceRepo(t)
	script, env := cloneScript(t)

	src, termination, out, err := runClone(t, script, env, "file://"+repo, first)

	require.NoError(t, err, string(out))
	require.Equal(t, "one", readFile(t, filepath.Join(src, "a.txt")))
	require.Equal(t, first, readFile(t, termination))
}

func TestCloneScript_anEmptyRefClonesTheDefaultBranch(t *testing.T) {
	requireGit(t)
	repo, _, second := sourceRepo(t)
	script, env := cloneScript(t)

	_, termination, out, err := runClone(t, script, env, "file://"+repo, "")

	require.NoError(t, err, string(out))
	require.Equal(t, second, readFile(t, termination))
}

func TestCloneScript_failsAndReportsNothingForAnUnknownRef(t *testing.T) {
	requireGit(t)
	repo, _, _ := sourceRepo(t)
	script, env := cloneScript(t)

	_, termination, _, err := runClone(t, script, env, "file://"+repo, "no-such-branch")

	require.Error(t, err)
	_, statErr := os.Stat(termination)
	require.True(t, os.IsNotExist(statErr), "a failed clone must not leave a commit to be recorded")
}

func TestCloneScript_aRefThatLooksLikeAnOptionIsNeverTreatedAsOne(t *testing.T) {
	requireGit(t)
	repo, _, _ := sourceRepo(t)
	script, env := cloneScript(t)
	marker := filepath.Join(t.TempDir(), "pwned")

	_, _, _, err := runClone(t, script, env, "file://"+repo, "--upload-pack=touch "+marker)

	require.Error(t, err)
	_, statErr := os.Stat(marker)
	require.True(t, os.IsNotExist(statErr))
}

func credentialsDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return dir
}

func TestCloneScript_httpsCredentialIsGivenToGitThroughAnAskpassProgramNotTheURL(t *testing.T) {
	requireGit(t)
	repo, _, _ := sourceRepo(t)
	script, env := cloneScript(t, httpsCredential())
	creds := credentialsDir(t, map[string]string{"username": "alice\n", "token": "s3cret-token\r\n"})
	work := t.TempDir()
	cmd := exec.Command("sh", "-c", script, "clone", "file://"+repo, "main", filepath.Join(work, "src"), filepath.Join(work, "term"))
	cmd.Env = append(append(os.Environ(), env...), "HOME="+work, "TMPDIR="+work, "GIT_CREDENTIALS_DIR="+creds)

	out, err := cmd.CombinedOutput()

	require.NoError(t, err, string(out))
	require.NotContains(t, string(out), "s3cret-token", "the token must never reach the log")
	askpass := filepath.Join(work, "git-askpass.sh")
	ask := func(prompt string) ([]byte, error) {
		c := exec.Command(askpass, prompt)
		c.Env = append(os.Environ(), "GIT_CREDENTIAL_HOST=git.example.test")
		return c.Output()
	}
	user, err := ask("Username for 'https://git.example.test': ")
	require.NoError(t, err)
	pass, err := ask("Password for 'https://alice@git.example.test': ")
	require.NoError(t, err)
	require.Equal(t, "alice", string(user), "no trailing newline: git would send it as part of the username")
	require.Equal(t, "s3cret-token", string(pass))
	cfg := readFile(t, filepath.Join(work, "src", ".git", "config"))
	require.NotContains(t, cfg, "s3cret-token")
}

// A fake ssh records how git invoked it and fails, so the options that make the
// connection safe can be checked without a server.
func fakeSSH(t *testing.T) (pathEnv, record string) {
	t.Helper()
	bin := t.TempDir()
	record = filepath.Join(bin, "ssh-args")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > " + record + "\n" +
		"idx=''\nwhile [ $# -gt 0 ]; do if [ \"$1\" = -i ]; then idx=$2; fi; shift; done\n" +
		"[ -n \"$idx\" ] && { stat -c %a \"$idx\" > " + record + ".mode; cat \"$idx\" > " + record + ".key; }\n" +
		"exit 255\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o700))
	return "PATH=" + bin + ":" + os.Getenv("PATH"), record
}

func TestCloneScript_sshUsesAPrivateCopyOfTheKeyAndNeverAcceptsUnknownHosts(t *testing.T) {
	requireGit(t)
	b := sshBuild()
	pod, err := build.NewPod(b, reconcilerConfig(), sshCredential())
	require.NoError(t, err)
	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	creds := credentialsDir(t, map[string]string{"ssh-privatekey": "PRIVATE-KEY-BYTES\n", "known_hosts": "git.example.test ssh-ed25519 AAAA\n"})
	pathEnv, record := fakeSSH(t)
	work := t.TempDir()
	cmd := exec.Command("sh", "-c", clone.Command[2], "clone", clone.Args[0], "main", filepath.Join(work, "src"), filepath.Join(work, "term"))
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CREDENTIAL_TYPE="+string(paasv1beta1.GitCredentialSSHKey), "GIT_CREDENTIALS_DIR="+creds, pathEnv), "HOME="+work, "TMPDIR="+work)

	_, runErr := cmd.CombinedOutput()

	require.Error(t, runErr, "the fake ssh always fails")
	args := readFile(t, record)
	require.Contains(t, args, "StrictHostKeyChecking=yes")
	require.Contains(t, args, "UserKnownHostsFile="+creds+"/known_hosts")
	require.Contains(t, args, "IdentitiesOnly=yes")
	require.Contains(t, args, "BatchMode=yes")
	require.Equal(t, "600", strings.TrimSpace(readFile(t, record+".mode")), "ssh refuses a key readable by others")
	require.Equal(t, "PRIVATE-KEY-BYTES\n", readFile(t, record+".key"))
	require.NotContains(t, readFile(t, record), creds+"/ssh-privatekey", "ssh is given the private copy, not the mounted file")
}

func TestCloneScript_askpassAnswersOnlyForTheCredentialHost(t *testing.T) {
	requireGit(t)
	repo, _, _ := sourceRepo(t)
	script, env := cloneScript(t, httpsCredential())
	creds := credentialsDir(t, map[string]string{"username": "alice", "token": "s3cret-token"})
	work := t.TempDir()
	cmd := exec.Command("sh", "-c", script, "clone", "file://"+repo, "main", filepath.Join(work, "src"), filepath.Join(work, "term"))
	cmd.Env = append(append(os.Environ(), env...), "GIT_CREDENTIAL_HOST=git.example.test", "HOME="+work, "TMPDIR="+work, "GIT_CREDENTIALS_DIR="+creds)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	askpass := filepath.Join(work, "git-askpass.sh")
	run := func(prompt string) (string, error) {
		c := exec.Command(askpass, prompt)
		c.Env = append(os.Environ(), "GIT_CREDENTIAL_HOST=git.example.test")
		o, e := c.Output()
		return string(o), e
	}

	pass, err := run("Password for 'https://alice@git.example.test': ")
	require.NoError(t, err)
	require.Equal(t, "s3cret-token", pass)

	for _, prompt := range []string{
		"Password for 'http://git.example.test': ",
		"Password for 'https://evil.example.test': ",
		"Password for 'https://git.example.test.evil.test': ",
		"Password for 'https://evil.test/git.example.test': ",
		"Username for 'https://evil.example.test': ",
		"Enter passphrase: ",
	} {
		got, err := run(prompt)
		require.Error(t, err, prompt)
		require.Empty(t, got, prompt)
	}
}

func TestCloneScript_sshIgnoresTheUsersSSHConfig(t *testing.T) {
	requireGit(t)
	b := sshBuild()
	pod, err := build.NewPod(b, reconcilerConfig(), sshCredential())
	require.NoError(t, err)
	clone := containerByName(t, pod.Spec.InitContainers, "clone")
	require.Contains(t, clone.Command[2], "-F /dev/null")
}
