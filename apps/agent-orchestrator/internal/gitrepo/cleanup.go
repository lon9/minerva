package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// RemoveWhenFree is Remove, tried again every interval for up to wait. The platform answers a
// workspace's deletion before its Pod has stopped, and until then the directory may not go. It
// does not wait once ctx is done.
func (s *Store) RemoveWhenFree(ctx context.Context, taskID string, interval, wait time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	deadline := time.After(wait)
	for {
		err := s.Remove(taskID)
		if err == nil || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-deadline:
			return err
		case <-ticker.C:
		}
	}
}

// Remove deletes the directory of one run.
func (s *Store) Remove(taskID string) error {
	if !isDirName(taskID) {
		return fmt.Errorf("invalid task id %q", taskID)
	}
	return removeTree(filepath.Join(s.volumeDir, "tasks", taskID))
}

// removeTree removes what a workspace left at dir. The workspace runs as our user, so it can
// leave directories closed to us and chains of them longer than any path may be. Each directory's
// subdirectories are therefore opened and moved up to dir before it is removed: no path ever
// holds more than two names, and nothing is kept open per level. os.Root keeps every step inside
// dir, and a link is removed, not followed.
func removeTree(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return os.Remove(dir)
	}
	// A failure to open it up shows in what follows.
	_ = os.Chmod(dir, 0o700)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	names, err := readNames(root, ".")
	if err != nil {
		return err
	}
	var errs []error
	moved := 0
	for len(names) > 0 {
		name := names[len(names)-1]
		names = names[:len(names)-1]
		if !isDirectory(root, name) {
			errs = append(errs, root.Remove(name))
			continue
		}
		_ = root.Chmod(name, 0o700)
		children, err := readNames(root, name)
		errs = append(errs, err)
		for _, child := range children {
			path := name + "/" + child
			if !isDirectory(root, path) {
				errs = append(errs, root.Remove(path))
				continue
			}
			// Moving a directory to another parent needs write permission on it.
			_ = root.Chmod(path, 0o700)
			var free string
			for {
				moved++
				free = fmt.Sprintf("removing-%d", moved)
				if _, err := root.Lstat(free); errors.Is(err, fs.ErrNotExist) {
					break
				}
			}
			if err := root.Rename(path, free); err != nil {
				errs = append(errs, err)
				continue
			}
			names = append(names, free)
		}
		errs = append(errs, root.Remove(name))
	}
	// Removing dir says whether anything is left.
	if err := os.Remove(dir); err != nil {
		return errors.Join(append(errs, err)...)
	}
	return nil
}

func isDirectory(root *os.Root, name string) bool {
	info, err := root.Lstat(name)
	return err == nil && info.IsDir()
}

func readNames(root *os.Root, name string) ([]string, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.Readdirnames(-1)
}

// Sweep removes the directories that earlier runs left behind: those unchanged for longer than
// olderThan, the longest a workspace of ours lives. What cannot be removed now is tried
// again by the next call.
func (s *Store) Sweep(olderThan time.Duration) error {
	entries, err := os.ReadDir(filepath.Join(s.volumeDir, "tasks"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if time.Since(info.ModTime()) < olderThan {
			continue
		}
		errs = append(errs, s.Remove(entry.Name()))
	}
	return errors.Join(errs...)
}
