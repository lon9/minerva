package ai

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	sha256HexLen = 64
	// minDigestDistinctChars separates a real digest (about 16 distinct hex
	// characters in 64) from a placeholder such as 000… or abcdabcd….
	minDigestDistinctChars = 8
)

var (
	imageDigestRef = regexp.MustCompile(`sha256:([0-9A-Za-z]*)`)
	// yamlComment matches a comment: a # at the line start or after whitespace.
	yamlComment = regexp.MustCompile(`(^|\s)#.*`)
)

// placeholderDigest returns the first image digest in the manifest that cannot
// be a real sha256: the wrong length, or too few distinct characters. A made-up
// digest passes validation but cannot be pulled, so it must not read as valid.
func placeholderDigest(manifestYAML string) (string, bool) {
	for _, m := range imageDigestRef.FindAllStringSubmatch(withoutComments(manifestYAML), -1) {
		hex := strings.ToLower(m[1])
		if len(hex) != sha256HexLen || distinctChars(hex) < minDigestDistinctChars {
			return m[0], true
		}
	}
	return "", false
}

func distinctChars(s string) int {
	seen := map[rune]struct{}{}
	for _, r := range s {
		seen[r] = struct{}{}
	}
	return len(seen)
}

// rejectPlaceholderDigest returns the check result with a made-up image digest
// turned into an error, so the model sees it in the validate loop and the final
// answer is not reported valid. The input result is left unchanged.
func rejectPlaceholderDigest(res CheckResult, manifestYAML string) CheckResult {
	ref, found := placeholderDigest(manifestYAML)
	if !found {
		return res
	}
	msg := fmt.Sprintf("the image digest %q is not a real sha256 digest. Do not invent one: leave the release block out and say in \"unsupported\" that the user must provide the digest", ref)
	return CheckResult{Valid: false, Errors: append(append([]string{}, res.Errors...), msg)}
}

// withoutComments drops YAML comments, where the model explains a digest the
// user still has to provide. Only a value that is read as an image reference
// can be a placeholder.
func withoutComments(manifestYAML string) string {
	lines := strings.Split(manifestYAML, "\n")
	for i, l := range lines {
		lines[i] = yamlComment.ReplaceAllString(l, "")
	}
	return strings.Join(lines, "\n")
}
