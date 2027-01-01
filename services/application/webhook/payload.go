package webhook

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const branchRefPrefix = "refs/heads/"

// commitSHA matches a full SHA-1 or SHA-256 object name. The commit becomes
// the Build's git ref, so anything else (for example an option-looking string)
// must be rejected before it reaches git.
var commitSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// push is what the receiver needs from a push event. Ignored events (tags,
// branch deletions, pings) are acknowledged without a Build.
type push struct {
	Branch  string
	Commit  string
	Ignored bool
}

type pushPayload struct {
	Ref string `json:"ref"`
	// After is GitHub's head commit; CheckoutSHA is GitLab's (null on delete).
	After       string  `json:"after"`
	CheckoutSHA *string `json:"checkout_sha"`
	Deleted     bool    `json:"deleted"`
}

func parsePush(provider Provider, h http.Header, body []byte) (push, error) {
	if !isPushEvent(provider, h) {
		return push{Ignored: true}, nil
	}
	var p pushPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return push{}, fmt.Errorf("webhook: decode push payload: %w", err)
	}
	branch, ok := strings.CutPrefix(p.Ref, branchRefPrefix)
	if !ok || branch == "" || p.Deleted {
		return push{Ignored: true}, nil
	}
	commit := p.After
	if provider == ProviderGitLab {
		if p.CheckoutSHA == nil {
			return push{Ignored: true}, nil
		}
		commit = *p.CheckoutSHA
	}
	// An all-zero SHA is how Git hosts spell "the ref no longer exists"; it must
	// be ignored before the shape check, which it would otherwise pass.
	if isZeroSHA(commit) {
		return push{Ignored: true}, nil
	}
	if !commitSHA.MatchString(commit) {
		return push{}, fmt.Errorf("webhook: push commit %q is not a full SHA", commit)
	}
	return push{Branch: branch, Commit: commit}, nil
}

func isPushEvent(provider Provider, h http.Header) bool {
	if provider == ProviderGitHub {
		return h.Get("X-GitHub-Event") == "push"
	}
	return h.Get("X-Gitlab-Event") == "Push Hook"
}

func isZeroSHA(s string) bool {
	return s != "" && strings.Trim(s, "0") == ""
}
