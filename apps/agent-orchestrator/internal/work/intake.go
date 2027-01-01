package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

const (
	// intakeInterval is how often it is looked for marked issues, and intakeRetry how long that rests after
	// they could not be read: the token may lack the permission.
	intakeInterval = 2 * time.Minute
	intakeRetry    = 15 * time.Minute
	// intakeTimeout bounds one look at all issues or at one.
	intakeTimeout = time.Minute
	// maxIntakeFailures ends a round: the hosting service is likely away. One issue that cannot be read does not
	// keep the others out.
	maxIntakeFailures = 3
)

// intake takes in the issues that were marked, and returns how long to wait until the next look. What is not
// taken in now, such as because too much is queued, is found again then.
func (m *Manager) intake() time.Duration {
	var issues []codehost.Issue
	if err := m.within(intakeTimeout, func(ctx context.Context) (err error) {
		issues, err = m.runner.Issues(ctx)
		return err
	}); err != nil {
		m.warn("look for marked issues", err)
		return intakeDelay(err)
	}
	if len(issues) == 0 {
		return intakeInterval
	}
	if err := m.within(storeTimeout, func(ctx context.Context) (err error) {
		issues, err = m.store.NewIssues(ctx, issues)
		return err
	}); err != nil {
		m.warn("look which issues are new", err)
		return intakeInterval
	}
	failed := 0
	for _, issue := range issues {
		m.alive(idleGrace)
		err := m.take(issue.Number)
		switch {
		case err == nil, errors.Is(err, ErrTaken), errors.Is(err, codehost.ErrIssueNotReady):
			continue
		case errors.Is(err, ErrFull):
			return intakeInterval
		}
		m.warn("take an issue in", err)
		if failed++; failed >= maxIntakeFailures {
			return intakeDelay(err)
		}
	}
	return intakeInterval
}

func intakeDelay(err error) time.Duration {
	if fault.KindOf(err) == fault.Temporary {
		return intakeInterval
	}
	return intakeRetry
}

// take begins work for an issue as it is now. What is written there later does not change the work.
func (m *Manager) take(number int) error {
	var issue codehost.Issue
	if err := m.within(intakeTimeout, func(ctx context.Context) (err error) {
		issue, err = m.runner.Issue(ctx, number)
		return err
	}); err != nil {
		return err
	}
	if issue.Rewritten {
		if m.rewritten == nil {
			m.rewritten = map[string]bool{}
		}
		if !m.rewritten[issue.Mark] {
			m.rewritten[issue.Mark] = true
			slog.Warn("an issue was changed after it was marked, by somebody who may not write to the repository: read it, then put the label on again", "issue", issue.Number)
		}
		return codehost.ErrIssueNotReady
	}
	return m.within(storeTimeout, func(ctx context.Context) error {
		added, err := m.accept(ctx, markedID(issue.Mark), Submission{
			// Characters that a person does not see on the page are left out.
			Issue: strings.TrimSpace(codehost.PlainText(issue.Title + "\n\n" + issue.Body)),
			By:    "github:" + issue.MarkedBy, IssueNumber: issue.Number, IssueMark: issue.Mark,
		})
		if err == nil {
			slog.Info("work begun for an issue", "work", added.ID, "issue", issue.Number)
		}
		return err
	})
}

// markedID is the id of the work that a mark begins. It is the same each time: if the record was lost, as
// after the database was restored, the run finds the branch and the pull request of the first time.
func markedID(mark string) string {
	sum := sha256.Sum256([]byte("issue mark " + mark))
	return hex.EncodeToString(sum[:8])
}
