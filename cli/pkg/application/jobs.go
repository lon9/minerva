package application

import (
	"context"
	"fmt"
	"iter"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

var jobColumns = []cmdutil.Column[*applicationv1.Job]{
	{Header: "ID", Value: func(j *applicationv1.Job) string { return j.JobId }},
	{Header: "NAME", Value: func(j *applicationv1.Job) string { return j.GetName() }},
	{Header: "DISPLAY_NAME", Value: func(j *applicationv1.Job) string { return j.GetSettings().GetDisplayName() }},
	{Header: "BUILD", Value: func(j *applicationv1.Job) string { return j.GetSettings().GetBuildId() }},
	{Header: "SCHEDULE", Value: func(j *applicationv1.Job) string { return j.GetSettings().GetSchedule() }},
	{Header: "LAST_SCHEDULED_AT", Value: func(j *applicationv1.Job) string { return cmdutil.FormatTime(j.LastScheduleTime) }},
	{Header: "CREATED_AT", Value: func(j *applicationv1.Job) string { return cmdutil.FormatTime(j.CreateTime) }},
}

var jobRunColumns = []cmdutil.Column[*applicationv1.JobRun]{
	{Header: "RUN", Value: func(r *applicationv1.JobRun) string { return r.RunName }},
	{Header: "TRIGGER", Value: func(r *applicationv1.JobRun) string { return runTriggerName(r.Trigger) }},
	{Header: "STATUS", Value: func(r *applicationv1.JobRun) string { return cmdutil.StatusLabel(r.GetStatus()) }},
	{Header: "STARTED_AT", Value: func(r *applicationv1.JobRun) string { return cmdutil.FormatTime(r.StartTime) }},
	{Header: "COMPLETED_AT", Value: func(r *applicationv1.JobRun) string { return cmdutil.FormatTime(r.CompletionTime) }},
	{Header: "FAILED_PODS", Value: func(r *applicationv1.JobRun) string { return fmt.Sprint(r.FailedPods) }},
	{Header: "REASON", Value: func(r *applicationv1.JobRun) string { return cmdutil.StatusReason(r.GetStatus()) }},
}

func runTriggerName(t applicationv1.JobRunTrigger) string {
	switch t {
	case applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_MANUAL:
		return "manual"
	case applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_SCHEDULE:
		return "schedule"
	}
	return ""
}

// NewJobsCommand builds the `minerva jobs` command tree (ADR-0085). Jobs belong
// to the same service as Applications, so the tree lives in this package.
func NewJobsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "jobs",
		Short:         "Create, run and manage Jobs (run-to-completion workloads)",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newJobCreateCommand(f),
		newJobGetCommand(f),
		newJobListCommand(f),
		newJobUpdateCommand(f),
		newJobRunCommand(f),
		newJobRunsCommand(f),
		newJobDeleteCommand(f),
	)
	return root
}

// jobFlags are the Job settings shared by `jobs create` and `jobs update`.
type jobFlags struct {
	name, displayName, build, config, schedule, concurrency string
	startingDeadline, activeDeadline, backoff               int32
	command, args, env                                      []string
	sizing                                                  sizingFlags
	volumes                                                 volumeFlags
}

func (j *jobFlags) register(cmd *cobra.Command) {
	j.volumes.register(cmd)
	cmd.Flags().StringVar(&j.displayName, "display-name", "", "Job display name (on create, defaults to --name)")
	cmd.Flags().StringVar(&j.build, "build", "", "ID of the succeeded Build whose image the Job runs")
	cmd.Flags().StringArrayVar(&j.command, "command", nil, "override the image entrypoint (repeatable, one element per flag)")
	cmd.Flags().StringArrayVar(&j.args, "arg", nil, "argument passed to the command (repeatable)")
	cmd.Flags().StringArrayVar(&j.env, "env", nil, "literal, non-secret NAME=VALUE environment variable (repeatable)")
	cmd.Flags().StringVar(&j.config, "config", "", "name of a ConfigRevision in the same Environment (optional)")
	cmd.Flags().StringVar(&j.schedule, "schedule", "", "five-field cron expression in UTC, e.g. \"0 3 * * *\"; empty means run only with `jobs run`")
	cmd.Flags().StringVar(&j.concurrency, "concurrency", "", "forbid (default) or allow: what a scheduled run does while the previous one is going")
	cmd.Flags().Int32Var(&j.startingDeadline, "starting-deadline", 0, "how late a scheduled run may still start, in seconds (default 60)")
	cmd.Flags().Int32Var(&j.activeDeadline, "active-deadline", 0, "longest one run may take, in seconds, at most 21600 (default 3600)")
	cmd.Flags().Int32Var(&j.backoff, "backoff-limit", 0, "how many times a failed Pod is retried within one run, 0-6 (default 0)")
	j.sizing.registerResources(cmd)
}

// anyChanged reports whether at least one of the named flags was given.
func anyChanged(cmd *cobra.Command, names ...string) bool {
	for _, n := range names {
		if cmd.Flags().Changed(n) {
			return true
		}
	}
	return false
}

var jobResourceFlagNames = []string{"cpu-request", "memory-request", "cpu-limit", "memory-limit"}

func parseConcurrency(v string) (applicationv1.JobConcurrencyPolicy, error) {
	switch strings.ToLower(v) {
	case "":
		return applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_UNSPECIFIED, nil
	case "forbid":
		return applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_FORBID, nil
	case "allow":
		return applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_ALLOW, nil
	}
	return 0, fmt.Errorf("unknown --concurrency %q: want forbid or allow", v)
}

// settingsForCreate turns every flag into settings; unset ones stay empty so
// the server applies its defaults.
func (j *jobFlags) settingsForCreate() (*applicationv1.JobSettings, error) {
	policy, err := parseConcurrency(j.concurrency)
	if err != nil {
		return nil, err
	}
	env, err := parseJobEnv(j.env)
	if err != nil {
		return nil, err
	}
	return &applicationv1.JobSettings{
		DisplayName: j.displayName, BuildId: j.build,
		Container:               &applicationv1.JobContainer{Command: j.command, Args: j.args, Env: env},
		ConfigRef:               j.config,
		Resources:               j.sizing.resources(),
		Schedule:                j.schedule,
		ConcurrencyPolicy:       policy,
		StartingDeadlineSeconds: j.startingDeadline, ActiveDeadlineSeconds: j.activeDeadline, BackoffLimit: j.backoff,
	}, nil
}

// applyTo copies the flags that were given into settings and returns the update_mask paths they
// stand for. UpdateJob changes only those paths, so the Job is not read first.
func (j *jobFlags) applyTo(cmd *cobra.Command, settings *applicationv1.JobSettings) ([]string, error) {
	settings.Container = &applicationv1.JobContainer{}
	var paths []string
	set := func(flag, path string, apply func() error) error {
		if !cmd.Flags().Changed(flag) {
			return nil
		}
		paths = append(paths, "settings."+path)
		return apply()
	}
	steps := []struct {
		flag, path string
		apply      func() error
	}{
		{"display-name", "display_name", func() error { settings.DisplayName = j.displayName; return nil }},
		{"build", "build_id", func() error { settings.BuildId = j.build; return nil }},
		{"command", "container.command", func() error { settings.Container.Command = j.command; return nil }},
		{"arg", "container.args", func() error { settings.Container.Args = j.args; return nil }},
		{"env", "container.env", func() error {
			env, err := parseJobEnv(j.env)
			settings.Container.Env = env
			return err
		}},
		{"config", "config_ref", func() error { settings.ConfigRef = j.config; return nil }},
		{"schedule", "schedule", func() error { settings.Schedule = j.schedule; return nil }},
		{"concurrency", "concurrency_policy", func() error {
			policy, err := parseConcurrency(j.concurrency)
			settings.ConcurrencyPolicy = policy
			return err
		}},
		{"starting-deadline", "starting_deadline_seconds", func() error { settings.StartingDeadlineSeconds = j.startingDeadline; return nil }},
		{"active-deadline", "active_deadline_seconds", func() error { settings.ActiveDeadlineSeconds = j.activeDeadline; return nil }},
		{"backoff-limit", "backoff_limit", func() error { settings.BackoffLimit = j.backoff; return nil }},
	}
	for _, st := range steps {
		if err := set(st.flag, st.path, st.apply); err != nil {
			return nil, err
		}
	}
	if anyChanged(cmd, jobResourceFlagNames...) {
		settings.Resources = j.sizing.resources()
		paths = append(paths, "settings.resources")
	}
	return paths, nil
}

var jobSettingFlagNames = append([]string{
	"display-name", "build", "command", "arg", "env", "config", "schedule", "concurrency",
	"starting-deadline", "active-deadline", "backoff-limit", volumeFlag,
}, jobResourceFlagNames...)

func newJobCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var jf jobFlags
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Job from a succeeded Build",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			settings, err := jf.settingsForCreate()
			if err != nil {
				return err
			}
			if _, err := jf.volumes.parse(); err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			if settings.Volumes, err = jf.volumes.mounts(cmd.Context(), client.Application, project, environment); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			job, err := client.Application.CreateJob(cmd.Context(), &applicationv1.CreateJobRequest{
				ProjectId: project, EnvironmentId: environment, Name: jf.name, Settings: settings,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Created job %q (id %s).\n", job.GetName(), job.JobId)
			if !wait.Wait {
				return cmdutil.PrintDocument(cmd, job)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, job, func() (*applicationv1.Job, error) {
				return client.Application.WaitJob(ctx, project, environment, job.JobId, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for job %s: %w", job.JobId, err)
			}
			return reportReady(cmdutil.Notes(cmd), "job", job.JobId, done.GetStatus())
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	jf.register(cmd)
	wait.Add(cmd, "the Job to be ready")
	cmd.Flags().StringVar(&jf.name, "name", "", "unique name in the Environment (required): a DNS-1035 label of at most 40 characters; immutable")
	cmd.MarkFlagRequired("name")
	cmd.MarkFlagRequired("build")
	return cmd
}

func newJobGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Get a Job",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveJob(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			job, err := client.Application.GetJob(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, job, jobColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newJobListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Jobs in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Application.ListJobs(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, jobColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newJobUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var jf jobFlags
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a Job's settings",
		Long: "Change a Job's settings. Only the flags you give change; the rest keep their current\n" +
			"value. The name cannot be changed. Resource flags replace the Job's resources as a whole.\n" +
			"`--schedule \"\"` removes the schedule so the Job only runs with `jobs run`.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !anyChanged(cmd, jobSettingFlagNames...) {
				return fmt.Errorf("nothing to update: give at least one setting flag")
			}
			settings := &applicationv1.JobSettings{}
			paths, err := jf.applyTo(cmd, settings)
			if err != nil {
				return err
			}
			if _, err := jf.volumes.parse(); err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			if cmd.Flags().Changed(volumeFlag) {
				if settings.Volumes, err = jf.volumes.mounts(cmd.Context(), client.Application, project, environment); err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				paths = append(paths, "settings.volumes")
			}

			id, err := resolveJob(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var job *applicationv1.Job
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Application.GetJob(cmd.Context(), project, environment, id)
				if err != nil {
					return err
				}
				job, err = client.Application.UpdateJob(cmd.Context(), &applicationv1.UpdateJobRequest{
					ProjectId: project, EnvironmentId: environment, JobId: id,
					Resource: &applicationv1.Job{Etag: current.Etag, Settings: settings}, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, job, "Updated job %q (id %s).\n", job.GetName(), job.JobId)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	jf.register(cmd)
	return cmd
}

func newJobRunCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, requestID string
	cmd := &cobra.Command{
		Use:   "run <name-or-id>",
		Short: "Start one run of a Job now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveJob(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			runName, err := client.Application.RunJob(cmd.Context(), project, environment, id, application.WithRunRequestID(requestID))
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &applicationv1.RunJobResponse{RunName: runName}, "Requested run %s of job %s. Follow it with `minerva jobs runs %s`.\n", runName, args[0], args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value returns the run the first call started")
	return cmd
}

func newJobRunsCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "runs <name-or-id>",
		Short: "List a Job's recent runs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveJob(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			runs, err := client.Application.ListJobRuns(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, runs, jobRunColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newJobDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a Job and its run history",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveJob(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete job %q?", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			if err := client.Application.DeleteJob(cmd.Context(), project, environment, id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &applicationv1.DeleteJobResponse{}, "Deleted job %q.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func parseJobEnv(pairs []string) ([]*applicationv1.EnvVar, error) {
	parsed, err := cmdutil.ParseEnvPairs(pairs)
	if err != nil {
		return nil, err
	}
	env := make([]*applicationv1.EnvVar, len(parsed))
	for i, p := range parsed {
		env[i] = &applicationv1.EnvVar{Name: p.Name, Value: p.Value}
	}
	return env, nil
}

// resolveJob turns a Job name or id into its id.
func resolveJob(ctx context.Context, c *application.Client, project, environment, ref string) (string, error) {
	return cmdutil.ResolveRef("Job", ref,
		func() iter.Seq2[*applicationv1.Job, error] { return c.ListJobs(ctx, project, environment) },
		(*applicationv1.Job).GetJobId, (*applicationv1.Job).GetName)
}
