// Package catalog implements `minerva-operator catalog ...`: registering
// permission keys and predefined roles in IAM's permission catalog
// (IamPlatformAdminService.RegisterPermission/RegisterPredefinedRole,
// ADR-0022/0029). Services normally do this themselves through
// trusted-system-services init-catalog; these commands are for manual seeding
// and repair.
package catalog

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// tierByName maps the --tier flag to the PermissionTier enum (ADR-0029).
var tierByName = map[string]iamv1.PermissionTier{
	"reader": iamv1.PermissionTier_PERMISSION_TIER_READER,
	"writer": iamv1.PermissionTier_PERMISSION_TIER_WRITER,
	"admin":  iamv1.PermissionTier_PERMISSION_TIER_ADMIN,
}

// NewCommand builds `minerva-operator catalog ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "catalog", Short: "Register permission keys and predefined roles in the IAM permission catalog (ADR-0029)"}
	root.AddCommand(newRegisterPermissionCommand(f), newRegisterRoleCommand(f))
	return root
}

func newRegisterPermissionCommand(f *opfactory.Factory) *cobra.Command {
	var service, permissionKey, tierName string
	cmd := &cobra.Command{
		Use:   "register-permission",
		Short: "Idempotently register one permission key under a service",
		Long: "Idempotently register one permission key under a service with the tier that decides which\n" +
			"basic roles (reader, writer, admin) receive it. Services normally do this themselves; use this\n" +
			"only to seed or repair an entry by hand. Also callable by a trusted system service.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			tier, ok := tierByName[tierName]
			if !ok {
				return fmt.Errorf("unknown --tier %q (want reader, writer, or admin)", tierName)
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.PlatformAdmin.RegisterPermission(cmd.Context(), service, permissionKey, tier); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.RegisterPermissionResponse{}, "Registered permission %q under service %q (tier %s).\n", permissionKey, service, tierName)
		},
	}
	cmd.Flags().StringVar(&service, "service", "", "providing service name, such as 'application' (required)")
	cmd.Flags().StringVar(&permissionKey, "permission-key", "", "permission key, such as 'application.deploy' (required)")
	cmd.Flags().StringVar(&tierName, "tier", "", "reader, writer, or admin (required)")
	cmd.MarkFlagRequired("service")
	cmd.MarkFlagRequired("permission-key")
	cmd.MarkFlagRequired("tier")
	return cmd
}

func newRegisterRoleCommand(f *opfactory.Factory) *cobra.Command {
	var name string
	var permissionKeys []string
	cmd := &cobra.Command{
		Use:   "register-role",
		Short: "Register or overwrite a predefined role's permission set",
		Long: "Register a predefined role, or overwrite the permission set of an existing role with the same\n" +
			"name. An overwrite replaces the old set without keeping a copy. Also callable by a trusted system service.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			role, err := client.PlatformAdmin.RegisterPredefinedRole(cmd.Context(), name, permissionKeys)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, role, "Registered role %q (id %s) with %d permission(s): %s\n",
				role.GetName(), role.GetRoleId(), len(permissionKeys), strings.Join(permissionKeys, ", "))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "role name, such as 'roles/application.viewer' (required)")
	cmd.Flags().StringArrayVar(&permissionKeys, "permission-key", nil, "permission key to include; repeat for each (required)")
	cmd.MarkFlagRequired("name")
	cmd.MarkFlagRequired("permission-key")
	return cmd
}
