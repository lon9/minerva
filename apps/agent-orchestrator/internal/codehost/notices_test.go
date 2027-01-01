package codehost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

// issueTracker is the part of GitHub that notices need.
type issueTracker struct {
	// issues and comments are bodies; an issue's number is its index and 1.
	issues   []string
	comments map[int][]string
	requests []string
	// answer, if it returns a status, refuses the request. If kept, the request has an effect anyway.
	answer func(method, path string) (status int, kept bool)
	// old is how many of the comments were written long ago.
	old int
}

func (tr *issueTracker) created(comment int) string {
	if comment < tr.old {
		return "2025-01-01T00:00:00Z"
	}
	return "2026-01-02T03:04:05Z"
}

func (tr *issueTracker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/repos/o/r")
	tr.requests = append(tr.requests, r.Method+" "+path)
	status, kept := 0, true
	if tr.answer != nil {
		if status, kept = tr.answer(r.Method, path); status == 0 {
			kept = true
		}
	}
	var sent struct{ Title, Body string }
	_ = json.NewDecoder(r.Body).Decode(&sent)
	var number int
	_, _ = fmt.Sscanf(path, "/issues/%d/comments", &number)
	var result any
	code := http.StatusOK
	switch {
	case number > len(tr.issues):
		status = http.StatusNotFound
	case r.Method == http.MethodPost && kept:
		code = http.StatusCreated
		if number == 0 {
			tr.issues = append(tr.issues, sent.Body)
			result = map[string]any{"number": len(tr.issues)}
			break
		}
		if tr.comments == nil {
			tr.comments = map[int][]string{}
		}
		tr.comments[number] = append(tr.comments[number], sent.Body)
		result = map[string]any{"id": len(tr.comments[number])}
	case number == 0:
		listed := []any{map[string]any{"number": 99, "body": nil, "pull_request": map[string]any{}}}
		for i, body := range tr.issues {
			listed = append([]any{map[string]any{"number": i + 1, "body": body}}, listed...)
		}
		result = listed
	default:
		listed := []any{}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		for i, body := range tr.comments[number] {
			if i/size == max(page, 1)-1 {
				listed = append(listed, map[string]any{"id": i + 1, "body": body, "created_at": tr.created(i)})
			}
		}
		result = listed
	}
	if status != 0 {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message":"refused"}`))
		return
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(result)
}

func notice(id string) Notice {
	return Notice{ID: id, ThreadID: "thread", Text: "New work is stopped.", Time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func TestTheFirstNoticeOpensAnIssueAndTheNextOnesUseIt(t *testing.T) {
	tracker := &issueTracker{issues: []string{"somebody else's"}}
	host := fakeGitHub(t, tracker.ServeHTTP)

	thread, err := host.Notify(context.Background(), notice("a"))
	if err != nil || thread != 2 {
		t.Fatalf("thread = %d, err = %v", thread, err)
	}
	second := notice("b")
	second.Thread = thread
	if thread, err = host.Notify(context.Background(), second); err != nil || thread != 2 {
		t.Fatalf("thread = %d, err = %v", thread, err)
	}

	if len(tracker.issues) != 2 || len(tracker.comments[2]) != 2 {
		t.Fatalf("issues = %q, comments = %v", tracker.issues, tracker.comments)
	}
	if got := tracker.comments[2][0]; !strings.HasPrefix(got, "New work is stopped.") || !strings.Contains(got, "<!-- agent-orchestrator:a -->") {
		t.Errorf("comment = %q", got)
	}
}

func TestANoticeWhoseAnswerWasLostIsNotRepeated(t *testing.T) {
	for _, lost := range []string{"/issues", "/issues/1/comments"} {
		tracker := &issueTracker{answer: func(method, path string) (int, bool) {
			if method == http.MethodPost && path == lost {
				return http.StatusBadGateway, true
			}
			return 0, true
		}}
		host := fakeGitHub(t, tracker.ServeHTTP)
		// The thread is told as soon as it is known.
		first, err := host.Notify(context.Background(), notice("a"))
		if fault.KindOf(err) != fault.Temporary || (first == 1) != (lost != "/issues") {
			t.Fatalf("%s: thread = %d, err = %v", lost, first, err)
		}
		tracker.answer = nil
		second := notice("a")
		second.Again = true

		thread, err := host.Notify(context.Background(), second)

		if err != nil || thread != 1 || len(tracker.issues) != 1 || len(tracker.comments[1]) != 1 {
			t.Errorf("%s: thread = %d, err = %v, issues = %q, comments = %v", lost, thread, err, tracker.issues, tracker.comments)
		}
	}
}

func TestANoticeThatDidNotArriveIsSentAgain(t *testing.T) {
	tracker := &issueTracker{issues: []string{"<!-- agent-orchestrator:thread -->"}, comments: map[int][]string{1: {"another"}}}
	host := fakeGitHub(t, tracker.ServeHTTP)
	again := notice("a")
	again.Thread, again.Again = 1, true

	if _, err := host.Notify(context.Background(), again); err != nil || len(tracker.comments[1]) != 2 {
		t.Errorf("err = %v, comments = %v", err, tracker.comments)
	}
}

func TestADeletedIssueIsReplaced(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone, http.StatusMovedPermanently} {
		tracker := &issueTracker{issues: []string{"moved away", "a copy: <!-- agent-orchestrator:thread -->"}, answer: func(_, path string) (int, bool) {
			if path == "/issues/1/comments" {
				return status, false
			}
			return 0, true
		}}
		host := fakeGitHub(t, tracker.ServeHTTP)
		sent := notice("a")
		sent.Thread = 1

		if thread, err := host.Notify(context.Background(), sent); err != nil || thread != 3 || len(tracker.comments[3]) != 1 {
			t.Errorf("%d: thread = %d, err = %v, comments = %v", status, thread, err, tracker.comments)
		}
	}
}

func TestANoticeThatMayNotBeWrittenFails(t *testing.T) {
	tracker := &issueTracker{issues: []string{"x"}, answer: func(string, string) (int, bool) { return http.StatusForbidden, false }}
	host := fakeGitHub(t, tracker.ServeHTTP)
	sent := notice("a")
	sent.Thread = 1

	if _, err := host.Notify(context.Background(), sent); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("err = %v", err)
	}
	if len(tracker.requests) != 1 {
		t.Errorf("requests = %q", tracker.requests)
	}
}

// GitHub returns whole texts, and an answer is only read up to a limit. What was written just before is
// at its beginning.
func TestTheIssueIsFoundBeforeLongOnes(t *testing.T) {
	long := strings.Repeat("x", maxResponseBytes/2)
	tracker := &issueTracker{issues: []string{long, long, long, "<!-- agent-orchestrator:thread -->"}}
	host := fakeGitHub(t, tracker.ServeHTTP)

	if thread, err := host.Notify(context.Background(), notice("a")); err != nil || thread != 4 {
		t.Errorf("thread = %d, err = %v", thread, err)
	}
}

func TestAnAnswerThatIsNoListIsAnError(t *testing.T) {
	host := fakeGitHub(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) })

	if _, err := host.Notify(context.Background(), notice("a")); err == nil {
		t.Error("the answer was accepted")
	}
}
