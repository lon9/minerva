package iam

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var workloadIdentityBindingColumns = []cmdutil.Column[*iamv1.WorkloadIdentityBinding]{
	{Header: "ID", Value: func(b *iamv1.WorkloadIdentityBinding) string { return b.WorkloadIdentityBindingId }},
	{Header: "SERVICE_ACCOUNT", Value: func(b *iamv1.WorkloadIdentityBinding) string { return b.ServiceAccountId }},
	{Header: "SUBJECT", Value: func(b *iamv1.WorkloadIdentityBinding) string { return b.Subject }},
}

// newWorkloadIdentityBindingsCommand builds
// `minerva iam workload-identity-bindings ...` (ADR-0063). Roles are granted
// to the bound ServiceAccount through ordinary role bindings, not here.
func newWorkloadIdentityBindingsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "workload-identity-bindings", Short: "Manage Workload Identity bindings between Applications, Functions or Jobs and ServiceAccounts"}
	root.AddCommand(
		newWorkloadIdentityBindingsCreateCommand(f),
		newWorkloadIdentityBindingsListCommand(f),
		newWorkloadIdentityBindingsDeleteCommand(f),
	)
	return root
}

func newWorkloadIdentityBindingsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, serviceAccount, environment, application, function, job string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Let an Application, Function or Job act as a ServiceAccount",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			var b *iamv1.WorkloadIdentityBinding
			switch {
			case job != "":
				b, err = client.IAM.CreateJobWorkloadIdentityBinding(cmd.Context(), project, serviceAccount, environment, job)
			case function != "":
				b, err = client.IAM.CreateFunctionWorkloadIdentityBinding(cmd.Context(), project, serviceAccount, environment, function)
			default:
				b, err = client.IAM.CreateWorkloadIdentityBinding(cmd.Context(), project, serviceAccount, environment, application)
			}
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, b, "Created workload identity binding %q (subject %s).\n", b.WorkloadIdentityBindingId, b.Subject)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&serviceAccount, "service-account", "", "ServiceAccount ID the workload will act as (required)")
	cmd.Flags().StringVar(&application, "application", "", "Application ID to bind (exactly one of --application, --function and --job)")
	cmd.Flags().StringVar(&function, "function", "", "Function ID to bind (exactly one of --application, --function and --job)")
	cmd.Flags().StringVar(&job, "job", "", "Job ID to bind (exactly one of --application, --function and --job)")
	for _, name := range []string{"service-account"} {
		cmd.MarkFlagRequired(name)
	}
	cmd.MarkFlagsOneRequired("application", "function", "job")
	cmd.MarkFlagsMutuallyExclusive("application", "function", "job")
	return cmd
}

func newWorkloadIdentityBindingsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, serviceAccount string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the Workload Identity bindings of a ServiceAccount, or of the whole Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.IAM.ListWorkloadIdentityBindings(cmd.Context(), project, serviceAccount)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, workloadIdentityBindingColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&serviceAccount, "service-account", "", "ServiceAccount ID whose bindings to list (default: every binding in the Project)")
	return cmd
}

func newWorkloadIdentityBindingsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a Workload Identity binding",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete workload identity binding %q?", args[0]))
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

			if err := client.IAM.DeleteWorkloadIdentityBinding(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeleteWorkloadIdentityBindingResponse{}, "Deleted workload identity binding %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
