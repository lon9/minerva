package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// ErrNotRegular means that a path of the base is a link, a directory or a submodule.
var ErrNotRegular = errors.New("not a regular file")

// ReadBase returns a file as it is in the base commit, whatever a run does to it. It follows no
// link. A missing file is fs.ErrNotExist, and one larger than maxBytes an error.
func (s *Store) ReadBase(ctx context.Context, base Base, name string, maxBytes int) ([]byte, error) {
	repo := s.SharedRepo()
	out, err := s.git(ctx, nil, "--git-dir", repo, "ls-tree", "-z", "-l", "--full-tree", base.Commit, "--", name)
	if err != nil {
		return nil, fmt.Errorf("look for %s: %w", name, err)
	}
	// "mode type id size" TAB name NUL
	meta, found, _ := strings.Cut(strings.TrimSuffix(out, "\x00"), "\t")
	if found != name {
		return nil, fmt.Errorf("%s: %w", name, fs.ErrNotExist)
	}
	fields := strings.Fields(meta)
	if len(fields) != 4 {
		return nil, fmt.Errorf("look for %s: unexpected output", name)
	}
	if fields[1] != "blob" || fields[0] == modeSymlink {
		return nil, fmt.Errorf("%s: %w", name, ErrNotRegular)
	}
	size, err := strconv.Atoi(fields[3])
	if err != nil {
		return nil, fmt.Errorf("look for %s: %w", name, err)
	}
	if size > maxBytes || size > maxOutputBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, min(maxBytes, maxOutputBytes))
	}
	content, err := s.git(ctx, nil, "--git-dir", repo, "cat-file", "blob", fields[2])
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return []byte(content), nil
}

// FindBase returns the paths in the base commit whose last part is one of names, at most limit.
func (s *Store) FindBase(ctx context.Context, base Base, names []string, limit int) ([]string, error) {
	found := finder{names: names, limit: limit}
	if err := s.gitTo(ctx, &found, nil, "--git-dir", s.SharedRepo(),
		"ls-tree", "-r", "-z", "--name-only", "--full-tree", base.Commit); err != nil {
		return nil, fmt.Errorf("list the repository's files: %w", err)
	}
	return found.paths, nil
}

// finder picks paths out of a listing that may be longer than is worth keeping.
type finder struct {
	names []string
	limit int
	paths []string
	rest  []byte
}

func (f *finder) Write(p []byte) (int, error) {
	f.rest = append(f.rest, p...)
	for {
		name, rest, ok := bytes.Cut(f.rest, []byte{0})
		if !ok {
			break
		}
		if len(f.paths) < f.limit && slices.Contains(f.names, path.Base(string(name))) {
			f.paths = append(f.paths, string(name))
		}
		f.rest = rest
	}
	if len(f.rest) > maxPathBytes {
		return 0, errOutputTooLarge
	}
	// A copy, so that the listing seen so far can be freed.
	f.rest = bytes.Clone(f.rest)
	return len(p), nil
}
