package work

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// MergeNote says why a pull request that was to be merged by itself was not. Empty means that nothing does.
type MergeNote string

const (
	NoteStopped          MergeNote = "merging_stopped"
	NoteNobodyAsked      MergeNote = "nobody_asked"
	NoteNoChecks         MergeNote = "no_checks"
	NoteNoReview         MergeNote = "no_review"
	NotePartialReview    MergeNote = "partly_reviewed"
	NoteTestsRemoved     MergeNote = "tests_removed"
	NoteMadeDraft        MergeNote = "made_draft"
	NoteFindings         MergeNote = "review_findings"
	NoteCI               MergeNote = "ci_not_passed"
	NoteChanged          MergeNote = "branch_changed"
	NoteTooLarge         MergeNote = "too_large"
	NoteChangesRequested MergeNote = "changes_requested"
	NoteNoRequiredChecks MergeNote = "no_required_checks"
	NoteBypass           MergeNote = "rules_bypassed"
	NoteBaseNotPassing   MergeNote = "base_not_passing"
	NoteConflict         MergeNote = "conflict"
	NoteBlocked          MergeNote = "blocked"
)

func (n MergeNote) sentence() string {
	switch n {
	case NoteNobodyAsked:
		return "a model proposed the change, and nobody asked for it"
	case NoteStopped:
		return "merging by itself is stopped until a person resumes it"
	case NoteNoChecks:
		return "no check of the repository ran on the change"
	case NoteNoReview:
		return "the change was not reviewed"
	case NotePartialReview:
		return "the change is too large or not all text, so the reviewer may not have seen all of it"
	case NoteTestsRemoved:
		return "it removes or renames a test"
	case NoteMadeDraft:
		return "a person made it a draft again"
	case NoteFindings:
		return "the review has findings that are not minor"
	case NoteCI:
		return "CI did not pass"
	case NoteChanged:
		return "the pull request is not as it was checked"
	case NoteTooLarge:
		return "the change is too large, or has a file that cannot be read as text"
	case NoteChangesRequested:
		return "a person has requested changes and has not approved since"
	case NoteNoRequiredChecks:
		return "no ruleset requires checks of the default branch"
	case NoteBypass:
		return "the application can get by the rules of the default branch"
	case NoteBaseNotPassing:
		return "CI does not pass on the default branch"
	case NoteConflict:
		return "it conflicts with the default branch"
	case NoteBlocked:
		return "GitHub does not allow the merge"
	}
	return "a condition is not met"
}

// told is what is added to what a person is told about a pull request that was left to them.
func (n MergeNote) told() string {
	if n == "" {
		return ""
	}
	return fmt.Sprintf("\n\nIt is not merged by itself: %s (`%s`). A person has to merge it.", n.sentence(), n)
}

// Watched is a change that was merged by itself, whose CI on the default branch is not known yet.
type Watched struct {
	WorkID string
	// PullRequest is its number on the hosting service, and Title its title.
	PullRequest int
	Title       string
	// Commit is the merge commit on the default branch.
	Commit string
	// Age is how long ago it was merged.
	Age time.Duration
}

// Verdict is what became of the watching of a merge.
type Verdict struct {
	// Done says that it is not looked at any more.
	Done bool
	// RevertURL is the pull request that takes the change back, if one was opened.
	RevertURL string
	// Stop is why no more pull requests are merged by themselves until a person resumes. Empty leaves that as it is.
	Stop string
}

// PullRequestNumber returns the number in the URL of a pull request, or 0.
func PullRequestNumber(url string) int {
	_, last, ok := strings.Cut(url, "/pull/")
	if !ok {
		return 0
	}
	number, err := strconv.Atoi(last)
	if err != nil || number < 0 {
		return 0
	}
	return number
}

// watchTimeout bounds one look at a merged change, which can push its revert.
const watchTimeout = 3 * time.Minute

// watch looks at the CI of what was merged by itself.
func (m *Manager) watch() {
	var watched []Watched
	m.warn("look for merged changes to watch", m.within(storeTimeout, func(ctx context.Context) (err error) {
		watched, err = m.store.Watched(ctx)
		return err
	}))
	failed := 0
	for _, merged := range watched {
		m.alive(idleGrace)
		var verdict Verdict
		if err := m.within(watchTimeout, func(ctx context.Context) (err error) {
			verdict, err = m.runner.AfterMerge(ctx, merged)
			return err
		}); err != nil {
			m.warn("look at a merged change", err)
			if failed++; failed >= maxIssueFailures {
				return
			}
			continue
		}
		if !verdict.Done {
			continue
		}
		if verdict.Stop != "" {
			slog.Warn("merging by itself is stopped", "work", merged.WorkID, "revert", verdict.RevertURL)
		}
		m.warn("record a merged change", m.within(storeTimeout, func(ctx context.Context) error {
			return m.store.SettleWatch(ctx, merged.WorkID, verdict)
		}))
	}
}
