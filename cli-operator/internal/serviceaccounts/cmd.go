// Package serviceaccounts implements `minerva-operator service-accounts
// ...` (docs/design/operator-cli-sdk-design.md 6 章): CreateInternalServiceAccount/
// ListInternalServiceAccounts, the generalized internal ServiceAccount
// create/list RPCs (ADR-0026), plus RotateServiceAccountSecret (ADR-0043 -
// moved here from `bootstrap project-service-account rotate-secret` since
// it works for any ServiceAccount, not only ones under the internal
// Project).
package serviceaccounts

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var columns = []cmdutil.Column[*iamv1.ServiceAccount]{
	{Header: "ID", Value: func(sa *iamv1.ServiceAccount) string { return sa.GetServiceAccountId() }},
	{Header: "NAME", Value: func(sa *iamv1.ServiceAccount) string { return sa.GetName() }},
	{Header: "CREATED_AT", Value: func(sa *iamv1.ServiceAccount) string { return cmdutil.FormatTime(sa.GetCreateTime()) }},
}

// NewCommand builds `minerva-operator service-accounts ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "service-accounts", Short: "Manage internal system ServiceAccounts (ADR-0026)"}
	root.AddCommand(newCreateCommand(f), newListCommand(f), newListProjectCommand(f), newRotateSecretCommand(f))
	return root
}

func newCreateCommand(f *opfactory.Factory) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Idempotently create (or find, by name) an internal ServiceAccount",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.PlatformAdmin.CreateInternalServiceAccount(cmd.Context(), name)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			if cmdutil.Structured(cmd) {
				if resp.GetClientSecret() != "" {
					fmt.Fprintln(cmdutil.Notes(cmd), secretWarning)
				}
				return cmdutil.PrintDocument(cmd, resp)
			}
			out := cmd.OutOrStdout()
			if resp.GetAlreadyExisted() {
				fmt.Fprintf(out, "ServiceAccount %q already exists (id %s).\n", resp.GetServiceAccount().GetName(), resp.GetServiceAccount().GetServiceAccountId())
			} else {
				fmt.Fprintf(out, "Created ServiceAccount %q (id %s).\n", resp.GetServiceAccount().GetName(), resp.GetServiceAccount().GetServiceAccountId())
			}
			if resp.GetHydraClientId() != "" {
				fmt.Fprintf(out, "hydra_client_id: %s\n", resp.GetHydraClientId())
			}
			if resp.GetClientSecret() != "" {
				fmt.Fprintf(out, "client_secret:   %s\n", resp.GetClientSecret())
				fmt.Fprintln(out, "This is the only time client_secret will be shown; store it now.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "ServiceAccount name (required)")
	cmd.MarkFlagRequired("name")
	return cmd
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List internal ServiceAccounts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PlatformAdmin.ListInternalServiceAccounts(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newRotateSecretCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "rotate-secret <service_account_id>",
		Short: "Reissue the given ServiceAccount's Hydra client_secret",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.PlatformAdmin.RotateServiceAccountSecret(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			if cmdutil.Structured(cmd) {
				if resp.GetClientSecret() != "" {
					fmt.Fprintln(cmdutil.Notes(cmd), secretWarning)
				}
				return cmdutil.PrintDocument(cmd, resp)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "hydra_client_id: %s\n", resp.GetHydraClientId())
			fmt.Fprintf(out, "client_secret:   %s\n", resp.GetClientSecret())
			fmt.Fprintln(out, "This is the only time the new client_secret will be shown; store it now.")
			return nil
		},
	}
}

func newListProjectCommand(f *opfactory.Factory) *cobra.Command {
	var projectID string
	var limit int
	cmd := &cobra.Command{
		Use:   "list-project",
		Short: "List the ServiceAccounts owned by a given Project",
		Long: "List the ServiceAccounts owned by any Project, not only the internal one. Use it to find a tenant\n" +
			"Project's automation account, for example to pick an OPERATOR-scope notification recipient. Returns no credentials.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PlatformAdmin.ListProjectServiceAccounts(cmd.Context(), projectID), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().StringVar(&projectID, "project-id", "", "Project ID that owns the ServiceAccounts (required)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	cmd.MarkFlagRequired("project-id")
	return cmd
}

const secretWarning = "This is the only time client_secret will be shown; store it now."
