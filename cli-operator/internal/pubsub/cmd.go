// Package pubsub implements `minerva-operator pubsub ...`
// (pubsub-service-design.md 6 章): the Operator view of Pub/Sub Accounts across
// every Project, and the forced suspension and resumption of an Account.
package pubsub

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// trustedOnlyNote is appended to the Long help of RPCs that only a trusted
// system service may call (ADR-0025): an Operator credential is refused.
const trustedOnlyNote = "Only succeeds when the credential belongs to a registered trusted system service; " +
	"any other caller, including an Operator, is refused."

var accountColumns = []cmdutil.Column[*pubsubv1.PubSubAccount]{
	{Header: "PROJECT_ID", Value: func(a *pubsubv1.PubSubAccount) string { return a.GetProjectId() }},
	{Header: "STATE", Value: func(a *pubsubv1.PubSubAccount) string { return a.GetState() }},
	{Header: "SUSPENDED", Value: func(a *pubsubv1.PubSubAccount) string { return fmt.Sprintf("%t", a.GetSuspended()) }},
	{Header: "SUSPEND_REASON", Value: func(a *pubsubv1.PubSubAccount) string { return a.GetSuspendReason() }},
	{Header: "CREATED_AT", Value: func(a *pubsubv1.PubSubAccount) string { return cmdutil.FormatTime(a.GetCreateTime()) }},
}

// NewCommand builds `minerva-operator pubsub ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "pubsub", Short: "Manage Pub/Sub accounts across every Project"}
	accounts := &cobra.Command{Use: "accounts", Short: "List, suspend and resume Pub/Sub accounts"}
	accounts.AddCommand(newListCommand(f), newSuspendCommand(f), newResumeCommand(f))
	root.AddCommand(accounts)
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var projectID string
	var suspendedOnly bool
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Pub/Sub accounts across every Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PubSubPlatform.ListAllAccounts(cmd.Context(), projectID, suspendedOnly), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, accountColumns)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "only this Project's account")
	cmd.Flags().BoolVar(&suspendedOnly, "suspended-only", false, "only suspended accounts")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newSuspendCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, reason string
	var yes bool
	cmd := &cobra.Command{
		Use:   "suspend",
		Short: "Suspend a Project's Pub/Sub account and drop its connections",
		Long: "Blocks the account: every live connection is dropped and new credentials are refused. Topics, " +
			"subscriptions and retained messages are kept. The reason is recorded in the audit log. Idempotent; a " +
			"suspended account keeps the first reason. " + trustedOnlyNote,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Suspend Pub/Sub account of project %q?", projectID))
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

			acct, err := client.PubSubPlatform.SuspendAccount(cmd.Context(), projectID, reason)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, acct, "Suspended the Pub/Sub account of %q (reason: %s).\n", acct.GetProjectId(), acct.GetSuspendReason())
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project whose account to suspend (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "why the account is suspended; goes to the audit log (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("reason")
	return cmd
}

func newResumeCommand(f *opfactory.Factory) *cobra.Command {
	var projectID string
	cmd := &cobra.Command{
		Use:   "resume",
		Short: "Lift the suspension on a Project's Pub/Sub account",
		Long:  "Lifts the suspension so the account can connect and obtain credentials again. Idempotent. " + trustedOnlyNote,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			acct, err := client.PubSubPlatform.ResumeAccount(cmd.Context(), projectID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, acct, "Resumed the Pub/Sub account of %q.\n", acct.GetProjectId())
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project whose account to resume (required)")
	cmd.MarkFlagRequired("project")
	return cmd
}
