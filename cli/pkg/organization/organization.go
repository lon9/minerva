package organization

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	orgsdk "github.com/lon9/minerva/sdk/go/organization"
)

var organizationColumns = []cmdutil.Column[*organizationv1.Organization]{
	{Header: "ID", Value: func(o *organizationv1.Organization) string { return o.OrganizationId }},
	{Header: "NAME", Value: func(o *organizationv1.Organization) string { return o.Name }},
	{Header: "CREATED_BY", Value: func(o *organizationv1.Organization) string { return o.CreatedBy }},
	{Header: "CREATED_AT", Value: func(o *organizationv1.Organization) string { return cmdutil.FormatTime(o.CreateTime) }},
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var name, requestID string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an Organization",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			org, err := client.Organization.CreateOrganization(cmd.Context(), name, orgsdk.WithRequestID(requestID))
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, org, "Created organization %q (id %s).\n", org.Name, org.OrganizationId)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Organization name (required)")
	cmd.MarkFlagRequired("name")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value returns the organization the first call created")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Get an Organization",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			org, err := client.Organization.GetOrganization(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, org, organizationColumns)
		},
	}
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the Organizations you are a member of",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Organization.ListOrganizations(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, organizationColumns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
