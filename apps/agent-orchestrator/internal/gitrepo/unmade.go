package gitrepo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// plainFile is the mode of a file that is neither executable nor a link.
const plainFile = "100644"

// Without makes, in the result's repository, a commit on the base that has the content of commit with
// the files at paths as the base has them: what was added is not there. Only those of paths that commit
// has as plain files are put back, and restored names them. Something that is to make these files again
// finds nothing of what commit has in them.
func (s *Store) Without(ctx context.Context, result Result, base Base, commit string, paths []string) (without string, restored []string, err error) {
	dir, err := os.MkdirTemp(result.root, "without-*")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// git removes from an index only where there is a working tree: an empty one will do.
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index"), "GIT_WORK_TREE=" + dir}
	git := func(args ...string) (string, error) {
		return s.git(ctx, index, append([]string{"--git-dir", result.Dir, "--literal-pathspecs"}, args...)...)
	}
	if _, err := git("read-tree", commit); err != nil {
		return "", nil, fmt.Errorf("read the commit: %w", err)
	}
	for _, path := range paths {
		mode, _, err := entry(git, commit, path)
		if err != nil {
			return "", nil, err
		}
		if mode != plainFile {
			continue
		}
		mode, id, err := entry(git, base.Commit, path)
		if err != nil {
			return "", nil, err
		}
		// To put back a directory, a link or an executable would hide that it changed.
		if mode != "" && mode != plainFile {
			continue
		}
		args := []string{"update-index", "--force-remove", "--", path}
		if mode != "" {
			args = []string{"update-index", "--add", "--replace", "--cacheinfo", mode + "," + id + "," + path}
		}
		if _, err := git(args...); err != nil {
			return "", nil, fmt.Errorf("put a file back: %w", err)
		}
		restored = append(restored, path)
	}
	tree, err := git("write-tree")
	if err != nil {
		return "", nil, fmt.Errorf("write the files: %w", err)
	}
	out, err := s.git(ctx, identity(), "--git-dir", result.Dir, "commit-tree", "-p", base.Commit,
		"-m", "Generated files as they were", strings.TrimSpace(tree))
	if err != nil {
		return "", nil, fmt.Errorf("make the commit: %w", err)
	}
	return strings.TrimSpace(out), restored, nil
}

// entry is the mode and object of what is at path, both empty if the commit has nothing there.
func entry(git func(...string) (string, error), commit, path string) (mode, id string, err error) {
	out, err := git("ls-tree", "-z", "--full-tree", commit, "--", path)
	if err != nil {
		return "", "", fmt.Errorf("look for a file: %w", err)
	}
	// "mode type id" TAB name NUL
	meta, name, _ := strings.Cut(strings.TrimSuffix(out, "\x00"), "\t")
	fields := strings.Fields(meta)
	if name != path || len(fields) != 3 {
		return "", "", nil
	}
	return fields[0], fields[2], nil
}
