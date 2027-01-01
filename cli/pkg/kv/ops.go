package kv

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	sdkkv "github.com/lon9/minerva/sdk/go/kv"
)

var connectionColumns = []cmdutil.Column[*kvv1.ConnectionInfo]{
	{Header: "HOST", Value: func(c *kvv1.ConnectionInfo) string { return c.Host }},
	{Header: "PORT", Value: func(c *kvv1.ConnectionInfo) string { return strconv.Itoa(int(c.Port)) }},
	{Header: "USER", Value: func(c *kvv1.ConnectionInfo) string { return c.User }},
	{Header: "URI", Value: func(c *kvv1.ConnectionInfo) string { return c.Uri }},
}

func newConnectionCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "connection <name-or-id>",
		Short: "Show how to reach a KV store (no password; TLS only, reachable only from inside the Environment)",
		Long: "Show the host, port, user and rediss:// URI of a KV store. The server certificate is signed by the CA in\n" +
			"the JSON output (`-o json`, field ca_cert), which clients must trust. The password is never shown here.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				info, err := c.GetConnectionInfo(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintOutputOne(cmd, info, connectionColumns)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

var credentialColumns = []cmdutil.Column[*kvv1.KVCredentials]{
	{Header: "USER", Value: func(c *kvv1.KVCredentials) string { return c.User }},
	{Header: "PASSWORD", Value: func(c *kvv1.KVCredentials) string { return c.Password }},
	{Header: "URI", Value: func(c *kvv1.KVCredentials) string { return c.Uri }},
}

func newCredentialsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "credentials",
		Short: "Read or rotate a KV store's credentials",
	}
	cmd.AddCommand(newCredentialsReadCommand(f), newCredentialsRotateCommand(f))
	return cmd
}

func newCredentialsReadCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "read <name-or-id>",
		Short: "Print the password in plaintext (every call is audited)",
		Long: "Print the password in plaintext. Every call is audited. Prefer a Config kv_ref, which hands the value to\n" +
			"the Pod without it ever being shown.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				creds, err := c.ReadKVCredentials(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintOutputOne(cmd, creds, credentialColumns)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newCredentialsRotateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "rotate <name-or-id>",
		Short: "Replace the password; the KV store restarts and its contents are lost",
		Long: "Replace the password. The Valkey Pod restarts to load it, which drops every key. Workloads holding the old\n" +
			"password fail to connect until they restart; the ConfigRevisions that reference the store are listed afterwards.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				ok, err := confirm(f, cmd, yes, fmt.Sprintf("Rotate the password of KV store %q? The Pod restarts.%s", args[0], contentsLostNote))
				if err != nil || !ok {
					return err
				}
				resp, err := c.RotateKVCredentials(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				if err := cmdutil.PrintResult(cmd, resp, "Rotated the password of KV store %s.\n", args[0]); err != nil {
					return err
				}
				if revs := resp.GetReferencingConfigRevisions(); len(revs) > 0 {
					fmt.Fprintf(cmdutil.Notes(cmd), "Restart the workloads that use these ConfigRevisions to pick it up (a Function needs a new version): %s\n", joinNames(revs))
				}
				return nil
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
