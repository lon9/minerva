// Package notification implements the `minerva notifications` command tree
// (design doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource>
// <verb>` naming). It is CLI-only UX (output formatting, flag parsing) built
// on top of sdk/go/notification; it never calls gRPC directly (design doc
// 1/6.2 章). It only covers the tenant-facing NotificationService - the
// Operator-or-trusted-system-service NotificationPlatformAdminService belongs to cli-operator
// instead, matching audit's precedent (cli/pkg/audit vs.
// audit-log-implementation-todo.md Phase 8's cli-operator counterpart).
package notification

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva notifications` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "notifications",
		Short:         "List, watch, and manage your notifications",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newListCommand(f),
		newWatchCommand(f),
		newMarkReadCommand(f),
		newMarkAllReadCommand(f),
		newUnreadCountCommand(f),
		newDestinationsCommand(f),
	)
	return root
}
