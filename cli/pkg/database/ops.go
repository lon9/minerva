package database

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

var connectionColumns = []cmdutil.Column[*databasev1.ConnectionInfo]{
	{Header: "HOST", Value: func(c *databasev1.ConnectionInfo) string { return c.Host }},
	{Header: "PORT", Value: func(c *databasev1.ConnectionInfo) string { return strconv.Itoa(int(c.Port)) }},
	{Header: "DBNAME", Value: func(c *databasev1.ConnectionInfo) string { return c.Dbname }},
	{Header: "USER", Value: func(c *databasev1.ConnectionInfo) string { return c.User }},
	{Header: "URI", Value: func(c *databasev1.ConnectionInfo) string { return c.Uri }},
}

func newConnectionCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "connection <name-or-id>",
		Short: "Show how to reach a Database (no password; reachable only from inside the Environment)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			info, err := client.Database.GetConnectionInfo(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, info, connectionColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

var credentialColumns = []cmdutil.Column[*databasev1.DatabaseCredentials]{
	{Header: "USER", Value: func(c *databasev1.DatabaseCredentials) string { return c.User }},
	{Header: "PASSWORD", Value: func(c *databasev1.DatabaseCredentials) string { return c.Password }},
	{Header: "URI", Value: func(c *databasev1.DatabaseCredentials) string { return c.Uri }},
}

func newCredentialsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "credentials",
		Short: "Read or rotate a Database owner's credentials",
	}
	cmd.AddCommand(newCredentialsReadCommand(f), newCredentialsRotateCommand(f))
	return cmd
}

func newCredentialsReadCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "read <name-or-id>",
		Short: "Print the owner's password in plaintext (every call is audited)",
		Long: "Print the owner's password in plaintext. Every call is audited. Prefer a Config database_ref, which hands\n" +
			"the value to the Pod without it ever being shown.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			creds, err := client.Database.ReadDatabaseCredentials(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, creds, credentialColumns)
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
		Short: "Replace the owner's password",
		Long: "Replace the owner's password. Pods that were handed the old value keep it until they restart, and a Function\n" +
			"needs a new version; the ConfigRevisions that expose the credentials are listed afterwards.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Rotate the password of Database %q? Workloads holding the old one fail to connect until restarted.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			resp, err := client.Database.RotateDatabaseCredentials(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if err := cmdutil.PrintResult(cmd, resp, "Rotated the password of Database %s.\n", args[0]); err != nil {
				return err
			}
			if revs := resp.GetReferencingConfigRevisions(); len(revs) > 0 {
				fmt.Fprintf(out, "Restart the workloads that use these ConfigRevisions to pick it up (a Function needs a new version): %s\n", joinNames(revs))
			}
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

var backupColumns = []cmdutil.Column[*databasev1.Backup]{
	{Header: "ID", Value: func(b *databasev1.Backup) string { return b.BackupId }},
	{Header: "STATUS", Value: func(b *databasev1.Backup) string { return cmdutil.StatusLabel(b.GetStatus()) }},
	{Header: "KIND", Value: func(b *databasev1.Backup) string {
		if b.Manual {
			return "manual"
		}
		return "scheduled"
	}},
	{Header: "STARTED_AT", Value: func(b *databasev1.Backup) string { return cmdutil.FormatTime(b.StartTime) }},
	{Header: "STOPPED_AT", Value: func(b *databasev1.Backup) string { return cmdutil.FormatTime(b.StopTime) }},
	{Header: "ERROR", Value: func(b *databasev1.Backup) string { return b.GetStatus().GetMessage() }},
}

func printBackups(cmd *cobra.Command, backups []*databasev1.Backup) error {
	return cmdutil.PrintOutput(cmd, backups, backupColumns)
}

func newBackupsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "backups",
		Short: "List and trigger a Database's base backups",
	}
	cmd.AddCommand(newBackupsListCommand(f), newBackupsCreateCommand(f))
	return cmd
}

func newBackupsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list <name-or-id>",
		Short: "List a Database's backups, scheduled and manual",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			items, err := cmdutil.Collect(client.Database.ListBackups(cmd.Context(), project, environment, id), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printBackups(cmd, items)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newBackupsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create <name-or-id>",
		Short: "Start a base backup now, in addition to the daily one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			b, err := client.Database.TriggerBackup(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !wait.Wait {
				return cmdutil.PrintOutputOne(cmd, b, backupColumns)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := client.Database.WaitBackup(ctx, project, environment, id, b.BackupId, 0)
			if err != nil {
				return errors.Join(cmdutil.PrintDocument(cmd, b), fmt.Errorf("waiting for backup %s: %w", b.BackupId, err))
			}
			if err := cmdutil.PrintOutputOne(cmd, done, backupColumns); err != nil {
				return err
			}
			return cmdutil.CheckReady("backup", b.BackupId, done.GetStatus())
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	wait.Add(cmd, "the backup to finish")
	return cmd
}

var restorePointColumns = []cmdutil.Column[*databasev1.RestorePoints]{
	{Header: "EARLIEST_RECOVERY_POINT", Value: func(r *databasev1.RestorePoints) string { return cmdutil.FormatTime(r.EarliestRecoveryTime) }},
	{Header: "LAST_SUCCESSFUL_BACKUP", Value: func(r *databasev1.RestorePoints) string { return cmdutil.FormatTime(r.LastSuccessfulBackupTime) }},
}

func newRestorePointsCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "restore-points <name-or-id>",
		Short: "Show how far back a Database can be restored to",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			points, err := client.Database.ListRestorePoints(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, points, restorePointColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

// notMeasured is shown for a figure the Database has no measurement of (stopped, or not scraped
// yet): a dash, never a zero that would read as an empty Database.
const notMeasured = "-"

var usageColumns = []cmdutil.Column[*databasev1.DatabaseUsage]{
	{Header: "STORAGE_PROVISIONED_GB", Value: func(u *databasev1.DatabaseUsage) string { return fmt.Sprint(u.StorageProvisionedGb) }},
	{Header: "STORAGE_USED", Value: func(u *databasev1.DatabaseUsage) string {
		if u.StorageUsedBytes == nil {
			return notMeasured
		}
		return formatGiB(u.GetStorageUsedBytes())
	}},
	{Header: "CONNECTIONS", Value: func(u *databasev1.DatabaseUsage) string {
		if u.Connections == nil {
			return notMeasured
		}
		return fmt.Sprint(u.GetConnections())
	}},
	{Header: "SAMPLE_TIME", Value: func(u *databasev1.DatabaseUsage) string { return orDash(cmdutil.FormatTime(u.SampleTime)) }},
	{Header: "LAST_SUCCESSFUL_BACKUP", Value: func(u *databasev1.DatabaseUsage) string {
		return orDash(cmdutil.FormatTime(u.LastSuccessfulBackupTime))
	}},
}

func formatGiB(bytes int64) string { return fmt.Sprintf("%.1f GiB", float64(bytes)/(1<<30)) }

func orDash(s string) string {
	if s == "" {
		return notMeasured
	}
	return s
}

func newUsageCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "usage <name-or-id>",
		Short: "Show a Database's storage and connection use",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			usage, err := client.Database.GetUsage(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, usage, usageColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}
