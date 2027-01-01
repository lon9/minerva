package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
)

// ErrCannotRevert means that a commit cannot be taken back without somebody deciding how.
var ErrCannotRevert = errors.New("the commit cannot be taken back by itself")

// RevertBranch is where the commit goes that takes a merged change of the work back.
func RevertBranch(workID string) (string, error) {
	if !workIDPattern.MatchString(workID) {
		return "", fmt.Errorf("invalid work id %q", workID)
	}
	return BranchPrefix + "revert-" + workID, nil
}

// Revert pushes, to a branch of its own, a commit on the default branch that takes merged back, and
// returns it. merged is a commit of that branch with one parent. If the branch is there, what it has
// is returned. Files that were changed since make it ErrCannotRevert: nothing is merged line by line.
func (s *Store) Revert(ctx context.Context, remote codehost.Remote, branch, merged, workID, message string) (string, error) {
	target, err := RevertBranch(workID)
	if err != nil {
		return "", err
	}
	if !commitPattern.MatchString(merged) {
		return "", fmt.Errorf("invalid commit %q", merged)
	}
	if tip, err := s.RemoteTip(ctx, remote, target); err != nil || tip != "" {
		return tip, err
	}
	tip, err := s.Sync(ctx, remote)
	if err != nil {
		return "", err
	}
	if tip.Branch != branch {
		return "", fmt.Errorf("%w: the default branch is another one now", ErrCannotRevert)
	}
	dir, err := os.MkdirTemp(s.workDir, "revert-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	repo, err := s.clonePrivate(ctx, dir)
	if err != nil {
		return "", err
	}
	if _, err := s.git(ctx, nil, "--git-dir", repo, "merge-base", "--is-ancestor", merged, tip.Commit); err != nil {
		return "", fmt.Errorf("%w: it is not on the default branch: %w", ErrCannotRevert, err)
	}
	out, err := s.git(ctx, nil, "--git-dir", repo, "rev-list", "--parents", "--max-count=1", merged)
	if err != nil {
		return "", fmt.Errorf("read the merged commit: %w", err)
	}
	commits := strings.Fields(out)
	if len(commits) != 2 {
		return "", fmt.Errorf("%w: it has not one parent", ErrCannotRevert)
	}

	// The change from merged to its parent, applied to the head: file by file.
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	if _, err := s.git(ctx, index, "--git-dir", repo, "read-tree", "-i", "-m", "--aggressive", merged, tip.Commit, commits[1]); err != nil {
		return "", fmt.Errorf("%w: %w", ErrCannotRevert, err)
	}
	// It fails if a file was changed on both sides.
	tree, err := s.git(ctx, index, "--git-dir", repo, "write-tree")
	if err != nil {
		return "", fmt.Errorf("%w: files were changed since: %w", ErrCannotRevert, err)
	}
	tree = strings.TrimSpace(tree)
	before, err := s.git(ctx, nil, "--git-dir", repo, "rev-parse", "--verify", tip.Commit+"^{tree}")
	if err != nil {
		return "", fmt.Errorf("read the default branch: %w", err)
	}
	if tree == strings.TrimSpace(before) {
		return "", fmt.Errorf("%w: it is taken back already", ErrCannotRevert)
	}
	out, err = s.git(ctx, identity(), "--git-dir", repo, "commit-tree", "-p", tip.Commit, "-m", message, tree)
	if err != nil {
		return "", fmt.Errorf("make the commit: %w", err)
	}
	commit := strings.TrimSpace(out)
	ref := "refs/heads/" + target
	// An empty expected value makes git refuse if the branch exists at all.
	if _, err := s.git(ctx, credential(remote), "--git-dir", repo, "push", "--quiet",
		"--force-with-lease="+ref+":", "--", remote.URL, commit+":"+ref); err != nil {
		return "", fmt.Errorf("push: %w", remoteError(err))
	}
	return commit, nil
}
