package iam

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva iam` command tree (design doc 6.1 章's
// `minerva <service> <resource> <verb>` naming, 6.3 章's per-service
// extension pattern). f is the only way this package reaches an SDK client;
// it never dials one itself.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "iam",
		Short:         "Manage IAM resources (Users, ServiceAccounts, Groups, Roles, RoleBindings, WorkloadIdentityBindings)",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newServiceAccountsCommand(f))
	root.AddCommand(newGroupsCommand(f))
	root.AddCommand(newRolesCommand(f))
	root.AddCommand(newPermissionsCommand(f))
	root.AddCommand(newAccessRequestsCommand(f))
	root.AddCommand(newRoleBindingsCommand(f))
	root.AddCommand(newWorkloadIdentityBindingsCommand(f))
	root.AddCommand(newMcpClientsCommand(f))
	root.AddCommand(newUsersCommand(f))
	root.AddCommand(newWhoamiCommand(f))
	return root
}
