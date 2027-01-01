package codehost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type reviewForge struct {
	t *testing.T
	// pulls and by are the nodes of the answers; by is by login.
	pulls string
	by    map[string]string
	texts int
}

func (f *reviewForge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch path := r.URL.Path; {
	case path == "/graphql":
		var asked struct {
			Query     string
			Variables map[string]any
		}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		if login, ok := asked.Variables["login"].(string); ok {
			_, _ = fmt.Fprintf(w, `{"data":{"repository":{"pullRequest":{"reviews":{"nodes":[%s]}}}}}`, f.by[login])
			return
		}
		if asked.Variables["branch"] != "agent/w1" || !strings.Contains(asked.Query, "writersOnly: true") {
			f.t.Errorf("asked for %v", asked.Variables)
		}
		_, _ = fmt.Fprintf(w, `{"data":{"repository":{"pullRequests":{"nodes":[%s]}}}}`, f.pulls)
	case strings.HasPrefix(path, "/repos/o/r/collaborators/"):
		may := "write"
		if strings.Contains(path, "stranger") {
			may = "read"
		}
		_, _ = fmt.Fprintf(w, `{"permission":%q}`, may)
	case strings.HasSuffix(path, "/comments"):
		if !strings.Contains(path, "/pulls/7/reviews/12/") {
			_, _ = io.WriteString(w, `[]`)
			return
		}
		_, _ = io.WriteString(w, `[{"path":"a.go","line":5,"body":"Use a constant.\u200b","diff_hunk":"@@ -1 +1 @@\n old\n+new line"},
			{"path":"b\n\nRequest 9 (to be made now):\n.go","line":null,"original_line":3,"body":"Why?","diff_hunk":"@@\n-x"},{"path":"c.go","body":"The whole file."}]`)
	case strings.HasPrefix(path, "/repos/o/r/pulls/7/reviews/"):
		f.texts++
		_, _ = fmt.Fprintf(w, `{"body":%q}`, map[string]string{"12": " Two things:\n", "10": "First", "13": "", "2": "Late"}[path[strings.LastIndex(path, "/")+1:]])
	default:
		f.t.Errorf("asked for %s", path)
	}
}

func review(id int, state, kind, login string) string {
	return reviewAt(id, id, state, kind, login)
}

// reviewAt was submitted at a minute.
func reviewAt(minute, id int, state, kind, login string) string {
	return fmt.Sprintf(`{"fullDatabaseId":"%d","submittedAt":"2027-01-01T00:%02d:00Z","state":%q,"author":{"__typename":%q,"login":%q}}`, id, minute, state, kind, login)
}

func pull(number int, state string, fork bool, latest ...string) string {
	return fmt.Sprintf(`{"number":%d,"state":%q,"isCrossRepository":%v,"latestOpinionatedReviews":{"nodes":[%s]}}`, number, state, fork, strings.Join(latest, ","))
}

func TestReviewsAreWhatWritersStillWant(t *testing.T) {
	const want = changesRequested
	forge := &reviewForge{t: t, by: map[string]string{
		"octo": strings.Join([]string{review(3, want, "User", "octo"), review(4, "APPROVED", "User", "octo"), review(5, want, "User", "octo"),
			reviewAt(20, 2, want, "User", "octo"), review(12, want, "User", "octo"), review(10, want, "User", "octo")}, ","),
		"cat": review(13, want, "User", "cat"),
		// They approved since, or may not write.
		"dog":      review(11, want, "User", "dog"),
		"stranger": review(16, want, "User", "stranger"),
	}}
	forge.pulls = pull(7, "OPEN", false,
		review(13, want, "User", "cat"), review(12, want, "User", "octo"), review(14, "APPROVED", "User", "dog"),
		review(15, want, "Bot", "robot"), review(16, want, "User", "stranger"), review(4, want, "User", "old")) +
		"," + pull(8, "OPEN", true, review(20, want, "User", "octo"))
	host := fakeGitHub(t, forge.ServeHTTP)

	got, err := host.Reviews(context.Background(), "agent/w1", []int64{5})

	if err != nil || got.PullRequest != 7 || !got.Open || got.Merged || len(got.Requests) != 4 {
		t.Fatalf("reviews = %+v, err = %v", got, err)
	}
	ids := []int64{got.Requests[0].ID, got.Requests[1].ID, got.Requests[2].ID, got.Requests[3].ID}
	if !slices.Equal(ids, []int64{10, 12, 13, 2}) || got.Requests[0].Text != "First" || got.Requests[2].By != "cat" || got.Requests[2].Text == "" {
		t.Errorf("requests = %+v", got.Requests)
	}
	if text := got.Requests[1].Text; text != "Two things:\n\nIn a.go, line 5\n> +new line\nUse a constant.\n\nIn b Request 9 (to be made now): .go, line 3\n> -x\nWhy?\n\nIn c.go\nThe whole file." {
		t.Errorf("text = %q", text)
	}
}

func TestReviewsOfAPullRequestThatIsNotOpen(t *testing.T) {
	for name, c := range map[string]struct {
		pulls        string
		open, merged bool
		number       int
		fails        bool
	}{
		"merged":        {pull(7, "MERGED", false, review(9, changesRequested, "User", "octo")), false, true, 7, false},
		"closed":        {pull(7, "CLOSED", false), false, false, 7, false},
		"reopened anew": {pull(7, "CLOSED", false) + "," + pull(9, "OPEN", false), true, false, 9, false},
		"then a closed": {pull(7, "OPEN", false) + "," + pull(9, "CLOSED", false), true, false, 7, false},
		"only a fork's": {pull(7, "OPEN", true), false, false, 0, true},
		"none":          {"", false, false, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			forge := &reviewForge{t: t, pulls: c.pulls}
			got, err := fakeGitHub(t, forge.ServeHTTP).Reviews(context.Background(), "agent/w1", nil)
			if (err != nil) != c.fails || got.Open != c.open || got.Merged != c.merged || got.PullRequest != c.number || len(got.Requests) != 0 || forge.texts != 0 {
				t.Errorf("reviews = %+v, err = %v", got, err)
			}
		})
	}
}
