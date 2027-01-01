package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

func fromIssue() work.Claim {
	claim := claimed()
	claim.Work.IssueNumber, claim.Work.IssueMark = 12, "m1"
	return claim
}

func TestAnIssueThatWasMarkedAgainMakesWayForItsNewText(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, _, _ := newPipeline(t, model)
	claim := fromIssue()
	claim.Work.IssueMark = "older"

	if _, err := p.Run(context.Background(), claim, &fakeJournal{}); !errors.Is(err, codehost.ErrIssueNotReady) || model.asked != 0 {
		t.Errorf("err = %v, asked = %d", err, model.asked)
	}
}

// The token works, so new work must not be stopped.
func TestAnIssueThatCannotBeLookedAtWaits(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{})
	for _, kind := range []fault.Kind{fault.Permanent, fault.Credential} {
		hostOf(p).marked = fault.Mark(errors.New("refused"), kind)
		if _, err := p.Run(context.Background(), fromIssue(), &fakeJournal{}); fault.KindOf(err) != fault.Temporary {
			t.Errorf("err = %v", err)
		}
	}
}

func TestIssuesAreLookedForOnlyWithALabel(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{})
	if got, err := p.Issues(context.Background()); err != nil || got != nil {
		t.Errorf("without a label: %v, err = %v", got, err)
	}
	p.cfg.IssueLabel = "agent"
	if got, err := p.Issues(context.Background()); err != nil || len(got) != 1 || got[0].Mark != "agent" {
		t.Errorf("issues = %v, err = %v", got, err)
	}
}

// Between the label and the first run may be days.
func TestAnIssueThatWasTakenBackIsNotBegun(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	hostOf(p).marked = fmt.Errorf("%w: somebody is assigned to it", codehost.ErrIssueNotReady)

	_, err := p.Run(context.Background(), fromIssue(), &fakeJournal{})

	if !errors.Is(err, codehost.ErrIssueNotReady) || model.asked != 0 || platform.tasks != 0 {
		t.Errorf("err = %v, asked = %d, tasks = %d", err, model.asked, platform.tasks)
	}
}

func TestWorkThatHasBegunDoesNotLookAtItsIssue(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	first := &fakeJournal{confirm: func(int) error { return work.ErrLeaseLost }}
	if _, err := p.Run(context.Background(), fromIssue(), first); !errors.Is(err, work.ErrLeaseLost) {
		t.Fatal(err)
	}
	claim := fromIssue()
	claim.Base = first.base
	hostOf(p).marked = codehost.ErrIssueNotReady
	// That the base is known does not mean that the model was asked.
	if _, err := p.Run(context.Background(), claim, &fakeJournal{}); !errors.Is(err, codehost.ErrIssueNotReady) {
		t.Fatal(err)
	}
	claim.Work.Tokens = 1
	if _, err := p.Run(context.Background(), claim, &fakeJournal{}); err != nil {
		t.Fatal(err)
	}
	if got := hostOf(p).looked; !slices.Equal(got, []int{12, 12}) {
		t.Errorf("looked at %v", got)
	}
}

func TestThePullRequestNamesItsIssueAndTheOverlaps(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	host := hostOf(p)
	host.overlaps = codehost.Overlaps{PullRequests: []codehost.Overlap{{Number: 3, Files: 1}}}
	journal := &fakeJournal{}

	if _, err := p.Run(context.Background(), fromIssue(), journal); err != nil {
		t.Fatal(err)
	}

	got := host.opened[0]
	if got.Issue != 12 || !reflect.DeepEqual(got.Overlaps, host.overlaps) || !slices.Equal(host.compared, []string{"fixed.txt"}) {
		t.Errorf("pull request = %+v, compared = %q", got, host.compared)
	}
	// A run that only has to open the pull request says the same.
	if !reflect.DeepEqual(journal.publication.PullRequest, got) {
		t.Errorf("stored = %+v", journal.publication.PullRequest)
	}
}

func TestAPullRequestIsOpenedWithoutKnowingTheOverlaps(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	hostOf(p).overlapsErr = errors.New("away")

	if _, err := runOnce(p); err != nil || !hostOf(p).opened[0].Overlaps.Partial {
		t.Errorf("err = %v, opened = %+v", err, hostOf(p).opened)
	}
}

func TestACorrectionStillNamesTheIssueAndTheOverlaps(t *testing.T) {
	o := newOpened(t)
	host := hostOf(o.pipeline)
	host.report, host.overlaps = ciFailed, codehost.Overlaps{PullRequests: []codehost.Overlap{{Number: 3, Files: 1}}}
	o.claim.Work.IssueNumber = 12
	o.platform.change = func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "more.txt"), []byte("more"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := o.Run(context.Background(), o.claim, &fakeJournal{}); err != nil {
		t.Fatal(err)
	}

	if len(host.updated) != 1 || host.updated[0].Issue != 12 || len(host.updated[0].Overlaps.PullRequests) != 1 ||
		!slices.Equal(host.compared, []string{"fixed.txt", "more.txt"}) {
		t.Errorf("updated = %+v, compared = %q", host.updated, host.compared)
	}
}
