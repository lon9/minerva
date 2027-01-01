package iam

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	sdkiam "github.com/lon9/minerva/sdk/go/iam"
)

var serviceAccountColumns = []cmdutil.Column[*iamv1.ServiceAccount]{
	{Header: "ID", Value: func(sa *iamv1.ServiceAccount) string { return sa.ServiceAccountId }},
	{Header: "PROJECT", Value: func(sa *iamv1.ServiceAccount) string { return sa.ProjectId }},
	{Header: "NAME", Value: func(sa *iamv1.ServiceAccount) string { return sa.Name }},
	{Header: "CREATED_AT", Value: func(sa *iamv1.ServiceAccount) string { return cmdutil.FormatTime(sa.CreateTime) }},
}

// newServiceAccountsCommand builds `minerva iam service-accounts ...`
// (implementation todo Phase 5).
func newServiceAccountsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "service-accounts", Short: "Manage IAM ServiceAccounts"}
	root.AddCommand(
		newServiceAccountsCreateCommand(f),
		newServiceAccountsGetCommand(f),
		newServiceAccountsListCommand(f),
		newServiceAccountsDeleteCommand(f),
		newServiceAccountsRotateKeyCommand(f),
	)
	return root
}

func newServiceAccountsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, name string
	var noClientCredentials bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a ServiceAccount",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			var opts []sdkiam.CreateServiceAccountOption
			if noClientCredentials {
				opts = append(opts, sdkiam.WithoutClientCredentials())
			}
			resp, err := client.IAM.CreateServiceAccount(cmd.Context(), project, name, opts...)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			if err := cmdutil.PrintResult(cmd, resp, "Created service account %q (id %s).\n", resp.ServiceAccount.Name, resp.ServiceAccount.ServiceAccountId); err != nil {
				return err
			}
			if noClientCredentials {
				fmt.Fprintln(cmdutil.Notes(cmd), "No client credentials were issued; attach a workload identity with `minerva iam workload-identity-bindings create`.")
				return nil
			}
			printClientCredentials(cmd, resp.ClientId, resp.ClientSecret)
			fmt.Fprintln(cmdutil.Notes(cmd), "This is the only time client_secret will be shown; store it now.")
			return nil
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&name, "name", "", "ServiceAccount name (required)")
	cmd.Flags().BoolVar(&noClientCredentials, "no-client-credentials", false, "do not issue a static client_id/client_secret (the ServiceAccount then authenticates only through a workload identity binding)")
	cmd.MarkFlagRequired("name")
	return cmd
}

func newServiceAccountsGetCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Get a ServiceAccount",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			sa, err := client.IAM.GetServiceAccount(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, sa, serviceAccountColumns)
		},
	}
}

func newServiceAccountsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List ServiceAccounts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.IAM.ListServiceAccounts(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, serviceAccountColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newServiceAccountsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a ServiceAccount",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete service account %q?", args[0]))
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

			if err := client.IAM.DeleteServiceAccount(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeleteServiceAccountResponse{}, "Deleted service account %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newServiceAccountsRotateKeyCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "rotate-key <id>",
		Short: "Regenerate a ServiceAccount's client_secret",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.IAM.RotateServiceAccountKey(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			if err := cmdutil.PrintDocument(cmd, resp); err != nil {
				return err
			}
			printClientCredentials(cmd, resp.ClientId, resp.ClientSecret)
			fmt.Fprintln(cmdutil.Notes(cmd), "This is the only time the new client_secret will be shown; store it now.")
			return nil
		},
	}
}

// printClientCredentials shows the credentials as text; a document already holds them, and stderr
// must not repeat a secret.
func printClientCredentials(cmd *cobra.Command, clientID, clientSecret string) {
	if cmdutil.Structured(cmd) {
		return
	}
	fmt.Fprintf(cmd.OutOrStdout(), "client_id:     %s\nclient_secret: %s\n", clientID, clientSecret)
}
