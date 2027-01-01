package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/config"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

// A workspace starts commands and file paths in /workspace. The repository is checked out under
// it, on the workspace's own disk: a working tree on the Volume is far slower.
const (
	repoDir    = "repo"
	workingDir = "/workspace/" + repoDir
)

// claudeProgram is looked up in PATH. Only an image built for it has it.
const claudeProgram = "claude"

// A deleted workspace's Pod stops within a few seconds; the run's directory is retried that long.
const (
	removeInterval = time.Second
	removeWait     = 15 * time.Second
)

// findTimeout bounds the last look for a pull request.
const findTimeout = 10 * time.Second

// platformAPI is what a run needs of the minerva API.
type platformAPI interface {
	workplace.API
	VolumeID(ctx context.Context, name string) (string, error)
	Exec(ctx context.Context, workspaceID string, command ...string) error
}

// pipeline is one run: fetch the repository, have the agent work on it in a new workspace until the
// repository's checks pass, and open a pull request with the result. A run can also end with a
// question; the run after the answer goes on with what was changed until then.
type pipeline struct {
	cfg config.Config
	api platformAPI
	// workspaces gives the agent's tools for a workspace.
	workspaces func(workspaceID string) agent.Workspace
	store      *gitrepo.Store
	host       codehost.Host
	// newEngine returns what works on the issue, for one run, newPlanner what looks for defects, and newReviewer
	// what reads the change that was made.
	newEngine   func(job agent.Job) agent.Engine
	newPlanner  func(job agent.Job) agent.Engine
	newReviewer func(job agent.Job) agent.Engine
}

// engineFor returns the engine the configuration asks for, with the model.
func engineFor(cfg config.Config, model string) func(agent.Job) agent.Engine {
	if cfg.Engine == config.EngineClaude {
		options := agent.ClaudeOptions{
			Program: claudeProgram, Model: model,
			CredentialName: cfg.ClaudeCredentialName, Credential: cfg.ClaudeCredential.Reveal(),
		}
		return func(job agent.Job) agent.Engine {
			return agent.NewClaude(options, job)
		}
	}
	return modelEngine(llm.New(cfg.LLMBaseURL, model, cfg.LLMAPIKey.Reveal(), nil), cfg.LLMContextTokens)
}

func modelEngine(model agent.Model, contextTokens int) func(agent.Job) agent.Engine {
	return func(job agent.Job) agent.Engine {
		return agent.New(model, contextTokens, job)
	}
}

// errBranchTaken means that the work's branch holds something this application did not push.
var errBranchTaken = errors.New("the branch of the work holds a commit that is not its own")

// Run implements work.Runner.
func (p *pipeline) Run(ctx context.Context, claim work.Claim, journal work.Journal) (work.Result, error) {
	log := slog.With("work", claim.Work.ID, "run", claim.RunID)
	// What earlier runs could not remove. A directory older than the longest life of a
	// workspace has no writer left.
	if err := p.store.Sweep(workplace.DefaultTTL); err != nil {
		log.Warn("remove old run directories", "error", err)
	}
	remote, err := p.host.Remote(ctx)
	if err != nil {
		return work.Result{}, err
	}
	if claim.Work.Kind == work.KindPlan {
		return p.plan(ctx, remote, claim, journal, log)
	}
	// Before anything is paid for: an earlier run may have got as far as the pull request.
	earlier, fix, done, err := p.earlier(ctx, remote, claim, journal)
	if done || err != nil {
		return earlier, err
	}
	if err := p.stillMarked(ctx, claim); err != nil {
		return earlier, err
	}
	if claim.Triage != nil {
		// The settings can have changed since they were read between the runs: then the work is begun.
		if result, err := p.triage(ctx, remote, claim, journal, log); !errors.Is(err, errTriageOff) {
			return result, err
		}
	}
	if claim.Split != nil {
		return p.checkParts(ctx, remote, claim, journal, log)
	}
	result, err := p.work(ctx, remote, claim, fix, journal, log)
	// The branch is also gone if it was deleted when its pull request was merged or closed.
	if errors.Is(err, gitrepo.ErrBranchMoved) && fix != nil {
		branch, branchErr := gitrepo.Branch(claim.Work.ID)
		if branchErr != nil {
			return earlier, branchErr
		}
		existing, ended := p.stillOpen(ctx, branch)
		if errors.Is(ended, errMerged) {
			earlier.Edited = existing.Head != "" && existing.Head != fix.commit
		}
		if ended != nil {
			err = ended
		}
	}
	switch {
	case errors.Is(err, gitrepo.ErrBranchMoved):
		// A person has gone on with it.
		log.Info("the branch of the work was changed by somebody else")
		return work.Result{PullRequestURL: earlier.PullRequestURL, CI: work.CISuperseded}, nil
	case errors.Is(err, errMerged):
		earlier.Merged = true
		return earlier, nil
	// A defect that could not be reproduced, or a refactoring that is not worth it, is left alone.
	case errors.Is(err, gitrepo.ErrNoChanges) && (claim.Work.Schedule != "" || claim.Work.Kind.Unasked()) && fix == nil:
		// It looked, and there is nothing to do this time.
		log.Info("there is nothing to change")
		return work.Result{}, nil
	case err != nil && result.PullRequestURL == "":
		// The pull request is still there, as it was.
		return earlier, err
	case err != nil:
		return result, err
	}
	return result, nil
}

// work has the agent work on the issue, or on the correction of its pull request, and publishes the
// result.
func (p *pipeline) work(ctx context.Context, remote codehost.Remote, claim work.Claim, fix *correction, journal work.Journal, log *slog.Logger) (work.Result, error) {
	limits, err := p.limitsFor(claim)
	if err != nil {
		return work.Result{}, err
	}
	volumeID, err := p.api.VolumeID(ctx, p.cfg.VolumeName)
	if err != nil {
		return work.Result{}, err
	}
	// The shared repository is made before the workspace that mounts it.
	base, err := p.baseFor(ctx, remote, claim, journal)
	if err != nil {
		return work.Result{}, err
	}
	// Settings that cannot be read end the run here.
	policy, guidance, err := p.readRepository(ctx, base)
	if err != nil {
		return work.Result{}, err
	}
	var closing sync.WaitGroup
	defer closing.Wait()
	workplaces := workplace.New(p.api, workplace.Spec{
		ProjectID:     p.cfg.ProjectID,
		EnvironmentID: p.cfg.EnvironmentID,
		VolumeID:      volumeID,
		Image:         p.cfg.WorkspaceImage,
		Plan:          workspacev1.WorkspacePlan(workspacev1.WorkspacePlan_value["WORKSPACE_PLAN_"+strings.ToUpper(p.cfg.WorkspacePlan)]),
		Opened:        journal.PlaceOpened,
	})
	closePlace := func(opened workplace.Workplace, release func()) error {
		err := p.closeWorkplace(ctx, workplaces, opened, release, log)
		if err == nil {
			journal.PlaceClosed(ctx, opened)
		}
		return err
	}
	opened, release, err := p.openWorkplace(ctx, workplaces, journal, claim.RunID)
	if err != nil {
		return work.Result{}, err
	}
	defer func() {
		// It does not undo the result: the workspace is removed later, or goes at its time limit.
		if closeErr := closePlace(opened, release); closeErr != nil {
			log.Warn("remove the workspace", "error", closeErr)
		}
	}()

	kept, err := p.checkOut(ctx, remote, opened, base, claim, fix)
	if err != nil {
		return work.Result{}, err
	}
	if kept == "" && claim.Kept != "" {
		log.Warn("what the work had changed is gone: it starts again from its base")
	}
	d := &draft{
		p: p, journal: journal, runID: claim.RunID, workID: claim.Work.ID, fix: fix, resumed: kept != "", bounded: claim.Work.Kind == work.KindRefactor, log: log, base: base, policy: policy, workplaces: workplaces, agentPlace: opened,
		limits: limits, used: journal.Used, issue: reviewIssue(claim), guidance: guidance,
		closeLater: func(opened workplace.Workplace, release func(), name string) {
			closing.Go(func() {
				if err := closePlace(opened, release); err != nil {
					log.Warn("remove the workspace of the checks", "workspace", name, "error", err)
				}
			})
		},
	}
	defer d.discard()
	job := agent.Job{
		Workspace: p.workspaces(opened.WorkspaceID), Dir: repoDir, Instructions: withChecks(guidance, policy.Checks), Verify: d.verify,
		Limits: limits, Used: d.wrote, Elsewhere: d.reviewUsed, Log: log,
	}
	// Nobody knows of work that nobody asked for before its pull request, so a question of it would not be seen.
	// The answers to the questions of the parts of one task could not be told apart on its issue.
	if len(claim.Work.Questions) < work.MaxQuestions && !claim.Work.Kind.Unasked() && claim.Work.Parent == "" {
		job.Ask = d.ask
	}
	outcome, err := p.newEngine(job).Run(ctx, p.assignment(claim, base, kept, fix))
	done, summary := d.accepted, outcome.Summary
	switch {
	// What had passed is published if the correction of the findings came to nothing. An outage or a
	// refused key is another matter: the run is tried again, or stops.
	case err != nil && d.held != nil && ctx.Err() == nil && fault.KindOf(err) == fault.Permanent:
		log.Warn("the findings of the review were not corrected", "reason", failureCode(err))
		done, summary = d.held, d.held.summary
	case err != nil:
		return work.Result{}, fmt.Errorf("agent: %w", err)
	}
	if err == nil && outcome.Question != nil {
		log.Info("asked a question", "number", len(claim.Work.Questions)+1, "steps", outcome.Steps, "tokens", outcome.Tokens)
		return work.Result{Question: d.asked}, nil
	}
	if done == nil {
		return work.Result{}, errors.New("the agent finished without its work being verified")
	}
	url, err := p.publish(ctx, claim.Work, base, *done, summary, fix, journal, log)
	if err != nil {
		return work.Result{PullRequestURL: url}, err
	}
	log.Info("published a pull request", "correction", fix != nil, "base", base.Commit, "steps", d.written.steps, "tokens", d.written.tokens, "fix_attempts", d.failed)
	return work.Result{PullRequestURL: url, LookAgain: ciInterval}, nil
}

// Forget implements work.Runner.
func (p *pipeline) Forget(unended func() ([]string, error)) error {
	return p.store.ForgetWork(unended)
}

// checkOut makes the working tree in the agent's workspace: at what the work has changed so far, or at
// its base if that is nothing or gone. It returns the commit, or "" in the second case.
func (p *pipeline) checkOut(ctx context.Context, remote codehost.Remote, opened workplace.Workplace, base gitrepo.Base, claim work.Claim, fix *correction) (string, error) {
	commands := cloneCommands(base)
	// Before anything of the repository runs there.
	kept, err := p.handOver(ctx, remote, opened.TaskID, claim.Work.ID, base, claim.Kept, fix)
	if err != nil {
		return "", err
	}
	if kept != "" {
		bundle := path.Join(workplace.ResultDir, gitrepo.HandOverName)
		commands = append(commands, gitrepo.CheckoutCommand(workingDir, bundle, kept), gitrepo.StartCommand(workingDir, kept))
	}
	return kept, p.exec(ctx, opened.WorkspaceID, commands...)
}

// CleanUp implements work.Runner.
func (p *pipeline) CleanUp(ctx context.Context, leftover work.Leftover) error {
	return p.closeWorkplace(ctx, workplace.New(p.api, workplace.Spec{}), leftover.Place, func() {}, slog.With("run", leftover.RunID))
}

// limitsFor is what the runs before have left of the work's steps and tokens. The time is each run's.
// It fails if the day has not as many tokens left: the work is put off as a whole, for a short while if
// only what other runs may still use stands in the way.
func (p *pipeline) limitsFor(claim work.Claim) (agent.Limits, error) {
	steps, tokens := claim.Work.Steps-claim.StepsBefore, claim.Work.Tokens-claim.TokensBefore
	limits := agent.Limits{Steps: p.cfg.MaxSteps - steps, Tokens: p.cfg.MaxTokens - tokens, Duration: p.cfg.MaxDuration}
	switch {
	case limits.Steps <= 0:
		return agent.Limits{}, fmt.Errorf("%w (%d steps)", agent.ErrStepLimit, steps)
	case limits.Tokens <= 0:
		return agent.Limits{}, fmt.Errorf("%w (%d used)", agent.ErrTokenLimit, tokens)
	case limits.Tokens > claim.TokensLeftToday+claim.TokensReserved:
		return agent.Limits{}, work.ErrDailyLimit
	case limits.Tokens > claim.TokensLeftToday:
		return agent.Limits{}, work.ErrTokensReserved
	}
	return limits, nil
}

// baseFor returns the commit the work starts from. The first run chooses it, and it stays the same
// from then on: settings, instructions and the difference are all relative to it.
func (p *pipeline) baseFor(ctx context.Context, remote codehost.Remote, claim work.Claim, journal work.Journal) (gitrepo.Base, error) {
	tip, err := p.store.Sync(ctx, remote)
	if err != nil {
		return gitrepo.Base{}, err
	}
	if claim.Base.Commit == "" {
		return tip, journal.SaveBase(ctx, tip)
	}
	return claim.Base, p.store.Keep(ctx, remote, claim.Base)
}

// openWorkplace waits until there may be one more workspace and opens a workplace. release is to be
// handed to closeWorkplace.
func (p *pipeline) openWorkplace(ctx context.Context, workplaces *workplace.Manager, journal work.Journal, name string) (workplace.Workplace, func(), error) {
	release, err := journal.TakeSlot(ctx)
	if err != nil {
		return workplace.Workplace{}, nil, fmt.Errorf("wait for a workspace slot: %w", err)
	}
	opened, err := workplaces.Open(ctx, name)
	if err != nil {
		release()
		return workplace.Workplace{}, nil, err
	}
	return opened, release, nil
}

// closeWorkplace removes a workplace and its directory of the Volume.
func (p *pipeline) closeWorkplace(ctx context.Context, workplaces *workplace.Manager, opened workplace.Workplace, release func(), log *slog.Logger) error {
	err := workplaces.Close(ctx, opened)
	// Also if it failed: nothing would give the slot back later, and the platform makes a workspace wait
	// for the quota.
	release()
	// After the workspace is deleted. A failure does not count: Sweep tries again.
	if removeErr := p.store.RemoveWhenFree(ctx, opened.TaskID, removeInterval, removeWait); removeErr != nil {
		log.Warn("remove the run directory", "error", removeErr)
	}
	return err
}

// publish pushes the accepted commit to the work's branch, and opens the pull request or has it tell about
// the correction. What it is about
// to do is stored first, so that another run can finish it. What comes from the workspace is
// published, so the credentials are removed from it. An error with a URL means that a correction was pushed.
func (p *pipeline) publish(ctx context.Context, claimed work.Work, base gitrepo.Base,
	done accepted, summary string, fix *correction, journal work.Journal, log *slog.Logger) (string, error) {
	workID := claimed.ID
	branch, err := gitrepo.Branch(workID)
	if err != nil {
		return "", err
	}
	var tests []codehost.ChangedFile
	for _, change := range done.changedTests {
		tests = append(tests, codehost.ChangedFile{
			Path: p.cfg.Redact(codehost.PlainText(change.Path)), Deleted: change.Kind == gitrepo.Deleted,
		})
	}
	var generated []string
	for _, path := range done.generated {
		generated = append(generated, p.cfg.Redact(codehost.PlainText(path)))
	}
	request := codehost.PullRequest{
		Branch: branch, Base: base.Branch, Title: done.title, Summary: p.cfg.Redact(codehost.PlainText(summary)),
		Checks: done.checks, ChangedTests: tests, Issue: claimed.IssueNumber, Found: claimed.Kind.Unasked(), Refactoring: claimed.Kind == work.KindRefactor, Overlaps: p.overlaps(ctx, branch, done.commit, log),
		Review: p.shownReview(done.review), Generated: generated,
	}
	publication := work.Publication{Commit: done.commit.ID, PullRequest: request, Hold: holdOf(done.checks, done.review, done.changedTests, done.commit.ID),
		Generated: done.generated}
	// What a plan found is for a person to judge.
	if claimed.Kind.Unasked() {
		publication.Hold = work.NoteNobodyAsked
	}
	if fix != nil {
		publication.PullRequest.Title = fix.title
		publication.Previous, publication.Revision, publication.Answered = fix.commit, fix.revision, fix.answered
		publication.Readied, publication.Lifted = fix.readied, fix.lifted
		if !fix.requested {
			publication.Fixes = fix.fixes + 1
		}
	}
	// If CI fails, the work goes on from here. The branch has it too, so this may fail.
	if err := p.store.SaveWork(ctx, workID, done.result, base, done.commit.ID); err != nil {
		log.Warn("keep what is published", "error", err)
	}
	if fix != nil {
		if _, err := p.stillOpen(ctx, branch); err != nil {
			return "", err
		}
	}
	if err := journal.SavePublication(ctx, publication); err != nil {
		return "", err
	}
	// The agent may have taken longer than a token lasts.
	remote, err := p.host.Remote(ctx)
	if err != nil {
		return "", err
	}
	if err := journal.Confirm(ctx); err != nil {
		return "", err
	}
	if _, err := p.store.Push(ctx, done.result, remote, base, done.commit.ID, workID); err != nil {
		if fix == nil {
			return "", err
		}
		// It says only that it was refused. Was it because the branch has moved?
		tip, tipErr := p.store.RemoteTip(ctx, remote, branch)
		if tipErr == nil && tip != fix.commit && tip != done.commit.ID {
			return "", gitrepo.ErrBranchMoved
		}
		if tipErr != nil || tip != done.commit.ID {
			return "", err
		}
	}
	if fix != nil {
		return fix.url, p.updatePullRequest(ctx, fix.number, publication.PullRequest, journal)
	}
	return p.openPullRequest(ctx, request, journal)
}

// openPullRequest opens the pull request of a branch that was pushed.
func (p *pipeline) openPullRequest(ctx context.Context, request codehost.PullRequest, journal work.Journal) (string, error) {
	if err := journal.Confirm(ctx); err != nil {
		return "", err
	}
	url, err := p.host.OpenPullRequest(ctx, request)
	if err == nil {
		return url, nil
	}
	// It may be there although the answer was lost, or the work canceled meanwhile.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), findTimeout)
	defer cancel()
	if existing, found, findErr := p.host.FindPullRequest(ctx, request.Branch); findErr == nil && found && !existing.Closed {
		return existing.URL, nil
	}
	return "", fmt.Errorf("the work is on the branch %s, but has no pull request: %w", request.Branch, err)
}

// cloneCommands make the repository's working tree in a new workspace, ready to commit in.
func cloneCommands(base gitrepo.Base) [][]string {
	return [][]string{
		gitrepo.CloneCommand(path.Join(workplace.SharedDir, gitrepo.SharedRepoName), workingDir),
		gitrepo.StartCommand(workingDir, base.Commit),
		{"git", "-C", workingDir, "config", "user.name", "agent-orchestrator"},
		{"git", "-C", workingDir, "config", "user.email", "agent@example.invalid"},
	}
}

// limitCode names the limit of the agent that err is, if it is one.
func limitCode(err error) (string, bool) {
	for _, known := range []struct {
		err  error
		code string
	}{
		{agent.ErrStepLimit, work.FailureStepLimit}, {agent.ErrTokenLimit, work.FailureTokenLimit},
		{agent.ErrTimeLimit, work.FailureTimeLimit}, {agent.ErrContextLimit, work.FailureContextLimit},
	} {
		if errors.Is(err, known.err) {
			return known.code, true
		}
	}
	return "", false
}

// failureCode names a failure for the statistics.
func failureCode(err error) string {
	if code, ok := limitCode(err); ok {
		return code
	}
	for _, known := range []struct {
		err  error
		code string
	}{
		{work.ErrTookTooLong, work.FailureTimeLimit}, {errChecksFailed, work.FailureChecksFailed}, {errCheckNotRun, work.FailureCheckNotRun},
		{gitrepo.ErrRefused, work.FailureRefused}, {gitrepo.ErrNoChanges, work.FailureNoChanges}, {errBranchTaken, work.FailureBranchTaken},
		{errCIFailed, work.FailureCIFailed}, {errTooLarge, work.FailureRefused},
	} {
		if errors.Is(err, known.err) {
			return known.code
		}
	}
	return work.FailureOther
}

func (p *pipeline) exec(ctx context.Context, workspaceID string, commands ...[]string) error {
	for _, command := range commands {
		if err := p.api.Exec(ctx, workspaceID, command...); err != nil {
			return fmt.Errorf("run a command in the workspace: %w", err)
		}
	}
	return nil
}
