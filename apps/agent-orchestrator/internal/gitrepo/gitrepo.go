// Package gitrepo moves source and results between the hosting service, the shared Volume and a
// workspace.
//
// The base repository goes to a workspace as a bare repository in shared/, which the workspace
// can only read. The result comes back as one git bundle file in the run's own directory, which
// the workspace controls: the Application takes nothing else from there, because a repository
// carries configuration and hooks and a bundle carries only commits.
package gitrepo

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

const (
	// SharedRepoName is the bare repository under shared/.
	SharedRepoName = "repo.git"
	// BundleName is the result file in the run's directory.
	BundleName = "result.bundle"
	// ResultRef is the only ref taken from a result bundle.
	ResultRef = "refs/heads/agent-result"
	// baseRef names the base in the private repository of a result.
	baseRef = "refs/heads/agent-base"
	// MaxBundleBytes bounds the result of one run.
	MaxBundleBytes = 32 << 20

	// staleLock is longer than a run, so a lock this old belongs to a process that died.
	staleLock = 2 * time.Hour
	// maxErrorBytes keeps what git prints from filling the run's state.
	maxErrorBytes = 2 << 10
	// maxOutputBytes bounds what is read from one git command: the repositories are not ours, and
	// one object can name millions of others.
	maxOutputBytes = 1 << 20
	// gitWaitDelay is how long a killed git's helpers may keep its output open.
	gitWaitDelay = 5 * time.Second
)

var errOutputTooLarge = errors.New("git printed too much")

// ErrNoChanges means the workspace committed nothing.
var ErrNoChanges = errors.New("the run made no changes")

// Base is the commit a run starts from, on the repository's default branch.
type Base struct {
	Branch string
	Commit string
}

// Result is the imported work, in a repository private to the Application.
type Result struct {
	// Dir is a bare repository in which ResultRef points at Commit.
	Dir    string
	Commit string

	// previous is the commit the work's branch has already, empty if there is no branch.
	previous string
	root     string
}

// Close removes the private repository.
func (r Result) Close() {
	if r.root != "" {
		_ = os.RemoveAll(r.root)
	}
}

// Store keeps the repositories of the orchestrator.
type Store struct {
	volumeDir string
	workDir   string
	// shared holds a value while one of the runs writes the shared repository.
	shared chan struct{}
	// lock, if set, keeps other processes from writing the shared repository.
	lock func(ctx context.Context) (release func(), err error)
}

// New returns a Store. volumeDir is where the Application mounts the shared Volume; workDir is a
// directory on the Application's own disk that no workspace sees.
func New(volumeDir, workDir string) (*Store, error) {
	if !filepath.IsAbs(volumeDir) || !filepath.IsAbs(workDir) {
		return nil, errors.New("the volume and work directories must be absolute paths")
	}
	return &Store{volumeDir: volumeDir, workDir: workDir, shared: make(chan struct{}, 1)}, nil
}

// SharedRepo is the bare repository every workspace reads.
func (s *Store) SharedRepo() string { return filepath.Join(s.volumeDir, "shared", SharedRepoName) }

// lockShared waits for the turn to write the shared repository, and returns what ends it.
func (s *Store) lockShared(ctx context.Context) (release func(), err error) {
	select {
	case s.shared <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the shared repository: %w", ctx.Err())
	}
	if s.lock == nil {
		return func() { <-s.shared }, nil
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		<-s.shared
		return nil, fault.Mark(fmt.Errorf("wait for the shared repository: %w", err), fault.Temporary)
	}
	return func() {
		unlock()
		<-s.shared
	}, nil
}

// LockWith has writing the shared repository also take lock, which keeps the other processes on the Volume
// out. It is to be called before the Store is used.
func (s *Store) LockWith(lock func(ctx context.Context) (release func(), err error)) { s.lock = lock }

// Sync brings the shared repository up to date with the remote's default branch. The remote's URL
// and token are given to each command and never written to the repository, which workspaces read.
func (s *Store) Sync(ctx context.Context, remote codehost.Remote) (_ Base, err error) {
	release, err := s.lockShared(ctx)
	if err != nil {
		return Base{}, err
	}
	defer release()
	defer func() { err = lockedError(err) }()
	repo := s.SharedRepo()
	// Safe to repeat: it completes a repository that an interrupted run left half made.
	if _, err := s.git(ctx, nil, "init", "--quiet", "--bare", repo); err != nil {
		return Base{}, fmt.Errorf("make the shared repository: %w", err)
	}
	// Workspaces borrow its objects (clone --shared), so nothing may ever be pruned.
	for _, setting := range [][2]string{{"gc.auto", "0"}, {"maintenance.auto", "false"}} {
		if _, err := s.git(ctx, nil, "--git-dir", repo, "config", setting[0], setting[1]); err != nil {
			return Base{}, fmt.Errorf("configure the shared repository: %w", err)
		}
	}
	if err := removeStaleLocks(repo); err != nil {
		return Base{}, fmt.Errorf("remove stale locks: %w", err)
	}

	env := credential(remote)
	head, err := s.git(ctx, env, "ls-remote", "--symref", "--", remote.URL, "HEAD")
	if err != nil {
		return Base{}, fmt.Errorf("read the default branch: %w", remoteError(err))
	}
	ref, ok := symrefTarget(head)
	if !ok {
		return Base{}, errors.New("the repository has no default branch")
	}
	if _, err := s.git(ctx, env, "--git-dir", repo, "fetch", "--quiet", "--no-tags", "--", remote.URL, "+"+ref+":"+ref); err != nil {
		return Base{}, fmt.Errorf("fetch: %w", remoteError(err))
	}
	if _, err := s.git(ctx, nil, "--git-dir", repo, "symbolic-ref", "HEAD", ref); err != nil {
		return Base{}, fmt.Errorf("set the default branch: %w", err)
	}
	commit, err := s.git(ctx, nil, "--git-dir", repo, "rev-parse", "--verify", ref)
	if err != nil {
		return Base{}, fmt.Errorf("read the base commit: %w", err)
	}
	return Base{Branch: strings.TrimPrefix(ref, "refs/heads/"), Commit: strings.TrimSpace(commit)}, nil
}

// Keep makes sure that the shared repository has a base that an earlier run started from. The Volume
// may have been made anew since, and the commit may not be on any branch any more.
func (s *Store) Keep(ctx context.Context, remote codehost.Remote, base Base) (err error) {
	release, err := s.lockShared(ctx)
	if err != nil {
		return err
	}
	defer release()
	defer func() { err = lockedError(err) }()
	repo := s.SharedRepo()
	if _, err := s.git(ctx, nil, "--git-dir", repo, "cat-file", "-e", base.Commit+"^{commit}"); err == nil {
		return nil
	}
	if _, err := s.git(ctx, credential(remote), "--git-dir", repo, "fetch", "--quiet", "--no-tags", "--", remote.URL, base.Commit); err != nil {
		return fmt.Errorf("fetch the commit the work started from: %w", remoteError(err))
	}
	return nil
}

// Import reads the bundle the run's workspace left into a new private repository. The caller
// closes the Result.
func (s *Store) Import(ctx context.Context, taskID string, base Base) (_ Result, err error) {
	if !isDirName(taskID) {
		return Result{}, fmt.Errorf("invalid task id %q", taskID)
	}
	dir, err := os.MkdirTemp(s.workDir, "result-*")
	if err != nil {
		return Result{}, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()

	bundle := filepath.Join(dir, "incoming.bundle")
	if err := copyBundle(filepath.Join(s.volumeDir, "tasks", taskID, BundleName), bundle); err != nil {
		return Result{}, err
	}
	repo, err := s.clonePrivate(ctx, dir)
	if err != nil {
		return Result{}, err
	}
	// verify looks for the base on a branch, and it may have left the only one.
	if _, err := s.git(ctx, nil, "--git-dir", repo, "update-ref", baseRef, base.Commit); err != nil {
		return Result{}, fmt.Errorf("name the base: %w", err)
	}
	// verify insists on a bundle: fetch alone would follow a file that names another repository.
	if _, err := s.git(ctx, nil, "--git-dir", repo, "bundle", "verify", "--quiet", bundle); err != nil {
		return Result{}, fmt.Errorf("the result is not a bundle made from the base: %w", err)
	}
	if _, err := s.git(ctx, nil, "--git-dir", repo, "-c", "transfer.fsckObjects=true",
		"fetch", "--quiet", "--no-tags", "--", bundle, ResultRef+":"+ResultRef); err != nil {
		return Result{}, fmt.Errorf("fetch the result: %w", err)
	}
	out, err := s.git(ctx, nil, "--git-dir", repo, "rev-parse", "--verify", ResultRef+"^{commit}")
	if err != nil {
		return Result{}, fmt.Errorf("read the result: %w", err)
	}
	commit := strings.TrimSpace(out)
	if commit == base.Commit {
		return Result{}, ErrNoChanges
	}
	if _, err := s.git(ctx, nil, "--git-dir", repo, "merge-base", "--is-ancestor", base.Commit, commit); err != nil {
		return Result{}, fmt.Errorf("the result does not descend from the base: %w", err)
	}
	return Result{Dir: repo, Commit: commit, root: dir}, nil
}

// clonePrivate makes a bare repository in dir, which no workspace sees.
func (s *Store) clonePrivate(ctx context.Context, dir string) (string, error) {
	repo := filepath.Join(dir, "repo.git")
	// --shared borrows the base objects from shared/, which only the Application writes.
	if _, err := s.git(ctx, nil, "clone", "--quiet", "--bare", "--shared", "--", s.SharedRepo(), repo); err != nil {
		return "", fmt.Errorf("make a private repository: %w", err)
	}
	return repo, nil
}

// isDirName reports whether s names one directory entry, so that joining it cannot leave tasks/.
func isDirName(s string) bool {
	return s != "" && s != "." && s != ".." && s == filepath.Base(s)
}

// copyBundle takes the file out of the workspace's reach. The workspace chose what is at src, so
// it is not followed as a link, not waited on as a pipe and not read past the size limit.
func copyBundle(src, dst string) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		// PublishCommand writes no file when there is nothing to send.
		return ErrNoChanges
	}
	if err != nil {
		return fmt.Errorf("open the result: %w", err)
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("the result is not a regular file")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, MaxBundleBytes+1))
	if err := errors.Join(err, out.Close()); err != nil {
		return fmt.Errorf("copy the result: %w", err)
	}
	if n > MaxBundleBytes {
		return fmt.Errorf("the result is larger than %d bytes", MaxBundleBytes)
	}
	return nil
}

// git runs git on the Application's side. It takes no configuration or environment from outside,
// and runs no hooks.
func (s *Store) git(ctx context.Context, env []string, args ...string) (string, error) {
	stdout := cappedBuffer{limit: maxOutputBytes}
	err := s.gitTo(ctx, &stdout, env, args...)
	// git dies of the closed pipe before the buffer's error is reported, so ask the buffer.
	if stdout.overflowed {
		return "", errOutputTooLarge
	}
	if err != nil {
		return "", err
	}
	return stdout.buffer.String(), nil
}

// gitTo is git with its output written to stdout.
func (s *Store) gitTo(ctx context.Context, stdout io.Writer, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git",
		append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = s.workDir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + s.workDir,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	}, env...)
	cmd.WaitDelay = gitWaitDelay
	stderr := cappedBuffer{limit: maxOutputBytes}
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.buffer.String())
		if len(message) > maxErrorBytes {
			message = message[:maxErrorBytes]
		}
		return fmt.Errorf("git: %w: %s", err, message)
	}
	return nil
}

var (
	refusedCredential = regexp.MustCompile(`returned error: 40[13]\b|Authentication failed|could not read Username`)
	remoteAway        = regexp.MustCompile(`returned error: (408|429|5\d\d)\b|Could not resolve|Failed to connect|Connection (refused|reset|timed out)|Operation timed out|early EOF|hung up|(TLS|SSL)[_ ](connect|connection|handshake|certificate|ERROR|read)`)
	// gitsOwnWords are the lines git writes itself. What the server says begins with "remote:", and it
	// can repeat names that the workspace chose.
	gitsOwnWords = regexp.MustCompile(`(?m)(?:^|exit status \d+: )((?:fatal|error): .*)$`)
	quoted       = regexp.MustCompile(`'[^']*'`)
	heldLock     = regexp.MustCompile(`cannot lock ref|could not lock |Unable to create .*: File exists`)
)

// lockedError marks the failure of git to take a lock of the repository. Another process holds it, or
// left it: it is gone after a while.
func lockedError(err error) error {
	if err != nil && heldLock.MatchString(ownWords(err)) {
		return fault.Mark(err, fault.Temporary)
	}
	return err
}

// ownWords is what git itself said of the failure.
func ownWords(err error) string {
	var own strings.Builder
	for _, line := range gitsOwnWords.FindAllStringSubmatch(err.Error(), -1) {
		own.WriteString(quoted.ReplaceAllString(line[1], "") + "\n")
	}
	return own.String()
}

// remoteError marks the failure of a git command that talks to the hosting service. git has only its
// words for the reason. They are in English, as it is given no locale.
func remoteError(err error) error {
	if err == nil {
		return nil
	}
	own := ownWords(err)
	switch {
	case refusedCredential.MatchString(own):
		return fault.Mark(err, fault.Credential)
	case remoteAway.MatchString(own):
		return fault.Mark(err, fault.Temporary)
	}
	return err
}

// cappedBuffer fails the command that writes more than limit bytes to it.
type cappedBuffer struct {
	buffer     bytes.Buffer
	limit      int
	overflowed bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > b.limit {
		b.overflowed = true
		return 0, errOutputTooLarge
	}
	return b.buffer.Write(p)
}

// credential passes the token as an HTTP header through the environment, so that it is in neither
// the command line nor a file.
func credential(remote codehost.Remote) []string {
	if remote.Token == "" {
		return nil
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + remote.Token))
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + basic,
	}
}

// symrefTarget reads "ref: refs/heads/main\tHEAD" from the output of ls-remote --symref.
func symrefTarget(output string) (string, bool) {
	for line := range strings.Lines(output) {
		rest, ok := strings.CutPrefix(line, "ref: ")
		if !ok {
			continue
		}
		ref, _, ok := strings.Cut(rest, "\t")
		if ok && strings.HasPrefix(ref, "refs/heads/") {
			return ref, true
		}
	}
	return "", false
}

// removeStaleLocks removes lock files a killed git left, which would fail every later fetch.
func removeStaleLocks(repo string) error {
	return filepath.WalkDir(repo, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == "objects":
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".lock"):
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if time.Since(info.ModTime()) < staleLock {
			return nil
		}
		return os.Remove(path)
	})
}
