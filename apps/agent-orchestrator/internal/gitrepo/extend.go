package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
)

var (
	// ErrNothingNew means that the result is what the branch has already.
	ErrNothingNew = errors.New("the result has no changes since the last push")
	// ErrBranchMoved means that the work's branch is not where the work left it.
	ErrBranchMoved = errors.New("the branch of the work was changed by somebody else")
)

// publishedRef names, in a private repository, what the work's branch has.
const publishedRef = "refs/heads/agent-published"

// Extend has Squash and Push add to the work's branch, which must still be at previous. The workspace
// may have rewritten its history, so the commit is not looked for in the result.
func (s *Store) Extend(ctx context.Context, result Result, remote codehost.Remote, workID, previous string) (Result, error) {
	if err := s.fetchPublished(ctx, result.Dir, remote, workID, previous); err != nil {
		return result, err
	}
	result.previous = previous
	return result, nil
}

// Refetch returns the commit that the work's branch has, for a work whose saved commit is gone. The
// caller closes the Result.
func (s *Store) Refetch(ctx context.Context, remote codehost.Remote, workID, commit string) (_ Result, err error) {
	dir, err := os.MkdirTemp(s.workDir, "result-*")
	if err != nil {
		return Result{}, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	repo, err := s.clonePrivate(ctx, dir)
	if err != nil {
		return Result{}, err
	}
	if err := s.fetchPublished(ctx, repo, remote, workID, commit); err != nil {
		return Result{}, err
	}
	return Result{Dir: repo, Commit: commit, root: dir}, nil
}

func (s *Store) fetchPublished(ctx context.Context, repo string, remote codehost.Remote, workID, want string) error {
	branch, err := Branch(workID)
	if err != nil {
		return err
	}
	if !commitPattern.MatchString(want) {
		return fmt.Errorf("invalid commit %q", want)
	}
	tip, err := s.RemoteTip(ctx, remote, branch)
	if err != nil {
		return err
	}
	if tip != want {
		return ErrBranchMoved
	}
	if _, err := s.git(ctx, credential(remote), "--git-dir", repo, "fetch", "--quiet", "--no-tags", "--",
		remote.URL, "+refs/heads/"+branch+":"+publishedRef); err != nil {
		return fmt.Errorf("fetch the branch of the work: %w", remoteError(err))
	}
	out, err := s.git(ctx, nil, "--git-dir", repo, "rev-parse", "--verify", publishedRef)
	if err != nil {
		return fmt.Errorf("read the branch of the work: %w", err)
	}
	if strings.TrimSpace(out) != want {
		return ErrBranchMoved
	}
	return nil
}

func (s *Store) sameContent(ctx context.Context, repo, a, b string) (bool, error) {
	out, err := s.git(ctx, nil, "--git-dir", repo, "rev-parse", "--verify", a+"^{tree}")
	if err != nil {
		return false, fmt.Errorf("read the content of a commit: %w", err)
	}
	other, err := s.git(ctx, nil, "--git-dir", repo, "rev-parse", "--verify", b+"^{tree}")
	if err != nil {
		return false, fmt.Errorf("read the content of a commit: %w", err)
	}
	return out == other, nil
}
