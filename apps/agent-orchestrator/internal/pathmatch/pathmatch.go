// Package pathmatch compares paths of a repository with the patterns its owners wrote.
package pathmatch

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/bmatcuk/doublestar/v4"
	"golang.org/x/text/unicode/norm"
)

// SameName returns one spelling for the names that some filesystem takes for the same: composed,
// without case, characters that show nothing, and dots and spaces at the end. "." and ".." become "".
func SameName(name string) string {
	visible := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	// Upper case first: it also joins letters such as the long s, which has no lower case.
	return strings.TrimRight(norm.NFC.String(strings.ToLower(strings.ToUpper(visible))), ". ")
}

func samePath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = SameName(part)
	}
	return strings.Join(parts, "/")
}

// Set is a list of patterns, relative to the repository's root. "*" matches within one name and
// "**" any number of directories. A pattern that matches a directory covers all that is below it.
type Set struct {
	patterns []string
	loose    bool
}

// WithFiles returns the Set with these files added, whose names hold no pattern.
func (s Set) WithFiles(paths []string) Set {
	patterns := slices.Clone(s.patterns)
	for _, path := range paths {
		if s.loose {
			path = samePath(path)
		}
		patterns = append(patterns, path)
	}
	return Set{patterns: patterns, loose: s.loose}
}

// Compile returns a Set that compares names exactly.
func Compile(patterns []string) (Set, error) { return compile(patterns, false) }

// CompileLoose returns a Set that also matches the other spellings of a name (SameName). It is for
// patterns that protect something.
func CompileLoose(patterns []string) (Set, error) { return compile(patterns, true) }

func compile(patterns []string, loose bool) (Set, error) {
	compiled := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		if err := check(pattern); err != nil {
			return Set{}, fmt.Errorf("pattern %q: %w", pattern, err)
		}
		pattern = strings.TrimSuffix(pattern, "/")
		if loose {
			pattern = samePath(pattern)
		}
		if !doublestar.ValidatePattern(pattern) {
			return Set{}, fmt.Errorf("pattern %q is not valid", pattern)
		}
		compiled = append(compiled, pattern)
	}
	return Set{patterns: compiled, loose: loose}, nil
}

// check refuses patterns that would never match, which protect nothing without anyone noticing.
func check(pattern string) error {
	if strings.Contains(pattern, `\`) {
		return errors.New("a backslash is not supported")
	}
	for _, part := range strings.Split(strings.TrimSuffix(pattern, "/"), "/") {
		if strings.Trim(part, ". ") == "" {
			return errors.New("names that are empty or made of dots are not supported; write it relative to the repository's root")
		}
	}
	return nil
}

// Match reports whether a pattern matches path or a directory above it.
func (s Set) Match(path string) bool {
	if s.loose {
		path = samePath(path)
	}
	for _, pattern := range s.patterns {
		for end := 0; end < len(path); {
			next := strings.IndexByte(path[end:], '/')
			if next < 0 {
				end = len(path)
			} else {
				end += next
			}
			if doublestar.MatchUnvalidated(pattern, path[:end]) {
				return true
			}
			end++
		}
	}
	return false
}

// Empty reports whether the Set has no pattern.
func (s Set) Empty() bool { return len(s.patterns) == 0 }
