package codehost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

const (
	// maxBodyRunes is the longest body GitHub takes.
	maxBodyRunes     = 65536
	gitHubAPIURL     = "https://api.github.com"
	gitHubAPIVersion = "2022-11-28"
	requestTimeout   = 30 * time.Second

	maxResponseBytes = 1 << 20
	maxReasonBytes   = 1 << 10

	// GitHub's limit on a title.
	maxTitleRunes   = 256
	maxSummaryRunes = 4000
	// maxPathRunes keeps the body within GitHub's limit, however long the paths are.
	maxPathRunes = 200
	// maxReviewBytes bounds what of the findings is shown, so that the body keeps within GitHub's limit.
	maxReviewBytes = 24 << 10
	// maxOverlaps is how many other pull requests are named.
	maxOverlaps  = 20
	defaultTitle = "Change by agent-orchestrator"

	// Put inside a reference, it keeps GitHub from reading it as one.
	zeroWidthSpace = "\u200b"
)

// GitHub is a Host for one repository on GitHub.
type GitHub struct {
	repository string
	// token is used if app is nil.
	token string
	app   *app
	// APIURL and Client are replaced in tests.
	APIURL string
	Client *http.Client

	mu sync.Mutex
	// strangers are accounts that were found not to be allowed to write, and when.
	strangers map[string]time.Time
}

// NewGitHub returns the Host of a repository, given as owner/name.
func NewGitHub(repository, token string) *GitHub {
	return &GitHub{repository: repository, token: token, APIURL: gitHubAPIURL, Client: &http.Client{
		Timeout: requestTimeout,
		// A POST is not repeated somewhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// GitHubRemote is the remote of a repository on GitHub, given as owner/name.
func GitHubRemote(repository, token string) Remote {
	return Remote{URL: "https://github.com/" + repository + ".git", Token: token}
}

// Remote implements Host.
func (g *GitHub) Remote(ctx context.Context) (Remote, error) {
	token, err := g.accessToken(ctx)
	if err != nil {
		return Remote{}, err
	}
	return GitHubRemote(g.repository, token), nil
}

// OpenPullRequest implements Host. The pull request is a draft, so that a person has to look at
// it before it can be merged.
func (g *GitHub) OpenPullRequest(ctx context.Context, request PullRequest) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"head":  request.Branch,
		"base":  request.Base,
		"title": SafeTitle(request.Title),
		"body":  pullRequestBody(request),
		"draft": true,
	})
	if err != nil {
		return "", err
	}
	body, err := g.call(ctx, http.MethodPost, "/pulls", payload, http.StatusCreated)
	if err != nil {
		return "", fmt.Errorf("open the pull request: %w", err)
	}
	var created struct {
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(body, &created); err != nil || !strings.HasPrefix(created.HTMLURL, "https://") {
		return "", errors.New("GitHub did not return the pull request's URL")
	}
	return created.HTMLURL, nil
}

// UpdatePullRequest implements Host.
func (g *GitHub) UpdatePullRequest(ctx context.Context, number int, request PullRequest) error {
	payload, err := json.Marshal(map[string]string{"body": pullRequestBody(request)})
	if err != nil {
		return err
	}
	if _, err := g.call(ctx, http.MethodPatch, fmt.Sprintf("/pulls/%d", number), payload, http.StatusOK); err != nil {
		return fmt.Errorf("update the pull request: %w", err)
	}
	return nil
}

// FindPullRequest implements Host.
func (g *GitHub) FindPullRequest(ctx context.Context, branch string) (Existing, bool, error) {
	owner, _, _ := strings.Cut(g.repository, "/")
	query := url.Values{"head": {owner + ":" + branch}, "state": {"all"}}
	body, err := g.call(ctx, http.MethodGet, "/pulls?"+query.Encode(), nil, http.StatusOK)
	if err != nil {
		return Existing{}, false, fmt.Errorf("look for the pull request: %w", err)
	}
	var listed []struct {
		HTMLURL  string `json:"html_url"`
		Number   int    `json:"number"`
		State    string `json:"state"`
		MergedAt string `json:"merged_at"`
		Head     struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		return Existing{}, false, errors.New("look for the pull request: GitHub's answer cannot be read")
	}
	var found Existing
	any := false
	for _, pull := range listed {
		// GitHub ignores a filter it does not understand.
		if pull.Head.Ref != branch || !strings.HasPrefix(pull.HTMLURL, "https://") {
			continue
		}
		merged := pull.MergedAt != ""
		closed := pull.State == "closed" && !merged
		// One that is open or merged says more than one that was closed.
		if !any || found.Closed && !closed {
			found, any = Existing{URL: pull.HTMLURL, Number: pull.Number, Merged: merged, Closed: closed, Head: pull.Head.SHA}, true
		}
	}
	return found, any, nil
}

// call sends one request about the repository and returns the body of the answer it wants.
func (g *GitHub) call(ctx context.Context, method, path string, payload []byte, want int) ([]byte, error) {
	body, _, err := g.send(ctx, method, path, payload, want)
	return body, err
}

// send is call that also returns the header of the answer.
func (g *GitHub) send(ctx context.Context, method, path string, payload []byte, want int) ([]byte, http.Header, error) {
	return g.request(ctx, method, g.repositoryURL()+path, payload, want, maxResponseBytes)
}

func (g *GitHub) repositoryURL() string { return g.APIURL + "/repos/" + g.repository }

// request sends one request to a URL of the API, and reads the answer up to a limit in bytes.
func (g *GitHub) request(ctx context.Context, method, url string, payload []byte, want int, limit int64) ([]byte, http.Header, error) {
	token, err := g.accessToken(ctx)
	if err != nil {
		return nil, nil, err
	}
	body, header, err := g.requestAs(ctx, token, method, url, payload, want, limit)
	if refusal := (*refusal)(nil); !errors.As(err, &refusal) || refusal.status != http.StatusUnauthorized || !g.refused(token) {
		return body, header, err
	}
	// It ended before its time. A request that was refused did nothing.
	if token, err = g.accessToken(ctx); err != nil {
		return nil, nil, err
	}
	return g.requestAs(ctx, token, method, url, payload, want, limit)
}

// requestAs is request with a given credential.
func (g *GitHub) requestAs(ctx context.Context, credential, method, url string, payload []byte, want int, limit int64) ([]byte, http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(payload))
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+credential)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-GitHub-Api-Version", gitHubAPIVersion)
	request.Header.Set("User-Agent", "agent-orchestrator")

	response, err := g.Client.Do(request)
	if err != nil {
		return nil, nil, fault.Mark(err, fault.Temporary)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, limit))
	if err != nil {
		return nil, nil, fault.Mark(fmt.Errorf("read GitHub's answer: %w", err), fault.Temporary)
	}
	if response.StatusCode != want {
		kind, status := kindOf(response, body), response.StatusCode
		if status == http.StatusForbidden && kind == fault.Temporary {
			// A rate limit is no lack of permission.
			status = http.StatusTooManyRequests
		}
		return nil, nil, fault.Mark(&refusal{status, reason(body)}, kind)
	}
	return body, response.Header, nil
}

// refusal is an answer other than the one a request wants.
type refusal struct {
	status int
	reason string
}

func (r *refusal) Error() string { return fmt.Sprintf("GitHub answered %d: %s", r.status, r.reason) }

// Is tells a request that the credential may not make from the other refusals.
func (r *refusal) Is(target error) bool {
	return target == ErrForbidden && r.status == http.StatusForbidden
}

// kindOf tells a rate limit, which GitHub also answers with 403, from a token without permission.
func kindOf(response *http.Response, body []byte) fault.Kind {
	if response.StatusCode == http.StatusForbidden &&
		(response.Header.Get("Retry-After") != "" || response.Header.Get("X-RateLimit-Remaining") == "0" ||
			strings.Contains(strings.ToLower(reason(body)), "rate limit")) {
		return fault.Temporary
	}
	return fault.OfHTTPStatus(response.StatusCode)
}

// reason is what GitHub says about a refused request.
func reason(body []byte) string {
	var answer struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return "no reason given"
	}
	parts := []string{answer.Message}
	for _, e := range answer.Errors {
		if e.Message != "" {
			parts = append(parts, e.Message)
		}
	}
	text := strings.Join(parts, ": ")
	return strings.ToValidUTF8(text[:min(len(text), maxReasonBytes)], "")
}

var issueShorthand = regexp.MustCompile(`(?i)\b(gh-)(\d)`)

// SafeTitle makes one line of the model's words that neither mentions anyone, refers to an issue
// nor tells CI to skip. It is used for the pull request's title and the commit's message, and
// applying it twice changes nothing.
func SafeTitle(title string) string {
	// Format characters go too: they reorder or hide text.
	title = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, title)
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return defaultTitle
	}
	title = strings.NewReplacer(
		"@", "@"+zeroWidthSpace,
		"#", "#"+zeroWidthSpace,
		"[", "["+zeroWidthSpace,
		"://", ":"+zeroWidthSpace+"//",
	).Replace(title)
	title = issueShorthand.ReplaceAllString(title, "${1}"+zeroWidthSpace+"${2}")
	runes := []rune(title)
	return strings.TrimSpace(string(runes[:min(len(runes), maxTitleRunes)]))
}

// PlainText removes the characters that hide or reorder text. Do this before looking for a
// credential in what will be published: a hidden character inside one would keep it from being
// found.
func PlainText(text string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\t':
			return r
		case '\u2028', '\u2029':
			// They end a line too, for some readers.
			return '\n'
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
}

// pullRequestBody is what the Application knows about the change and the model's summary of it.
func pullRequestBody(request PullRequest) string {
	if request.Text != "" {
		return request.Text
	}
	var body strings.Builder
	body.WriteString("Opened by agent-orchestrator. A model wrote the title and the summary below: review the change itself.\n\n")
	switch {
	case request.Refactoring:
		body.WriteString("A model proposed this refactoring by reading the code. Nobody asked for the change. It is meant to keep the behaviour: check that it does, and that it is worth it.\n\n")
	case request.Found:
		body.WriteString("A model found this defect by reading the code. Nobody asked for the change and nobody has confirmed that it is a defect.\n\n")
	}
	if request.Issue > 0 {
		// GitHub links the two, so that nobody begins the issue again, and closes the issue with the merge.
		fmt.Fprintf(&body, "Closes #%d\n\n", request.Issue)
	}
	body.WriteString(codeBlock(firstRunes(PlainText(request.Summary), maxSummaryRunes)))

	body.WriteString("\n\n### Checks\n\n")
	if len(request.Checks) == 0 {
		body.WriteString("No checks: the repository configures none.")
	} else {
		body.WriteString("Run on this commit in a separate workspace, before it was pushed.\n")
	}
	for _, check := range request.Checks {
		result := "passed"
		if check.Skipped {
			result = "not run: no changed file calls for it"
		}
		// A name is not from the workspace, and holds no markup.
		fmt.Fprintf(&body, "\n- `%s`: %s", check.Name, result)
	}
	describeReview(&body, request.Review)

	if len(request.ChangedTests) > 0 {
		body.WriteString("\n\n### Existing tests that were changed\n\nA check can pass because its test was weakened: look at these first.\n\n")
		var files strings.Builder
		for _, file := range request.ChangedTests {
			action := "changed"
			if file.Deleted {
				action = "deleted"
			}
			path := strings.Map(func(r rune) rune {
				if unicode.IsSpace(r) {
					return ' '
				}
				return r
			}, file.Path)
			fmt.Fprintf(&files, "%s  %s\n", action, firstRunes(PlainText(path), maxPathRunes))
		}
		body.WriteString(codeBlock(files.String()))
	}
	describeGenerated(&body, request.Generated)
	describeOverlaps(&body, request.Overlaps)
	return body.String()
}

// maxShownGenerated keeps the description within what the service takes.
const maxShownGenerated = 50

// describeGenerated names what nobody and no model has read.
func describeGenerated(body *strings.Builder, paths []string) {
	if len(paths) == 0 {
		return
	}
	body.WriteString("\n\n### Generated files\n\nThe repository's generator made these again, byte for byte, in a separate workspace. They were not reviewed and do not count toward the size that is merged by itself.\n\n")
	var files strings.Builder
	for _, path := range paths[:min(len(paths), maxShownGenerated)] {
		path = strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return ' '
			}
			return r
		}, path)
		fmt.Fprintf(&files, "%s\n", firstRunes(PlainText(path), min(maxPathRunes, 200)))
	}
	if more := len(paths) - maxShownGenerated; more > 0 {
		fmt.Fprintf(&files, "and %d more\n", more)
	}
	body.WriteString(codeBlock(files.String()))
}

// describeReview tells what a model that read the change found. It is no approval, and says so.
func describeReview(body *strings.Builder, review *Review) {
	body.WriteString("\n\n### Review by a model\n\n")
	switch {
	case review == nil:
		body.WriteString("None: the repository's settings turn it off.")
		return
	case review.Failure != "":
		fmt.Fprintf(body, "**The change could not be reviewed** (`%s`).", review.Failure)
		if len(review.Findings) == 0 {
			return
		}
		body.WriteString(" An earlier version of it was, and these findings were not checked again.\n\n")
	default:
		commit := review.Commit[:min(len(review.Commit), 12)]
		if len(review.Findings) == 0 {
			fmt.Fprintf(body, "Another model conversation was given the change (commit %s) and reported no problem. It can miss things, and may not have read all of a large change: it is no approval.", commit)
			return
		}
		fmt.Fprintf(body, "Another model conversation read the change (commit %s) and reported the following, which was not corrected. It can be wrong.\n\n", commit)
	}
	var found strings.Builder
	left := 0
	for i, finding := range review.Findings {
		where := firstRunes(PlainText(strings.Join(strings.Fields(finding.File), " ")), maxPathRunes)
		if finding.Line > 0 {
			where += fmt.Sprintf(":%d", finding.Line)
		}
		shown := fmt.Sprintf("[%s] %s\n%s\n\n", finding.Severity, where, PlainText(finding.Problem))
		if found.Len()+len(shown) > maxReviewBytes {
			left = len(review.Findings) - i
			break
		}
		found.WriteString(shown)
	}
	body.WriteString(codeBlock(strings.TrimSpace(found.String())))
	if left > 0 {
		fmt.Fprintf(body, "\n\nNot shown for lack of room: %d more.", left)
	}
}

// describeOverlaps names the pull requests by their number only: the rest is what others wrote.
func describeOverlaps(body *strings.Builder, overlaps Overlaps) {
	if len(overlaps.PullRequests) == 0 && !overlaps.Partial {
		return
	}
	body.WriteString("\n\n### Other open pull requests that change the same files\n\n")
	shown := overlaps.PullRequests[:min(len(overlaps.PullRequests), maxOverlaps)]
	for _, pull := range shown {
		fmt.Fprintf(body, "- #%d (files in common: %d)\n", pull.Number, pull.Files)
	}
	if more := len(overlaps.PullRequests) - len(shown); more > 0 {
		fmt.Fprintf(body, "- and %d more\n", more)
	}
	if overlaps.Partial {
		body.WriteString("\nNot all open pull requests could be looked at: there may be more.\n")
	}
	body.WriteString("\nThis is as of the last push of this branch.")
}

func firstRunes(text string, limit int) string {
	runes := []rune(text)
	return string(runes[:min(len(runes), limit)])
}

// codeBlock shows text where GitHub neither notifies, links nor loads anything.
func codeBlock(text string) string {
	text = strings.TrimSpace(text)
	// A block ends only at a run of backticks at least as long as the one that began it.
	longest, current := 0, 0
	for _, r := range text {
		if r == '`' {
			current++
			longest = max(longest, current)
		} else {
			current = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "text\n" + text + "\n" + fence
}
