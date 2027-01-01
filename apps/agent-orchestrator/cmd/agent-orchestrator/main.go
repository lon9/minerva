// Command agent-orchestrator takes one issue at a time and, in an isolated workspace, has an agent
// work on it. See docs/design/agent-orchestrator-design.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/config"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/confine"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/platform"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/server"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workdb"
	"github.com/lon9/minerva/sdk/go/auth"
)

const shutdownTimeout = 10 * time.Second

func main() {
	// Before anything else: the claude program is started through this one.
	confine.Main()
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx, os.Getenv, auth.DefaultWorkloadIdentityTokenPath)
	stop()
	if err != nil {
		slog.Error("exit", "error", err)
		os.Exit(1)
	}
}

// serve wires the orchestrator and runs it until ctx ends.
func serve(ctx context.Context, getenv func(string) string, tokenPath string) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}

	if cfg.Engine == config.EngineClaude {
		version, err := agent.CheckClaude(ctx, claudeProgram)
		if err != nil {
			return fmt.Errorf("AGENT_ENGINE is %s: %w", cfg.Engine, err)
		}
		slog.Info("claude can be run", "version", version)
	}

	api, err := platform.Connect(ctx, cfg.APIURL, tokenPath, cfg.ProjectID, cfg.EnvironmentID)
	if err != nil {
		return fmt.Errorf("connect to the platform: %w", err)
	}
	defer func() { _ = api.Close() }()

	store, err := gitrepo.New(cfg.VolumeDir, os.TempDir())
	if err != nil {
		return err
	}
	database, err := workdb.Open(ctx, cfg.DatabaseURL.Reveal(), cfg.DatabaseCACert,
		work.DailyLimits{Works: cfg.DailyWorks, Tokens: cfg.DailyTokens, WorkTokens: cfg.MaxTokens},
		work.Concurrency{Works: cfg.MaxConcurrentWorks, Unasked: cfg.MaxConcurrentUnaskedWorks, Workspaces: cfg.MaxWorkspaces})
	if err != nil {
		return err
	}
	defer database.Close()
	// Other processes may mount the Volume too.
	store.LockWith(func(ctx context.Context) (func(), error) {
		held, err := database.Lock(ctx, work.LockRepository)
		if err != nil {
			return nil, err
		}
		return held.Release, nil
	})
	// Before the worker starts: a second process on the port would work beside the first.
	listener, err := net.Listen("tcp", net.JoinHostPort("", cfg.Port))
	if err != nil {
		return err
	}
	host, err := hostFor(cfg)
	if err != nil {
		return err
	}
	works := work.NewManager(database, &pipeline{
		cfg:         cfg,
		api:         api,
		workspaces:  func(id string) agent.Workspace { return api.Workspace(id) },
		store:       store,
		host:        host,
		newEngine:   engineFor(cfg, cfg.LLMModel),
		newPlanner:  engineFor(cfg, cfg.PlanModel),
		newReviewer: engineFor(cfg, cfg.ReviewModel),
	}, work.Options{Redact: cfg.Redact, FailureCode: failureCode, Retention: cfg.Retention, MaxRuns: cfg.MaxConcurrentWorksPerPod})
	defer works.Shutdown()

	slog.Info("listening", "port", cfg.Port)
	return serveHTTP(ctx, listener, server.New(works), works.Shutdown)
}

// hostFor returns the repository, signed in as the GitHub App if there is one.
func hostFor(cfg config.Config) (codehost.Host, error) {
	if cfg.GitHubAppID != "" {
		return codehost.NewGitHubApp(cfg.GitHubRepository, cfg.GitHubAppID, cfg.GitHubAppKey.Reveal())
	}
	return codehost.NewGitHub(cfg.GitHubRepository, cfg.GitHubToken.Reveal()), nil
}

// serveHTTP serves handler until ctx ends. It then calls cancelRuns, which returns when the runs
// have cleaned up, and waits for it.
func serveHTTP(ctx context.Context, listener net.Listener, handler http.Handler, cancelRuns func()) error {
	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- httpServer.Serve(listener) }()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// Cancel the run at once, not after the HTTP server: its cleanup needs the grace period.
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		cancelRuns()
	}()
	defer func() { <-stopped }()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
