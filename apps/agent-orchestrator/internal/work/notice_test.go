package work

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func succeed(context.Context, Claim, Journal) (string, error) { return "url", nil }

func TestADueNoticeIsSentAndRecorded(t *testing.T) {
	t.Parallel()
	store := &fakeStore{due: []Notice{
		{Kind: NoticeFailures, Reason: "3 pieces of work failed in a row", Message: codehost.Notice{ID: "a", Again: true}},
		{Kind: NoticeLongWait, WorkID: "w7", Message: codehost.Notice{ID: "b"}},
	}}
	sent := make(chan codehost.Notice, 2)
	start(t, store, runner{run: succeed, notify: func(n codehost.Notice) (int, error) {
		sent <- n
		return 5, nil
	}}, Options{})

	waitFor(t, "the notices", func() bool { return store.isSent("a", 5) && store.isSent("b", 5) })

	if a := <-sent; !a.Again || !strings.Contains(a.Text, "3 pieces of work failed in a row") || !strings.Contains(a.Text, "POST /resume") {
		t.Errorf("sent %+v", a)
	}
	if b := <-sent; !strings.Contains(b.Text, "w7") {
		t.Errorf("sent %+v", b)
	}
}

// The token may lack the permission. That is no reason to stop the work, nor to ask all the time.
func TestANoticeThatCannotBeSentStopsNothing(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"issue"}, due: []Notice{{Kind: NoticeFailures, Message: codehost.Notice{ID: "a"}}}}
	var tries atomic.Int32
	start(t, store, runner{run: succeed, notify: func(codehost.Notice) (int, error) {
		tries.Add(1)
		return 9, fault.Mark(errors.New("not accessible"), fault.Credential)
	}}, Options{})

	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })
	rounds := store.rounds()
	waitFor(t, "more rounds", func() bool { return store.rounds() > rounds+3 })

	if got := store.ended()[0]; got.State != StateSucceeded || got.Stop != "" {
		t.Errorf("ending = %+v", got)
	}
	if tries.Load() != 1 || store.isSent("a", 9) || store.thread != 9 {
		t.Errorf("tries = %d", tries.Load())
	}
}

func TestEveryNoticeSaysWhatItIsAbout(t *testing.T) {
	t.Parallel()
	for kind, want := range map[NoticeKind]string{
		NoticeFailures: "because", NoticeCredential: "because", NoticeLongWait: "w1", NoticeDailyLimit: "2 pieces of work wait",
	} {
		if got := (Notice{Kind: kind, Reason: "because", WorkID: "w1", Waiting: 2}).text(); !strings.Contains(got, want) {
			t.Errorf("%s: %q", kind, got)
		}
	}
}
