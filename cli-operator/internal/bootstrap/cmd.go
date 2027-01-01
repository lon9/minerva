// Package bootstrap implements `minerva-operator bootstrap ...`
// (docs/design/operator-cli-sdk-design.md 6 章): the SeedIAMPermissions RPC, the
// same RPC cmd/iam-admin's retired CLI flags used to call directly
// (ADR-0027). ServiceAccount creation and secret rotation - including
// Project Service's own - now go through `minerva-operator
// service-accounts ...` (ADR-0026, ADR-0042, ADR-0043): this package no
// longer has a project-service-account subgroup of its own.
package bootstrap

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds `minerva-operator bootstrap ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "bootstrap", Short: "Run one-shot IAM/Project bootstrap operations"}
	root.AddCommand(newSeedIAMPermissionsCommand(f))
	root.AddCommand(newEnableInternalProjectCoreServicesCommand(f))
	return root
}

func newSeedIAMPermissionsCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "seed-iam-permissions",
		Short: "Register IAM's own permission_keys and grant them to the Owner basic role",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.PlatformAdmin.SeedIAMPermissions(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			// admin_role_id is printed for operational visibility only
			// (ADR-0031: GrantProjectAdminRole resolves it by name
			// server-side, so cmd/project-admin no longer needs this value).
			return cmdutil.PrintResult(cmd, resp, "Seeded IAM permissions.\nadmin_role_id: %s\n", resp.GetAdminRole().GetRoleId())
		},
	}
}
