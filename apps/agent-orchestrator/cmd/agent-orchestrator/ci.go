package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const (
	// ciInterval is how long to wait between two looks at CI, and before the first one.
	ciInterval = 2 * time.Minute
	// ciGrace is how long after a push nothing may have run before CI counts as absent.
	ciGrace = 10 * time.Minute
	// ciWait is how long CI is waited for, after a push or after it was started if that is later.
	ciWait = 6 * time.Hour
	// maxCIFixes is how many commits a work may add because CI failed.
	maxCIFixes = 2
	// maxNamesBytes bounds the names of the failed jobs in an error, and maxCILogBytes what the model
	// is shown of one log.
	maxNamesBytes = 500
	maxCILogBytes = 12 << 10
)

var (
	// errCIFailed means that CI failed and the agent did not get it to pass.
	errCIFailed = errors.New("CI still fails")
	// errPublishedGone means that what was published cannot be worked on.
	errPublishedGone = errors.New("the published commit cannot be read")
	// errMerged means that a person merged the pull request while the agent corrected it.
	errMerged = errors.New("the pull request was merged meanwhile")
)

// correction is a pull request whose CI failed, or of which a person requested changes, for the agent to go on with.
type correction struct {
	number int
	url    string
	// commit is what the branch has, and what failed or was reviewed.
	commit string
	// fixes counts the corrections before this one, and title is the pull request's.
	fixes int
	title string
	// report is empty if requested is set: a person requested changes.
	report    codehost.CIReport
	requested bool
	// readied says that the application had made the pull request no draft.
	readied, lifted bool
	// revision is the last of the work's revisions that the correction answers, and answered the last that the branch
	// does.
	revision, answered int
}

// earlier looks for what the runs before this one published. If done is false the agent has to work: on
// the correction, or on the issue if that is nil. The hosting service is asked and not the database,
// which may have been restored from a backup.
func (p *pipeline) earlier(ctx context.Context, remote codehost.Remote, claim work.Claim, journal work.Journal) (result work.Result, fix *correction, done bool, err error) {
	branch, err := gitrepo.Branch(claim.Work.ID)
	if err != nil {
		return work.Result{}, nil, false, err
	}
	existing, found, err := p.host.FindPullRequest(ctx, branch)
	if err != nil {
		return work.Result{}, nil, false, err
	}
	result = work.Result{PullRequestURL: existing.URL}
	published := claim.Publication
	switch {
	case found && existing.Closed:
		return result, nil, true, work.ErrPullRequestClosed
	// Without a record there is nothing to compare the branch with.
	case found && (existing.Merged || published == nil):
		result.Merged = existing.Merged
		if !existing.Merged || published == nil {
			return result, nil, true, nil
		}
		result.Edited = existing.Head != "" && existing.Head != published.Commit
		if published.Merging && !result.Edited {
			// The run that merged it did not get to its end.
			pull, err := p.host.PullState(ctx, existing.Number)
			if err != nil {
				return result, nil, false, err
			}
			// The call may not have got through, and a person merged the same commit.
			if pull.MergedByOwn {
				result.MergedCommit, result.CI = pull.MergeCommit, work.CIPassed
			}
		}
		return result, nil, true, nil
	}
	tip, err := p.store.RemoteTip(ctx, remote, branch)
	if err != nil {
		return result, nil, false, err
	}
	if !found {
		switch {
		case tip == "":
			return work.Result{}, nil, false, nil
		case published == nil || tip != published.Commit:
			return work.Result{}, nil, false, fmt.Errorf("%w: %s", errBranchTaken, branch)
		}
		url, err := p.openPullRequest(ctx, published.PullRequest, journal)
		if err != nil {
			return work.Result{}, nil, false, err
		}
		return work.Result{PullRequestURL: url, LookAgain: ciInterval}, nil, true, nil
	}

	pushed := tip == published.Commit
	if !pushed && (published.Previous == "" || tip != published.Previous) {
		result.CI = work.CISuperseded
		return result, nil, true, nil
	}
	if pushed && !published.Told {
		// The run that pushed did not get to its end.
		if published.Previous != "" {
			if err := p.updatePullRequest(ctx, existing.Number, published.PullRequest, journal); err != nil {
				return result, nil, false, err
			}
		}
		result.LookAgain = ciInterval
		return result, nil, true, nil
	}
	answered := published.Revision
	if !pushed {
		// The branch still has the commit before.
		answered = published.Answered
	}
	if last := len(claim.Work.Revisions); last > answered {
		return result, &correction{
			number: existing.Number, url: existing.URL, commit: tip, title: published.PullRequest.Title, requested: true, revision: last, answered: answered,
			readied: published.Readied, lifted: published.Lifted,
		}, false, nil
	}
	report, err := p.host.CI(ctx, tip)
	switch {
	case errors.Is(err, codehost.ErrCIUnreadable):
		slog.Warn("the results of CI cannot be read: does the token have the permission Actions: Read?", "work", claim.Work.ID, "error", p.cfg.Redact(err.Error()))
		result.CI = work.CIUnreadable
	case err != nil:
		return result, nil, false, err
	default:
		result.CI, result.LookAgain = afterCI(report, claim.Published)
	}
	if result.CI != work.CIFailed {
		if result.CI != "" && pushed {
			result, err = p.merge(ctx, claim, existing.Number, result, journal)
			return result, nil, true, err
		}
		return result, nil, true, nil
	}
	fixes := published.Fixes
	if !pushed {
		// The last one was not pushed.
		fixes--
	}
	if fixes >= maxCIFixes {
		return result, nil, true, fmt.Errorf("%w after %d corrections: %s", errCIFailed, fixes, p.failedJobs(report))
	}
	return result, &correction{
		number: existing.Number, url: existing.URL, commit: tip, fixes: fixes, title: published.PullRequest.Title, report: report, revision: answered, answered: answered,
		readied: published.Readied, lifted: published.Lifted,
	}, false, nil
}

// Merge implements work.Runner.
func (p *pipeline) Merge(ctx context.Context, w work.Work) (work.Merge, string, error) {
	branch, err := gitrepo.Branch(w.ID)
	if err != nil {
		return work.MergeOpen, "", err
	}
	existing, found, err := p.host.FindPullRequest(ctx, branch)
	switch {
	case err != nil:
		return work.MergeOpen, "", err
	case found && existing.Merged:
		return work.MergeDone, existing.Head, nil
	// Ended work gets no pull request any more. One that was opened and is not found now is no reason to
	// give up what waits for it.
	case found && existing.Closed, !found && w.PullRequestURL == "":
		return work.MergeNever, "", nil
	}
	return work.MergeOpen, "", nil
}

// afterCI is what CI, so long after the push, means for the work: a result, or a time to look again.
func afterCI(report codehost.CIReport, waited time.Duration) (work.CI, time.Duration) {
	switch report.State {
	case codehost.CIPassed:
		return work.CIPassed, 0
	case codehost.CIFailed:
		return work.CIFailed, 0
	case codehost.CINotRun:
		return work.CINotRun, 0
	case codehost.CINone:
		if waited >= ciGrace {
			return work.CINone, 0
		}
	case codehost.CIPending:
		// A person may have had CI run again long after the push.
		if !report.Started.IsZero() {
			waited = min(waited, time.Since(report.Started))
		}
		if waited >= ciWait {
			return work.CITimedOut, 0
		}
	}
	return "", ciInterval
}

func (p *pipeline) failedJobs(report codehost.CIReport) string {
	names := make([]string, len(report.Failures))
	for i, f := range report.Failures {
		names[i] = f.Workflow + " / " + f.Job
	}
	text := p.cfg.Redact(codehost.PlainText(strings.Join(names, ", ")))
	return strings.ToValidUTF8(text[:min(len(text), maxNamesBytes)], "")
}

// stillOpen looks whether the correction of a pull request is still wanted, and returns the pull request.
func (p *pipeline) stillOpen(ctx context.Context, branch string) (codehost.Existing, error) {
	existing, found, err := p.host.FindPullRequest(ctx, branch)
	switch {
	case err != nil:
		return existing, err
	case found && existing.Merged:
		return existing, errMerged
	case !found || existing.Closed:
		return existing, work.ErrPullRequestClosed
	}
	return existing, nil
}

// updatePullRequest has the pull request tell about the commit that was added to it.
func (p *pipeline) updatePullRequest(ctx context.Context, number int, request codehost.PullRequest, journal work.Journal) error {
	if err := journal.Confirm(ctx); err != nil {
		return err
	}
	return p.host.UpdatePullRequest(ctx, number, request)
}

// restorePublished saves the published commit again, for a Volume that was made anew.
func (p *pipeline) restorePublished(ctx context.Context, remote codehost.Remote, workID string, base gitrepo.Base, commit string) error {
	result, err := p.store.Refetch(ctx, remote, workID, commit)
	if err != nil {
		return err
	}
	defer result.Close()
	return p.store.SaveWork(ctx, workID, result, base, commit)
}

// handOver gives the workspace of the Task what the work has changed so far, and returns that commit. It
// is empty if there is nothing, or nothing any more. For a correction it is never empty: a commit made
// from the base would take back what is in the pull request.
func (p *pipeline) handOver(ctx context.Context, remote codehost.Remote, taskID, workID string, base gitrepo.Base, kept string, fix *correction) (string, error) {
	if kept == "" && fix == nil {
		return "", nil
	}
	if kept == "" {
		kept = fix.commit
	}
	err := p.store.HandOverSaved(taskID, workID, kept)
	if errors.Is(err, fs.ErrNotExist) && fix != nil {
		kept = fix.commit
		if err := p.restorePublished(ctx, remote, workID, base, kept); err != nil {
			return "", fmt.Errorf("%w: %w", errPublishedGone, err)
		}
		err = p.store.HandOverSaved(taskID, workID, kept)
	}
	switch {
	case err == nil:
		return kept, nil
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	}
	// The Volume. What it holds was paid or waited for: it is worth another try.
	return "", fault.Mark(err, fault.Temporary)
}

// Notify implements work.Runner.
func (p *pipeline) Notify(ctx context.Context, notice codehost.Notice) (int, error) {
	return p.host.Notify(ctx, notice)
}
