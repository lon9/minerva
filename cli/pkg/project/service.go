package project

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

var enabledServiceColumns = []cmdutil.Column[*projectv1.EnabledService]{
	{Header: "SERVICE", Value: func(s *projectv1.EnabledService) string { return s.ServiceName }},
	{Header: "STATUS", Value: func(s *projectv1.EnabledService) string { return cmdutil.StatusLabel(s.Status) }},
	{Header: "PROJECT", Value: func(s *projectv1.EnabledService) string { return s.ProjectId }},
	{Header: "ENABLED_BY", Value: func(s *projectv1.EnabledService) string { return s.EnabledBy }},
	{Header: "ENABLED_AT", Value: func(s *projectv1.EnabledService) string { return cmdutil.FormatTime(s.EnableTime) }},
}

var availableServiceColumns = []cmdutil.Column[*projectv1.AvailableService]{
	{Header: "SERVICE", Value: func(s *projectv1.AvailableService) string { return s.ServiceName }},
	{Header: "DESCRIPTION", Value: func(s *projectv1.AvailableService) string { return s.Description }},
	{Header: "REQUIRES", Value: func(s *projectv1.AvailableService) string { return strings.Join(s.RequiredServices, ",") }},
	{Header: "OPTIONAL", Value: func(s *projectv1.AvailableService) string { return strings.Join(s.OptionalServices, ",") }},
}

// newServicesCommand builds `minerva project services ...` (ADR-0030).
func newServicesCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "services", Short: "Enable and disable platform services for a Project"}
	root.AddCommand(
		newServicesEnableCommand(f),
		newServicesDisableCommand(f),
		newServicesListCommand(f),
		newServicesAvailableCommand(f),
	)
	return root
}

// servicesPollInterval is how often --wait asks for the state.
const servicesPollInterval = time.Second

func newServicesEnableCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "enable <service>",
		Short: "Enable a service (e.g. application, build, release) for a Project",
		Long: "Accepts the enablement and returns. Authorization applies it a few seconds later: until\n" +
			"`project services list` shows the service ACTIVE, its commands may fail with \"service is not enabled\".\n" +
			"Pass --wait to return once it is active.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			enabled, err := client.Project.EnableService(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			out := cmdutil.Notes(cmd)
			fmt.Fprintf(out, "Enabling service %q for project %s was accepted.\n", args[0], project)
			if !wait.Wait {
				fmt.Fprintf(out, "Check its state with: minerva project services list --project %s\n", project)
				return cmdutil.PrintDocument(cmd, enabled)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			if _, err := cmdutil.AwaitResult(cmd, enabled, func() (*projectv1.EnabledService, error) {
				return client.Project.WaitServiceActive(ctx, project, args[0], servicesPollInterval)
			}); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(out, "Service %q is active.\n", args[0])
			return nil
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	wait.Add(cmd, "the service to become active")
	return cmd
}

func newServicesDisableCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "disable <service>",
		Short: "Disable a service for a Project",
		Long:  "Removes the service's enablement record. RoleBindings the service was granted are not revoked.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Disable service %q for project %s?", args[0], project))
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

			if err := client.Project.DisableService(cmd.Context(), project, args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &projectv1.DisableServiceResponse{}, "Disabled service %q for project %s.\n", args[0], project)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newServicesListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the services enabled for a Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.Project.ListEnabledServices(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, enabledServiceColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newServicesAvailableCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "available",
		Short: "List the services a Project can enable",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.Project.ListAvailableServices(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, availableServiceColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
