package audit

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	sdkaudit "github.com/lon9/minerva/sdk/go/audit"
)

var retentionPolicyColumns = []cmdutil.Column[*auditv1.RetentionPolicy]{
	{Header: "PROJECT", Value: func(p *auditv1.RetentionPolicy) string { return p.ProjectId }},
	{Header: "RETENTION_CLASS", Value: func(p *auditv1.RetentionPolicy) string { return formatRetentionClass(p.RetentionClass) }},
	{Header: "ARCHIVE_ENABLED", Value: func(p *auditv1.RetentionPolicy) string { return strconv.FormatBool(p.ArchiveEnabled) }},
	{Header: "ARCHIVE_BUCKET", Value: func(p *auditv1.RetentionPolicy) string { return p.ArchiveBucket }},
	{Header: "UPDATED_AT", Value: func(p *auditv1.RetentionPolicy) string { return cmdutil.FormatTime(p.UpdateTime) }},
}

// newRetentionCommand builds `minerva audit retention ...`.
func newRetentionCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "retention", Short: "Manage a Project's audit log retention policy"}
	root.AddCommand(newRetentionGetCommand(f), newRetentionUpdateCommand(f))
	return root
}

func newRetentionGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Get a Project's retention policy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			policy, err := client.Audit.GetRetentionPolicy(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, policy, retentionPolicyColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newRetentionUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, retentionClass, archiveBucket, confirmArchiveDisable string
	var archiveEnabled bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update a Project's retention policy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			class, err := parseRetentionClass(retentionClass)
			if err != nil {
				return err
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			var policy *auditv1.RetentionPolicy
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Audit.GetRetentionPolicy(cmd.Context(), project)
				if err != nil {
					return err
				}
				policy, err = client.Audit.UpdateRetentionPolicy(cmd.Context(), sdkaudit.UpdateRetentionPolicyParams{
					ProjectID:             project,
					RetentionClass:        class,
					ArchiveEnabled:        archiveEnabled,
					ArchiveBucket:         archiveBucket,
					ConfirmArchiveDisable: confirmArchiveDisable,
					ETag:                  current.GetEtag(),
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			for _, w := range policy.Warnings {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
			}
			return cmdutil.PrintOutputOne(cmd, policy, retentionPolicyColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&retentionClass, "retention-class", "", "retention class for new events: 30d, 90d, or 365d (required)")
	cmd.Flags().BoolVar(&archiveEnabled, "archive-enabled", false, "enable archival to a Storage Bucket in the Project (needs --archive-bucket)")
	cmd.Flags().StringVar(&archiveBucket, "archive-bucket", "", "Storage Bucket that receives the archive; required when enabling, locked while enabled (omit to keep the stored one)")
	cmd.Flags().StringVar(&confirmArchiveDisable, "confirm-archive-disable", "", "must equal --project; required when disabling archival (archive-enabled true -> false)")
	cmd.MarkFlagRequired("retention-class")
	return cmd
}
