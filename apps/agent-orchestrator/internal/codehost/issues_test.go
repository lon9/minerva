package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

// graphHub plays the parts of GitHub that marked issues and overlaps need.
type graphHub struct {
	// pages are the answers of GraphQL, one after another, as the JSON of the repository.
	pages []string
	// raw, if set, is the whole answer.
	raw         string
	permissions map[string]string
	// refuse is the status of the permission requests, if not 0.
	refuse   int
	asked    []map[string]any
	lookedUp []string
}

func (h *graphHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/graphql" {
		var sent struct {
			Query     string
			Variables map[string]any
		}
		_ = json.NewDecoder(r.Body).Decode(&sent)
		h.asked = append(h.asked, sent.Variables)
		if h.raw != "" {
			_, _ = w.Write([]byte(h.raw))
			return
		}
		_, _ = fmt.Fprintf(w, `{"data":{"repository":%s}}`, h.pages[min(len(h.asked), len(h.pages))-1])
		return
	}
	login := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/o/r/collaborators/"), "/permission")
	h.lookedUp = append(h.lookedUp, login)
	permission, known := h.permissions[login]
	switch {
	case h.refuse != 0:
		w.WriteHeader(h.refuse)
	case !known:
		w.WriteHeader(http.StatusNotFound)
	default:
		_, _ = fmt.Fprintf(w, `{"permission":%q}`, permission)
	}
}

func labeled(id, kind, login, label string) string {
	return fmt.Sprintf(`{"id":%q,"createdAt":"2026-01-02T00:00:00Z","actor":{"__typename":%q,"login":%q},"label":{"name":%q}}`, id, kind, login, label)
}

// issueJSON is an open issue that nobody works on, with these times that a label was put on it.
func issueJSON(number int, events ...string) string {
	return fmt.Sprintf(`{"number":%d,"title":"Title","body":"Body","state":"OPEN","lastEditedAt":null,"editor":null,"renames":{"nodes":[]},"labels":{"nodes":[{"name":"bug"},{"name":"Agent"}]},
		"assignees":{"totalCount":0},"closedByPullRequestsReferences":{"totalCount":0},"timelineItems":{"nodes":[%s]}}`,
		number, strings.Join(events, ","))
}

func issuesPage(next string, issues ...string) string {
	return fmt.Sprintf(`{"issues":{"pageInfo":{"hasNextPage":%t,"endCursor":%q},"nodes":[%s]}}`, next != "", next, strings.Join(issues, ","))
}

var byWriter = labeled("m1", "User", "writer", "agent")

func TestOnlyIssuesMarkedByAPersonWhoMayWriteAreListed(t *testing.T) {
	assigned := strings.Replace(issueJSON(2, byWriter), `"assignees":{"totalCount":0}`, `"assignees":{"totalCount":1}`, 1)
	linked := strings.Replace(issueJSON(3, byWriter), `References":{"totalCount":0}`, `References":{"totalCount":1}`, 1)
	hub := &graphHub{
		permissions: map[string]string{"writer": "write", "admin": "admin", "triage": "read", "none": "none", "a-bot": "write"},
		pages: []string{
			issuesPage("next",
				issueJSON(1, labeled("old", "User", "triage", "agent"), byWriter, labeled("x", "User", "triage", "bug")),
				assigned, linked,
				// Whoever put it there first, the last one counts.
				issueJSON(4, labeled("m4", "User", "writer", "agent"), labeled("m5", "User", "triage", "agent")),
				issueJSON(5, labeled("m6", "User", "none", "agent")),
				issueJSON(6, labeled("m7", "User", "stranger", "agent")),
				issueJSON(7, labeled("m8", "Bot", "a-bot", "agent")),
				issueJSON(8, `{"id":"m9","actor":null,"label":{"name":"agent"}}`),
				issueJSON(9, labeled("m10", "User", "writer", "agents"))),
			issuesPage("", issueJSON(10, labeled("m11", "User", "admin", "AGENT")), issueJSON(11, labeled("m12", "User", "writer", "agent"))),
		},
	}
	host := fakeGitHub(t, hub.ServeHTTP)

	got, err := host.MarkedIssues(context.Background(), "agent")

	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, issue := range got {
		found = append(found, fmt.Sprint(issue.Number, issue.Mark, issue.MarkedBy))
	}
	if want := []string{"1m1writer", "10m11admin", "11m12writer"}; !slices.Equal(found, want) {
		t.Errorf("found = %q, want %q", found, want)
	}
	if hub.asked[0]["label"] != "agent" || hub.asked[0]["owner"] != "o" || hub.asked[0]["name"] != "r" || hub.asked[1]["after"] != "next" {
		t.Errorf("asked = %v", hub.asked)
	}
	slices.Sort(hub.lookedUp)
	if want := []string{"admin", "none", "stranger", "triage", "writer"}; !slices.Equal(hub.lookedUp, want) {
		t.Errorf("looked up = %q, want each person once: %q", hub.lookedUp, want)
	}
}

func TestAMarkedIssueIsReadAsItIsNow(t *testing.T) {
	ready := issueJSON(7, byWriter)
	cases := map[string]struct{ issue, why string }{
		"ready":       {ready, ""},
		"closed":      {strings.Replace(ready, "OPEN", "CLOSED", 1), "closed"},
		"unlabeled":   {strings.Replace(ready, `"Agent"`, `"other"`, 1), "taken off"},
		"assigned":    {strings.Replace(ready, `"assignees":{"totalCount":0}`, `"assignees":{"totalCount":1}`, 1), "assigned"},
		"linked":      {strings.Replace(ready, `References":{"totalCount":0}`, `References":{"totalCount":1}`, 1), "linked"},
		"by a reader": {issueJSON(7, byWriter, labeled("m2", "User", "reader", "agent")), "may not write"},
		"unknown":     {issueJSON(7), "not known who"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			hub := &graphHub{pages: []string{`{"issue":` + c.issue + `}`}, permissions: map[string]string{"writer": "write", "reader": "read"}}
			host := fakeGitHub(t, hub.ServeHTTP)

			got, err := host.MarkedIssue(context.Background(), "agent", 7)

			if c.why == "" {
				if want := (Issue{Number: 7, Mark: "m1", MarkedBy: "writer", Title: "Title", Body: "Body"}); err != nil || got != want {
					t.Errorf("issue = %+v, err = %v", got, err)
				}
				return
			}
			if !errors.Is(err, ErrIssueNotReady) || !strings.Contains(err.Error(), c.why) {
				t.Errorf("err = %v, want one naming %q", err, c.why)
			}
		})
	}
}

// What cannot be read must not pass for an issue that nobody works on, nor for one that was taken back.
func TestAnIssueThatCannotBeReadIsAnError(t *testing.T) {
	cases := map[string]struct {
		raw       string
		refuse    int
		kind      fault.Kind
		notReady  bool
		listFails bool
	}{
		"partial": {raw: `{"data":{"repository":{"issue":` + strings.Replace(issueJSON(7, byWriter), `"assignees":{"totalCount":0}`, `"assignees":null`, 1) +
			`}},"errors":[{"type":"FORBIDDEN","path":["repository","issue","assignees"],"message":"no"}]}`, listFails: true},
		"field missing": {raw: `{"data":{"repository":{"issue":{"number":7,"state":"OPEN","labels":{"nodes":[{"name":"agent"}]}},
			"issues":{"nodes":[{"number":7}]}}}}`, listFails: true},
		"null error":    {raw: `{"data":{"repository":{"issue":` + issueJSON(7, byWriter) + `}},"errors":[null,{"type":"FORBIDDEN","message":"x"}]}`, kind: fault.Temporary, listFails: true},
		"rate limited":  {raw: `{"errors":[{"type":"RATE_LIMITED","message":"later"}]}`, kind: fault.Temporary, listFails: true},
		"gave up":       {raw: `{"data":null,"errors":[{"message":"Something went wrong"}]}`, kind: fault.Temporary, listFails: true},
		"no repository": {raw: `{"data":{"repository":null},"errors":[{"type":"NOT_FOUND","path":["repository"],"message":"x"}]}`, listFails: true},
		"null":          {raw: `{"data":{"repository":{"issue":null,"issues":null}}}`, listFails: true},
		"no JSON":       {raw: `<html>`, listFails: true},
		"deleted":       {raw: `{"data":{"repository":{"issue":null}},"errors":[{"type":"NOT_FOUND","path":["repository","issue"],"message":"x"}]}`, notReady: true, listFails: true},
		"permission":    {refuse: http.StatusForbidden, kind: fault.Credential, listFails: true},
		"away":          {refuse: http.StatusBadGateway, kind: fault.Temporary, listFails: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			hub := &graphHub{raw: c.raw, refuse: c.refuse, pages: []string{`{"issue":` + issueJSON(7, byWriter) + `}`}}
			host := fakeGitHub(t, hub.ServeHTTP)
			if _, err := host.MarkedIssue(context.Background(), "agent", 7); err == nil || fault.KindOf(err) != c.kind || errors.Is(err, ErrIssueNotReady) != c.notReady {
				t.Errorf("one: kind = %v, err = %v", fault.KindOf(err), err)
			}

			hub.pages = []string{issuesPage("", issueJSON(7, byWriter))}
			hub.asked = nil
			if got, err := host.MarkedIssues(context.Background(), "agent"); err == nil || got != nil || errors.Is(err, ErrIssueNotReady) {
				t.Errorf("list: %v, err = %v", got, err)
			}
		})
	}
}

// The person who marked the issue has read it as it was then.
func TestATextThatWasChangedAfterTheMarkIsNoticed(t *testing.T) {
	const before, after = "2026-01-01T00:00:00Z", "2026-01-03T00:00:00Z"
	edit := func(at, who string) string {
		return strings.Replace(issueJSON(7, byWriter), `"lastEditedAt":null,"editor":null`,
			fmt.Sprintf(`"lastEditedAt":%q,"editor":%s`, at, who), 1)
	}
	rename := func(at, who string) string {
		return strings.Replace(issueJSON(7, byWriter), `"renames":{"nodes":[]}`,
			fmt.Sprintf(`"renames":{"nodes":[{"createdAt":%q,"actor":%s}]}`, at, who), 1)
	}
	account := func(kind, login string) string { return fmt.Sprintf(`{"__typename":%q,"login":%q}`, kind, login) }
	reader, writer, bot := account("User", "reader"), account("User", "writer"), account("Bot", "writer")
	for name, c := range map[string]struct {
		issue string
		want  bool
	}{
		"never": {issueJSON(7, byWriter), false}, "body before": {edit(before, reader), false}, "title before": {rename(before, reader), false},
		"body": {edit(after, reader), true}, "title": {rename(after, reader), true}, "deleted account": {edit(after, "null"), true},
		"bot": {edit(after, bot), true}, "body by a writer": {edit(after, writer), false}, "title by a writer": {rename(after, writer), false},
	} {
		hub := &graphHub{pages: []string{`{"issue":` + c.issue + `}`}, permissions: map[string]string{"writer": "write", "reader": "read"}}
		got, err := fakeGitHub(t, hub.ServeHTTP).MarkedIssue(context.Background(), "agent", 7)
		if err != nil || got.Rewritten != c.want {
			t.Errorf("%s: rewritten = %v, err = %v", name, got.Rewritten, err)
		}
	}
}

func pullJSON(number int, branch string, fork, more bool, paths ...string) string {
	var files []string
	for _, path := range paths {
		files = append(files, fmt.Sprintf(`{"path":%q}`, path))
	}
	return fmt.Sprintf(`{"number":%d,"headRefName":%q,"isCrossRepository":%t,"files":{"pageInfo":{"hasNextPage":%t},"nodes":[%s]}}`,
		number, branch, fork, more, strings.Join(files, ","))
}

func pullsPage(next string, pulls ...string) string {
	return strings.Replace(issuesPage(next, pulls...), `"issues"`, `"pullRequests"`, 1)
}

func TestOverlapsAreTheOtherPullRequestsWithTheSameFiles(t *testing.T) {
	hub := &graphHub{pages: []string{
		pullsPage("next", pullJSON(1, "agent/w1", false, false, "a.go"), pullJSON(2, "agent/w1", true, false, "a.go"), pullJSON(3, "x", false, false, "c.go")),
		pullsPage("", pullJSON(4, "y", false, true, "b.go", "a.go", "c.go")),
	}}
	host := fakeGitHub(t, hub.ServeHTTP)

	got, err := host.Overlaps(context.Background(), "agent/w1", []string{"a.go", "b.go"})

	if err != nil || got.Partial || !slices.Equal(got.PullRequests, []Overlap{{2, 1}, {4, 2}}) {
		t.Errorf("overlaps = %+v, err = %v", got, err)
	}
}

func TestOverlapsSayWhatWasNotLookedAt(t *testing.T) {
	cases := map[string]struct {
		pages []string
		raw   string
		fails bool
	}{
		"long pull request":  {pages: []string{pullsPage("", pullJSON(3, "x", false, true, "c.go"))}},
		"files unknown":      {pages: []string{pullsPage("", `{"number":3,"headRefName":"x","files":null}`)}},
		"many pull requests": {pages: []string{pullsPage("again", pullJSON(3, "x", false, false, "c.go"))}},
		"refused":            {raw: `{"errors":[{"type":"FORBIDDEN","message":"x"}]}`, fails: true},
		"null":               {pages: []string{`{"pullRequests":null}`}, fails: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			hub := &graphHub{pages: c.pages, raw: c.raw}
			got, err := fakeGitHub(t, hub.ServeHTTP).Overlaps(context.Background(), "b", []string{"a.go"})
			if !got.Partial || (err != nil) != c.fails || len(hub.asked) > maxPullPages {
				t.Errorf("overlaps = %+v, err = %v, asked %d times", got, err, len(hub.asked))
			}
		})
	}
}

func TestTheBodyNamesTheIssueAndTheOverlaps(t *testing.T) {
	many := make([]Overlap, maxOverlaps+2)
	for i := range many {
		many[i] = Overlap{Number: i + 100, Files: 1}
	}
	body := pullRequestBody(PullRequest{Issue: 12, Overlaps: Overlaps{PullRequests: many, Partial: true}})
	for _, want := range []string{"\nCloses #12\n", "- #100 (files in common: 1)", "- #119 ", "- and 2 more", "there may be more"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q is not in %q", want, body)
		}
	}
	if strings.Contains(body, "#120") {
		t.Errorf("body = %q", body)
	}
	if body := pullRequestBody(PullRequest{}); strings.Contains(body, "Closes") || strings.Contains(body, "Other open") {
		t.Errorf("body = %q", body)
	}
}
