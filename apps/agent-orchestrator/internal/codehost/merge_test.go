package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const sha = "1111111111111111111111111111111111111111"

// mergeForge answers by path, and records what was sent.
type mergeForge struct {
	answers map[string]string
	status  map[string]int
	sent    map[string]string
}

func newMergeForge(t *testing.T, answers map[string]string) (*GitHub, *mergeForge) {
	t.Helper()
	forge := &mergeForge{answers: answers, status: map[string]int{}, sent: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/repos/o/r")
		body, _ := io.ReadAll(r.Body)
		forge.sent[key] = string(body)
		answer, ok := forge.answers[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if code := forge.status[key]; code != 0 {
			w.WriteHeader(code)
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	host := NewGitHub("o/r", "token")
	host.APIURL = server.URL
	return host, forge
}

func pullAnswer(changed string) string {
	return `{"node_id":"PR_1","state":"open","merged":false,"draft":true,"mergeable":true,"mergeable_state":"blocked",
		"head":{"sha":"` + sha + `","repo":{"full_name":"o/r"}},"base":{"ref":"main"},"changed_files":` + changed + `,"additions":3,"deletions":2}`
}

func TestAPullRequestIsReadWithItsSize(t *testing.T) {
	host, _ := newMergeForge(t, map[string]string{
		"GET /pulls/7":       pullAnswer("2"),
		"GET /pulls/7/files": `[{"filename":"a","changes":5,"patch":"@@"},{"filename":"b.png","changes":0}]`,
	})

	got, err := host.PullState(context.Background(), 7)

	if err != nil {
		t.Fatal(err)
	}
	if !got.Open || !got.Draft || got.Head != sha || got.Base != "main" || got.State != "blocked" || got.Mergeable == nil || !*got.Mergeable {
		t.Errorf("state = %+v", got)
	}
	// b.png has no text to read.
	if got.Files != 2 || got.Lines != 5 || !got.Unreadable {
		t.Errorf("size = %+v", got)
	}
}

func TestAForksPullRequestIsNotTakenForOurs(t *testing.T) {
	host, _ := newMergeForge(t, map[string]string{
		"GET /pulls/7":       strings.Replace(pullAnswer("1"), "o/r", "x/r", 1),
		"GET /pulls/7/files": `[{"filename":"a","changes":1,"patch":"@@"}]`,
	})

	got, err := host.PullState(context.Background(), 7)

	if err != nil || got.Open {
		t.Errorf("state = %+v, err = %v", got, err)
	}
}

func TestMergeNamesTheCommitItIsFor(t *testing.T) {
	host, forge := newMergeForge(t, map[string]string{"PUT /pulls/7/merge": `{"sha":"abc","merged":true}`})

	got, err := host.Merge(context.Background(), 7, sha, "title (#7)", "Signed-off-by: a <b@c>")

	if err != nil || got != "abc" {
		t.Fatalf("commit = %q, err = %v", got, err)
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(forge.sent["PUT /pulls/7/merge"]), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["sha"] != sha || sent["merge_method"] != "squash" || sent["commit_title"] != "title (#7)" || sent["commit_message"] != "Signed-off-by: a <b@c>" {
		t.Errorf("sent = %v", sent)
	}
}

func TestARefusedMergeIsNoFailure(t *testing.T) {
	for code, want := range map[int]error{http.StatusConflict: ErrHeadMoved, http.StatusMethodNotAllowed: ErrMergeRefused} {
		host, forge := newMergeForge(t, map[string]string{"PUT /pulls/7/merge": `{"message":"no"}`})
		forge.status["PUT /pulls/7/merge"] = code

		_, err := host.Merge(context.Background(), 7, sha, "t", "")

		if !errors.Is(err, want) {
			t.Errorf("%d: err = %v, want %v", code, err, want)
		}
	}
}

func TestMergeRulesSayWhetherChecksHoldForTheApplication(t *testing.T) {
	required := `{"type":"required_status_checks","ruleset_id":5,"parameters":{"required_status_checks":[{"context":"test"}]}}`
	for name, c := range map[string]struct {
		rules, ruleset string
		want           MergeRules
	}{
		"no rules":             {`[]`, "", MergeRules{}},
		"no required checks":   {`[{"type":"deletion","ruleset_id":5}]`, "", MergeRules{}},
		"an empty list":        {`[{"type":"required_status_checks","ruleset_id":5,"parameters":{"required_status_checks":[]}}]`, "", MergeRules{}},
		"they hold":            {`[` + required + `]`, `{"current_user_can_bypass":"never"}`, MergeRules{RequiredChecks: true}},
		"they can be got by":   {`[` + required + `]`, `{"current_user_can_bypass":"always"}`, MergeRules{RequiredChecks: true, Bypass: true}},
		"it is not told":       {`[` + required + `]`, `{}`, MergeRules{RequiredChecks: true, Bypass: true}},
		"only by pull request": {`[` + required + `]`, `{"current_user_can_bypass":"pull_requests_only"}`, MergeRules{RequiredChecks: true, Bypass: true}},
	} {
		t.Run(name, func(t *testing.T) {
			host, _ := newMergeForge(t, map[string]string{"GET /rules/branches/main": c.rules, "GET /rulesets/5": c.ruleset})

			got, err := host.MergeRules(context.Background(), "main")

			if err != nil || got != c.want {
				t.Errorf("rules = %+v, err = %v, want %+v", got, err, c.want)
			}
		})
	}
}

func TestACommitIsReadWithItsParents(t *testing.T) {
	host, _ := newMergeForge(t, map[string]string{
		"GET /commits/main": `{"sha":"` + sha + `","parents":[{"sha":"p"}],"commit":{"committer":{"date":"2026-12-28T03:38:28Z"}}}`,
	})

	got, err := host.Commit(context.Background(), "main")

	if err != nil || got.SHA != sha || len(got.Parents) != 1 || got.Parents[0] != "p" || got.Time.IsZero() {
		t.Errorf("commit = %+v, err = %v", got, err)
	}
}

func TestADraftIsLiftedAndPutBack(t *testing.T) {
	for draft, mutation := range map[bool]string{false: "markPullRequestReadyForReview", true: "convertPullRequestToDraft"} {
		host, forge := newMergeForge(t, map[string]string{"POST /graphql": `{"data":{}}`})

		if err := host.SetDraft(context.Background(), "PR_1", draft); err != nil {
			t.Fatal(err)
		}

		if sent := forge.sent["POST /graphql"]; !strings.Contains(sent, mutation) || !strings.Contains(sent, "PR_1") {
			t.Errorf("sent = %s", sent)
		}
	}
}

func TestADraftThatCannotBeLiftedIsAnError(t *testing.T) {
	host, _ := newMergeForge(t, map[string]string{"POST /graphql": `{"data":{},"errors":[{"type":"FORBIDDEN","message":"no"}]}`})

	if err := host.SetDraft(context.Background(), "PR_1", false); err == nil {
		t.Error("no error")
	}
}

func TestOnlyPushesToTheBranchSayHowItsCIIs(t *testing.T) {
	run := func(id, workflow int, name, event, branch, conclusion string) string {
		return fmt.Sprintf(`{"id":%d,"workflow_id":%d,"name":%q,"event":%q,"head_branch":%q,"head_sha":%q,"status":"completed","conclusion":%q}`,
			id, workflow, name, event, branch, sha, conclusion)
	}
	host, _ := newMergeForge(t, map[string]string{"GET /actions/runs": `{"total_count":3,"workflow_runs":[` + strings.Join([]string{
		run(1, 1, "Test", "push", "main", "success"),
		run(2, 2, "Nightly", "schedule", "main", "failure"),
		run(3, 3, "Other", "push", "release", "failure"),
	}, ",") + `]}`})

	got, err := host.BranchCI(context.Background(), sha, "main")

	if err != nil || got.State != CIPassed || !slices.Equal(got.Passed, []string{"Test"}) {
		t.Errorf("report = %+v, err = %v", got, err)
	}
}

func TestAMissingPermissionIsToldFromOtherRefusals(t *testing.T) {
	host, forge := newMergeForge(t, map[string]string{"PUT /pulls/7/merge": `{"message":"Resource not accessible"}`})
	forge.status["PUT /pulls/7/merge"] = http.StatusForbidden

	_, err := host.Merge(context.Background(), 7, sha, "t", "m")

	if !errors.Is(err, ErrForbidden) {
		t.Errorf("err = %v", err)
	}
	forge.answers["PUT /pulls/7/merge"] = `{"message":"API rate limit exceeded"}`
	if _, err := host.Merge(context.Background(), 7, sha, "t", "m"); errors.Is(err, ErrForbidden) {
		t.Errorf("a rate limit: err = %v", err)
	}
}

func TestARulesetThatCanBeGotByCountsAlsoWithoutChecks(t *testing.T) {
	host, _ := newMergeForge(t, map[string]string{
		"GET /rules/branches/main": `[{"type":"required_status_checks","ruleset_id":1,"parameters":{"required_status_checks":[{"context":"t"}]}},
			{"type":"pull_request","ruleset_id":2}]`,
		"GET /rulesets/1": `{"current_user_can_bypass":"never"}`,
		"GET /rulesets/2": `{"current_user_can_bypass":"always"}`,
	})

	got, err := host.MergeRules(context.Background(), "main")

	if err != nil || !got.RequiredChecks || !got.Bypass {
		t.Errorf("rules = %+v, err = %v", got, err)
	}
}

func TestAMergeByTheApplicationIsToldFromAPersons(t *testing.T) {
	merged := func(login string) string {
		return `{"state":"closed","merged":true,"merge_commit_sha":"m","merged_by":{"login":"` + login + `"},"head":{"sha":"` + sha +
			`","repo":{"full_name":"o/r"}},"base":{"ref":"main"}}`
	}
	for login, want := range map[string]bool{"me": true, "somebody": false} {
		host, _ := newMergeForge(t, map[string]string{"GET /pulls/7": merged(login), "GET /user": `{"login":"me"}`})

		got, err := host.PullState(context.Background(), 7)

		if err != nil || got.MergedByOwn != want {
			t.Errorf("%s: state = %+v, err = %v", login, got, err)
		}
	}
}
