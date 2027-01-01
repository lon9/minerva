package iam

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var mcpClientColumns = []cmdutil.Column[*iamv1.McpClient]{
	{Header: "CLIENT_ID", Value: func(c *iamv1.McpClient) string { return c.ClientId }},
	{Header: "NAME", Value: func(c *iamv1.McpClient) string { return c.Name }},
	{Header: "CONSENTED_AT", Value: func(c *iamv1.McpClient) string { return cmdutil.FormatTime(c.ConsentTime) }},
	{Header: "LAST_USED_AT", Value: func(c *iamv1.McpClient) string { return cmdutil.FormatTime(c.LastUseTime) }},
}

// newMcpClientsCommand builds `minerva iam mcp-clients ...` (ADR-0165): the
// caller's own MCP clients.
func newMcpClientsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "mcp-clients", Short: "Manage the MCP clients you have allowed to act as you"}
	root.AddCommand(newMcpClientsListCommand(f))
	root.AddCommand(newMcpClientsDeleteCommand(f))
	return root
}

func newMcpClientsListCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List your MCP clients (the names are the programs' own claims)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.IAM.ListMcpClients(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, mcpClientColumns)
		},
	}
}

func newMcpClientsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete CLIENT_ID",
		Short: "Stop and remove an MCP client; the Tasks it created are closed and what they own is deleted",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete MCP client %q? Its calls are refused within seconds, and the Tasks it created are closed, deleting what they own.", args[0]))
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

			if err := client.IAM.DeleteMcpClient(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeleteMcpClientResponse{}, "Deleted MCP client %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
