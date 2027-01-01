package work

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
)

const (
	// MaxRevisions is how often people may have one pull request be changed.
	MaxRevisions = 5
	// reviewInterval is how often the pull requests of ended work are looked at, and reviewTimeout bounds one look.
	reviewInterval = 2 * time.Minute
	reviewTimeout  = time.Minute
	// maxRevisionBytes bounds one request: the model is given all of them.
	maxRevisionBytes = 32 << 10
	cutNote          = "\n\n(The rest of the review is too long and left out. Say so in the summary.)"
)

// ErrTooManyRevisions means that the pull request was changed as often as it may be.
var ErrTooManyRevisions = errors.New("the pull request was changed too often already")

// Revision is a change that people requested in a review of the work's pull request.
type Revision struct {
	// Number counts the work's revisions from 1.
	Number      int       `json:"number"`
	Text        string    `json:"request"`
	RequestedBy string    `json:"requested_by"`
	Time        time.Time `json:"request_time"`
	// PullRequest is its number on the hosting service.
	PullRequest int `json:"pull_request"`
}

// Reviewed is ended work whose pull request people may still request changes of.
type Reviewed struct {
	Work Work
	// Seen are the reviews that were seen to.
	Seen []int64
}

// review has work go on whose pull request people requested changes of. All that was requested since the last time is
// one revision.
func (m *Manager) review() {
	var reviewed []Reviewed
	m.warn("look for pull requests that may have reviews", m.within(storeTimeout, func(ctx context.Context) (err error) {
		reviewed, err = m.store.Reviewed(ctx)
		return err
	}))
	failed := 0
	for _, r := range reviewed {
		m.alive(idleGrace)
		err := m.reviewOne(r)
		if err == nil || errors.Is(err, ErrTaken) {
			continue
		}
		m.warn("look for reviews", err)
		if failed++; failed >= maxIssueFailures {
			return
		}
	}
}

func (m *Manager) reviewOne(r Reviewed) error {
	var found codehost.Reviews
	if err := m.within(reviewTimeout, func(ctx context.Context) (err error) {
		found, err = m.runner.Reviews(ctx, r.Work, r.Seen)
		return err
	}); err != nil {
		return err
	}
	return m.within(storeTimeout, func(ctx context.Context) error {
		if !found.Open {
			return m.store.SettleMerge(ctx, r.Work.ID, found.Merged, found.Head)
		}
		if len(found.Requests) == 0 {
			return nil
		}
		text, by, ids := requestOf(found.Requests, m.storable)
		err := m.store.Revise(ctx, r.Work.ID, ids, Revision{Text: text, RequestedBy: m.storable(by), PullRequest: found.PullRequest})
		switch {
		case errors.Is(err, ErrTooManyRevisions):
			slog.Info("changes were requested once too often", "work", r.Work.ID)
			return nil
		case err == nil:
			slog.Info("changes were requested", "work", r.Work.ID, "pull_request", found.PullRequest)
		}
		return err
	})
}

// requestOf makes one request of the reviews, or of the first of them if they are long: the others are for the next
// time. A text is cleaned before it is cut.
func requestOf(requests []codehost.ChangeRequest, clean func(string) string) (text, by string, ids []int64) {
	var people []string
	for _, request := range requests {
		next := clean("Review by " + request.By + ":\n\n" + request.Text)
		if len(ids) > 0 && len(text)+len(next) > maxRevisionBytes {
			break
		}
		if len(next) > maxRevisionBytes {
			next = strings.ToValidUTF8(next[:maxRevisionBytes-len(cutNote)], "") + cutNote
		}
		if len(ids) > 0 {
			text += "\n\n"
		}
		text += next
		ids = append(ids, request.ID)
		if person := "github:" + request.By; !slices.Contains(people, person) {
			people = append(people, person)
		}
	}
	return text, strings.Join(people, ", "), ids
}
