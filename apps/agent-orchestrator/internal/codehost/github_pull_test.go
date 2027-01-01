package codehost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func fakeGitHub(t *testing.T, handler http.HandlerFunc) *GitHub {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	host := NewGitHub("o/r", "tok-secret")
	host.APIURL = server.URL
	host.Client.Transport = server.Client().Transport
	return host
}

var request = PullRequest{Branch: "agent/1", Base: "main", Title: "Fix it", Summary: "Done"}

func TestOpenPullRequestOpensADraft(t *testing.T) {
	var method, path, auth string
	var sent map[string]any
	host := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		method, path, auth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&sent)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"html_url":"https://github.com/o/r/pull/7"}`)
	})

	got, err := host.OpenPullRequest(context.Background(), request)

	if err != nil || got != "https://github.com/o/r/pull/7" {
		t.Fatalf("url = %q, err = %v", got, err)
	}
	if method != http.MethodPost || path != "/repos/o/r/pulls" || auth != "Bearer tok-secret" {
		t.Errorf("request = %s %s, auth = %q", method, path, auth)
	}
	if sent["head"] != "agent/1" || sent["base"] != "main" || sent["title"] != "Fix it" || sent["draft"] != true {
		t.Errorf("sent = %v", sent)
	}
	if body, _ := sent["body"].(string); !strings.Contains(body, "```text\nDone\n```") || !strings.Contains(body, "No checks") {
		t.Errorf("body = %q", body)
	}
}

func TestOpenPullRequestReportsGitHubsReason(t *testing.T) {
	tests := map[string]struct {
		status int
		body   string
		want   string
	}{
		"rejected": {http.StatusUnprocessableEntity,
			`{"message":"Validation Failed","errors":[{"message":"A pull request already exists"}]}`, "already exists"},
		"unauthorized":  {http.StatusUnauthorized, `{"message":"Bad credentials"}`, "Bad credentials"},
		"not JSON":      {http.StatusBadGateway, strings.Repeat("<html>", 10_000), "502"},
		"redirected":    {http.StatusTemporaryRedirect, "", "307"},
		"no URL inside": {http.StatusCreated, `{}`, "URL"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			host := fakeGitHub(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "https://example.invalid/")
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			})

			_, err := host.OpenPullRequest(context.Background(), request)

			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want one naming %q", err, test.want)
			}
			if strings.Contains(err.Error(), "tok-secret") || len(err.Error()) > 2<<10 {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// The title and the summary are the model's words. On GitHub they must not notify anyone, close
// an issue, skip CI or load anything.
func TestTheModelsWordsAreDefused(t *testing.T) {
	title := SafeTitle("Fix\n\nfixes #1, GH-2, o/r#3 https://github.com/o/r/issues/4 @someone [skip ci]\x00")

	for _, active := range []string{"#1", "GH-2", "r#3", "://", "@someone", "[skip", "\n", "\x00"} {
		if strings.Contains(title, active) {
			t.Errorf("title keeps %q: %q", active, title)
		}
	}
	if got := SafeTitle(title); got != title {
		t.Errorf("defusing twice changed %q to %q", title, got)
	}
	if got := SafeTitle(" \n\u202e "); got != defaultTitle {
		t.Errorf("empty title = %q", got)
	}
	if got := []rune(SafeTitle(strings.Repeat("#", 1000))); len(got) > maxTitleRunes {
		t.Errorf("title has %d characters", len(got))
	}

	body := pullRequestBody(PullRequest{
		Summary:      "a ```` fence\r\n@someone fixes #1\x00" + strings.Repeat("x", 10_000),
		ChangedTests: []ChangedFile{{Path: "a\n```\n@someone_test.go"}, {Path: strings.Repeat("y", 10_000)}},
	})

	if !strings.Contains(body, "\n`````text\n") || !strings.Contains(body, "x\n`````\n") {
		t.Errorf("the summary can leave its code block: %.200q", body)
	}
	if strings.ContainsAny(body, "\x00\r") || len(body) > maxSummaryRunes+maxPathRunes+1000 {
		t.Errorf("body of %d bytes: %.200q", len(body), body)
	}
	if !strings.HasSuffix(body, "\n````") || !strings.Contains(body, "\n````text\nchanged  a ``` @someone_test.go\n") {
		t.Errorf("a path can leave its code block: %q", body[maxSummaryRunes:])
	}
}

func TestTheBodySaysWhatWasChecked(t *testing.T) {
	body := pullRequestBody(PullRequest{
		Checks:       []Check{{Name: "test"}, {Name: "docs", Skipped: true}},
		ChangedTests: []ChangedFile{{Path: "a_test.go"}, {Path: "b_test.go", Deleted: true}},
	})
	for _, want := range []string{"- `test`: passed", "- `docs`: not run", "changed  a_test.go\ndeleted  b_test.go"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q is not in %q", want, body)
		}
	}
	if body := pullRequestBody(PullRequest{}); strings.Contains(body, "Existing tests") || strings.Contains(body, "passed") {
		t.Errorf("body = %q", body)
	}
}

func TestTheBodyTellsWhatTheReviewFound(t *testing.T) {
	commit := strings.Repeat("a", 40)
	for name, tc := range map[string]struct {
		review *Review
		want   []string
	}{
		"off":     {want: []string{"the repository's settings turn it off"}},
		"failed":  {review: &Review{Commit: commit, Failure: "step_limit"}, want: []string{"could not be reviewed", "`step_limit`"}},
		"nothing": {review: &Review{Commit: commit}, want: []string{"commit aaaaaaaaaaaa) and reported no problem", "may not have read all", "no approval"}},
		"failed after findings": {review: &Review{Commit: commit, Failure: "other", Findings: []Finding{{Severity: "major", File: "a.go", Problem: "p"}}},
			want: []string{"could not be reviewed", "not checked again", "[major] a.go"}},
		"findings": {review: &Review{Commit: commit, Findings: []Finding{
			{Severity: "major", File: "a\n```\n.go", Line: 7, Problem: "```` @someone fixes #1\x00"},
		}}, want: []string{"not corrected", "`````text\n[major] a ``` .go:7\n```` @someone fixes #1\n`````"}},
	} {
		body := pullRequestBody(PullRequest{Review: tc.review})
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: %q is not in %q", name, want, body)
			}
		}
	}
}

// GitHub refuses a longer body, after the branch was pushed. The text is at the longest that each part
// lets through, in characters of more than one byte.
func TestTheLongestBodyIsOneThatGitHubTakes(t *testing.T) {
	long := func(n int) string { return strings.Repeat("あ", n) }
	request := PullRequest{Summary: long(10_000), Issue: 1 << 30, Review: &Review{Commit: strings.Repeat("a", 40)}}
	for range 20 {
		request.Checks = append(request.Checks, Check{Name: strings.Repeat("c", 50), Skipped: true})
		// As the agent bounds them, and then redacted: a short secret can grow.
		request.Review.Findings = append(request.Review.Findings, Finding{Severity: "critical", File: long(1000), Line: 1 << 30, Problem: long(3000)})
	}
	for range 100 {
		request.ChangedTests = append(request.ChangedTests, ChangedFile{Path: long(4096), Deleted: true})
	}
	for i := range 100 {
		request.Overlaps.PullRequests = append(request.Overlaps.PullRequests, Overlap{Number: 1<<30 + i, Files: 100})
	}
	request.Overlaps.Partial = true

	body := pullRequestBody(request)
	if length := utf8.RuneCountInString(body); length > maxBodyRunes {
		t.Errorf("the body has %d characters", length)
	}
	if !strings.Contains(body, "for lack of room") {
		t.Error("findings were left out without saying so")
	}
}

func TestTheBodyOfARefactoringSaysWhatToCheck(t *testing.T) {
	body := pullRequestBody(PullRequest{Found: true, Refactoring: true})
	if !strings.Contains(body, "proposed this refactoring") || strings.Contains(body, "found this defect") {
		t.Errorf("body = %q", body)
	}
}
