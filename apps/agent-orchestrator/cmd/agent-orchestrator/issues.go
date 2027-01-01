package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// overlapsTimeout bounds the look at the other pull requests, which must not keep the work from being published.
const overlapsTimeout = 30 * time.Second

// Issues implements work.Runner.
func (p *pipeline) Issues(ctx context.Context) ([]codehost.Issue, error) {
	if p.cfg.IssueLabel == "" {
		return nil, nil
	}
	return p.host.MarkedIssues(ctx, p.cfg.IssueLabel)
}

// Issue implements work.Runner.
func (p *pipeline) Issue(ctx context.Context, number int) (codehost.Issue, error) {
	return p.host.MarkedIssue(ctx, p.cfg.IssueLabel, number)
}

// Settings implements work.Runner.
func (p *pipeline) Settings(ctx context.Context) (work.Settings, error) {
	data, err := p.host.File(ctx, repoconfig.FileName, repoconfig.MaxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return work.Settings{}, nil
	}
	if err != nil {
		return work.Settings{}, err
	}
	settings, err := repoconfig.Parse(data)
	if err != nil {
		return work.Settings{}, err
	}
	result := work.Settings{Schedules: settings.Schedules, Triage: settings.Triage}
	if settings.Planning != nil {
		result.Schedules = append(slices.Clone(settings.Schedules), settings.Planning.Schedule)
	}
	return result, nil
}

// Reviews implements work.Runner.
func (p *pipeline) Reviews(ctx context.Context, w work.Work, seen []int64) (codehost.Reviews, error) {
	branch, err := gitrepo.Branch(w.ID)
	if err != nil {
		return codehost.Reviews{}, err
	}
	return p.host.Reviews(ctx, branch, seen)
}

// Comment implements work.Runner.
func (p *pipeline) Comment(ctx context.Context, comment codehost.Comment) (int64, error) {
	return p.host.Comment(ctx, comment)
}

// Replies implements work.Runner.
func (p *pipeline) Replies(ctx context.Context, issue int, after int64) ([]codehost.Reply, error) {
	return p.host.Replies(ctx, issue, after)
}

// stillMarked looks at the work's issue again before anything is paid for: the work may have waited for days, and
// a person may have taken the issue over. If it was marked again, the text may have changed, and other work begins for
// it. Work that the model has seen is not stopped by any of that.
func (p *pipeline) stillMarked(ctx context.Context, claim work.Claim) error {
	if claim.Work.IssueNumber == 0 || claim.Work.Tokens > claim.TokensBefore || claim.Publication != nil || claim.Split != nil {
		return nil
	}
	issue, err := p.Issue(ctx, claim.Work.IssueNumber)
	switch {
	case errors.Is(err, codehost.ErrIssueNotReady):
		return err
	case err != nil:
		// The token was just accepted for the pull requests. What is refused here is no reason to stop other work.
		return fault.Mark(err, fault.Temporary)
	case issue.Mark != claim.Work.IssueMark:
		return fmt.Errorf("%w: the label was put on it again", codehost.ErrIssueNotReady)
	}
	return nil
}

// overlaps looks which other pull requests change the same files. That is only told: it stops nothing.
func (p *pipeline) overlaps(ctx context.Context, branch string, commit gitrepo.Commit, log *slog.Logger) codehost.Overlaps {
	ctx, cancel := context.WithTimeout(ctx, overlapsTimeout)
	defer cancel()
	paths := make([]string, len(commit.Changes))
	for i, change := range commit.Changes {
		paths[i] = change.Path
	}
	found, err := p.host.Overlaps(ctx, branch, paths)
	if err != nil {
		log.Warn("look for pull requests that change the same files", "error", p.cfg.Redact(err.Error()))
		found.Partial = true
	}
	return found
}
