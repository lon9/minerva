package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const (
	// maxMergeFiles and maxMergeLines bound what is merged without a person, well below what a pull request
	// may change.
	maxMergeFiles = 20
	maxMergeLines = 500
	// mergeWait is how long after a push, or after the draft was lifted, the merge is waited for. CI runs
	// within it.
	mergeWait = 2 * time.Hour
)

// holdOf is why a commit may not be merged by itself, as far as its checks and its review say. review is what
// the reviewer reported, not what is shown of it.
func holdOf(checks []codehost.Check, review *codehost.Review, changedTests []gitrepo.Change, commit string) work.MergeNote {
	switch {
	case !slices.ContainsFunc(checks, func(c codehost.Check) bool { return !c.Skipped }):
		return work.NoteNoChecks
	// A renamed test is one removed and one added.
	case slices.ContainsFunc(changedTests, func(c gitrepo.Change) bool { return c.Kind == gitrepo.Deleted }):
		return work.NoteTestsRemoved
	case review == nil || review.Failure != "" || review.Commit != commit:
		return work.NoteNoReview
	case review.Partial:
		return work.NotePartialReview
	case slices.ContainsFunc(review.Findings, func(f codehost.Finding) bool { return f.Severity != string(agent.SeverityMinor) }):
		return work.NoteFindings
	}
	return ""
}

// mergeSettings are what the owners of the repository ask for now: they may have changed their mind since
// the work began. Without the file, or with one that cannot be read, nothing is merged.
func (p *pipeline) mergeSettings(ctx context.Context) (repoconfig.Config, error) {
	data, err := p.host.File(ctx, repoconfig.FileName, repoconfig.MaxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return repoconfig.None(), nil
	}
	if err != nil {
		return repoconfig.None(), fmt.Errorf("read the repository's settings: %w", err)
	}
	settings, err := repoconfig.Parse(data)
	if err != nil {
		slog.Warn("the repository's settings cannot be read: no pull request is merged by itself", "error", p.cfg.Redact(err.Error()))
		return repoconfig.None(), nil
	}
	return settings, nil
}

// merge merges the pull request of work whose CI is known, if the repository asks for that and every condition
// holds. What is not known yet is looked at again.
func (p *pipeline) merge(ctx context.Context, claim work.Claim, number int, result work.Result, journal work.Journal) (work.Result, error) {
	settings, err := p.mergeSettings(ctx)
	switch {
	case err != nil && (ctx.Err() != nil || !forGood(err)):
		return result, err
	case err != nil:
		slog.Warn("whether to merge cannot be found out", "work", claim.Work.ID, "error", p.cfg.Redact(err.Error()))
		result.MergeNote = work.NoteBlocked
		return result, nil
	case !settings.AutoMerge:
		return result, nil
	}
	published := *claim.Publication
	// So that of two runs the second sees what the first did to the default branch.
	merging, err := journal.LockMerging(ctx)
	if err != nil {
		return result, err
	}
	defer merging.Release()
	pull, note, again, err := p.judge(ctx, claim, number, result.CI, settings)
	switch {
	case err != nil && (ctx.Err() != nil || !forGood(err)):
		return result, err
	case err != nil:
		// The pull request is there: what cannot be judged is left to a person.
		slog.Warn("whether to merge cannot be found out", "work", claim.Work.ID, "error", p.cfg.Redact(err.Error()))
		note, again = work.NoteBlocked, false
	}

	switch {
	case again && claim.Published < mergeWait:
		result.LookAgain = ciInterval
		return result, nil
	case note != "":
		return p.leave(ctx, result, published, pull, note, journal)
	case pull.Draft:
		// Stored first, so that the draft is put back if nothing comes of it.
		published.Readied = true
		if err := record(ctx, journal, published); err != nil {
			return result, err
		}
		if err := p.host.SetDraft(ctx, pull.NodeID, false); err != nil {
			if ctx.Err() != nil || !forGood(err) {
				return result, err
			}
			result.MergeNote = work.NoteBlocked
			return result, nil
		}
		published.Lifted = true
		if err := record(ctx, journal, published); err != nil {
			return result, err
		}
		result.LookAgain = ciInterval
		return result, nil
	}

	// What another change did to the default branch may have stopped merging since the run began.
	stopped, err := journal.MergingStopped(ctx)
	if err != nil {
		return result, err
	}
	if stopped {
		return p.leave(ctx, result, published, pull, work.NoteStopped, journal)
	}
	// Stored first, so that a run that is cut off knows that the merge was the application's.
	published.Merging = true
	if err := record(ctx, journal, published); err != nil {
		return result, err
	}
	// Another process may merge if this one does not hold the lock any more.
	if err := merging.Check(ctx); err != nil {
		return result, fault.Mark(fmt.Errorf("the lock of merging: %w", err), fault.Temporary)
	}
	title := fmt.Sprintf("%s (#%d)", published.PullRequest.Title, number)
	commit, err := p.host.Merge(ctx, number, published.Commit, title, p.mergeMessage())
	refused := errors.Is(err, codehost.ErrMergeRefused) || err != nil && !errors.Is(err, codehost.ErrHeadMoved) && forGood(err)
	switch {
	case refused || errors.Is(err, codehost.ErrHeadMoved):
		published.Merging = false
		if err := record(ctx, journal, published); err != nil {
			return result, err
		}
		if refused {
			return p.leave(ctx, result, published, pull, work.NoteBlocked, journal)
		}
		result.LookAgain = ciInterval
		return result, nil
	case err != nil:
		// It may have been merged although the answer was lost: the next look finds out.
		return result, err
	}
	slog.Info("merged a pull request", "work", claim.Work.ID, "pull_request", result.PullRequestURL)
	result.Merged, result.MergedCommit = true, commit
	return result, nil
}

// record stores the publication, and makes sure that the run may still act.
func record(ctx context.Context, journal work.Journal, published work.Publication) error {
	if err := journal.SavePublication(ctx, published); err != nil {
		return err
	}
	return journal.Confirm(ctx)
}

// leave leaves the pull request to a person, as a draft again if the application had lifted that.
func (p *pipeline) leave(ctx context.Context, result work.Result, published work.Publication, pull codehost.PullState, note work.MergeNote,
	journal work.Journal) (work.Result, error) {
	result.MergeNote = note
	if !published.Readied || !pull.Open || pull.Draft {
		return result, nil
	}
	// A later commit may have its draft lifted again. Stored first: a draft of the application's own must not
	// count as a person's.
	published.Readied, published.Lifted = false, false
	if err := journal.SavePublication(ctx, published); err != nil {
		return result, err
	}
	if err := journal.Confirm(ctx); err != nil {
		return result, err
	}
	if err := p.host.SetDraft(ctx, pull.NodeID, true); err != nil {
		slog.Warn("make the pull request a draft again", "error", p.cfg.Redact(err.Error()))
	}
	return result, nil
}

// forGood says that to ask again would get the same answer, for a request that only merging needs: the
// application goes on with its other work, and a person with this merge.
func forGood(err error) bool {
	return errors.Is(err, codehost.ErrForbidden) || fault.KindOf(err) == fault.Permanent
}

// judge looks at every condition of a merge. note is the first that does not hold, and again says that it may
// hold later. pull is how the pull request is, if it was read.
func (p *pipeline) judge(ctx context.Context, claim work.Claim, number int, ci work.CI, settings repoconfig.Config) (pull codehost.PullState, note work.MergeNote, again bool, err error) {
	published := claim.Publication
	pull, err = p.host.PullState(ctx, number)
	if err != nil {
		return pull, "", false, err
	}
	// What the settings of today no longer call generated counts again.
	var generated []string
	for _, path := range published.Generated {
		if settings.Generated != nil && settings.Generated.Matches(path) {
			generated = append(generated, path)
		}
	}
	files, lines, unreadable := pull.Without(generated)
	switch {
	case claim.MergingStopped:
		return pull, work.NoteStopped, false, nil
	case ci != work.CIPassed:
		return pull, work.NoteCI, false, nil
	case published.Lifted && pull.Draft:
		return pull, work.NoteMadeDraft, false, nil
	case published.Hold != "":
		return pull, published.Hold, false, nil
	case !pull.Open || pull.Head != published.Commit || pull.Base != published.PullRequest.Base:
		return pull, work.NoteChanged, false, nil
	case files > maxMergeFiles || lines > maxMergeLines || unreadable:
		return pull, work.NoteTooLarge, false, nil
	}

	rules, err := p.host.MergeRules(ctx, pull.Base)
	switch {
	case err != nil:
		return pull, "", false, err
	case !rules.RequiredChecks:
		return pull, work.NoteNoRequiredChecks, false, nil
	case rules.Bypass:
		return pull, work.NoteBypass, false, nil
	}
	// A default branch that fails already would hide what the change does to it.
	head, err := p.host.Commit(ctx, pull.Base)
	if err != nil {
		return pull, "", false, err
	}
	report, err := p.host.BranchCI(ctx, head.SHA, pull.Base)
	switch {
	case errors.Is(err, codehost.ErrCIUnreadable):
		return pull, work.NoteBaseNotPassing, false, nil
	case err != nil:
		return pull, "", false, err
	case report.State == codehost.CIFailed || report.State == codehost.CINotRun:
		return pull, work.NoteBaseNotPassing, false, nil
	case report.State == codehost.CIPending || report.State == codehost.CINone && time.Since(head.Time) < ciGrace:
		return pull, work.NoteBaseNotPassing, true, nil
	}

	// Without what was seen to: a request stands until the person approves.
	reviews, err := p.host.Reviews(ctx, published.PullRequest.Branch, nil)
	if err != nil {
		return pull, "", false, err
	}
	if len(reviews.Requests) > 0 {
		return pull, work.NoteChangesRequested, false, nil
	}
	switch {
	case pull.Mergeable != nil && !*pull.Mergeable:
		return pull, work.NoteConflict, false, nil
	case pull.Draft:
		return pull, "", false, nil
	case pull.Mergeable == nil || pull.State != "clean":
		return pull, work.NoteBlocked, true, nil
	}
	return pull, "", false, nil
}

// mergeMessage is the message of the commit that the hosting service makes. It is never empty: the service
// might take the pull request's description, which holds a model's words.
func (p *pipeline) mergeMessage() string {
	if p.cfg.CommitSignoff == "" {
		return "Merged by agent-orchestrator."
	}
	return "Signed-off-by: " + p.cfg.CommitSignoff
}

// AfterMerge implements work.Runner: it looks at CI on the merge commit, and takes the change back if that
// failed and what was there before passes.
func (p *pipeline) AfterMerge(ctx context.Context, merged work.Watched) (work.Verdict, error) {
	verdict, err := p.afterMerge(ctx, merged)
	// What cannot be looked at for so long is not known to be well.
	if err != nil && ctx.Err() == nil && merged.Age >= ciWait {
		slog.Warn("look at a merged change", "work", merged.WorkID, "error", p.cfg.Redact(err.Error()))
		return stopMerging(merged, "what CI says about it could not be read"), nil
	}
	return verdict, err
}

// stopMerging ends the watching of a merge, and has nothing more merged until a person has looked.
func stopMerging(merged work.Watched, why string) work.Verdict {
	return work.Verdict{Done: true, Stop: fmt.Sprintf("pull request #%d was merged, and %s", merged.PullRequest, why)}
}

func (p *pipeline) afterMerge(ctx context.Context, merged work.Watched) (work.Verdict, error) {
	done := work.Verdict{Done: true}
	stop := func(why string) work.Verdict { return stopMerging(merged, why) }
	pull, err := p.host.PullState(ctx, merged.PullRequest)
	if err != nil {
		return work.Verdict{}, err
	}
	report, err := p.host.BranchCI(ctx, merged.Commit, pull.Base)
	switch {
	case errors.Is(err, codehost.ErrCIUnreadable):
		return stop("CI of the default branch cannot be read"), nil
	case err != nil:
		return work.Verdict{}, err
	}
	switch report.State {
	case codehost.CIPassed:
		return done, nil
	case codehost.CIPending:
		if merged.Age < ciWait {
			return work.Verdict{}, nil
		}
		return stop("CI of the default branch did not finish"), nil
	case codehost.CINone:
		if merged.Age < ciGrace {
			return work.Verdict{}, nil
		}
	case codehost.CINotRun:
		return stop("CI of the default branch did not run"), nil
	}

	commit, err := p.host.Commit(ctx, merged.Commit)
	if err != nil {
		return work.Verdict{}, err
	}
	if len(commit.Parents) != 1 {
		return stop("CI of the default branch failed"), nil
	}
	before, err := p.host.BranchCI(ctx, commit.Parents[0], pull.Base)
	switch {
	case errors.Is(err, codehost.ErrCIUnreadable):
		return stop("CI of the default branch cannot be read"), nil
	case err != nil:
		return work.Verdict{}, err
	}
	if report.State == codehost.CINone {
		// A repository without CI there has none to wait for.
		if before.State == codehost.CINone {
			return done, nil
		}
		return stop("CI of the default branch did not start"), nil
	}
	// A workflow that did not run before may have been broken for a while.
	passedBefore := !slices.ContainsFunc(report.Failures, func(f codehost.CIFailure) bool {
		return !slices.Contains(before.Passed, f.Workflow)
	})
	switch {
	case before.State == codehost.CIFailed:
		slog.Info("CI of the default branch failed before the merge already", "work", merged.WorkID)
		return done, nil
	case before.State == codehost.CIPending && merged.Age < ciWait:
		return work.Verdict{}, nil
	case before.State != codehost.CIPassed || !passedBefore:
		return stop("CI of the default branch failed. Whether it passed before is not known"), nil
	}

	url, err := p.revert(ctx, merged, commit.SHA)
	switch {
	case errors.Is(err, gitrepo.ErrCannotRevert), err != nil && merged.Age >= ciWait:
		slog.Warn("take back a merged change", "work", merged.WorkID, "error", p.cfg.Redact(err.Error()))
		return stop("CI of the default branch failed. The change could not be taken back: a person has to"), nil
	case err != nil:
		return work.Verdict{}, err
	}
	verdict := stop("CI of the default branch failed. This pull request takes it back: " + url)
	verdict.RevertURL = url
	return verdict, nil
}

// revert opens a pull request that takes a merged change back. It is never merged by the application.
func (p *pipeline) revert(ctx context.Context, merged work.Watched, commit string) (string, error) {
	branch, err := gitrepo.RevertBranch(merged.WorkID)
	if err != nil {
		return "", err
	}
	if existing, found, err := p.host.FindPullRequest(ctx, branch); err != nil || found {
		return existing.URL, err
	}
	pull, err := p.host.PullState(ctx, merged.PullRequest)
	if err != nil {
		return "", err
	}
	remote, err := p.host.Remote(ctx)
	if err != nil {
		return "", err
	}
	title := strings.TrimSpace("Revert: " + merged.Title)
	if _, err := p.store.Revert(ctx, remote, pull.Base, commit, merged.WorkID, commitMessage(title, p.cfg.CommitSignoff)); err != nil {
		return "", err
	}
	return p.host.OpenPullRequest(ctx, codehost.PullRequest{
		Branch: branch, Base: pull.Base, Title: title,
		Text: fmt.Sprintf("Opened by agent-orchestrator. CI of `%s` failed after #%d was merged, and passed before it. "+
			"This takes #%d back. A person has to merge it.", pull.Base, merged.PullRequest, merged.PullRequest),
	})
}
