package projects

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	projectStateEnumPrefix  = "PROJECT_STATE_"
	taskStateEnumPrefix     = "PROJECT_DELETION_TASK_STATE_"
	deletionStateFilterHelp = "delete_requested, deleting or deleted (repeatable); default: all three"
)

func newDeletionsCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "deletions", Short: "Inspect and repair Project deletions (cleanup tasks per service)"}
	root.AddCommand(
		newDeletionsListCommand(f),
		newDeletionsGetCommand(f),
		newDeletionsRetryCommand(f),
		newDeletionsSkipCommand(f),
	)
	return root
}

// summaryColumns show enough to spot a Project stuck on a FAILED task.
var summaryColumns = []cmdutil.Column[*projectv1.ProjectDeletionSummary]{
	{Header: "PROJECT_ID", Value: func(s *projectv1.ProjectDeletionSummary) string { return s.GetProjectId() }},
	{Header: "NAME", Value: func(s *projectv1.ProjectDeletionSummary) string { return s.GetName() }},
	{Header: "STATE", Value: func(s *projectv1.ProjectDeletionSummary) string {
		return enumName(s.GetState().String(), projectStateEnumPrefix)
	}},
	{Header: "REASON", Value: func(s *projectv1.ProjectDeletionSummary) string { return s.GetStatus().GetReason() }},
	{Header: "PENDING", Value: func(s *projectv1.ProjectDeletionSummary) string { return fmt.Sprint(s.GetTaskCounts().GetPending()) }},
	{Header: "IN_PROGRESS", Value: func(s *projectv1.ProjectDeletionSummary) string { return fmt.Sprint(s.GetTaskCounts().GetInProgress()) }},
	{Header: "DONE", Value: func(s *projectv1.ProjectDeletionSummary) string { return fmt.Sprint(s.GetTaskCounts().GetDone()) }},
	{Header: "FAILED", Value: func(s *projectv1.ProjectDeletionSummary) string { return fmt.Sprint(s.GetTaskCounts().GetFailed()) }},
	{Header: "SKIPPED", Value: func(s *projectv1.ProjectDeletionSummary) string { return fmt.Sprint(s.GetTaskCounts().GetSkipped()) }},
	{Header: "DELETE_REQUESTED_AT", Value: func(s *projectv1.ProjectDeletionSummary) string { return cmdutil.FormatTime(s.GetDeleteRequestTime()) }},
}

var taskColumns = []cmdutil.Column[*projectv1.ProjectDeletionTask]{
	{Header: "SERVICE", Value: func(t *projectv1.ProjectDeletionTask) string { return t.GetServiceName() }},
	{Header: "STAGE", Value: func(t *projectv1.ProjectDeletionTask) string { return fmt.Sprint(t.GetStage()) }},
	{Header: "STATE", Value: func(t *projectv1.ProjectDeletionTask) string {
		return enumName(t.GetState().String(), taskStateEnumPrefix)
	}},
	{Header: "ATTEMPTS", Value: func(t *projectv1.ProjectDeletionTask) string { return fmt.Sprint(t.GetAttempts()) }},
	{Header: "LAST_ERROR", Value: func(t *projectv1.ProjectDeletionTask) string { return t.GetLastError() }},
	{Header: "SKIPPED_BY", Value: func(t *projectv1.ProjectDeletionTask) string { return t.GetSkippedBy() }},
	{Header: "SKIP_REASON", Value: func(t *projectv1.ProjectDeletionTask) string { return t.GetSkipReason() }},
}

// enumName strips the proto enum prefix, so PROJECT_STATE_DELETING prints as DELETING.
func enumName(full, prefix string) string {
	return strings.TrimPrefix(full, prefix)
}

// parseDeletionStates maps --state values such as "deleting" to ProjectState.
// An empty list means every deletion state. An unknown name is an error that
// names the valid ones, so a typo never reads as "no deletions".
func parseDeletionStates(names []string) ([]projectv1.ProjectState, error) {
	valid := map[string]projectv1.ProjectState{
		"delete_requested": projectv1.ProjectState_PROJECT_STATE_DELETE_REQUESTED,
		"deleting":         projectv1.ProjectState_PROJECT_STATE_DELETING,
		"deleted":          projectv1.ProjectState_PROJECT_STATE_DELETED,
	}
	states := make([]projectv1.ProjectState, 0, len(names))
	for _, name := range names {
		st, ok := valid[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			return nil, fmt.Errorf("unknown state %q; valid states: %s", name, validDeletionStateNames(valid))
		}
		states = append(states, st)
	}
	return states, nil
}

func validDeletionStateNames(valid map[string]projectv1.ProjectState) string {
	names := make([]string, 0, len(valid))
	for name := range valid {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func newDeletionsListCommand(f *opfactory.Factory) *cobra.Command {
	var stateNames []string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Projects being deleted, with per-state task counts (read-only)",
		Long: "Lists Projects in DELETE_REQUESTED, DELETING or DELETED, optionally filtered by --state. " +
			"A Project with a non-zero FAILED count needs `projects deletions retry` or `skip`. " +
			"Only succeeds when the credential is an Operator or a registered trusted system service.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			states, err := parseDeletionStates(stateNames)
			if err != nil {
				return err
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.ProjectPlatform.ListProjectDeletions(cmd.Context(), states...), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, items, summaryColumns)
		},
	}
	cmd.Flags().StringSliceVar(&stateNames, "state", nil, deletionStateFilterHelp)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newDeletionsGetCommand(f *opfactory.Factory) *cobra.Command {
	var projectID string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show one Project's deletion: state, timestamps and every service cleanup task (read-only)",
		Long: "Prints each cleanup task with its stage, state, attempts and last error, then the dependency edges between tasks. " +
			"Returns NOT_FOUND for an ACTIVE or unknown Project. Only succeeds when the credential is an Operator or a registered trusted system service.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.ProjectPlatform.GetProjectDeletion(cmd.Context(), projectID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if cmdutil.Structured(cmd) {
				return cmdutil.PrintDocument(cmd, resp)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Project %s: %s (requested %s, grace period ends %s)\n", projectID,
				enumName(resp.GetState().String(), projectStateEnumPrefix),
				cmdutil.FormatTime(resp.GetDeleteRequestTime()), cmdutil.FormatTime(resp.GetGracePeriodExpireTime()))
			if err := cmdutil.PrintOutput(cmd, resp.GetTasks(), taskColumns); err != nil {
				return err
			}
			for _, edge := range resp.GetEdges() {
				fmt.Fprintf(out, "%s depends on %s (%s)\n", edge.GetFromService(), edge.GetToService(),
					strings.TrimPrefix(edge.GetKind().String(), "PROJECT_DELETION_EDGE_KIND_"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID (required)")
	cmd.MarkFlagRequired("project")
	return cmd
}

func newDeletionsRetryCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, serviceName string
	var yes bool
	cmd := &cobra.Command{
		Use:   "retry",
		Short: "Re-run one FAILED Project deletion task",
		Long: "Puts a FAILED cleanup task back to PENDING with its attempts reset, so the service retries the cleanup. " +
			"Fails with FAILED_PRECONDITION for any other state. Only succeeds when the credential is an Operator (is_operator claim); " +
			"a trusted system service credential is refused.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Retry deletion task %q for project %q?", serviceName, projectID))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.ProjectPlatform.RetryProjectDeletionTask(cmd.Context(), projectID, serviceName); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &projectv1.RetryProjectDeletionTaskResponse{}, "Retrying deletion task %q for project %s.\n", serviceName, projectID)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID (required)")
	cmd.Flags().StringVar(&serviceName, "service", "", "service whose FAILED deletion task to retry (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("service")
	return cmd
}

func newDeletionsSkipCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, serviceName, reason string
	var yes bool
	cmd := &cobra.Command{
		Use:   "skip",
		Short: "Mark one FAILED Project deletion task SKIPPED so the deletion can finish",
		Long: "Marks a FAILED cleanup task SKIPPED and moves the deletion on, without that service's cleanup having run. " +
			"Leftover resources owned by that service may remain; use only when the task cannot succeed. --reason is required and goes to the audit log. " +
			"Fails with FAILED_PRECONDITION for any state other than FAILED. Only succeeds when the credential is an Operator (is_operator claim); " +
			"a trusted system service credential is refused.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(reason) == "" {
				return fmt.Errorf("--reason must not be empty")
			}
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Skip deletion task %q for project %q? Its cleanup will not run.", serviceName, projectID))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.ProjectPlatform.SkipProjectDeletionTask(cmd.Context(), projectID, serviceName, reason); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &projectv1.SkipProjectDeletionTaskResponse{}, "Skipped deletion task %q for project %s.\n", serviceName, projectID)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID (required)")
	cmd.Flags().StringVar(&serviceName, "service", "", "service whose FAILED deletion task to skip (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "why the task is skipped; goes to the audit log (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("service")
	cmd.MarkFlagRequired("reason")
	return cmd
}
