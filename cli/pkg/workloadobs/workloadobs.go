package workloadobs

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	sdkworkloadobs "github.com/lon9/minerva/sdk/go/workloadobs"
)

// defaultMetricsWindow is the range `workloads metrics` reads when --since is
// not given.
const defaultMetricsWindow = time.Hour

// metricNames maps the CLI spelling of --metric to the proto enum, in the
// order the error message lists them.
var metricNames = []struct {
	name   string
	metric workloadobsv1.WorkloadMetric
}{
	{"request-rate", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE},
	{"error-rate", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_ERROR_RATE},
	{"latency-p50", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P50},
	{"latency-p95", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P95},
	{"latency-p99", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P99},
	{"cpu", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE},
	{"memory", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_MEMORY_USAGE},
	{"ready-replicas", workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_READY_REPLICAS},
}

func parseMetric(s string) (workloadobsv1.WorkloadMetric, error) {
	names := make([]string, 0, len(metricNames))
	for _, m := range metricNames {
		if m.name == s {
			return m.metric, nil
		}
		names = append(names, m.name)
	}
	return 0, fmt.Errorf("--metric must be one of %s", strings.Join(names, ", "))
}

// scopeFlags holds the flags every workloads command needs to locate its
// workload: an Application (--application), a Function (--function) or, for a
// command that reads Jobs too, a Job (--job).
type scopeFlags struct {
	project, environment, application, function, job string
}

func (s *scopeFlags) register(cmd *cobra.Command, f *cmdutil.Factory, withJob bool) {
	cmdutil.AddScopeFlags(cmd, f, &s.project, &s.environment)
	kinds := []string{"application", "function"}
	others := "--function"
	if withJob {
		kinds, others = append(kinds, "job"), "--function or --job"
		cmd.Flags().StringVar(&s.job, "job", "", "Job name or ID (this, --application or --function is required)")
	}
	cmd.Flags().StringVar(&s.application, "application", "", "Application name or ID (this or "+others+" is required)")
	cmd.Flags().StringVar(&s.function, "function", "", "Function name or ID (this or another workload flag is required)")
	cmd.MarkFlagsMutuallyExclusive(kinds...)
	cmd.MarkFlagsOneRequired(kinds...)
	// AddScopeFlags resolved --project/--environment to ids; run after it.
	scopePreRun := cmd.PreRunE
	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		if err := scopePreRun(c, args); err != nil {
			return err
		}
		return s.resolveWorkload(c, f)
	}
}

// resolveWorkload turns --application / --function / --job names into ids, so a wrong
// name is a NotFound-style error instead of an empty log.
func (s *scopeFlags) resolveWorkload(cmd *cobra.Command, f *cmdutil.Factory) error {
	if s.application == "" && s.function == "" && s.job == "" {
		return nil
	}
	client, err := f.Client(cmd.Context())
	if err != nil {
		return err
	}
	if s.application != "" {
		id, found, err := cmdutil.MatchByName("Application", s.application,
			client.Application.ListApplications(cmd.Context(), s.project, s.environment),
			(*applicationv1.Application).GetApplicationId, (*applicationv1.Application).GetName)
		if err != nil {
			return err
		}
		if found {
			s.application = id
		}
		return nil
	}
	if s.job != "" {
		id, found, err := cmdutil.MatchByName("Job", s.job,
			client.Application.ListJobs(cmd.Context(), s.project, s.environment),
			(*applicationv1.Job).GetJobId, (*applicationv1.Job).GetName)
		if err != nil {
			return err
		}
		if found {
			s.job = id
		}
		return nil
	}
	id, found, err := cmdutil.MatchByName("Function", s.function,
		client.Function.ListFunctions(cmd.Context(), s.project, s.environment),
		(*functionv1.Function).GetFunctionId, (*functionv1.Function).GetName)
	if err != nil {
		return err
	}
	if found {
		s.function = id
	}
	return nil
}

func (s *scopeFlags) workload() sdkworkloadobs.Workload {
	w := sdkworkloadobs.Workload{
		ProjectID:     s.project,
		EnvironmentID: s.environment,
		Kind:          workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION,
		ID:            s.application,
	}
	if s.function != "" {
		w.Kind = workloadobsv1.WorkloadKind_WORKLOAD_KIND_FUNCTION
		w.ID = s.function
	}
	if s.job != "" {
		w.Kind = workloadobsv1.WorkloadKind_WORKLOAD_KIND_JOB
		w.ID = s.job
	}
	return w
}

func formatLogLine(e *workloadobsv1.LogEntry) string {
	return fmt.Sprintf("%s %s/%s %s", cmdutil.FormatTime(e.Time), e.Pod, e.Container, e.Message)
}

var logLevels = map[string]workloadobsv1.LogLevel{
	"":      workloadobsv1.LogLevel_LOG_LEVEL_UNSPECIFIED,
	"info":  workloadobsv1.LogLevel_LOG_LEVEL_INFO,
	"warn":  workloadobsv1.LogLevel_LOG_LEVEL_WARN,
	"error": workloadobsv1.LogLevel_LOG_LEVEL_ERROR,
}

// newLogsCommand streams log lines as they arrive. Table output is one plain
// line per entry (a repeated table header per line would make a log stream
// unreadable); json/yaml go through cmdutil.Print per entry so every field is
// present.
func newLogsCommand(f *cmdutil.Factory) *cobra.Command {
	var scope scopeFlags
	var since time.Duration
	var limit int32
	var pod, container, contains, minLevel string
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Print the runtime logs of an Application, Function or Job",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			level, ok := logLevels[minLevel]
			if !ok {
				return fmt.Errorf("--min-level must be info, warn or error, got %q", minLevel)
			}
			opts := sdkworkloadobs.LogsOptions{
				Limit: limit, Pod: pod, Container: container, Contains: contains, MinLevel: level, Follow: follow,
			}
			if since > 0 {
				opts.Start = time.Now().Add(-since)
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			print := func(e *workloadobsv1.LogEntry) error {
				if format == cmdutil.FormatTable {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), formatLogLine(e))
					return err
				}
				return cmdutil.PrintStreamItem(cmd, e, nil)
			}

			if !follow {
				// A bounded read (the server caps it) is one unary call.
				entries, err := client.WorkloadObs.QueryWorkloadLogs(cmd.Context(), scope.workload(), opts)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				for _, e := range entries {
					if err := print(e); err != nil {
						return err
					}
				}
				return nil
			}
			for e, err := range client.WorkloadObs.GetWorkloadLogs(cmd.Context(), scope.workload(), opts) {
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				if err := print(e); err != nil {
					return err
				}
			}
			return nil
		},
	}
	scope.register(cmd, f, true)
	cmdutil.SinceVar(cmd.Flags(), &since, 0, "only logs newer than this, e.g. 30m or 1d (0 = server default)")
	cmd.Flags().Int32Var(&limit, "limit", 0, "maximum number of lines (0 = server default)")
	cmd.Flags().StringVar(&pod, "pod", "", "only this Pod (exact name)")
	cmd.Flags().StringVar(&container, "container", "", "only this container (exact name)")
	cmd.Flags().StringVar(&contains, "contains", "", "only lines containing this text (case-sensitive)")
	cmd.Flags().StringVar(&minLevel, "min-level", "", "only lines at this level or above: info, warn or error (lines without a recognisable level are left out)")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep streaming new lines")
	return cmd
}

var metricPointColumns = []cmdutil.Column[*workloadobsv1.MetricPoint]{
	{Header: "TIME", Value: func(p *workloadobsv1.MetricPoint) string { return cmdutil.FormatTime(p.Time) }},
	{Header: "VALUE", Value: func(p *workloadobsv1.MetricPoint) string { return strconv.FormatFloat(p.Value, 'g', -1, 64) }},
}

func newMetricsCommand(f *cmdutil.Factory) *cobra.Command {
	var scope scopeFlags
	var metricName string
	var since, step time.Duration
	cmd := &cobra.Command{
		Use:   "metrics",
		Short: "Print one metric series of an Application or Function",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			metric, err := parseMetric(metricName)
			if err != nil {
				return err
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			if since <= 0 {
				since = defaultMetricsWindow
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			end := time.Now()
			points, err := client.WorkloadObs.GetWorkloadMetrics(cmd.Context(), scope.workload(), metric, end.Add(-since), end, step)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, points, metricPointColumns)
		},
	}
	scope.register(cmd, f, false)
	cmd.Flags().StringVar(&metricName, "metric", "", "series to read: request-rate, error-rate, latency-p50, latency-p95, latency-p99, cpu, memory or ready-replicas (required)")
	cmd.MarkFlagRequired("metric")
	cmdutil.SinceVar(cmd.Flags(), &since, defaultMetricsWindow, "how far back to read, e.g. 6h or 2d (at most 7d)")
	cmd.Flags().DurationVar(&step, "step", 0, "time between samples, at least 15s (0 = server chooses)")
	return cmd
}
