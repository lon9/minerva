package instructions

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
)

var errTooLarge = errors.New("too large")

// repository reads from a map. "LINK" stands for a symbolic link.
func repository(t *testing.T, files map[string]string) Read {
	return func(name string, maxBytes int) ([]byte, error) {
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			t.Errorf("asked for %q", name)
		}
		text, ok := files[name]
		switch {
		case !ok:
			return nil, fs.ErrNotExist
		case text == "LINK":
			return nil, gitrepo.ErrNotRegular
		case len(text) > maxBytes:
			return nil, errTooLarge
		}
		return []byte(text), nil
	}
}

func TestLoad(t *testing.T) {
	tests := map[string]struct {
		files  map[string]string
		nested []string
		want   []string
		not    []string
		read   []string
	}{
		"none":                 {},
		"AGENTS.md first":      {files: map[string]string{"AGENTS.md": "agents", "CLAUDE.md": "claude"}, want: []string{"agents"}, not: []string{"claude"}, read: []string{"AGENTS.md"}},
		"CLAUDE.md otherwise":  {files: map[string]string{"CLAUDE.md": "claude"}, want: []string{"claude"}, read: []string{"CLAUDE.md"}},
		"a link to the other":  {files: map[string]string{"AGENTS.md": "LINK", "CLAUDE.md": "claude"}, want: []string{"claude"}, read: []string{"CLAUDE.md"}},
		"an import":            {files: map[string]string{"CLAUDE.md": "@docs/a.md\nsee @./b.md.", "docs/a.md": "deep @c.md", "b.md": "second", "c.md": "third"}, want: []string{"deep", "second"}, not: []string{"third"}, read: []string{"CLAUDE.md", "docs/a.md", "b.md"}},
		"imports nothing else": {files: map[string]string{"CLAUDE.md": "@/etc/passwd @../../x @~/y @docs/link by @someone, a@b.md `@b.md`\n```\n@b.md\n```", "docs/link": "LINK", "b.md": "second"}, not: []string{"second", "# From b"}, read: []string{"CLAUDE.md"}},
		"not from AGENTS.md":   {files: map[string]string{"AGENTS.md": "@b.md", "b.md": "second"}, not: []string{"second"}, read: []string{"AGENTS.md"}},
		"names the others":     {files: map[string]string{"AGENTS.md": "agents"}, nested: []string{"AGENTS.md", "web/AGENTS.md", "x\ny/CLAUDE.md"}, want: []string{`- "web/AGENTS.md"`, `"x\ny/CLAUDE.md"`}, not: []string{`- "AGENTS.md"`}, read: []string{"AGENTS.md"}},
		"only others":          {nested: []string{"web/AGENTS.md"}, want: []string{"web/AGENTS.md", `git show "abc123:<path>"`}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			loaded, err := Load(repository(t, tt.files), "abc123", nil, tt.nested)
			if err != nil {
				t.Fatal(err)
			}
			got := loaded.Text
			if !slices.Equal(loaded.Files, tt.read) {
				t.Errorf("files = %q", loaded.Files)
			}
			if len(tt.files)+len(tt.nested) == 0 && got != "" {
				t.Errorf("got %q", got)
			}
			for _, want := range tt.want {
				if strings.Count(got, want) != 1 {
					t.Errorf("%q is not once in %q", want, got)
				}
			}
			for _, not := range tt.not {
				if strings.Contains(got, not) {
					t.Errorf("%q is in %q", not, got)
				}
			}
		})
	}
}

// Instructions that are cut could say the opposite of what was written.
func TestLoadRefusesWhatIsTooLarge(t *testing.T) {
	half := strings.Repeat("x", MaxBytes/2+1)
	if _, err := Load(repository(t, map[string]string{"AGENTS.md": half + half}), "abc123", nil, nil); !errors.Is(err, errTooLarge) {
		t.Errorf("one file: err = %v", err)
	}
	if _, err := Load(repository(t, map[string]string{"CLAUDE.md": half + " @a", "a": half}), "abc123", nil, nil); !errors.Is(err, errTooLarge) {
		t.Errorf("with an import: err = %v", err)
	}
	many := map[string]string{}
	for i := range maxImports + 1 {
		many[fmt.Sprintf("f%d", i)] = "x"
		many["CLAUDE.md"] += fmt.Sprintf("@f%d\n", i)
	}
	if _, err := Load(repository(t, many), "abc123", nil, nil); err == nil {
		t.Error("many imports were accepted")
	}
	if _, err := Load(repository(t, map[string]string{"AGENTS.md": "\xff"}), "abc123", nil, nil); err == nil {
		t.Error("a binary file was accepted")
	}
}

func TestLoadListedFiles(t *testing.T) {
	files := map[string]string{
		"AGENTS.md": "agents", "CLAUDE.md": "claude @AGENTS.md @extra.md", "extra.md": "extra",
		"docs/rules.md": "rules @extra.md", "web/AGENTS.md": "web",
	}
	nested := []string{"AGENTS.md", "CLAUDE.md", "web/AGENTS.md", "api/AGENTS.md"}
	tests := map[string]struct {
		listed   []string
		sections []string
	}{
		"instead of the default":          {[]string{"docs/rules.md"}, []string{"docs/rules.md"}},
		"in their order":                  {[]string{"web/AGENTS.md", "docs/rules.md"}, []string{"web/AGENTS.md", "docs/rules.md"}},
		"with what CLAUDE.md imports":     {[]string{"CLAUDE.md"}, []string{"CLAUDE.md", "AGENTS.md", "extra.md"}},
		"an import that is listed, once":  {[]string{"CLAUDE.md", "AGENTS.md"}, []string{"CLAUDE.md", "extra.md", "AGENTS.md"}},
		"an import that was listed first": {[]string{"extra.md", "CLAUDE.md"}, []string{"extra.md", "CLAUDE.md", "AGENTS.md"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			loaded, err := Load(repository(t, files), "abc123", tt.listed, nested)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(loaded.Files, tt.sections) {
				t.Errorf("files = %q", loaded.Files)
			}
			rest := loaded.Text
			for _, name := range tt.sections {
				_, after, found := strings.Cut(rest, "# From "+name+"\n")
				if !found {
					t.Fatalf("%s is not in its place in %q", name, loaded.Text)
				}
				rest = after
			}
			if got := strings.Count(loaded.Text, "# From "); got != len(tt.sections) {
				t.Errorf("%d sections in %q", got, loaded.Text)
			}
			if !strings.Contains(loaded.Text, `- "api/AGENTS.md"`) {
				t.Errorf("the other file is not named in %q", loaded.Text)
			}
			if named := strings.Contains(loaded.Text, `- "web/AGENTS.md"`); named == slices.Contains(tt.listed, "web/AGENTS.md") {
				t.Errorf("web/AGENTS.md is named: %t", named)
			}
		})
	}
}

// Whoever lists a file counts on it.
func TestLoadRefusesListedFilesItCannotRead(t *testing.T) {
	half := strings.Repeat("x", MaxBytes/2+1)
	files := map[string]string{"AGENTS.md": "agents", "link.md": "LINK", "a": half, "b": half}
	for name, tt := range map[string]struct {
		listed []string
		want   error
	}{
		"missing":            {[]string{"AGENTS.md", "none.md"}, fs.ErrNotExist},
		"a link":             {[]string{"link.md"}, gitrepo.ErrNotRegular},
		"too large together": {[]string{"a", "b"}, errTooLarge},
	} {
		if _, err := Load(repository(t, files), "abc123", tt.listed, nil); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
