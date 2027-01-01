// Command agent-eval has the agent work on one issue in a running container, review a commit of a
// repository, or look for defects in one part of it, and prints how that went. It opens no pull request and needs no platform: the work stays in the container, for the
// caller to judge. The container must have the repository at repo/ in its working directory, and
// should have no network.
//
//	CLAUDE_CODE_OAUTH_TOKEN=... agent-eval -container ID -model MODEL < issue.md
//	CLAUDE_CODE_OAUTH_TOKEN=... agent-eval -review -repo DIR -base ID -commit ID -model MODEL < issue.md
//	CLAUDE_CODE_OAUTH_TOKEN=... agent-eval -plan -repo DIR -base ID -path DIR -model MODEL
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/confine"
)

const (
	repoDir       = "repo"
	maxIssueBytes = 1 << 20
)

// report is what is printed.
type report struct {
	// Finished says that the agent declared the work done, not that the work is right.
	Finished bool `json:"finished"`
	// Question is what the agent asked instead. There is nobody to answer it.
	Question string  `json:"question,omitempty"`
	Progress string  `json:"progress,omitempty"`
	Title    string  `json:"title,omitempty"`
	Summary  string  `json:"summary,omitempty"`
	Steps    int     `json:"steps,omitempty"`
	Tokens   int     `json:"tokens,omitempty"`
	Seconds  float64 `json:"seconds"`
	// Findings is set by a review that reported, also if it found nothing.
	Findings *[]agent.Finding `json:"findings,omitempty"`
	// Proposals is set by a plan that reported, also if it found nothing.
	Proposals *[]agent.Proposal `json:"proposals,omitempty"`
	Error     string            `json:"error,omitempty"`
	// Limit names the limit that ended the run. Such a run says little about what the agent can do.
	Limit string `json:"limit,omitempty"`
}

func main() {
	// Before anything else: the claude program is started through this one.
	confine.Main()
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent-eval:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout io.Writer) error {
	flags := flag.NewFlagSet("agent-eval", flag.ContinueOnError)
	var limits agent.Limits
	id := flags.String("container", "", "the running container")
	model := flags.String("model", "", "the model")
	docker := flags.String("docker", "docker", "the docker program")
	claude := flags.String("claude", "claude", "the claude program")
	review := flags.Bool("review", false, "review a commit instead")
	plan := flags.Bool("plan", false, "look for defects in one part of the commit -base instead")
	refactoring := flags.Bool("refactoring", false, "have a plan also propose refactorings")
	area := flags.String("path", "", "what a plan looks at: a directory, or all of the repository")
	var commits reviewed
	flags.StringVar(&commits.repo, "repo", "", "the repository of a review")
	flags.StringVar(&commits.base, "base", "", "the full id of the commit before the change")
	flags.StringVar(&commits.commit, "commit", "", "the full id of the commit to review")
	flags.IntVar(&limits.Steps, "steps", 200, "the most replies of the model")
	flags.IntVar(&limits.Tokens, "tokens", 20_000_000, "the most tokens, cached ones included")
	flags.DurationVar(&limits.Duration, "duration", 45*time.Minute, "the most time")
	if err := flags.Parse(args); err != nil {
		return err
	}
	switch {
	case *review && (commits.repo == "" || commits.base == "" || commits.commit == "" || *model == ""):
		return errors.New("-repo, -base, -commit and -model are required")
	case *plan && (commits.repo == "" || commits.base == "" || *model == ""):
		return errors.New("-repo, -base and -model are required")
	case !*review && !*plan && (*id == "" || *model == ""):
		return errors.New("-container and -model are required")
	}
	options := agent.ClaudeOptions{Program: *claude, Model: *model}
	for _, name := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		value := strings.TrimSpace(getenv(name))
		if value == "" {
			continue
		}
		if options.Credential != "" {
			return errors.New("set only one of CLAUDE_CODE_OAUTH_TOKEN and ANTHROPIC_API_KEY")
		}
		options.CredentialName, options.Credential = name, value
	}
	if options.Credential == "" {
		return errors.New("CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY is required")
	}
	issue, err := io.ReadAll(io.LimitReader(stdin, maxIssueBytes))
	if err != nil {
		return err
	}
	if !*plan && len(strings.TrimSpace(string(issue))) == 0 {
		return errors.New("the issue is empty")
	}

	job := agent.Job{
		Workspace: &container{docker: *docker, id: *id}, Dir: repoDir, Limits: limits,
		Ask: func(context.Context, agent.Question) (string, error) { return "", nil },
	}
	task := string(issue)
	if *review {
		work, err := os.MkdirTemp("", "agent-eval-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(work) }()
		if job, task, err = commits.job(ctx, work, task, limits); err != nil {
			return err
		}
	}
	if *plan {
		work, err := os.MkdirTemp("", "agent-eval-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(work) }()
		if job, task, err = commits.plan(ctx, work, *area, *refactoring, limits); err != nil {
			return err
		}
	}
	start := time.Now()
	outcome, err := agent.NewClaude(options, job).Run(ctx, task)
	result := report{
		Finished: err == nil && outcome.Question == nil, Title: outcome.Title, Summary: outcome.Summary,
		Steps: outcome.Steps, Tokens: outcome.Tokens, Seconds: time.Since(start).Seconds(),
	}
	if outcome.Question != nil {
		result.Question, result.Progress = outcome.Question.Text, outcome.Question.Progress
	}
	if outcome.Review != nil {
		findings := append([]agent.Finding{}, outcome.Review.Findings...)
		result.Findings = &findings
	}
	if outcome.Proposed != nil {
		result.Proposals = &outcome.Proposed.Proposals
	}
	if err != nil {
		result.Error, result.Limit = err.Error(), limitOf(err)
	}
	return json.NewEncoder(stdout).Encode(result)
}

func limitOf(err error) string {
	for name, limit := range map[string]error{
		"steps": agent.ErrStepLimit, "tokens": agent.ErrTokenLimit, "time": agent.ErrTimeLimit, "usage": agent.ErrUsageLimit,
	} {
		if errors.Is(err, limit) {
			return name
		}
	}
	return ""
}
