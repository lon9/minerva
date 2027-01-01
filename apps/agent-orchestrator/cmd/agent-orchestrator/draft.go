package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"strings"
	"sync"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/instructions"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

var errTooLarge = errors.New("the refactoring is too large")

// maxNestedInstructions bounds how many instruction files below the top are named to the model.
const maxNestedInstructions = 50

// draft is what one run has made so far. The engine calls its verify and ask, one call at a time.
type draft struct {
	p *pipeline
	// runID names the workspaces of the run.
	journal work.Journal
	runID   string
	workID  string
	// fix is nil if there is no pull request yet.
	fix    *correction
	log    *slog.Logger
	base   gitrepo.Base
	policy repoconfig.Config

	workplaces *workplace.Manager
	// agentPlace is where the agent works.
	agentPlace workplace.Workplace
	// closeLater removes a workplace without keeping the agent waiting.
	closeLater func(opened workplace.Workplace, release func(), name string)

	// failed counts how often the checks failed.
	failed int
	// checkRuns counts the times the checks ran: each has workspaces of its own.
	checkRuns int
	accepted  *accepted
	// held is what had passed the checks when the author was given what a review found.
	held *accepted
	// resumed says that the workspace began with changes of earlier runs, and warned that the model was
	// told that they are gone.
	resumed, warned bool
	// bounded says that the work is a refactoring, which may only be small.
	bounded bool
	// asked is set when the run ends with a question.
	asked *work.Question
	// insisted says that the model was told that it has corrected nothing.
	insisted bool

	// limits are what the run may use, and used records what it does.
	limits agent.Limits
	used   func(steps, tokens int)
	// issue and guidance are what the reviewer is told, as the author of the change was.
	issue, guidance string
	// written and reviewing are what the author and the reviews have used of the limits. The claude engine
	// reports them side by side, so mu guards them.
	mu                 sync.Mutex
	written, reviewing usage
	// returned counts the reviews whose findings the author was given, and reviewed is the last review.
	returned int
	reviewed *reviewed
}

// accepted is work that may be published.
type accepted struct {
	result gitrepo.Result
	commit gitrepo.Commit
	title  string
	checks []codehost.Check
	// changedTests are the existing test files the commit modifies or deletes.
	changedTests []gitrepo.Change
	// generated are the files of the commit that the repository's generator made again.
	generated []string
	// review is nil if the repository's settings turn it off.
	review *codehost.Review
	// summary is the author's, which the engine gives only for work that is accepted.
	summary string
}

// discard removes what was imported.
func (d *draft) discard() {
	for _, kept := range []*accepted{d.accepted, d.held} {
		if kept != nil {
			kept.result.Close()
		}
	}
}

// verify implements agent.Verify: it takes the work out of the workspace, inspects it and runs the
// repository's checks on it. What passes is exactly the commit that is pushed.
func (d *draft) verify(ctx context.Context, outcome agent.Outcome) (problem string, err error) {
	// SafeTitle removes hidden characters, so the title is redacted after it.
	title := d.p.cfg.Redact(codehost.SafeTitle(outcome.Title))
	result, commit, err := d.take(ctx, commitMessage(title, d.p.cfg.CommitSignoff))
	if errors.Is(err, gitrepo.ErrNothingNew) {
		if d.insisted && d.fix.requested {
			return "", fmt.Errorf("%w for the review", gitrepo.ErrNoChanges)
		}
		if d.insisted {
			return "", fmt.Errorf("%w: the agent found nothing to change", errCIFailed)
		}
		d.insisted = true
		if d.fix.requested {
			return "error: you have changed nothing since the review. Make the requested changes, then call finish again. If it is not clear what is wanted, ask, if you can. If you call finish again without a change, a person is told that nothing was done.", agent.ErrUnchanged
		}
		return "error: you have changed nothing since CI failed. Correct the cause, then call finish again. If the change of this work is not the cause, call finish again without a change: a person will look at it.", agent.ErrUnchanged
	}
	if err != nil {
		return "", err
	}
	kept := false
	defer func() {
		if !kept {
			result.Close()
		}
	}()
	d.checkRuns++
	checks, failures, err := d.runChecks(ctx, fmt.Sprintf("%s-c%d", d.runID, d.checkRuns), result, commit)
	if err != nil {
		return "", err
	}
	if len(failures) > 0 {
		d.failed++
		left := d.policy.MaxFixAttempts - d.failed
		if left < 0 {
			return "", fmt.Errorf("%w after %d corrections: %s", errChecksFailed, d.policy.MaxFixAttempts, failedNames(failures))
		}
		return describeFailures(failures, left), nil
	}
	generated, err := d.madeAgain(ctx, fmt.Sprintf("%s-g%d", d.runID, d.checkRuns), result, commit)
	if err != nil {
		return "", err
	}
	// What a person asked to have changed is as large as it has to be, also when it is corrected for CI later.
	if d.bounded && (d.fix == nil || d.fix.revision == 0) {
		problem, err := d.tooLarge(ctx, result, commit, generated)
		if err != nil || problem != "" {
			return problem, err
		}
	}
	review, problem, err := d.review(ctx, result, commit, generated)
	if err != nil {
		return "", err
	}
	passed := &accepted{result: result, commit: commit, title: title, checks: checks, changedTests: changedTests(d.policy, commit), review: review, summary: outcome.Summary, generated: generated}
	kept = true
	if problem != "" {
		if d.held != nil {
			d.held.result.Close()
		}
		passed.review, d.held = d.returnedReview(), passed
		return problem, nil
	}
	d.accepted = passed
	return "", nil
}

// tooLarge says what the agent has to make smaller, or fails if it had its corrections. The generated files
// do not count: nobody reads them.
func (d *draft) tooLarge(ctx context.Context, result gitrepo.Result, commit gitrepo.Commit, generated []string) (string, error) {
	files, lines, binary, err := d.p.store.Snapshot(result, d.base, commit.ID).Size(ctx, generated)
	if err != nil {
		return "", err
	}
	if files <= agent.MaxRefactorFiles && lines <= agent.MaxRefactorLines && !binary {
		return "", nil
	}
	size := fmt.Sprintf("%d files and %d lines", files, lines)
	if binary {
		size += ", with a file that is not text"
	}
	d.failed++
	if d.failed > d.policy.MaxFixAttempts {
		return "", fmt.Errorf("%w: %s", errTooLarge, size)
	}
	return fmt.Sprintf("error: the change has %s. A refactoring may have at most %d files and %d lines of text. Make it smaller, "+
		"or put everything back and call finish without a change.", size, agent.MaxRefactorFiles, agent.MaxRefactorLines), nil
}

// take brings what the work has changed, over all its runs, out of the workspace as one commit on the
// base, and inspects it. The caller closes the result.
func (d *draft) take(ctx context.Context, message string) (gitrepo.Result, gitrepo.Commit, error) {
	bundle := path.Join(workplace.ResultDir, gitrepo.BundleName)
	if err := d.p.exec(ctx, d.agentPlace.WorkspaceID, gitrepo.PublishCommand(workingDir, d.base.Commit, bundle)); err != nil {
		return gitrepo.Result{}, gitrepo.Commit{}, err
	}
	result, err := d.p.store.Import(ctx, d.agentPlace.TaskID, d.base)
	if err != nil {
		return gitrepo.Result{}, gitrepo.Commit{}, err
	}
	if d.fix != nil {
		remote, err := d.p.host.Remote(ctx)
		if err != nil {
			result.Close()
			return gitrepo.Result{}, gitrepo.Commit{}, err
		}
		if result, err = d.p.store.Extend(ctx, result, remote, d.workID, d.fix.commit); err != nil {
			result.Close()
			return gitrepo.Result{}, gitrepo.Commit{}, err
		}
	}
	commit, err := d.p.store.Squash(ctx, result, d.base, message, d.policy.Protected)
	if err != nil {
		result.Close()
		return gitrepo.Result{}, gitrepo.Commit{}, err
	}
	return result, commit, nil
}

// ask implements agent.Ask: it keeps what was changed so far for the run after the answer. The checks
// do not run: the work is not done.
func (d *draft) ask(ctx context.Context, question agent.Question) (problem string, err error) {
	asked := &work.Question{Text: d.shown(question.Text), Progress: d.shown(question.Progress)}
	if strings.TrimSpace(asked.Text) == "" || strings.TrimSpace(asked.Progress) == "" {
		return "error: question and progress must have text that can be seen", nil
	}
	result, commit, err := d.take(ctx, "Work in progress")
	switch {
	case errors.Is(err, gitrepo.ErrNoChanges) && d.resumed && !d.warned:
		d.warned = true
		return "error: the repository has none of the changes that were there when you began. If you put them aside, bring them back, then ask again. If you mean to drop them, ask again.", nil
	case errors.Is(err, gitrepo.ErrNoChanges):
	case errors.Is(err, gitrepo.ErrNothingNew):
		asked.Commit = d.fix.commit
	case errors.Is(err, gitrepo.ErrRefused):
		// It may not even be meant to stay.
		return fmt.Sprintf("error: what you have changed cannot be kept until the answer: %v. By now it is committed on the current branch: put those files back as they are in %s, then ask again.", err, d.base.Commit), nil
	case err != nil:
		return "", err
	default:
		defer result.Close()
		if err := d.p.store.SaveWork(ctx, d.workID, result, d.base, commit.ID); err != nil {
			return "", err
		}
		asked.Commit = commit.ID
	}
	d.asked = asked
	return "", nil
}

// shown is a text of the model as a person gets to see it.
func (d *draft) shown(text string) string { return d.p.cfg.Redact(codehost.PlainText(text)) }

func commitMessage(title, signoff string) string {
	if signoff == "" {
		return title
	}
	return title + "\n\nSigned-off-by: " + signoff
}

// changedTests leaves out new files: they weaken nothing.
func changedTests(policy repoconfig.Config, commit gitrepo.Commit) []gitrepo.Change {
	var tests []gitrepo.Change
	for _, change := range commit.Changes {
		if change.Kind != gitrepo.Added && policy.Tests.Match(change.Path) {
			tests = append(tests, change)
		}
	}
	return tests
}

// readRepository reads what the repository's owners set and tell agents, from the base commit.
func (p *pipeline) readRepository(ctx context.Context, base gitrepo.Base) (repoconfig.Config, string, error) {
	policy := repoconfig.None()
	data, err := p.store.ReadBase(ctx, base, repoconfig.FileName, repoconfig.MaxBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return repoconfig.Config{}, "", fmt.Errorf("read the repository's settings: %w", err)
	default:
		if policy, err = repoconfig.Parse(data); err != nil {
			return repoconfig.Config{}, "", err
		}
	}

	nested, err := p.store.FindBase(ctx, base, instructions.FileNames, maxNestedInstructions)
	if err != nil {
		return repoconfig.Config{}, "", err
	}
	guidance, err := instructions.Load(func(name string, maxBytes int) ([]byte, error) {
		return p.store.ReadBase(ctx, base, name, maxBytes)
	}, base.Commit, policy.Instructions, nested)
	if err != nil {
		return repoconfig.Config{}, "", err
	}
	// They also instruct whoever works on the repository next.
	policy.Protected = policy.Protected.WithFiles(guidance.Files)
	return policy, guidance.Text, nil
}

// withChecks adds what will be run, so that the model can run it itself first.
func withChecks(text string, checks []repoconfig.Check) string {
	if len(checks) == 0 {
		return text
	}
	var list strings.Builder
	list.WriteString("# Checks\n\nWhen you call finish, these commands run on your change, in a new copy of the repository without network access. All that apply to the changed files have to succeed.\n")
	for _, check := range checks {
		fmt.Fprintf(&list, "\n- %s: %s", check.Name, check.Run)
	}
	if text == "" {
		return list.String()
	}
	return text + "\n\n" + list.String()
}
