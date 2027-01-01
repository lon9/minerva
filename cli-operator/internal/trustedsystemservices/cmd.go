// Package trustedsystemservices implements `minerva-operator
// trusted-system-services ...` (docs/design/operator-cli-sdk-design.md 6 章):
// RegisterTrustedSystemService/RevokeTrustedSystemService/
// ListTrustedSystemServices (ADR-0025).
package trustedsystemservices

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

var columns = []cmdutil.Column[*iamv1.TrustedSystemService]{
	{Header: "SERVICE_ACCOUNT_ID", Value: func(t *iamv1.TrustedSystemService) string { return t.GetServiceAccountId() }},
	{Header: "SERVICE_NAME", Value: func(t *iamv1.TrustedSystemService) string { return t.GetServiceName() }},
	{Header: "SERVICE_GROUP", Value: func(t *iamv1.TrustedSystemService) string { return t.GetServiceGroup() }},
	{Header: "OPERATOR_NOTIFICATIONS", Value: func(t *iamv1.TrustedSystemService) string {
		return strconv.FormatBool(t.GetReceivesOperatorNotifications())
	}},
	{Header: "GRANTED_BY", Value: func(t *iamv1.TrustedSystemService) string { return t.GetGrantedBy() }},
	{Header: "GRANTED_AT", Value: func(t *iamv1.TrustedSystemService) string { return cmdutil.FormatTime(t.GetGrantTime()) }},
}

// NewCommand builds `minerva-operator trusted-system-services ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "trusted-system-services", Short: "Manage the trusted internal system service registry (ADR-0025)"}
	root.AddCommand(newRegisterCommand(f), newRevokeCommand(f), newNotificationRecipientCommand(f), newListCommand(f), newInitCatalogCommand(f), newLookupCommand(f), newRegisteredServicesCommand(f))
	return root
}

func newRegisterCommand(f *opfactory.Factory) *cobra.Command {
	var serviceAccount, serviceName, operatorEndpoint, serviceGroup string
	cmd := &cobra.Command{
		Use:   "register",
		Short: "Register a ServiceAccount as a trusted internal system service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.PlatformAdmin.RegisterTrustedSystemService(cmd.Context(), serviceAccount, serviceName, operatorEndpoint, serviceGroup); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.RegisterTrustedSystemServiceResponse{}, "Registered %q as a trusted system service.\n", serviceAccount)
		},
	}
	cmd.Flags().StringVar(&serviceAccount, "service-account", "", "ServiceAccount ID to trust (required)")
	cmd.Flags().StringVar(&serviceName, "service-name", "", "optional: register as a cataloged/activatable service reachable by this name (ADR-0029/0030)")
	cmd.Flags().StringVar(&operatorEndpoint, "operator-endpoint", "", "optional: this service's ServiceOperatorService address (required if --service-name is set)")
	cmd.Flags().StringVar(&serviceGroup, "service-group", "", "optional: the service this ServiceAccount belongs to; it joins that service's group, which receives the service's self-granted RoleBindings (ADR-0098). Several ServiceAccounts, such as one per workload cluster, can share it")
	cmd.MarkFlagRequired("service-account")
	return cmd
}

func newInitCatalogCommand(f *opfactory.Factory) *cobra.Command {
	var serviceName string
	cmd := &cobra.Command{
		Use:   "init-catalog",
		Short: "Pull a registered service's permission/predefined-role catalog and register it with IAM (ADR-0029)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.PlatformAdmin.InitializeServiceCatalog(cmd.Context(), serviceName); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.InitializeServiceCatalogResponse{}, "Initialized catalog for service %q.\n", serviceName)
		},
	}
	cmd.Flags().StringVar(&serviceName, "service-name", "", "the service_name registered via 'trusted-system-services register --service-name' (required)")
	cmd.MarkFlagRequired("service-name")
	return cmd
}

func newRevokeCommand(f *opfactory.Factory) *cobra.Command {
	var serviceAccount string
	var yes bool
	cmd := &cobra.Command{
		Use:   "revoke",
		Short: "Revoke trust for a ServiceAccount",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Revoke trust for service account %q?", serviceAccount))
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

			if err := client.PlatformAdmin.RevokeTrustedSystemService(cmd.Context(), serviceAccount); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.RevokeTrustedSystemServiceResponse{}, "Revoked trust for %q.\n", serviceAccount)
		},
	}
	cmd.Flags().StringVar(&serviceAccount, "service-account", "", "ServiceAccount ID to revoke (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("service-account")
	return cmd
}

func newNotificationRecipientCommand(f *opfactory.Factory) *cobra.Command {
	var serviceAccount string
	var disable bool
	cmd := &cobra.Command{
		Use:   "notification-recipient",
		Short: "Deliver OPERATOR-scope notifications to a trusted ServiceAccount (ADR-0126)",
		Long: "Deliver OPERATOR-scope notifications to a trusted ServiceAccount, so an event-driven\n" +
			"automation running as that ServiceAccount receives the same events a human Operator does\n" +
			"(read them with its own credentials via WatchNotifications). Use --disable to stop.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			receives := !disable
			if err := client.PlatformAdmin.SetOperatorNotificationRecipient(cmd.Context(), serviceAccount, receives); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			now := "now receives"
			if !receives {
				now = "no longer receives"
			}
			return cmdutil.PrintResult(cmd, &iamv1.SetOperatorNotificationRecipientResponse{}, "%q %s OPERATOR-scope notifications.\n", serviceAccount, now)
		},
	}
	cmd.Flags().StringVar(&serviceAccount, "service-account", "", "trusted ServiceAccount ID (required)")
	cmd.Flags().BoolVar(&disable, "disable", false, "stop delivering OPERATOR-scope notifications")
	cmd.MarkFlagRequired("service-account")
	return cmd
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List registered trusted system services",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.PlatformAdmin.ListTrustedSystemServices(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, columns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newLookupCommand(f *opfactory.Factory) *cobra.Command {
	var serviceName string
	cmd := &cobra.Command{
		Use:   "lookup",
		Short: "Show the trusted system service registered under a service name",
		Long: "Show the trusted system service registered under a service name, including its operator endpoint\n" +
			"and service group. Fails with NOT_FOUND when no such service is registered.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			svc, err := client.PlatformAdmin.GetTrustedSystemServiceByName(cmd.Context(), serviceName)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, svc, lookupColumns)
		},
	}
	cmd.Flags().StringVar(&serviceName, "service-name", "", "service name registered via 'register --service-name' (required)")
	cmd.MarkFlagRequired("service-name")
	return cmd
}

var lookupColumns = []cmdutil.Column[*iamv1.TrustedSystemService]{
	{Header: "SERVICE_NAME", Value: func(t *iamv1.TrustedSystemService) string { return t.GetServiceName() }},
	{Header: "OPERATOR_ENDPOINT", Value: func(t *iamv1.TrustedSystemService) string { return t.GetOperatorEndpoint() }},
	{Header: "SERVICE_ACCOUNT_ID", Value: func(t *iamv1.TrustedSystemService) string { return t.GetServiceAccountId() }},
	{Header: "SERVICE_GROUP", Value: func(t *iamv1.TrustedSystemService) string { return t.GetServiceGroup() }},
}

var registeredServiceColumns = []cmdutil.Column[*iamv1.RegisteredService]{
	{Header: "SERVICE_NAME", Value: func(s *iamv1.RegisteredService) string { return s.GetServiceName() }},
	{Header: "OPERATOR_ENDPOINT", Value: func(s *iamv1.RegisteredService) string { return s.GetOperatorEndpoint() }},
}

func newRegisteredServicesCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "registered-services",
		Short: "List registered services and their operator endpoints (ADR-0075)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			services, err := client.PlatformAdmin.ListRegisteredServices(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, services, registeredServiceColumns)
		},
	}
}
