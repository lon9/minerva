// Package instructions collects what the owners of a repository tell agents: the
// files they list, or else AGENTS.md or CLAUDE.md, as they are in the commit the work starts from.
package instructions

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
)

const (
	// MaxBytes bounds the text, imported files included. It is sent with every request to the model.
	MaxBytes = 64 << 10
	// maxImports bounds how many files one text is made of.
	maxImports = 20

	agentsFile = "AGENTS.md"
	claudeFile = "CLAUDE.md"
)

// FileNames are the names instructions are found under, the preferred one first.
var FileNames = []string{agentsFile, claudeFile}

// Read returns a file of the commit. It fails with fs.ErrNotExist or gitrepo.ErrNotRegular, or if the file is
// larger than maxBytes.
type Read func(name string, maxBytes int) ([]byte, error)

// Instructions are what the owners tell agents.
type Instructions struct {
	// Text is "" if there are none.
	Text string
	// Files are the files that Text is made of.
	Files []string
}

// Load returns the instructions of the repository in commit: the listed files, all of which have to be
// there, or without a list the first of FileNames that is at the top. nested are the paths of the
// files with one of FileNames, which are only named.
func Load(read Read, commit string, listed, nested []string) (Instructions, error) {
	c := collector{read: read, listed: listed, left: MaxBytes}
	if len(listed) > 0 {
		for _, name := range listed {
			if err := c.add(name); err != nil {
				return Instructions{}, err
			}
		}
	} else if err := c.addUsual(); err != nil {
		return Instructions{}, err
	}
	return Instructions{Text: strings.Join(append(c.sections, others(commit, nested, c.files)...), "\n\n"), Files: c.files}, nil
}

// collector puts the text together.
type collector struct {
	read   Read
	listed []string
	// left is how many bytes the next file may have.
	left     int
	imported int
	sections []string
	files    []string
}

// addUsual adds the first of FileNames that is a file.
func (c *collector) addUsual() error {
	for _, name := range FileNames {
		// A link is often one of the names pointing to the other. It is not followed: the other
		// name is tried.
		if err := c.add(name); !notAFile(err) {
			return err
		}
	}
	return nil
}

func notAFile(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, gitrepo.ErrNotRegular)
}

// add adds a file and, if it is the CLAUDE.md at the top, what that imports.
func (c *collector) add(name string) error {
	text, err := c.addFile(name)
	if err != nil || name != claudeFile {
		return err
	}
	return c.addImports(text)
}

func (c *collector) addFile(name string) (string, error) {
	text, err := readText(c.read, name, c.left)
	if err != nil {
		return "", err
	}
	c.left -= len(text)
	c.sections = append(c.sections, "# From "+name+"\n\n"+strings.TrimSpace(text))
	c.files = append(c.files, name)
	return text, nil
}

// others names the nested files that are not among those given.
func others(commit string, nested, given []string) []string {
	var paths strings.Builder
	for _, name := range nested {
		if !slices.Contains(FileNames, name) && !slices.Contains(given, name) {
			fmt.Fprintf(&paths, "\n- %q", name)
		}
	}
	if paths.Len() == 0 {
		return nil
	}
	// From the commit, because what runs in the workspace can change the file itself.
	return []string{"# For parts of the repository\n\nThese files hold more instructions. Each is for the directory it is in: before you change something there, read it with git show \"" +
		commit + ":<path>\"." + paths.String()}
}

func readText(read Read, name string, maxBytes int) (string, error) {
	data, err := read(name, maxBytes)
	if err != nil {
		return "", fmt.Errorf("read the repository's instructions in %s: %w", name, err)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("the repository's instructions in %s are not text", name)
	}
	return string(data), nil
}

// importPattern finds @path at the start of a word. What it finds in the text may also be a mention
// of a person: only what names a file is an import.
var importPattern = regexp.MustCompile(`(?:^|[\s(])@([A-Za-z0-9_./-]*[A-Za-z0-9_/-])`)

// codePattern finds code, in which an @ imports nothing.
var codePattern = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")

// addImports adds the files text imports, one level deep. A listed file is not added here: it has its
// own place.
func (c *collector) addImports(text string) error {
	for _, match := range importPattern.FindAllStringSubmatch(codePattern.ReplaceAllString(text, " "), -1) {
		name := path.Clean(match[1])
		if path.IsAbs(name) || name == "." || name == ".." || strings.HasPrefix(name, "../") ||
			slices.Contains(c.files, name) || slices.Contains(c.listed, name) {
			continue
		}
		_, err := c.addFile(name)
		if notAFile(err) {
			continue
		}
		if err != nil {
			return err
		}
		if c.imported++; c.imported > maxImports {
			return fmt.Errorf("the repository's instructions import more than %d files", maxImports)
		}
	}
	return nil
}
