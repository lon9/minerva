package clusters

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

const (
	natsKubeconfigFlag     = "nats-kubeconfig"
	valuesDirFlag          = "values-dir"
	platformKubeconfigFlag = "platform-kubeconfig"
)

// newClustersRemoveCommand takes no cluster config file: the cluster may be
// gone, with the kubeconfig the file must have.
func newClustersRemoveCommand(f *opfactory.Factory) *cobra.Command {
	var yes bool
	var opts join.RemoveOptions
	var connected []string
	cmd := &cobra.Command{
		Use:   "remove <cluster-id> --values-dir <dir> --platform-kubeconfig <file>",
		Short: "Take a cluster that never took a Project out of the installation",
		Long: "For a cluster whose first join failed and will not be run again, or a spare that is no longer wanted: while it " +
			"is registered, join and verify of other clusters need it. Only a STANDBY cluster, or one that was never " +
			"registered but that the values directory has, can be removed. The cluster itself is not touched and need not " +
			"exist. If its connection.yaml has public addresses, the other orchestrators limit what their tenants reach on " +
			"them (as join set them): give the config file of every other joined cluster with --connected-config, as for " +
			"join, and their orchestrators, with that of \"default\" where it runs workloads, are applied last with the " +
			"limits of the clusters that stay. A dedicated Tenant NATS cluster stops admitting the addresses (--nats-kubeconfig). Their tenants then reach every port of the removed addresses that those " +
			"clusters do not also have, so destroy those machines or keep them closed to the other clusters. " +
			"First it checks, changing nothing, that the caller is a human Operator, that the values directory holds every " +
			"other registered cluster, and that no other connection of the Platform would change. " +
			"Then: it applies project-admin alone without the cluster, which from then on cannot become ACTIVE; takes its " +
			"connection from the Secrets kube-clusters and the ConfigMap cluster-ca and applies the other releases that hold " +
			"the clusters; removes it from the registry; revokes the trust in the four ServiceAccounts join made for it (the " +
			"accounts and their Hydra clients stay); deletes its client Certificate and Secret on the Platform (a copy the " +
			"cluster holds stays valid until it expires); updates those orchestrators; and deletes <id>/connection.yaml and <id>/generated from the " +
			"values directory. The checkout and the values directory must hold the Platform's releases as installed. " +
			"Running it again finishes a run that stopped." + operatorOnly,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			opts.ID = args[0]
			// "default" is no ID of a cluster that joins; the removal's own guard
			// says why it stays.
			if opts.ID != clustervalues.BundledClusterID {
				if err := clusterconfig.ValidateID(opts.ID); err != nil {
					return err
				}
			}
			// helmfile reads a relative path from its own directory.
			if opts.ValuesDir, err = filepath.Abs(opts.ValuesDir); err != nil {
				return err
			}
			if opts.PlatformKubeconfig, err = filepath.Abs(opts.PlatformKubeconfig); err != nil {
				return err
			}
			if opts.NATSKubeconfig != "" {
				if opts.NATSKubeconfig, err = filepath.Abs(opts.NATSKubeconfig); err != nil {
					return err
				}
			}
			out := cmd.OutOrStdout()
			ok, err := cmdutil.Confirm(f.IOStreams.In, cmd.ErrOrStderr(), f.IsInteractive(), yes,
				fmt.Sprintf("Remove cluster %q from the installation?", opts.ID))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(cmdutil.Notes(cmd), "Aborted.")
				return nil
			}
			if opts.Connected, err = loadConnected(connected); err != nil {
				return err
			}
			result := join.Remove(cmd.Context(), opts, removeDeps(cmd, f, opts.PlatformKubeconfig))
			if err := cmdutil.Print(out, format, []preflight.Check(result.Checks), preflightColumns); err != nil {
				return err
			}
			return result.Err()
		},
	}
	cmd.Flags().StringVar(&opts.ValuesDir, valuesDirFlag, "", "the shared values directory of all clusters (required)")
	cmd.Flags().StringVar(&opts.PlatformKubeconfig, platformKubeconfigFlag, "", "kubeconfig of the Platform's cluster (required)")
	cmd.Flags().StringVar(&opts.NATSKubeconfig, natsKubeconfigFlag, "",
		"kubeconfig of the dedicated Tenant NATS cluster, needed where there is one and the removed cluster has public addresses")
	cmd.Flags().StringVar(&opts.RepoDir, "repo", ".", "checkout of the minerva repository: charts, helmfile and manifests")
	cmd.Flags().StringVar(&opts.AudiencePrefix, "audience-prefix", defaultAudiencePrefix,
		"the charts' kubeClusters.tokenAudiencePrefix")
	cmd.Flags().StringSliceVar(&opts.ReservedIDs, "reserve-cluster-ids", nil,
		"IDs of clusters not joined yet, to list with the joined ones in kubeClusters.tokenClusterIDs so that joining one "+
			"does not change the Pods' definition; give the same IDs on every join and remove")
	cmd.Flags().StringArrayVar(&connected, connectedConfigFlag, nil,
		"with public addresses to remove: cluster config file of another joined cluster; repeat it for every one")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	_ = cmd.MarkFlagRequired(valuesDirFlag)
	_ = cmd.MarkFlagRequired(platformKubeconfigFlag)
	return cmd
}

// removeDeps connects the removal to the operator's own credentials and
// machine. Progress and the output of helm go to standard error.
func removeDeps(cmd *cobra.Command, f *opfactory.Factory, platformKubeconfig string) join.RemoveDeps {
	log := cmd.ErrOrStderr()
	return join.RemoveDeps{
		ListClusters: listClusters(f),
		RemoveCluster: func(ctx context.Context, id string) error {
			client, err := f.Client(ctx)
			if err != nil {
				return err
			}
			defer client.Close()
			return client.ProjectPlatform.RemoveCluster(ctx, id)
		},
		Platform: func() (join.Cluster, error) {
			cluster, err := join.NewLiveCluster(platformKubeconfig)
			if err != nil {
				return nil, err
			}
			return cluster, nil
		},
		Connect: func(kubeconfig string) (join.Cluster, error) {
			cluster, err := join.NewLiveCluster(kubeconfig)
			if err != nil {
				return nil, err
			}
			return cluster, nil
		},
		AwaitConnections: awaitConnections(platformKubeconfig),
		Run:              join.ExecRunner(log),
		Output:           join.ExecOutput,
		IAM: func(ctx context.Context) (join.RemovalIAM, io.Closer, error) {
			client, err := f.Client(ctx)
			if err != nil {
				return nil, nil, err
			}
			return client.PlatformAdmin, client, nil
		},
		Log: log,
	}
}
