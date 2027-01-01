package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// movingHost is a fakeHost whose default branch moves with a merge, with CI that has not finished yet.
type movingHost struct {
	*fakeHost
	mu     sync.Mutex
	head   string
	merges int
}

func (h *movingHost) Commit(context.Context, string) (codehost.CommitState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return codehost.CommitState{SHA: h.head, Time: time.Now().Add(-time.Hour)}, nil
}

func (h *movingHost) BranchCI(_ context.Context, commit, _ string) (codehost.CIReport, error) {
	if commit == mergeCommit {
		return codehost.CIReport{State: codehost.CIPending}, nil
	}
	return codehost.CIReport{State: codehost.CIPassed}, nil
}

func (h *movingHost) Reviews(context.Context, string, []int64) (codehost.Reviews, error) {
	return codehost.Reviews{PullRequest: 1, Open: true}, nil
}

func (h *movingHost) Merge(context.Context, int, string, string, string) (string, error) {
	// Long enough for another run to judge, if it may.
	time.Sleep(50 * time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.head, h.merges = mergeCommit, h.merges+1
	return mergeCommit, nil
}

// Both would be merged onto a default branch that nothing has tried with the other one.
func TestTwoPullRequestsAreNotMergedOntoTheSameCommit(t *testing.T) {
	o := mergeable(t)
	h := &movingHost{fakeHost: hostOf(o.pipeline), head: baseHead}
	o.host = h

	results := make([]work.Result, 2)
	errs := make([]error, 2)
	var runs sync.WaitGroup
	merging := &sync.Mutex{}
	for i := range results {
		runs.Go(func() {
			results[i], errs[i] = o.merge(context.Background(), o.claim, 1, work.Result{CI: work.CIPassed}, &fakeJournal{merging: merging})
		})
	}
	runs.Wait()

	if errs[0] != nil || errs[1] != nil || h.merges != 1 || results[0].Merged == results[1].Merged {
		t.Fatalf("%d merges, results = %+v, errs = %v", h.merges, results, errs)
	}
	// The other one is looked at again.
	if waits := results[0].LookAgain + results[1].LookAgain; waits != ciInterval {
		t.Errorf("results = %+v", results)
	}
}

// The change of another run broke the default branch after this one began.
func TestMergingThatStoppedDuringTheRunIsNotDone(t *testing.T) {
	o := mergeable(t)
	journal := &fakeJournal{stopped: true}

	result, err := o.run(journal, "")

	h := hostOf(o.pipeline)
	if err != nil || result.Merged || result.MergeNote != work.NoteStopped || len(h.merged) != 0 {
		t.Errorf("result = %+v, err = %v, merged = %q", result, err, h.merged)
	}
	// Nothing says that the application was about to merge: a merge by a person stays theirs.
	if journal.publication != nil && journal.publication.Merging {
		t.Errorf("publication = %+v", journal.publication)
	}
}

// lostJournal has a lock that is gone by the time it matters.
type lostJournal struct{ *fakeJournal }

func (j lostJournal) LockMerging(context.Context) (work.Lock, error) {
	return &fakeLock{gone: errors.New("the connection is gone"), release: func() {}}, nil
}

func TestNothingIsMergedIfTheLockOfMergingIsGone(t *testing.T) {
	o := mergeable(t)

	result, err := o.merge(context.Background(), o.claim, 1, work.Result{CI: work.CIPassed}, lostJournal{&fakeJournal{}})

	if h := hostOf(o.pipeline); err == nil || result.Merged || len(h.merged) != 0 {
		t.Errorf("result = %+v, err = %v, merged = %q", result, err, h.merged)
	}
}
