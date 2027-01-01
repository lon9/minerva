package clusters

import (
	"context"
	"net"
	"os/exec"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// defaultAudiencePrefix is the charts' default
// kubeClusters.tokenAudiencePrefix.
const defaultAudiencePrefix = "minerva-workload-api"

var preflightColumns = []cmdutil.Column[preflight.Check]{
	{Header: "CHECK", Value: func(c preflight.Check) string { return c.Name }},
	{Header: "STATUS", Value: func(c preflight.Check) string { return string(c.Status) }},
	{Header: "DETAIL", Value: func(c preflight.Check) string { return c.Detail }},
}

func newClustersPreflightCommand(f *opfactory.Factory) *cobra.Command {
	var file string
	var opts preflight.Options
	cmd := &cobra.Command{
		Use:   "preflight -f <cluster config file>",
		Short: "Check that a cluster or its machines are ready to be joined (read-only)",
		Long: "Reads the cluster config file and checks, without changing anything, what must hold before create and join. " +
			"For distribution existing: the nodes, the gvisor RuntimeClass, Cilium, a default StorageClass, an issuer of its own, " +
			"and that the cluster accepts the Platform's tokens for its own audience (it asks the Platform for a short-lived token). " +
			"For distribution k3s: the same of the cluster, except its trust of the Platform, which join configures; and SSH, " +
			"passwordless sudo and the architecture of each node, whose host keys must already be known to ssh. " +
			"Every check is printed, and the command fails if any of them failed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			cfg, err := clusterconfig.Load(file)
			if err != nil {
				return err
			}
			report := preflight.Run(cmd.Context(), cfg, opts, preflightDeps(f, cfg))
			if err := cmdutil.Print(cmd.OutOrStdout(), format, []preflight.Check(report), preflightColumns); err != nil {
				return err
			}
			return report.Err()
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "cluster config file (required)")
	cmd.Flags().StringVar(&opts.AudiencePrefix, "audience-prefix", defaultAudiencePrefix,
		"prefix of the audience the cluster trusts, the charts' kubeClusters.tokenAudiencePrefix")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

// preflightDeps connects the checks to the operator's own credentials.
// listClusters reads the registry with the operator's credential.
func listClusters(f *opfactory.Factory) func(ctx context.Context) ([]*projectv1.ClusterInfo, error) {
	return func(ctx context.Context) ([]*projectv1.ClusterInfo, error) {
		client, err := f.Client(ctx)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		return client.ProjectPlatform.ListClusters(ctx)
	}
}

func preflightDeps(f *opfactory.Factory, cfg clusterconfig.Config) preflight.Deps {
	return preflight.Deps{
		ListClusters: listClusters(f),
		Platform: func() (preflight.Cluster, error) {
			cluster, err := preflight.NewKubeCluster(cfg.Platform.KubeconfigFile)
			if err != nil {
				return nil, err
			}
			return cluster, nil
		},
		Target: func() (preflight.TargetCluster, error) {
			cluster, err := preflight.NewKubeCluster(cfg.KubeconfigFile)
			if err != nil {
				return nil, err
			}
			return cluster, nil
		},
		SSH:      preflight.ExecSSH{},
		DNS:      net.DefaultResolver,
		LookPath: exec.LookPath,
	}
}
