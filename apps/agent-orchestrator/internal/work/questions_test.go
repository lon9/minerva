package work

import (
	"context"
	"slices"
	"testing"
	"time"
)

func noRun(context.Context, Claim, Journal) (string, error) { return "", nil }

func TestAQuestionHasTheWorkWait(t *testing.T) {
	store := &fakeStore{issues: []string{"issue"}}
	start(t, store, runner{run: noRun, question: &Question{Text: "A or secret?", Progress: "saw\x00 secret", Commit: "c1"}}, Options{})
	waitFor(t, "the end of the run", func() bool { return len(store.ended()) > 0 })

	got := store.ended()[0]
	if got.State != StateWaiting || got.Delay != answerWithin || got.FailureCode != "" ||
		*got.Question != (Question{Text: "A or [redacted]?", Progress: "saw [redacted]", Commit: "c1"}) {
		t.Errorf("ending = %+v, question = %+v", got, got.Question)
	}
}

// What the run found out would be paid for again.
func TestAQuestionIsKeptWhenTheProcessStops(t *testing.T) {
	store := &fakeStore{issues: []string{"issue"}}
	running := make(chan struct{})
	m := start(t, store, runner{question: &Question{Text: "A or B?"}, run: func(ctx context.Context, _ Claim, _ Journal) (string, error) {
		close(running)
		<-ctx.Done()
		return "", nil
	}}, Options{})
	<-running
	m.Shutdown()

	if got := store.ended(); len(got) != 1 || got[0].State != StateWaiting || got[0].Question == nil {
		t.Errorf("endings = %+v", got)
	}
}

func TestAnAnswerStartsTheNextRunAtOnce(t *testing.T) {
	store := &fakeStore{}
	ran := make(chan string, 1)
	m := start(t, store, runner{run: func(_ context.Context, claim Claim, _ Journal) (string, error) {
		ran <- claim.Work.Issue
		return "", nil
	}}, Options{})
	waitFor(t, "the store", m.ready.Load)

	if _, err := m.Answer(context.Background(), "w1", 2, "the secret", "me"); err != nil {
		t.Fatal(err)
	}

	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("no run")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if !slices.Equal(store.answers, []string{"w1|2|the [redacted]|me"}) {
		t.Errorf("answers = %q", store.answers)
	}
}

func TestTheWorkerFiresTimersAndForgetsEndedWork(t *testing.T) {
	store := &fakeStore{}
	forgot := make(chan []string, 1)
	start(t, store, runner{run: noRun, forget: func(unended []string) { forgot <- unended }}, Options{})

	if got := <-forgot; !slices.Equal(got, []string{"w1"}) {
		t.Errorf("unended = %v", got)
	}
	waitFor(t, "the timers", func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return store.fired > 1
	})
}
