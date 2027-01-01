// Package clusters implements `minerva-operator clusters ...`
// (docs/design/cluster-autoscaling-design.md): the registered workload
// clusters and what the database owns about them. The commands that create and
// join a cluster belong here too (ADR-0147).
package clusters

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// NewCommand builds `minerva-operator clusters ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "clusters", Short: "Inspect and manage the registered workload clusters"}
	root.AddCommand(newClustersListCommand(f), newClustersSetStateCommand(f),
		newClustersSetLimitsCommand(f), newClustersRecordVerificationCommand(f),
		newClustersPreflightCommand(f), newClustersRecordConnectionCommand(f),
		newClustersVerifyCommand(f), newClustersCreateCommand(), newClustersJoinCommand(f),
		newClustersActivateCommand(f), newClustersRemoveCommand(f))
	return root
}

var clusterColumns = []cmdutil.Column[*projectv1.ClusterInfo]{
	{Header: "ID", Value: func(c *projectv1.ClusterInfo) string { return c.GetClusterId() }},
	{Header: "STATE", Value: func(c *projectv1.ClusterInfo) string { return c.GetState() }},
	{Header: "VERIFIED", Value: func(c *projectv1.ClusterInfo) string { return fmt.Sprint(c.GetVerified()) }},
	{Header: "RESERVED_UNITS", Value: func(c *projectv1.ClusterInfo) string { return fmt.Sprint(c.GetReservedUnits()) }},
	{Header: "PLACEMENT_UNITS", Value: func(c *projectv1.ClusterInfo) string { return fmt.Sprint(c.GetPlacementUnits()) }},
	{Header: "CAPACITY_UNITS", Value: func(c *projectv1.ClusterInfo) string { return fmt.Sprint(c.GetCapacityUnits()) }},
	{Header: "RESERVED_FUNCTIONS", Value: func(c *projectv1.ClusterInfo) string { return fmt.Sprint(c.GetReservedFunctions()) }},
	{Header: "FUNCTION_PLACEMENT", Value: func(c *projectv1.ClusterInfo) string { return fmt.Sprint(c.GetFunctionPlacement()) }},
	{Header: "FUNCTION_CAPACITY", Value: func(c *projectv1.ClusterInfo) string { return fmt.Sprint(c.GetFunctionCapacity()) }},
	{Header: "OIDC_ISSUER", Value: func(c *projectv1.ClusterInfo) string { return c.GetOidcIssuer() }},
	{Header: "API_SERVER_URL", Value: func(c *projectv1.ClusterInfo) string { return c.GetApiServerUrl() }},
}

func newClustersListCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List registered workload clusters in registration order (read-only)",
		Long:  "Shows each cluster's id, state (STANDBY, ACTIVE or DRAINING), whether its acceptance check is current, reserved units and Functions with their placement and capacity lines, OIDC issuer and API server URL. Contains no credentials. -o json also shows the connection_fingerprint record-verification needs.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			clusters, err := client.ProjectPlatform.ListClusters(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if clusters == nil {
				clusters = []*projectv1.ClusterInfo{}
			}
			return cmdutil.Print(cmd.OutOrStdout(), format, clusters, clusterColumns)
		},
	}
}
