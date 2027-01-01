package release

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	paas "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/sdk/go/status"
)

// releaseColumns is the table layout; url is the Application's public URL
// (every Release of an Application shares it), "" for a worker.
func releaseColumns(url string) []cmdutil.Column[*releasev1.Release] {
	return []cmdutil.Column[*releasev1.Release]{
		{Header: "ID", Value: func(r *releasev1.Release) string { return r.ReleaseId }},
		{Header: "APPLICATION", Value: func(r *releasev1.Release) string { return r.ApplicationId }},
		{Header: "BUILD", Value: func(r *releasev1.Release) string { return r.BuildId }},
		{Header: "STATUS", Value: func(r *releasev1.Release) string { return status.Label(r.GetStatus().GetPhase()) }},
		{Header: "REASON", Value: func(r *releasev1.Release) string { return r.GetStatus().GetReason() }},
		{Header: "TRAFFIC", Value: func(r *releasev1.Release) string { return strconv.Itoa(int(r.TrafficPercentage)) + "%" }},
		{Header: "URL", Value: func(*releasev1.Release) string { return url }},
		{Header: "CREATED_AT", Value: func(r *releasev1.Release) string { return cmdutil.FormatTime(r.CreateTime) }},
	}
}

// applicationURL resolves the Application's public URL. The URL is a
// convenience on top of the Release data, so a failed lookup (e.g. the caller
// may read Releases but not Applications) is reported on stderr instead of
// failing the command.
func applicationURL(cmd *cobra.Command, client *paas.Client, project, environment, applicationID string) string {
	app, err := client.Application.GetApplication(cmd.Context(), project, environment, applicationID)
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: URL not shown, could not read Application %s: %s\n", applicationID, cmdutil.FriendlyError(err, cmdutil.Verbose(cmd)))
		return ""
	}
	return cmdutil.PublicURL(app.GetHostname())
}

// parseProbe turns a --readiness-probe/--liveness-probe spec into a Probe:
// "tcp", "http:/path" or "exec:cmd arg...". An empty spec means no probe so the
// server applies its default. Timing fields are left to the server defaults.
func parseProbe(flag, spec string) (*releasev1.Probe, error) {
	if spec == "" {
		return nil, nil
	}
	kind, rest, hasRest := strings.Cut(spec, ":")
	switch kind {
	case "tcp":
		if hasRest {
			return nil, fmt.Errorf("invalid --%s %q: tcp takes no argument", flag, spec)
		}
		return &releasev1.Probe{Type: releasev1.ProbeType_PROBE_TYPE_TCP}, nil
	case "http":
		if !strings.HasPrefix(rest, "/") {
			return nil, fmt.Errorf("invalid --%s %q: want http:/path", flag, spec)
		}
		return &releasev1.Probe{Type: releasev1.ProbeType_PROBE_TYPE_HTTP, Path: rest}, nil
	case "exec":
		cmd := strings.Fields(rest)
		if len(cmd) == 0 {
			return nil, fmt.Errorf("invalid --%s %q: want exec:command [arg...]", flag, spec)
		}
		return &releasev1.Probe{Type: releasev1.ProbeType_PROBE_TYPE_EXEC, Command: cmd}, nil
	}
	return nil, fmt.Errorf("invalid --%s %q: want tcp, http:/path or exec:command", flag, spec)
}

// rolloutFlags holds the rollout-strategy flags of `releases create`.
type rolloutFlags struct {
	rollout         string
	canarySteps     []int32
	analysisProfile string
}

// toStrategy returns nil for the default rolling update so the server
// applies its own default; canary needs steps, rolling update forbids them
// (mirrors the server's validation to fail before the round trip).
func (r rolloutFlags) toStrategy() (*releasev1.RolloutStrategy, error) {
	switch strings.ToLower(r.rollout) {
	case "", "rolling":
		if len(r.canarySteps) > 0 {
			return nil, fmt.Errorf("--canary-step requires --rollout canary")
		}
		if r.analysisProfile != "" {
			return nil, fmt.Errorf("--analysis-profile requires --rollout canary")
		}
		return nil, nil
	case "canary":
		if len(r.canarySteps) == 0 {
			return nil, fmt.Errorf("--rollout canary requires at least one --canary-step")
		}
		steps := make([]*releasev1.CanaryStep, 0, len(r.canarySteps))
		for _, w := range r.canarySteps {
			steps = append(steps, &releasev1.CanaryStep{Weight: w})
		}
		rs := &releasev1.RolloutStrategy{Type: releasev1.RolloutType_ROLLOUT_TYPE_CANARY, CanarySteps: steps}
		if r.analysisProfile != "" {
			rs.Analysis = &releasev1.RolloutAnalysis{Enabled: true, Profile: r.analysisProfile}
		}
		return rs, nil
	}
	return nil, fmt.Errorf("unknown --rollout %q: want rolling or canary", r.rollout)
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, application, build, config string
	var port int32
	var envPairs, command, containerArgs []string
	var readiness, liveness string
	var promote bool
	var wait cmdutil.WaitFlags
	var requestID string
	var ro rolloutFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Release from a succeeded Build",
		Long: `Create a Release from a succeeded Build.

Creating a Release does not deploy it: the Release stays PENDING until it is
promoted. Pass --promote to create and activate it in one step, or run
'minerva releases promote <id>' afterwards.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if wait.Wait && !promote {
				return fmt.Errorf("--wait needs --promote: a Release that is not promoted never becomes active")
			}
			env, err := parseEnv(envPairs)
			if err != nil {
				return err
			}
			strategy, err := ro.toStrategy()
			if err != nil {
				return err
			}
			readinessProbe, err := parseProbe("readiness-probe", readiness)
			if err != nil {
				return err
			}
			livenessProbe, err := parseProbe("liveness-probe", liveness)
			if err != nil {
				return err
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if application, err = cmdutil.ResolveApplication(cmd.Context(), client.Application, project, environment, application); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			rel, err := client.Release.CreateRelease(cmd.Context(), &releasev1.CreateReleaseRequest{
				ProjectId: project, EnvironmentId: environment, ApplicationId: application,
				BuildId: build, ConfigRef: config,
				Container: &releasev1.Container{
					Port: port, Env: env, Command: command, Args: containerArgs,
					ReadinessProbe: readinessProbe, LivenessProbe: livenessProbe,
				},
				RolloutStrategy: strategy,
				RequestId:       requestID,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Created release %s.\n", rel.ReleaseId)
			if !promote && status.Available(rel.GetStatus()) {
				// A retry with --request-id found the Release already deployed.
				fmt.Fprintf(cmdutil.Notes(cmd), "It is already active.\n")
				return cmdutil.PrintDocument(cmd, rel)
			}
			if !promote {
				fmt.Fprintf(cmdutil.Notes(cmd), "It is not deployed yet. To activate it, run:\n  minerva releases promote %s --project %s --environment %s\n(or pass --promote to 'releases create' to do both in one step)\n",
					rel.ReleaseId, project, environment)
				return cmdutil.PrintDocument(cmd, rel)
			}
			promoted, err := client.Release.PromoteRelease(cmd.Context(), project, environment, rel.ReleaseId)
			if err != nil {
				return errors.Join(cmdutil.PrintDocument(cmd, rel), cmdutil.FriendlyError(err, cmdutil.Verbose(cmd)))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Promoting release %s.\n", rel.ReleaseId)
			if !wait.Wait {
				return cmdutil.PrintDocument(cmd, promoted)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, promoted, func() (*releasev1.Release, error) {
				return client.Release.WaitRelease(ctx, project, environment, rel.ReleaseId, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for release %s: %w", rel.ReleaseId, err)
			}
			if !status.Available(done.GetStatus()) {
				return fmt.Errorf("release %s did not become active (%s)", rel.ReleaseId, status.Summary(done.GetStatus()))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Release %s is active.\n", rel.ReleaseId)
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVar(&promote, "promote", false, "activate the Release right after creating it (otherwise it stays In progress/AwaitingPromotion until 'releases promote')")
	cmd.Flags().StringVar(&application, "application", "", "Application (name or id) the Release belongs to (required)")
	cmd.Flags().StringVar(&build, "build", "", "ID of the succeeded Build whose image to run (required)")
	cmd.Flags().Int32Var(&port, "port", 0, "container port traffic is routed to, 1-65535 (required for a web application; a worker may omit it or set an internal TCP port)")
	cmd.Flags().StringVar(&config, "config", "", "name of a ConfigRevision in the same Environment (optional)")
	cmd.Flags().StringArrayVar(&envPairs, "env", nil, "literal, non-secret NAME=VALUE environment variable (repeatable)")
	cmd.Flags().StringArrayVar(&command, "command", nil, "override the image entrypoint (repeatable, one element per flag)")
	cmd.Flags().StringArrayVar(&containerArgs, "arg", nil, "argument passed to the container command (repeatable)")
	cmd.Flags().StringVar(&readiness, "readiness-probe", "", "readiness probe: tcp, http:/path or exec:command [arg...] (default: TCP check on the port)")
	cmd.Flags().StringVar(&liveness, "liveness-probe", "", "liveness probe: tcp, http:/path or exec:command [arg...] (default: none)")
	cmd.Flags().StringVar(&ro.rollout, "rollout", "", "rolling (default) or canary")
	cmd.Flags().Int32SliceVar(&ro.canarySteps, "canary-step", nil, "traffic percentage for a canary step, 1-100 (repeatable, canary only)")
	cmd.Flags().StringVar(&ro.analysisProfile, "analysis-profile", "", "platform analysis profile for canary steps (canary only)")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value returns the release the first call created")
	wait.Add(cmd, "the Release to become active (needs --promote)")
	cmd.MarkFlagRequired("application")
	cmd.MarkFlagRequired("build")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Get a Release",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			r, err := client.Release.GetRelease(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			url := applicationURL(cmd, client, project, environment, r.ApplicationId)
			return cmdutil.PrintOne(cmd.OutOrStdout(), format, r, releaseColumns(url))
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, application string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List an Application's Releases",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if application, err = cmdutil.ResolveApplication(cmd.Context(), client.Application, project, environment, application); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			items, err := cmdutil.Collect(client.Release.ListReleases(cmd.Context(), project, environment, application), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			url := applicationURL(cmd, client, project, environment, application)
			return cmdutil.Print(cmd.OutOrStdout(), format, items, releaseColumns(url))
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&application, "application", "", "Application (name or id) whose Releases to list (required)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	cmd.MarkFlagRequired("application")
	return cmd
}

func newPromoteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "promote <id>",
		Short: "Make a never-activated Release the active one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			rel, err := client.Release.PromoteRelease(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, rel, "Promoting release %s.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newRollbackCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "rollback <id>",
		Short: "Make a previously active Release the active one again",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			rel, err := client.Release.RollbackRelease(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, rel, "Rolling back to release %s.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

// parseEnv turns repeated --env NAME=VALUE flags into EnvVars.
func parseEnv(pairs []string) ([]*releasev1.EnvVar, error) {
	parsed, err := cmdutil.ParseEnvPairs(pairs)
	if err != nil {
		return nil, err
	}
	env := make([]*releasev1.EnvVar, len(parsed))
	for i, p := range parsed {
		env[i] = &releasev1.EnvVar{Name: p.Name, Value: p.Value}
	}
	return env, nil
}
