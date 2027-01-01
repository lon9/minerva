// Package trustedgrants implements `minerva-operator trusted-grants ...`, the
// RoleBinding grants that only a trusted system service may make (ADR-0031,
// ADR-0098). Every command here is trusted-only: it succeeds only when the
// credential belongs to a ServiceAccount registered in the trusted system
// service registry. An Operator credential is refused, so these exist for
// automation and for testing a trusted ServiceAccount's own credentials.
package trustedgrants

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var principalTypeByName = map[string]iamv1.PrincipalType{
	"user":            iamv1.PrincipalType_PRINCIPAL_TYPE_USER,
	"service_account": iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT,
	"group":           iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP,
}

// NewCommand builds `minerva-operator trusted-grants ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "trusted-grants", Short: "RoleBinding grants reserved for trusted system services (trusted-only, ADR-0031/0098)"}
	root.AddCommand(newProjectAdminCommand(f), newServiceGroupCommand(f))
	return root
}

func newProjectAdminCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, principalType, principalID string
	cmd := &cobra.Command{
		Use:   "project-admin",
		Short: "Bind the admin basic role on a Project to a principal (trusted-only)",
		Long: "Bind the admin basic role on a Project to a principal (ADR-0031). TRUSTED-ONLY: this succeeds only\n" +
			"with a trusted system service's ServiceAccount credentials. An Operator credential is refused. The admin\n" +
			"role is resolved server-side, so no role id is passed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			pt, ok := principalTypeByName[principalType]
			if !ok {
				return fmt.Errorf("unknown --principal-type %q (want user, service_account, or group)", principalType)
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			principal := &iamv1.Principal{PrincipalType: pt, PrincipalId: principalID}
			binding, err := client.PlatformAdmin.GrantProjectAdminRole(cmd.Context(), projectID, principal)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, binding, "Granted the admin role on project %s to %s %s.\n", projectID, principalType, principalID)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID to grant admin on (required)")
	cmd.Flags().StringVar(&principalType, "principal-type", "", "user, service_account, or group (required)")
	cmd.Flags().StringVar(&principalID, "principal-id", "", "ID of the principal (required)")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("principal-type")
	cmd.MarkFlagRequired("principal-id")
	return cmd
}

func newServiceGroupCommand(f *opfactory.Factory) *cobra.Command {
	var projectID, roleName string
	cmd := &cobra.Command{
		Use:   "service-group",
		Short: "Bind a predefined role on a Project to the caller's service group (trusted-only)",
		Long: "Bind a predefined role on a Project to the caller's own service group (ADR-0098). TRUSTED-ONLY: this\n" +
			"succeeds only with a trusted system service's ServiceAccount credentials, and the grantee is that\n" +
			"service's group, not a field you pass. The role must be listed in the service's grantable roles, and\n" +
			"an Operator credential is refused. AlreadyExists means the binding is already in place.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			binding, err := client.PlatformAdmin.GrantRoleToServiceGroup(cmd.Context(), projectID, roleName)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, binding, "Granted role %q on project %s to the service group.\n", roleName, projectID)
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID to grant the role on (required)")
	cmd.Flags().StringVar(&roleName, "role", "", "predefined role name the service declared as grantable (required)")
	cmd.MarkFlagRequired("project")
	cmd.MarkFlagRequired("role")
	return cmd
}
