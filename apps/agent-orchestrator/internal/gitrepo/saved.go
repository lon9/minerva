package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// savedDir is where work is kept between two runs. No workspace mounts it.
const savedDir = "works"

// SaveWork keeps the commit, made from base in the result's repository, for a later run of the work.
// It is there as a whole or not at all.
func (s *Store) SaveWork(ctx context.Context, workID string, result Result, base Base, commit string) error {
	file, err := s.savedFile(workID, commit)
	if err != nil {
		return err
	}
	bundle, err := s.pack(ctx, result, base, commit)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(bundle) }()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return fmt.Errorf("save the work: %w", err)
	}
	// Left by a run that was cut off, or by one that made the same commit.
	unfinished := file + ".new"
	if err := os.RemoveAll(unfinished); err != nil {
		return fmt.Errorf("save the work: %w", err)
	}
	if err := copyNew(bundle, unfinished); err != nil {
		return fmt.Errorf("save the work: %w", err)
	}
	if err := os.Rename(unfinished, file); err != nil {
		return fmt.Errorf("save the work: %w", err)
	}
	return nil
}

// HandOverSaved is HandOver for a commit that SaveWork kept. The error is fs.ErrNotExist if it is
// gone, such as with the Volume.
func (s *Store) HandOverSaved(taskID, workID, commit string) error {
	if !isDirName(taskID) {
		return fmt.Errorf("invalid task id %q", taskID)
	}
	file, err := s.savedFile(workID, commit)
	if err != nil {
		return err
	}
	if _, err := os.Stat(file); err != nil {
		return fmt.Errorf("the saved work: %w", err)
	}
	// A directory of the Task that is missing must not look like missing work.
	if err := copyNew(file, filepath.Join(s.volumeDir, "tasks", taskID, HandOverName)); err != nil {
		return fmt.Errorf("hand over the saved work: %v", err)
	}
	return nil
}

// ForgetWork removes what is kept of all work but that which unended returns. It is asked after what is
// kept has been listed: work that begins meanwhile keeps what it saves.
func (s *Store) ForgetWork(unended func() ([]string, error)) error {
	dir := filepath.Join(s.volumeDir, savedDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	open, err := unended()
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if !slices.Contains(open, entry.Name()) {
			errs = append(errs, os.RemoveAll(filepath.Join(dir, entry.Name())))
		}
	}
	return errors.Join(errs...)
}

func (s *Store) savedFile(workID, commit string) (string, error) {
	if !workIDPattern.MatchString(workID) || !commitPattern.MatchString(commit) {
		return "", fmt.Errorf("invalid work id %q or commit %q", workID, commit)
	}
	return filepath.Join(s.volumeDir, savedDir, workID, commit+".bundle"), nil
}
