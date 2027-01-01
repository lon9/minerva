package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
)

// ErrTooLarge means that what was asked for is more than is read at once.
var ErrTooLarge = errors.New("more than is read at once")

// Snapshot reads one commit of a result and its difference to the base, from the Application's own
// repository. No working tree is read, so that nothing a workspace runs has a say in what is read.
type Snapshot struct {
	store              *Store
	repo, base, commit string
}

// Snapshot returns a reader of the commit, which Squash made of the result. It is good until the
// result is closed.
func (s *Store) Snapshot(result Result, base Base, commit string) Snapshot {
	return Snapshot{store: s, repo: result.Dir, base: base.Commit, commit: commit}
}

// git runs git on the snapshot's repository. A path is taken as it is, not as a pattern.
func (s Snapshot) git(ctx context.Context, args ...string) (string, error) {
	out, err := s.store.git(ctx, nil, append([]string{"--git-dir", s.repo, "--literal-pathspecs"}, args...)...)
	if errors.Is(err, errOutputTooLarge) {
		return "", ErrTooLarge
	}
	return out, err
}

// under limits a command to the directory, which is all of the repository if it is empty.
func under(dir string, args ...string) []string {
	args = append(args, "--")
	if dir != "" {
		args = append(args, dir)
	}
	return args
}

// Tree is the id of the commit's content: two commits with the same one differ in nothing that is read.
func (s Snapshot) Tree(ctx context.Context) (string, error) {
	out, err := s.git(ctx, "rev-parse", "--verify", s.commit+"^{tree}")
	if err != nil {
		return "", fmt.Errorf("read the content of a commit: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// Files are the paths of the files in the directory.
func (s Snapshot) Files(ctx context.Context, dir string) ([]string, error) {
	out, err := s.git(ctx, under(dir, "ls-tree", "-r", "-z", "--name-only", "--full-tree", s.commit)...)
	if err != nil {
		return nil, fmt.Errorf("list the files: %w", err)
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// File returns a file as the commit has it. It follows no link. A path that names no file of the
// repository is fs.ErrNotExist.
func (s Snapshot) File(ctx context.Context, name string) ([]byte, error) {
	if name == "" || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsRune(name, 0) {
		return nil, fs.ErrNotExist
	}
	out, err := s.git(ctx, "ls-tree", "-z", "--full-tree", s.commit, "--", name)
	if err != nil {
		return nil, fmt.Errorf("look for the file: %w", err)
	}
	// "mode type id" TAB name NUL
	meta, found, _ := strings.Cut(strings.TrimSuffix(out, "\x00"), "\t")
	fields := strings.Fields(meta)
	if found != name || len(fields) != 3 {
		return nil, fs.ErrNotExist
	}
	if fields[1] != "blob" || fields[0] == modeSymlink {
		return nil, ErrNotRegular
	}
	content, err := s.git(ctx, "cat-file", "blob", fields[2])
	if err != nil {
		return nil, fmt.Errorf("read the file: %w", err)
	}
	return []byte(content), nil
}

// Search returns the lines of the directory's files that hold the text, as "path:line:content".
func (s Snapshot) Search(ctx context.Context, text, dir string) (string, error) {
	args := under(dir, "grep", "-n", "-I", "--no-color", "--no-textconv", "--full-name", "--fixed-strings", "-e", text, s.commit)
	out, err := s.git(ctx, args...)
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return "", nil
	case err != nil:
		return "", fmt.Errorf("search the files: %w", err)
	}
	// git names the commit before each line.
	var lines strings.Builder
	for line := range strings.Lines(out) {
		lines.WriteString(strings.TrimPrefix(line, s.commit+":"))
	}
	return lines.String(), nil
}

// DiffExcept is the change from the base to the commit without that of the files named.
func (s Snapshot) DiffExcept(ctx context.Context, paths []string) (string, error) {
	// Without --literal-pathspecs, which would take the exclusion for a name.
	args := []string{"--git-dir", s.repo, "diff-tree", "-r", "-p", "--no-commit-id", "--no-renames", "--no-color",
		"--no-textconv", "--no-ext-diff", s.base, s.commit, "--"}
	for _, path := range paths {
		args = append(args, ":(top,exclude,literal)"+path)
	}
	out, err := s.store.git(ctx, nil, args...)
	switch {
	case errors.Is(err, errOutputTooLarge):
		return "", ErrTooLarge
	case err != nil:
		return "", fmt.Errorf("read the change: %w", err)
	}
	return out, nil
}

// Diff is the change from the base to the commit, of one file or of all if name is empty.
func (s Snapshot) Diff(ctx context.Context, name string) (string, error) {
	out, err := s.git(ctx, under(name, "diff-tree", "-r", "-p", "--no-commit-id", "--no-renames", "--no-color",
		"--no-textconv", "--no-ext-diff", s.base, s.commit)...)
	if err != nil {
		return "", fmt.Errorf("read the change: %w", err)
	}
	return out, nil
}

// Changes are the files that differ between the base and the commit.
func (s Snapshot) Changes(ctx context.Context) ([]Change, error) {
	out, err := s.git(ctx, "diff-tree", "-r", "-z", "--no-commit-id", "--no-renames", "--name-status", s.base, s.commit)
	if err != nil {
		return nil, fmt.Errorf("list the changes: %w", err)
	}
	if out == "" {
		return nil, nil
	}
	// "status" NUL path NUL
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields)%2 != 0 {
		return nil, errors.New("list the changes: unexpected output")
	}
	changes := make([]Change, 0, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		kind := Modified
		switch fields[i] {
		case "A":
			kind = Added
		case "D":
			kind = Deleted
		}
		changes = append(changes, Change{Path: fields[i+1], Kind: kind})
	}
	return changes, nil
}

// Size is how large the change from the base to the commit is, without the files left out: how many files,
// and how many lines added and removed. binary says that one of them has no lines to count.
func (s Snapshot) Size(ctx context.Context, without []string) (files, lines int, binary bool, err error) {
	out, err := s.git(ctx, "diff-tree", "-r", "-z", "--no-commit-id", "--no-renames", "--numstat", "--no-textconv", s.base, s.commit)
	if err != nil {
		return 0, 0, false, fmt.Errorf("count the changes: %w", err)
	}
	// "added" TAB "removed" TAB path NUL, with "-" for both numbers of a file that is not text.
	for record := range strings.SplitSeq(strings.TrimSuffix(out, "\x00"), "\x00") {
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			return 0, 0, false, errors.New("count the changes: unexpected output")
		}
		if slices.Contains(without, fields[2]) {
			continue
		}
		files++
		if fields[0] == "-" {
			binary = true
			continue
		}
		added, addedErr := strconv.Atoi(fields[0])
		removed, removedErr := strconv.Atoi(fields[1])
		if addedErr != nil || removedErr != nil {
			return 0, 0, false, errors.New("count the changes: unexpected output")
		}
		lines += added + removed
	}
	return files, lines, binary, nil
}

// BaseSnapshot returns a reader of the base commit itself, as the Application fetched it.
func (s *Store) BaseSnapshot(base Base) Snapshot {
	return Snapshot{store: s, repo: s.SharedRepo(), base: base.Commit, commit: base.Commit}
}

// maxListBytes bounds the list of all files, which is a few hundred thousand of them.
const maxListBytes = 64 << 20

// Entry is a file of the commit and the id of its content.
type Entry struct{ Path, ID string }

// Entries are the files of the commit.
func (s Snapshot) Entries(ctx context.Context) ([]Entry, error) {
	// It names every file, so it may be far longer than what else is read.
	listed := cappedBuffer{limit: maxListBytes}
	err := s.store.gitTo(ctx, &listed, nil, "--git-dir", s.repo, "ls-tree", "-r", "-z", "--full-tree", s.commit)
	if listed.overflowed {
		return nil, ErrTooLarge
	}
	if err != nil {
		return nil, fmt.Errorf("list the files: %w", err)
	}
	out := listed.buffer.String()
	var entries []Entry
	for record := range strings.SplitSeq(strings.TrimSuffix(out, "\x00"), "\x00") {
		// "mode type id" TAB name
		meta, name, found := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if found && len(fields) == 3 && fields[1] == "blob" {
			entries = append(entries, Entry{Path: name, ID: fields[2]})
		}
	}
	return entries, nil
}
