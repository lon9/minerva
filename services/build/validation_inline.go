package build

import (
	"strings"
	"unicode/utf8"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Limits of an inline source (ADR-0114). The CRD bounds the per-field sizes
// too; the total can only be checked here.
const (
	maxInlineFiles      = 16
	maxInlinePathLength = 128
	maxInlineTotalBytes = 64 * 1024
)

// validateInlineSource checks an inline source the way the Build Pod will use
// it: every path must stay inside the source root and every file must be plain
// UTF-8 text, so the later copy into /workspace can never escape or clash.
func validateInlineSource(inline *paasv1beta1.InlineSource) error {
	if inline == nil || len(inline.Files) == 0 {
		return invalidArgument("source.inline must contain at least one file")
	}
	if len(inline.Files) > maxInlineFiles {
		return invalidArgument("source.inline must contain at most %d files", maxInlineFiles)
	}
	paths := make(map[string]struct{}, len(inline.Files))
	total := 0
	for _, f := range inline.Files {
		if err := validateInlinePath(f.Path); err != nil {
			return err
		}
		if _, dup := paths[f.Path]; dup {
			return invalidArgument("source.inline has the path %q twice", f.Path)
		}
		paths[f.Path] = struct{}{}
		if !utf8.ValidString(f.Content) || strings.ContainsRune(f.Content, 0) {
			return invalidArgument("source.inline file %q must be UTF-8 text", f.Path)
		}
		total += len(f.Content)
	}
	if total > maxInlineTotalBytes {
		return invalidArgument("source.inline files must total at most %d bytes", maxInlineTotalBytes)
	}
	return rejectFileDirectoryClash(inline.Files, paths)
}

func validateInlinePath(path string) error {
	if path == "" || len(path) > maxInlinePathLength {
		return invalidArgument("source.inline path must be 1 to %d bytes", maxInlinePathLength)
	}
	if !utf8.ValidString(path) || strings.ContainsAny(path, `\`) {
		return invalidArgument("source.inline path %q must be UTF-8 without backslashes", path)
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return invalidArgument("source.inline path %q must not contain control characters", path)
		}
	}
	for element := range strings.SplitSeq(path, "/") {
		// A ConfigMap volume refuses an item path that starts with "..", so no
		// element may.
		if element == "" || element == "." || strings.HasPrefix(element, "..") {
			return invalidArgument("source.inline path %q must be a relative path without empty, \".\" or \"..\"-prefixed elements", path)
		}
	}
	return nil
}

// rejectFileDirectoryClash refuses a path that is both a file and the parent
// directory of another file ("a" and "a/b.js"), which cannot be written out.
func rejectFileDirectoryClash(files []paasv1beta1.InlineFile, paths map[string]struct{}) error {
	for _, f := range files {
		for i, r := range f.Path {
			if r != '/' {
				continue
			}
			if _, clash := paths[f.Path[:i]]; clash {
				return invalidArgument("source.inline path %q is both a file and a directory", f.Path[:i])
			}
		}
	}
	return nil
}
