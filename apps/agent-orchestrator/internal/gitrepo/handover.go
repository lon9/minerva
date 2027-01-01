package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const (
	// HandOverName is the file in the run's directory that brings a commit to a workspace.
	HandOverName = "input.bundle"
	// checkedRef is the only ref in it.
	checkedRef = "refs/heads/agent-checked"
)

// HandOver writes the commit, made from base in the result's repository, into the directory of the
// Task taskID, where only that Task's workspace sees it. Nothing of the repository may have run in
// that workspace yet: it could have put something else in the file's place.
func (s *Store) HandOver(ctx context.Context, taskID string, result Result, base Base, commit string) (err error) {
	if !isDirName(taskID) {
		return fmt.Errorf("invalid task id %q", taskID)
	}
	bundle, err := s.pack(ctx, result, base, commit)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(bundle)) }()
	if err := copyNew(bundle, filepath.Join(s.volumeDir, "tasks", taskID, HandOverName)); err != nil {
		return fmt.Errorf("hand over the commit: %w", err)
	}
	return nil
}

// pack writes the commit to a bundle beside the result's repository. The caller removes it.
func (s *Store) pack(ctx context.Context, result Result, base Base, commit string) (string, error) {
	bundle := filepath.Join(result.root, HandOverName)
	if _, err := s.git(ctx, nil, "--git-dir", result.Dir, "update-ref", checkedRef, commit); err != nil {
		return "", fmt.Errorf("name the commit: %w", err)
	}
	if _, err := s.git(ctx, nil, "--git-dir", result.Dir, "bundle", "create", "--quiet",
		bundle, checkedRef, "^"+base.Commit); err != nil {
		return "", fmt.Errorf("pack the commit: %w", err)
	}
	return bundle, nil
}

// copyNew copies a file of our own to a place where nothing may be yet.
func copyNew(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Sync(), out.Close())
}
