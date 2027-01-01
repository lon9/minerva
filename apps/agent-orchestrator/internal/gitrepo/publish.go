package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
)

// The most one pull request may change.
const (
	MaxChangedFiles = 100
	MaxFileBytes    = 1 << 20
	MaxTotalBytes   = 8 << 20
)

const (
	// BranchPrefix is the only place the Application pushes to.
	BranchPrefix = "agent/"

	authorName  = "agent-orchestrator"
	authorEmail = "agent@example.invalid"

	modeSymlink = "120000"
	modeGitlink = "160000"
	modeAbsent  = "000000"

	modeDirectory = "040000"
	// emptyTree is the id git knows without having the object.
	emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	// maxChangedDirectories bounds the walk through directories that hold no file.
	maxChangedDirectories = 500
	// maxPathBytes bounds one path, as Linux does. A bundle holds long names in almost no space.
	maxPathBytes = 4 << 10
)

// aiToolSettings are, in lower case, the files and directories AI coding tools take instructions or
// commands from. They act on the machine of whoever opens the repository next.
var aiToolSettings = []string{
	"agents.md", "agents.override.md", "claude.md", "claude.local.md", "gemini.md",
	".claude", ".agents", ".codex", ".gemini", ".cursor", ".cursorrules", ".mcp.json",
}

// ErrRefused means the result changes something a run may not change.
var ErrRefused = errors.New("the change is refused")

// A work id becomes part of a ref name.
var workIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// A commit's id, in SHA-1 or SHA-256.
var commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// ChangeKind is what happened to a file. A renamed file is one that was deleted and one that was
// added.
type ChangeKind int

const (
	Added ChangeKind = iota + 1
	Modified
	Deleted
)

// Change is one changed file. The workspace chose the path: it may hold any character.
type Change struct {
	Path string
	Kind ChangeKind
}

// Commit is the one commit made of a result.
type Commit struct {
	ID      string
	Changes []Change
}

// Squash inspects what the result changes and makes the one commit that is checked and pushed: the
// result's content on top of the base, or of what Extend found on the branch. What is inspected is
// always the whole difference to the base: otherwise each commit could go up to the limits again. None of the workspace's commits, with their authors, messages
// and intermediate files, is sent anywhere. protected are the files the repository's owners do not
// let a run change.
func (s *Store) Squash(ctx context.Context, result Result, base Base, message string, protected pathmatch.Set) (Commit, error) {
	changes, err := s.inspect(ctx, result, base)
	if err != nil {
		return Commit{}, err
	}
	for _, change := range changes {
		if protected.Match(change.Path) {
			return Commit{}, fmt.Errorf("%w: it changes a protected file", ErrRefused)
		}
	}
	parent := base.Commit
	if result.previous != "" {
		parent = result.previous
		same, err := s.sameContent(ctx, result.Dir, parent, result.Commit)
		if err != nil {
			return Commit{}, err
		}
		if same {
			return Commit{}, ErrNothingNew
		}
	}
	out, err := s.git(ctx, identity(), "--git-dir", result.Dir, "commit-tree",
		"-p", parent, "-m", message, result.Commit+"^{tree}")
	if err != nil {
		return Commit{}, fmt.Errorf("make the commit: %w", err)
	}
	return Commit{ID: strings.TrimSpace(out), Changes: changes}, nil
}

// identity is who the commits of the Application are by.
func identity() []string {
	return []string{
		"GIT_AUTHOR_NAME=" + authorName, "GIT_AUTHOR_EMAIL=" + authorEmail,
		"GIT_COMMITTER_NAME=" + authorName, "GIT_COMMITTER_EMAIL=" + authorEmail,
	}
}

// inspection is what has been seen of the changes so far.
type inspection struct {
	files       []Change
	directories int
	bytes       int
}

// inspect refuses a result that changes more than a pull request may. The paths come from the
// workspace, so they are not repeated in the errors.
func (s *Store) inspect(ctx context.Context, result Result, base Base) ([]Change, error) {
	var seen inspection
	if err := s.inspectTree(ctx, result.Dir, "", base.Commit+"^{tree}", result.Commit+"^{tree}", &seen); err != nil {
		return nil, err
	}
	if len(seen.files) == 0 {
		return nil, ErrNoChanges
	}
	return seen.files, nil
}

// inspectTree looks at one directory at a time and stops at the first limit. A tree can name one
// subtree many times, so that listing everything below it could take more memory than there is.
func (s *Store) inspectTree(ctx context.Context, repo, prefix, oldTree, newTree string, seen *inspection) error {
	out, err := s.git(ctx, nil, "--git-dir", repo, "diff-tree", "-z", "--no-renames", oldTree, newTree)
	if errors.Is(err, errOutputTooLarge) {
		return fmt.Errorf("%w: it changes too much in one directory", ErrRefused)
	}
	if err != nil {
		return fmt.Errorf("list the changes: %w", err)
	}
	if out == "" {
		return nil
	}
	// Records are ":oldmode newmode oldid newid status" NUL name NUL.
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields)%2 != 0 {
		return errors.New("list the changes: unexpected output")
	}
	for i := 0; i < len(fields); i += 2 {
		meta := strings.Fields(fields[i])
		if len(meta) != 5 {
			return errors.New("list the changes: unexpected output")
		}
		oldMode, newMode := strings.TrimPrefix(meta[0], ":"), meta[1]
		// Before they are joined: each level would keep a copy.
		if len(prefix)+len(fields[i+1]) > maxPathBytes {
			return fmt.Errorf("%w: a path is longer than %d bytes", ErrRefused, maxPathBytes)
		}
		path := prefix + fields[i+1]
		if err := checkPath(path); err != nil {
			return err
		}
		if oldMode == modeDirectory || newMode == modeDirectory {
			seen.directories++
			if seen.directories > maxChangedDirectories {
				return fmt.Errorf("%w: it changes more than %d directories", ErrRefused, maxChangedDirectories)
			}
			below := func(mode, id string) string {
				if mode == modeDirectory {
					return id
				}
				return emptyTree
			}
			if err := s.inspectTree(ctx, repo, path+"/", below(oldMode, meta[2]), below(newMode, meta[3]), seen); err != nil {
				return err
			}
		}
		isFile := func(mode string) bool { return mode != modeDirectory && mode != modeAbsent }
		if !isFile(oldMode) && !isFile(newMode) {
			continue
		}
		kind := Modified
		switch {
		case !isFile(oldMode):
			kind = Added
		case !isFile(newMode):
			kind = Deleted
		}
		seen.files = append(seen.files, Change{Path: path, Kind: kind})
		if len(seen.files) > MaxChangedFiles {
			return fmt.Errorf("%w: it changes more than %d files", ErrRefused, MaxChangedFiles)
		}
		if isFile(newMode) {
			if err := s.inspectFile(ctx, repo, newMode, meta[3], seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// inspectFile looks at what a file becomes.
func (s *Store) inspectFile(ctx context.Context, repo, mode, id string, seen *inspection) error {
	switch mode {
	case modeSymlink:
		// A link can point outside the repository, directly or through another link.
		return fmt.Errorf("%w: it adds or changes a symbolic link", ErrRefused)
	case modeGitlink:
		return fmt.Errorf("%w: it adds or changes a submodule", ErrRefused)
	}
	size, err := s.blobSize(ctx, repo, id)
	if err != nil {
		return err
	}
	if size > MaxFileBytes {
		return fmt.Errorf("%w: a file is larger than %d bytes", ErrRefused, MaxFileBytes)
	}
	seen.bytes += size
	if seen.bytes > MaxTotalBytes {
		return fmt.Errorf("%w: the changed files are larger than %d bytes in total", ErrRefused, MaxTotalBytes)
	}
	return nil
}

func (s *Store) blobSize(ctx context.Context, repo, id string) (int, error) {
	out, err := s.git(ctx, nil, "--git-dir", repo, "cat-file", "-s", id)
	if err != nil {
		return 0, fmt.Errorf("read a file's size: %w", err)
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// checkPath refuses what a run may not change.
func checkPath(path string) error {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = pathmatch.SameName(part)
	}
	// Workflows, the actions they run, and who reviews and updates what.
	if parts[0] == ".github" {
		return fmt.Errorf("%w: it changes a file under .github/", ErrRefused)
	}
	if parts[0] == repoconfig.FileName {
		return fmt.Errorf("%w: it changes %s", ErrRefused, repoconfig.FileName)
	}
	for _, part := range parts {
		switch part {
		case "", ".git":
			return fmt.Errorf("%w: it has a path that cannot be checked out", ErrRefused)
		case ".gitmodules":
			return fmt.Errorf("%w: it changes .gitmodules", ErrRefused)
		}
		if slices.Contains(aiToolSettings, part) {
			return fmt.Errorf("%w: it changes the settings of an AI tool (%s)", ErrRefused, part)
		}
	}
	return nil
}

// Branch is where the work with the id is pushed.
func Branch(workID string) (string, error) {
	if !workIDPattern.MatchString(workID) {
		return "", fmt.Errorf("invalid work id %q", workID)
	}
	return BranchPrefix + workID, nil
}

// RemoteTip returns the commit a branch of the remote points at, or "" if there is no such branch.
func (s *Store) RemoteTip(ctx context.Context, remote codehost.Remote, branch string) (string, error) {
	ref := "refs/heads/" + branch
	out, err := s.git(ctx, credential(remote), "ls-remote", "--", remote.URL, ref)
	if err != nil {
		return "", fmt.Errorf("look for the branch: %w", remoteError(err))
	}
	for line := range strings.Lines(out) {
		// The pattern also matches the end of a longer name.
		if commit, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && name == ref {
			return commit, nil
		}
	}
	return "", nil
}

// Push sends the commit to the work's branch and returns the branch's name. The branch must not exist
// yet, or be where Extend found it: it never overwrites what somebody else pushed.
func (s *Store) Push(ctx context.Context, result Result, remote codehost.Remote, base Base, commit, workID string) (string, error) {
	branch, err := Branch(workID)
	if err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch
	// git leaves out only what it knows the remote has. Without the branch's tip of now, a branch
	// that moved during the run would have the whole history sent with the commit.
	env := credential(remote)
	if _, err := s.git(ctx, env, "--git-dir", result.Dir, "fetch", "--quiet", "--no-tags", "--",
		remote.URL, "+refs/heads/"+base.Branch+":refs/remotes/upstream/"+base.Branch); err != nil {
		return "", fmt.Errorf("fetch the default branch before pushing: %w", remoteError(err))
	}
	// An empty expected value makes git refuse if the branch exists at all.
	if _, err := s.git(ctx, env, "--git-dir", result.Dir, "push", "--quiet",
		"--force-with-lease="+ref+":"+result.previous, "--", remote.URL, commit+":"+ref); err != nil {
		return "", fmt.Errorf("push: %w", remoteError(err))
	}
	return branch, nil
}
