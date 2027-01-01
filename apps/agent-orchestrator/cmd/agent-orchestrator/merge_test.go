package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const (
	mergeCommit  = "2222222222222222222222222222222222222222"
	parentCommit = "3333333333333333333333333333333333333333"
	baseHead     = "4444444444444444444444444444444444444444"
)

// mergeable is work whose pull request meets every condition, in a repository that asks for merging.
func mergeable(t *testing.T) *opened {
	t.Helper()
	o := newOpened(t)
	o.claim.Publication.Hold, o.claim.Published = "", 30*time.Minute
	h := hostOf(o.pipeline)
	h.file = []byte("merge: auto\n")
	h.report = codehost.CIReport{State: codehost.CIPassed}
	yes := true
	h.pull = codehost.PullState{
		NodeID: "PR_1", Head: o.claim.Publication.Commit, Base: "main", Open: true, Mergeable: &yes, State: "clean", Files: 1, Lines: 1,
	}
	h.rules = codehost.MergeRules{RequiredChecks: true}
	h.commits = map[string]codehost.CommitState{"main": {SHA: baseHead, Time: time.Now().Add(-time.Hour)}}
	return o
}

func TestAPullRequestIsMergedWhenEveryConditionHolds(t *testing.T) {
	o := mergeable(t)
	journal := &fakeJournal{}

	result, err := o.run(journal, "")

	h := hostOf(o.pipeline)
	if err != nil || !result.Merged || result.MergedCommit != mergeCommit || result.MergeNote != "" || result.LookAgain != 0 || result.CI != work.CIPassed {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if len(h.merged) != 1 || h.merged[0] != o.claim.Publication.Commit+" Fix (#1)" {
		t.Errorf("merged = %q", h.merged)
	}
	// Stored before the merge, so that a run that is cut off knows that the merge was its own.
	if journal.publication == nil || !journal.publication.Merging {
		t.Errorf("publication = %+v", journal.publication)
	}
}

func TestEachConditionKeepsAPullRequestFromBeingMerged(t *testing.T) {
	no := false
	for name, c := range map[string]struct {
		change func(o *opened, h *fakeHost)
		want   work.MergeNote
	}{
		"held since it was made":  {func(o *opened, _ *fakeHost) { o.claim.Publication.Hold = work.NoteFindings }, work.NoteFindings},
		"merging is stopped":      {func(o *opened, _ *fakeHost) { o.claim.MergingStopped = true }, work.NoteStopped},
		"CI ran nothing":          {func(_ *opened, h *fakeHost) { h.report.State = codehost.CINone }, work.NoteCI},
		"another head":            {func(_ *opened, h *fakeHost) { h.pull.Head = parentCommit }, work.NoteChanged},
		"another base":            {func(_ *opened, h *fakeHost) { h.pull.Base = "release" }, work.NoteChanged},
		"too many files":          {func(_ *opened, h *fakeHost) { h.pull.Files = maxMergeFiles + 1 }, work.NoteTooLarge},
		"too many lines":          {func(_ *opened, h *fakeHost) { h.pull.Lines = maxMergeLines + 1 }, work.NoteTooLarge},
		"a binary file":           {func(_ *opened, h *fakeHost) { h.pull.Unreadable = true }, work.NoteTooLarge},
		"changes requested":       {func(_ *opened, h *fakeHost) { h.requests = []codehost.ChangeRequest{{ID: 1}} }, work.NoteChangesRequested},
		"no required check":       {func(_ *opened, h *fakeHost) { h.rules.RequiredChecks = false }, work.NoteNoRequiredChecks},
		"the rules can be got by": {func(_ *opened, h *fakeHost) { h.rules.Bypass = true }, work.NoteBypass},
		"the default branch fails": {func(_ *opened, h *fakeHost) {
			h.ciOf = map[string]codehost.CIReport{baseHead: {State: codehost.CIFailed}}
		}, work.NoteBaseNotPassing},
		"a person made it a draft again": {func(o *opened, h *fakeHost) {
			o.claim.Publication.Readied, o.claim.Publication.Lifted = true, true
			h.pull.Draft, h.pull.State = true, "draft"
		}, work.NoteMadeDraft},
		"may not merge": {func(_ *opened, h *fakeHost) { h.mergeErr = codehost.ErrForbidden }, work.NoteBlocked},
		"a merge refused for good": {func(_ *opened, h *fakeHost) {
			h.mergeErr = fault.Mark(errors.New("422"), fault.Permanent)
		}, work.NoteBlocked},
		"may not read the rules": {func(_ *opened, h *fakeHost) { h.rulesErr = codehost.ErrForbidden }, work.NoteBlocked},
		"a conflict":             {func(_ *opened, h *fakeHost) { h.pull.Mergeable = &no }, work.NoteConflict},
		"GitHub refuses":         {func(_ *opened, h *fakeHost) { h.mergeErr = codehost.ErrMergeRefused }, work.NoteBlocked},
		"not allowed for good": {func(o *opened, h *fakeHost) {
			h.pull.State = "blocked"
			o.claim.Published = mergeWait
		}, work.NoteBlocked},
		"the rules cannot be read": {func(_ *opened, h *fakeHost) {
			h.rulesErr = fault.Mark(errors.New("403"), fault.Permanent)
		}, work.NoteBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			o := mergeable(t)
			c.change(o, hostOf(o.pipeline))

			result, err := o.run(&fakeJournal{}, "")

			if err != nil || result.Merged || result.MergeNote != c.want || result.LookAgain != 0 {
				t.Errorf("result = %+v, err = %v, want %s", result, err, c.want)
			}
			if h := hostOf(o.pipeline); len(h.merged) != 0 && c.want != work.NoteBlocked {
				t.Errorf("merged = %q", h.merged)
			}
		})
	}
}

func TestARepositoryThatDoesNotAskForItIsNotMerged(t *testing.T) {
	for _, file := range [][]byte{nil, []byte("merge: manual\n"), []byte("protectedPaths: [a]\n"), []byte("merge: [")} {
		o := mergeable(t)
		h := hostOf(o.pipeline)
		h.file = file

		result, err := o.run(&fakeJournal{}, "")

		if err != nil || result.Merged || result.MergeNote != "" || len(h.merged) != 0 {
			t.Errorf("%q: result = %+v, err = %v", file, result, err)
		}
	}
}

func TestWhatMayChangeIsWaitedFor(t *testing.T) {
	for name, change := range map[string]func(h *fakeHost){
		"not worked out":  func(h *fakeHost) { h.pull.Mergeable, h.pull.State = nil, "unknown" },
		"not yet allowed": func(h *fakeHost) { h.pull.State = "blocked" },
		"the default branch runs": func(h *fakeHost) {
			h.ciOf = map[string]codehost.CIReport{baseHead: {State: codehost.CIPending}}
		},
		"nothing has run on the default branch yet": func(h *fakeHost) {
			h.commits["main"] = codehost.CommitState{SHA: baseHead, Time: time.Now()}
			h.ciOf = map[string]codehost.CIReport{baseHead: {State: codehost.CINone}}
		},
		"the head moved while merging": func(h *fakeHost) { h.mergeErr = codehost.ErrHeadMoved },
	} {
		t.Run(name, func(t *testing.T) {
			o := mergeable(t)
			change(hostOf(o.pipeline))

			result, err := o.run(&fakeJournal{}, "")

			if err != nil || result.Merged || result.MergeNote != "" || result.LookAgain != ciInterval {
				t.Errorf("result = %+v, err = %v", result, err)
			}
		})
	}
}

// A draft is lifted only when nothing else is in the way, and the merge is left to a later run: lifting it can
// start CI again.
func TestADraftIsLiftedAndMergedOnALaterLook(t *testing.T) {
	o := mergeable(t)
	h := hostOf(o.pipeline)
	h.pull.Draft, h.pull.State = true, "draft"
	journal := &fakeJournal{}

	result, err := o.run(journal, "")

	if err != nil || result.Merged || result.LookAgain != ciInterval || len(h.merged) != 0 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if len(h.drafts) != 1 || h.drafts[0] || journal.publication == nil || !journal.publication.Readied || !journal.publication.Told {
		t.Fatalf("drafts = %v, publication = %+v", h.drafts, journal.publication)
	}

	// It does not come to anything: the draft is put back.
	o.claim.Publication = journal.publication
	h.pull.Draft, h.pull.State = false, "clean"
	h.requests = []codehost.ChangeRequest{{ID: 1}}
	result, err = o.run(&fakeJournal{}, "")
	if err != nil || result.MergeNote != work.NoteChangesRequested || len(h.drafts) != 2 || !h.drafts[1] {
		t.Errorf("result = %+v, drafts = %v, err = %v", result, h.drafts, err)
	}
}

func TestACanceledWorkIsNotMerged(t *testing.T) {
	o := mergeable(t)
	journal := &fakeJournal{confirm: func(int) error { return work.ErrCanceled }}

	_, err := o.run(journal, "")

	if !errors.Is(err, work.ErrCanceled) || len(hostOf(o.pipeline).merged) != 0 {
		t.Errorf("err = %v, merged = %v", err, hostOf(o.pipeline).merged)
	}
}

func TestAMergeWhoseAnswerWasLostIsWatched(t *testing.T) {
	o := mergeable(t)
	o.claim.Publication.Merging = true
	h := hostOf(o.pipeline)
	h.existing = &codehost.Existing{URL: "https://example.invalid/pull/1", Number: 1, Merged: true, Head: o.claim.Publication.Commit}
	h.pull.Merged, h.pull.MergeCommit, h.pull.MergedByOwn = true, mergeCommit, true

	result, err := o.run(&fakeJournal{}, "")

	if err != nil || !result.Merged || result.MergedCommit != mergeCommit {
		t.Errorf("result = %+v, err = %v", result, err)
	}

	// The call did not get through, and a person merged the same commit.
	h.pull.MergedByOwn = false
	result, err = o.run(&fakeJournal{}, "")
	if err != nil || !result.Merged || result.MergedCommit != "" {
		t.Errorf("a person's merge: result = %+v, err = %v", result, err)
	}
	h.pull.MergedByOwn = true

	// Somebody added to it and merged it: that was not the application.
	h.existing.Head = parentCommit
	result, err = o.run(&fakeJournal{}, "")
	if err != nil || !result.Merged || result.MergedCommit != "" || !result.Edited {
		t.Errorf("result = %+v, err = %v", result, err)
	}
}

func TestWhatKeepsAChangeFromBeingMergedIsKnownWhenItIsMade(t *testing.T) {
	passed := []codehost.Check{{Name: "test"}}
	clean := &codehost.Review{Commit: "c"}
	for name, c := range map[string]struct {
		checks []codehost.Check
		review *codehost.Review
		want   work.MergeNote
	}{
		"a review of a part":         {passed, &codehost.Review{Commit: "c", Partial: true}, work.NotePartialReview},
		"nothing":                    {passed, clean, ""},
		"minor findings":             {passed, &codehost.Review{Commit: "c", Findings: []codehost.Finding{{Severity: "minor"}}}, ""},
		"no checks":                  {nil, clean, work.NoteNoChecks},
		"all checks skipped":         {[]codehost.Check{{Name: "test", Skipped: true}}, clean, work.NoteNoChecks},
		"no review":                  {passed, nil, work.NoteNoReview},
		"a review that failed":       {passed, &codehost.Review{Commit: "c", Failure: "step_limit"}, work.NoteNoReview},
		"a review of another commit": {passed, &codehost.Review{Commit: "b"}, work.NoteNoReview},
		"a major finding":            {passed, &codehost.Review{Commit: "c", Findings: []codehost.Finding{{Severity: "major"}}}, work.NoteFindings},
		"a finding of no known kind": {passed, &codehost.Review{Commit: "c", Findings: []codehost.Finding{{}}}, work.NoteFindings},
	} {
		if got := holdOf(c.checks, c.review, nil, "c"); got != c.want {
			t.Errorf("%s: hold = %q, want %q", name, got, c.want)
		}
	}
}

func TestAChangeThatRemovesATestIsLeftToAPerson(t *testing.T) {
	checks, review := []codehost.Check{{Name: "test"}}, &codehost.Review{Commit: "c"}
	edited := []gitrepo.Change{{Path: "a_test.go", Kind: gitrepo.Modified}}
	removed := append(edited, gitrepo.Change{Path: "b_test.go", Kind: gitrepo.Deleted})

	if got := holdOf(checks, review, edited, "c"); got != "" {
		t.Errorf("edited: hold = %q", got)
	}
	if got := holdOf(checks, review, removed, "c"); got != work.NoteTestsRemoved {
		t.Errorf("removed: hold = %q", got)
	}
}

func TestAMergedChangeThatBreaksTheDefaultBranchIsTakenBack(t *testing.T) {
	failed := codehost.CIReport{State: codehost.CIFailed, Failures: []codehost.CIFailure{{Workflow: "Test", Job: "go"}}}
	passed := codehost.CIReport{State: codehost.CIPassed, Passed: []string{"Test"}}
	for name, c := range map[string]struct {
		after, before codehost.CIReport
		age           time.Duration
		done          bool
		stop, revert  bool
	}{
		"it passes":                 {after: passed, done: true},
		"it still runs":             {after: codehost.CIReport{State: codehost.CIPending}},
		"it does not end":           {after: codehost.CIReport{State: codehost.CIPending}, age: ciWait, done: true, stop: true},
		"nothing has run yet":       {after: codehost.CIReport{State: codehost.CINone}},
		"nothing runs there":        {after: codehost.CIReport{State: codehost.CINone}, before: codehost.CIReport{State: codehost.CINone}, age: ciGrace, done: true},
		"it did not begin":          {after: codehost.CIReport{State: codehost.CINone}, before: passed, age: ciGrace, done: true, stop: true},
		"that did not run before":   {after: failed, before: codehost.CIReport{State: codehost.CIPassed, Passed: []string{"Lint"}}, done: true, stop: true},
		"it was not run":            {after: codehost.CIReport{State: codehost.CINotRun}, done: true, stop: true},
		"it was broken before":      {after: failed, before: failed, done: true},
		"nobody knows about before": {after: failed, before: codehost.CIReport{State: codehost.CINone}, done: true, stop: true},
		"the change broke it":       {after: failed, before: passed, done: true, stop: true, revert: true},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, _ := newPipeline(t, &scripted{})
			h := hostOf(p)
			// The default branch has the change.
			shell(t, h.remote.URL, "git", "commit", "--quiet", "--allow-empty", "-m", "start")
			parent := headOf(t, h.remote.URL)
			put(t, filepath.Join(h.remote.URL, "broken.txt"), "x")
			shell(t, h.remote.URL, "git", "add", "-A")
			shell(t, h.remote.URL, "git", "commit", "--quiet", "-m", "the change")
			merged := headOf(t, h.remote.URL)
			h.pull = codehost.PullState{Base: "main", Merged: true, MergeCommit: merged}
			h.commits = map[string]codehost.CommitState{merged: {SHA: merged, Parents: []string{parent}}}
			h.ciOf = map[string]codehost.CIReport{merged: c.after, parent: c.before}

			verdict, err := p.AfterMerge(context.Background(), work.Watched{WorkID: "run1", PullRequest: 1, Title: "Fix", Commit: merged, Age: c.age})

			if err != nil || verdict.Done != c.done || (verdict.Stop != "") != c.stop || (verdict.RevertURL != "") != c.revert {
				t.Fatalf("verdict = %+v, err = %v", verdict, err)
			}
			if !c.revert {
				if len(h.opened) != 0 {
					t.Errorf("opened = %+v", h.opened)
				}
				return
			}
			if len(h.opened) != 1 || h.opened[0].Branch != "agent/revert-run1" || h.opened[0].Base != "main" ||
				h.opened[0].Title != "Revert: Fix" || h.opened[0].Text == "" || !strings.Contains(verdict.Stop, verdict.RevertURL) {
				t.Errorf("opened = %+v, verdict = %+v", h.opened, verdict)
			}
			if got := branches(t, p); got != "agent/revert-run1 main" {
				t.Errorf("branches = %q", got)
			}
			// Looking again opens no second one.
			if _, err := p.AfterMerge(context.Background(), work.Watched{WorkID: "run1", PullRequest: 1, Commit: merged}); err != nil || len(h.opened) != 1 {
				t.Errorf("opened = %d, err = %v", len(h.opened), err)
			}
		})
	}
}

func TestAMergeThatCannotBeLookedAtStopsMergingInTheEnd(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{})
	hostOf(p).reportErr = fault.Mark(errors.New("502"), fault.Temporary)
	merged := work.Watched{WorkID: "run1", PullRequest: 1, Commit: mergeCommit}

	if _, err := p.AfterMerge(context.Background(), merged); err == nil {
		t.Error("an outage is not waited out")
	}
	merged.Age = ciWait
	verdict, err := p.AfterMerge(context.Background(), merged)
	if err != nil || !verdict.Done || verdict.Stop == "" {
		t.Errorf("verdict = %+v, err = %v", verdict, err)
	}
}

func headOf(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
