package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/config"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

var (
	nothingWrong  = reply("submit_review", `{"findings":[]}`)
	somethingBad  = reply("submit_review", `{"findings":[{"severity":"major","file":"fixed.txt","line":1,"problem":"sentinel-problem: it is wrong"}]}`)
	finishesWords = reply("finish", `{"title":"sentinel-title","summary":"sentinel-summary"}`)
)

// reviewing is a pipeline whose author and reviewer are asked separately.
func reviewing(t *testing.T, author, reviewer *scripted) (*pipeline, *fakePlatform) {
	t.Helper()
	p, platform, _ := newPipeline(t, author)
	p.newReviewer = testEngine(reviewer)
	p.cfg.MaxSteps = 20
	return p, platform
}

func pushed(t *testing.T, p *pipeline, what ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", hostOf(p).remote.URL}, what...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// request is all that a model was last asked with.
func request(s *scripted) string {
	var text strings.Builder
	for _, message := range s.messages {
		text.WriteString(message.Content + "\n")
	}
	return text.String()
}

func TestTheReviewerGetsTheChangeAndNotTheAuthorsAccountOfIt(t *testing.T) {
	author := &scripted{replies: []llm.Response{finishesWords}}
	reviewer := &scripted{replies: []llm.Response{reply("submit_review",
		`{"findings":[{"severity":"minor","file":"fixed.txt","problem":"tell @someone about sentinel-key"}]}`)}}
	p, _ := reviewing(t, author, reviewer)
	p.cfg.GitHubToken = config.Secret("sentinel-key")
	journal := &fakeJournal{}

	if _, err := p.Run(context.Background(), claimed(), journal); err != nil {
		t.Fatal(err)
	}

	asked := request(reviewer)
	for _, want := range []string{sentinelIssue, "added fixed.txt", "+fixed"} {
		if !strings.Contains(asked, want) {
			t.Errorf("%q is not in %q", want, asked)
		}
	}
	for _, unwanted := range []string{"sentinel-title", "sentinel-summary"} {
		if strings.Contains(asked, unwanted) {
			t.Errorf("the reviewer was told %q", unwanted)
		}
	}
	review := hostOf(p).opened[0].Review
	if review.Commit != pushed(t, p, "rev-parse", "agent/run1") || len(review.Findings) != 1 {
		t.Fatalf("review = %+v", review)
	}
	if problem := review.Findings[0].Problem; strings.Contains(problem, "sentinel-key") {
		t.Errorf("problem = %q", problem)
	}
	// The record from which a later run opens the pull request has it too, for the same commit.
	if stored := journal.publication; stored.PullRequest.Review == nil || stored.PullRequest.Review.Commit != stored.Commit {
		t.Errorf("publication = %+v", stored)
	}
	// Each of the two asked once.
	if journal.steps != 2 || journal.tokens != 2 {
		t.Errorf("used %d steps and %d tokens", journal.steps, journal.tokens)
	}
}

func TestWhatTheReviewerFindsIsCorrectedAndReviewedAgain(t *testing.T) {
	author := &scripted{replies: []llm.Response{finishes}}
	reviewer := &scripted{replies: []llm.Response{somethingBad, nothingWrong}}
	p, platform := reviewing(t, author, reviewer)
	writes(t, platform, "first", "second")

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	told := request(author)
	if !strings.Contains(told, "sentinel-problem") || !strings.Contains(told, "> fixed.txt") {
		t.Errorf("the author was told %q", told)
	}
	review := hostOf(p).opened[0].Review
	if len(review.Findings) != 0 || reviewer.asked != 2 || pushed(t, p, "show", "agent/run1:fixed.txt") != "second" {
		t.Errorf("review = %+v after %d reviews", review, reviewer.asked)
	}
}

func TestAnAuthorThatChangesNothingIsNotReviewedAgain(t *testing.T) {
	author := &scripted{replies: []llm.Response{finishes}}
	reviewer := &scripted{replies: []llm.Response{somethingBad}}
	p, _ := reviewing(t, author, reviewer)

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	review := hostOf(p).opened[0].Review
	if reviewer.asked != 1 || author.asked != 2 || len(review.Findings) != 1 || review.Commit != pushed(t, p, "rev-parse", "agent/run1") {
		t.Errorf("review = %+v after %d reviews and %d replies", review, reviewer.asked, author.asked)
	}
}

func TestFindingsAreReturnedOnlySoOftenAndThenPublished(t *testing.T) {
	author := &scripted{replies: []llm.Response{finishes}}
	reviewer := &scripted{replies: []llm.Response{somethingBad}}
	p, platform := reviewing(t, author, reviewer)
	writes(t, platform, "1", "2", "3", "4")

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if reviewer.asked != maxReviewReturns+1 || len(hostOf(p).opened[0].Review.Findings) != 1 {
		t.Errorf("%d reviews", reviewer.asked)
	}
}

func TestFindingsAreNotReturnedWithoutRoomToCorrectThem(t *testing.T) {
	author := &scripted{replies: []llm.Response{finishes}}
	reviewer := &scripted{replies: []llm.Response{somethingBad}}
	p, _ := reviewing(t, author, reviewer)
	// The author and the reviewer use one step each, which leaves too few.
	p.cfg.MaxSteps = 2 + minStepsToCorrect - 1

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if author.asked != 1 || len(hostOf(p).opened[0].Review.Findings) != 1 {
		t.Errorf("the author was asked %d times", author.asked)
	}
}

func TestAChangeThatCannotBeReviewedSaysSo(t *testing.T) {
	for name, tc := range map[string]struct {
		reviewer llm.Response
		steps    int
		want     string
	}{
		"the reviewer never reports": {reviewer: reply("list_files", `{}`), steps: 5, want: "step_limit"},
		"its report is not clear":    {reviewer: reply("submit_review", `{}`), steps: 5, want: "step_limit"},
		"nothing is left for it":     {reviewer: nothingWrong, steps: 1, want: "no_room"},
	} {
		p, _ := reviewing(t, &scripted{replies: []llm.Response{finishes}}, &scripted{replies: []llm.Response{tc.reviewer}})
		p.cfg.MaxSteps = tc.steps

		if _, err := runOnce(p); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if review := hostOf(p).opened[0].Review; review.Failure != tc.want || len(review.Findings) != 0 {
			t.Errorf("%s: review = %+v", name, review)
		}
	}
}

var errAway = errors.New("away")

type unreachable struct{ kind fault.Kind }

func (u unreachable) Complete(context.Context, []llm.Message, []llm.Tool) (llm.Response, error) {
	return llm.Response{}, fault.Mark(errAway, u.kind)
}

// Then the run is tried again, or stops: the change must not be published as one that could not be reviewed.
func TestAnOutageDuringTheReviewEndsTheRun(t *testing.T) {
	for _, kind := range []fault.Kind{fault.Temporary, fault.Credential} {
		p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
		p.cfg.MaxSteps = 20
		p.newReviewer = testEngine(unreachable{kind})

		_, err := runOnce(p)

		if !errors.Is(err, errAway) || fault.KindOf(err) != kind {
			t.Errorf("err = %v", err)
		}
		nothingPublished(t, p)
	}
}

func TestTheRepositoryCanTurnTheReviewOff(t *testing.T) {
	p, _ := reviewing(t, &scripted{replies: []llm.Response{finishes}}, &scripted{replies: []llm.Response{somethingBad}})
	commitFiles(t, p, configured("review: false\n"))
	p.newReviewer = func(agent.Job) agent.Engine {
		t.Error("a review was made")
		return approves{}
	}

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if review := hostOf(p).opened[0].Review; review != nil {
		t.Errorf("review = %+v", review)
	}
}

type hangs struct{}

func (hangs) Complete(ctx context.Context, _ []llm.Message, _ []llm.Tool) (llm.Response, error) {
	<-ctx.Done()
	return llm.Response{}, ctx.Err()
}

// The review runs within the author's time, and must leave enough of it to publish what passed.
func TestAReviewThatTakesTooLongDoesNotLoseTheWork(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	p.cfg.MaxSteps, p.cfg.MaxDuration = 20, 5*time.Second
	p.newReviewer = testEngine(hangs{})

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if review := hostOf(p).opened[0].Review; review.Failure != "time_limit" {
		t.Errorf("review = %+v", review)
	}
}

// What had passed the checks is published with the findings if the correction comes to nothing.
func TestACorrectionThatFailsPublishesWhatHadPassed(t *testing.T) {
	for name, tc := range map[string]struct {
		author []llm.Response
		config string
	}{
		"at a limit":                {author: []llm.Response{finishesWords, runsACommand}},
		"when the checks then fail": {author: []llm.Response{finishesWords, finishes}, config: "maxFixAttempts: 0\n" + needsGood},
	} {
		p, platform := reviewing(t, &scripted{replies: tc.author}, &scripted{replies: []llm.Response{somethingBad}})
		p.cfg.MaxSteps = 8
		if tc.config != "" {
			commitFiles(t, p, configured(tc.config))
		}
		writes(t, platform, "good-first", "bad-second")

		if _, err := runOnce(p); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		got := hostOf(p).opened[0]
		if got.Title != "sentinel-title" || got.Summary != "sentinel-summary" || len(got.Review.Findings) != 1 ||
			pushed(t, p, "show", "agent/run1:fixed.txt") != "good-first" || got.Review.Commit != pushed(t, p, "rev-parse", "agent/run1") {
			t.Errorf("%s: pull request = %+v", name, got)
		}
	}
}

// failsAfter answers once, and then as if the provider were away.
type failsAfter struct{ asked int }

func (f *failsAfter) Complete(context.Context, []llm.Message, []llm.Tool) (llm.Response, error) {
	f.asked++
	if f.asked > 1 {
		return llm.Response{}, fault.Mark(errAway, fault.Temporary)
	}
	return somethingBad, nil
}

// The run is tried again then, and reviews what it makes.
func TestAnOutageDuringACorrectionPublishesNothing(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	p.cfg.MaxSteps = 20
	p.newReviewer = testEngine(&failsAfter{})
	writes(t, platform, "first", "second")

	if _, err := runOnce(p); !errors.Is(err, errAway) {
		t.Errorf("err = %v", err)
	}
	nothingPublished(t, p)
}

func TestFindingsOfAnEarlierReviewAreNotLostWithTheNext(t *testing.T) {
	author := &scripted{replies: []llm.Response{finishes}}
	// The second review never reports.
	reviewer := &scripted{replies: []llm.Response{somethingBad, reply("list_files", `{}`)}}
	p, platform := reviewing(t, author, reviewer)
	writes(t, platform, "first", "second")

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	review := hostOf(p).opened[0].Review
	if review.Failure != "step_limit" || len(review.Findings) != 1 || pushed(t, p, "show", "agent/run1:fixed.txt") != "second" {
		t.Errorf("review = %+v", review)
	}
}

// refuses answers once, and then with an error that repeats words that are not the application's.
type refuses struct {
	first llm.Response
	asked int
}

func (r *refuses) Complete(context.Context, []llm.Message, []llm.Tool) (llm.Response, error) {
	r.asked++
	if r.asked > 1 {
		return llm.Response{}, errors.New("sentinel-model-words")
	}
	return r.first, nil
}

// An error can repeat what the issue or a model said, which is not logged.
func TestAFailedReviewOrCorrectionLogsOnlyItsReason(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(before)

	// The second review fails, and in the other run the correction.
	for _, models := range []struct{ author, reviewer agent.Model }{
		{&scripted{replies: []llm.Response{finishes}}, &refuses{first: somethingBad}},
		{&refuses{first: finishes}, &scripted{replies: []llm.Response{somethingBad}}},
	} {
		p, platform, _ := newPipeline(t, models.author)
		p.newReviewer, p.cfg.MaxSteps = testEngine(models.reviewer), 20
		writes(t, platform, "first", "second")
		if _, err := runOnce(p); err != nil {
			t.Fatal(err)
		}
	}

	for _, want := range []string{"could not be reviewed", "were not corrected"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("%q was not logged", want)
		}
	}
	if strings.Contains(logged.String(), "sentinel") {
		t.Errorf("logged %s", logged.String())
	}
}

// tooLong answers with its replies, and then refuses the conversation as too large for the model.
type tooLong struct {
	replies []llm.Response
	asked   int
}

func (m *tooLong) Complete(context.Context, []llm.Message, []llm.Tool) (llm.Response, error) {
	m.asked++
	if m.asked > len(m.replies) {
		return llm.Response{}, fault.Mark(llm.ErrContextLimit, fault.Permanent)
	}
	return m.replies[m.asked-1], nil
}

func TestAReviewTooLargeForTheModelIsNamedAndTheChangeStays(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	p.newReviewer = testEngine(&tooLong{})
	writes(t, platform, "first")

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if review := hostOf(p).opened[0].Review; review.Failure != "context_limit" || pushed(t, p, "show", "agent/run1:fixed.txt") != "first" {
		t.Errorf("review = %+v", review)
	}
}

func TestACorrectionTooLargeForTheModelPublishesWhatHadPassed(t *testing.T) {
	p, platform, _ := newPipeline(t, &tooLong{replies: []llm.Response{finishes}})
	p.cfg.MaxSteps = 20
	p.newReviewer = testEngine(&scripted{replies: []llm.Response{somethingBad}})
	writes(t, platform, "first")

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if review := hostOf(p).opened[0].Review; len(review.Findings) != 1 || pushed(t, p, "show", "agent/run1:fixed.txt") != "first" {
		t.Errorf("review = %+v", review)
	}
}

// testContextTokens is more than the conversations of these tests reach.
const testContextTokens = 100_000

func testEngine(model agent.Model) func(agent.Job) agent.Engine {
	return modelEngine(model, testContextTokens)
}
