// Package audit implements the `minerva audit` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming). It is CLI-only UX (output formatting, flag parsing) built on top
// of sdk/go/audit; it never calls gRPC directly (design doc 1/6.2 章). It
// only covers the tenant-facing AuditService (list/get events, manage
// retention policy) - the Operator-or-trusted-system-service AuditPlatformAdminService belongs to
// cli-operator instead (audit-log-implementation-todo.md Phase 8).
package audit

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva audit` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "audit",
		Short:         "Query audit log events and manage retention policies",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newListCommand(f),
		newGetCommand(f),
		newRetentionCommand(f),
		newArchiveKeysCommand(f),
		newVerifyArchiveCommand(f),
	)
	return root
}
