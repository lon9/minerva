package codehost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func question(id string) Comment {
	return Comment{ID: id, Issue: 1, Lead: "A question.", Quote: "A or B, @octo? ```\n# not a heading\u202e", Text: "Reply here.",
		Time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func TestACommentShowsTheModelsWordsInABlock(t *testing.T) {
	tracker := &issueTracker{issues: []string{"x"}}
	host := fakeGitHub(t, tracker.ServeHTTP)

	id, err := host.Comment(context.Background(), question("a"))

	if err != nil || id != 1 {
		t.Fatalf("id = %d, err = %v", id, err)
	}
	want := "A question.\n\n````text\nA or B, @octo? ```\n# not a heading\n````\n\nReply here.\n\n<!-- agent-orchestrator:a -->"
	if got := tracker.comments[1]; !slices.Equal(got, []string{want}) {
		t.Errorf("comments = %q", got)
	}
}

func TestACommentWhoseAnswerWasLostIsFoundAgain(t *testing.T) {
	tracker := &issueTracker{issues: []string{"x"}, answer: func(method, _ string) (int, bool) {
		if method == http.MethodPost {
			return http.StatusBadGateway, true
		}
		return 0, true
	}}
	host := fakeGitHub(t, tracker.ServeHTTP)
	// More than fit on a page came before.
	tracker.comments = map[int][]string{1: slices.Repeat([]string{"another"}, 2*noticePage)}
	if _, err := host.Comment(context.Background(), question("a")); fault.KindOf(err) != fault.Temporary {
		t.Fatalf("err = %v", err)
	}
	tracker.answer = nil
	again := question("a")
	again.Again = true

	id, err := host.Comment(context.Background(), again)

	if err != nil || id != 2*noticePage+1 || len(tracker.comments[1]) != 2*noticePage+1 {
		t.Errorf("id = %d, err = %v, %d comments", id, err, len(tracker.comments[1]))
	}
}

// Unlike the thread for notices, a person's issue is not replaced.
func TestNoIssueIsOpenedForACommentOnOneThatIsGone(t *testing.T) {
	for _, again := range []bool{false, true} {
		tracker := &issueTracker{issues: []string{"x"}, answer: func(string, string) (int, bool) { return http.StatusGone, false }}
		comment := question("a")
		comment.Again = again
		if _, err := fakeGitHub(t, tracker.ServeHTTP).Comment(context.Background(), comment); !errors.Is(err, ErrIssueGone) || len(tracker.issues) != 1 {
			t.Errorf("err = %v, issues = %q", err, tracker.issues)
		}
	}
	// GitHub also answers 404 while the token has no access.
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusMovedPermanently} {
		tracker := &issueTracker{issues: []string{"x"}, answer: func(string, string) (int, bool) { return status, false }}
		if _, err := fakeGitHub(t, tracker.ServeHTTP).Comment(context.Background(), question("a")); err == nil || errors.Is(err, ErrIssueGone) || len(tracker.issues) != 1 {
			t.Errorf("%d: err = %v, issues = %q", status, err, tracker.issues)
		}
	}
}

func commentsPage(before string, comments ...string) string {
	return fmt.Sprintf(`{"issueOrPullRequest":{"comments":{"pageInfo":{"hasPreviousPage":%t,"startCursor":%q},"nodes":[%s]}}}`, before != "", before, strings.Join(comments, ","))
}

func commentJSON(id int, kind, login string) string {
	return fmt.Sprintf(`{"fullDatabaseId":"%d","author":{"__typename":%q,"login":%q}}`, id, kind, login)
}

// repliesHub adds the comments' texts to a graphHub.
type repliesHub struct {
	*graphHub
	texts map[string]string
	read  []string
}

func (h *repliesHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, isText := strings.CutPrefix(r.URL.Path, "/repos/o/r/issues/comments/")
	if !isText {
		h.graphHub.ServeHTTP(w, r)
		return
	}
	h.read = append(h.read, id)
	text, known := h.texts[id]
	if !known {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_, _ = fmt.Fprintf(w, `{"body":%q}`, text)
}

func TestOnlyRepliesOfPeopleWhoMayWriteAreRead(t *testing.T) {
	hub := &repliesHub{
		graphHub: &graphHub{
			permissions: map[string]string{"writer": "write", "admin": "admin", "triage": "read", "a-bot": "write"},
			pages: []string{
				commentsPage("older", commentJSON(20, "User", "admin"), commentJSON(21, "User", "writer"), commentJSON(22, "User", "writer"), commentJSON(23, "User", "writer")),
				commentsPage("oldest", commentJSON(9, "User", "writer"), commentJSON(10, "User", "writer"), commentJSON(11, "User", "triage"),
					commentJSON(12, "User", "stranger"), commentJSON(13, "Bot", "a-bot"), `{"fullDatabaseId":"14","author":null}`, commentJSON(15, "User", "writer")),
			},
		},
		texts: map[string]string{
			"15": " Take\u200b B. \n", "20": "And mind C.",
			// The application's own, with the account of a person.
			"21": "The work failed.\n\n<!-- agent-orchestrator:x -->", "22": "\u200b\n",
		},
	}
	host := fakeGitHub(t, hub.ServeHTTP)

	got, err := host.Replies(context.Background(), 7, 10)

	want := []Reply{{ID: 15, By: "writer", Text: "Take B."}, {ID: 20, By: "admin", Text: "And mind C."}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("replies = %+v, err = %v", got, err)
	}
	// What others wrote is not even fetched, and older pages are not looked at.
	if !slices.Equal(hub.read, []string{"15", "20", "21", "22", "23"}) || len(hub.asked) != 2 ||
		hub.asked[0]["number"] != 7.0 || hub.asked[1]["before"] != "older" {
		t.Errorf("read = %q, asked = %v", hub.read, hub.asked)
	}
}

func TestRepliesThatCannotBeReadAreAnError(t *testing.T) {
	for name, hub := range map[string]*graphHub{
		"no permission known": {refuse: http.StatusForbidden, pages: []string{commentsPage("", commentJSON(11, "User", "writer"))}},
		"no id":               {pages: []string{commentsPage("", `{"author":{"__typename":"User","login":"writer"}}`)}},
		"no comments":         {pages: []string{`{"issueOrPullRequest":{}}`}},
		"no issue":            {pages: []string{`{}`}},
	} {
		if got, err := fakeGitHub(t, hub.ServeHTTP).Replies(context.Background(), 7, 10); err == nil {
			t.Errorf("%s: replies = %+v", name, got)
		}
	}
}

func TestAnIssueThatIsGoneHasNoReplies(t *testing.T) {
	hub := &graphHub{raw: `{"data":{"repository":{"issueOrPullRequest":null}},"errors":[{"type":"NOT_FOUND","path":["repository","issueOrPullRequest"],"message":"gone"}]}`}
	if got, err := fakeGitHub(t, hub.ServeHTTP).Replies(context.Background(), 7, 10); err != nil || len(got) != 0 {
		t.Errorf("replies = %+v, err = %v", got, err)
	}
}

// Anybody can write long comments, and add the mark to an older one once it is public.
func TestACommentIsFoundAmongThoseOfOthers(t *testing.T) {
	copied := "old, and edited: <!-- agent-orchestrator:a -->"
	comments := append([]string{copied}, slices.Repeat([]string{strings.Repeat("x", 60_000)}, 25)...)
	tracker := &issueTracker{issues: []string{"x"}, comments: map[int][]string{1: append(comments, "<!-- agent-orchestrator:a -->")}, old: 1}
	again := question("a")
	again.Again = true

	id, err := fakeGitHub(t, tracker.ServeHTTP).Comment(context.Background(), again)

	if err != nil || id != 27 || len(tracker.comments[1]) != 27 {
		t.Errorf("id = %d, err = %v, %d comments", id, err, len(tracker.comments[1]))
	}
}

// Many strangers must not use up the token's requests, round after round.
func TestStrangersAreNotLookedUpEachTime(t *testing.T) {
	hub := &graphHub{permissions: map[string]string{}, pages: []string{commentsPage("", commentJSON(11, "User", "stranger"), commentJSON(12, "User", "other"))}}
	host := fakeGitHub(t, hub.ServeHTTP)
	look := func() {
		t.Helper()
		if got, err := host.Replies(context.Background(), 7, 10); err != nil || len(got) != 0 {
			t.Fatalf("replies = %+v, err = %v", got, err)
		}
	}
	look()
	look()
	if len(hub.lookedUp) != 2 {
		t.Errorf("looked up %q", hub.lookedUp)
	}
	// They may be let in later.
	for login := range host.strangers {
		host.strangers[login] = time.Now().Add(-strangerFor)
	}
	look()
	if len(hub.lookedUp) != 4 {
		t.Errorf("looked up %q", hub.lookedUp)
	}
}
