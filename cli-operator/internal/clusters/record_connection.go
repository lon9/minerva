package clusters

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const defaultRunsWorkloadsFlag = "default-runs-workloads"

func newClustersRecordConnectionCommand(f *opfactory.Factory) *cobra.Command {
	var file, caFile string
	var defaultRunsWorkloads bool
	cmd := &cobra.Command{
		Use:   "record-connection -f <cluster config file>",
		Short: "Write a registered cluster's connection to the values directory, applying nothing",
		Long: "For a cluster that was registered without join, or whose apiserver CA changed. Writes <valuesDir>/<id>/connection.yaml " +
			"(the registered API server URL, the CA, the public addresses, the tenant domain and the distribution), replacing it, " +
			"and <valuesDir>/platform/connection.yaml if there is none. Nothing is applied to any cluster or to the Platform. " +
			"The CA comes from kubeconfigFile, after checking that its cluster has the registered issuer, which no other cluster may share; with --ca-file it comes " +
			"from that file and is not checked against the cluster. " +
			"A config file that differs from an existing platform/connection.yaml is refused: change the Platform in that file.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := clusterconfig.Load(file)
			if err != nil {
				return err
			}
			registered, others, err := registeredCluster(cmd, f, cfg)
			if err != nil {
				return err
			}
			// The two must name one URL, or a join would be refused later.
			if url := registered.GetApiServerUrl(); cfg.APIServerURL != url {
				return fmt.Errorf("apiServerURL is %s, but cluster %q is registered with %s: write the registered one",
					cfg.APIServerURL, cfg.ID, url)
			}
			ca, err := clusterCA(cmd.Context(), cfg, caFile, registered, others)
			if err != nil {
				return err
			}
			var answer *bool
			if cmd.Flags().Changed(defaultRunsWorkloadsFlag) {
				answer = &defaultRunsWorkloads
			}
			written, err := clustervalues.RecordConnection(cfg, registered.GetApiServerUrl(), ca, answer)
			if err != nil {
				return err
			}
			out := cmdutil.Notes(cmd)
			if err := cmdutil.PrintDocument(cmd, recordedConnection{Written: written}); err != nil {
				return err
			}
			for _, path := range written {
				fmt.Fprintf(out, "Wrote %s\n", path)
			}
			if caFile != "" {
				fmt.Fprintf(out, "The CA of %s was not checked against the cluster.\n", caFile)
			}
			fmt.Fprintln(out, "Nothing was applied.")
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "cluster config file (required)")
	cmd.Flags().StringVar(&caFile, "ca-file", "", "PEM of the apiserver's CA, instead of the one in kubeconfigFile")
	cmd.Flags().BoolVar(&defaultRunsWorkloads, defaultRunsWorkloadsFlag, false,
		"whether the Platform's own cluster also runs workloads; required while there is no platform/connection.yaml")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

// registeredCluster is the registration of the cluster cfg describes, which
// must exist with the same architecture, and those of the other clusters.
func registeredCluster(cmd *cobra.Command, f *opfactory.Factory, cfg clusterconfig.Config) (
	found *projectv1.ClusterInfo, others []*projectv1.ClusterInfo, err error) {
	client, err := f.Client(cmd.Context())
	if err != nil {
		return nil, nil, err
	}
	defer client.Close()
	clusters, err := client.ProjectPlatform.ListClusters(cmd.Context())
	if err != nil {
		return nil, nil, cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	i := slices.IndexFunc(clusters, func(c *projectv1.ClusterInfo) bool { return c.GetClusterId() == cfg.ID })
	if i < 0 {
		return nil, nil, fmt.Errorf("cluster %q is not registered; this command only records registered clusters", cfg.ID)
	}
	if arch := clusters[i].GetArch(); arch != cfg.Arch {
		return nil, nil, fmt.Errorf("cluster %q is registered as %s, but the config file says %s", cfg.ID, arch, cfg.Arch)
	}
	return clusters[i], slices.Concat(clusters[:i], clusters[i+1:]), nil
}

// clusterCA reads the CA to record. From a kubeconfig it first reads the
// cluster's issuer over that CA, so that another cluster's kubeconfig cannot
// put its CA in place of this one's. An issuer that another registration
// shares cannot tell them apart, so then the CA must come from a file.
func clusterCA(ctx context.Context, cfg clusterconfig.Config, caFile string,
	registered *projectv1.ClusterInfo, others []*projectv1.ClusterInfo) (string, error) {
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return "", fmt.Errorf("read --ca-file: %w", err)
		}
		return string(pem), nil
	}
	registeredIssuer := registered.GetOidcIssuer()
	for _, other := range others {
		if other.GetOidcIssuer() == registeredIssuer {
			return "", fmt.Errorf("cluster %q is registered with the same issuer, %s, so the issuer cannot show that "+
				"kubeconfigFile is cluster %q's: give the apiserver's CA with --ca-file", other.GetClusterId(), registeredIssuer, cfg.ID)
		}
	}
	cluster, err := preflight.NewKubeCluster(cfg.KubeconfigFile)
	if err != nil {
		return "", err
	}
	ca, err := cluster.CAData()
	if err != nil {
		return "", fmt.Errorf("%s: %w", cfg.KubeconfigFile, err)
	}
	issuer, err := cluster.Issuer(ctx)
	if err != nil {
		return "", fmt.Errorf("read the issuer of the cluster in %s: %w", cfg.KubeconfigFile, err)
	}
	if issuer != registeredIssuer {
		return "", fmt.Errorf("%s is not cluster %q: its issuer is %s, the registered one is %s",
			cfg.KubeconfigFile, cfg.ID, issuer, registeredIssuer)
	}
	return ca, nil
}

// recordedConnection is what `-o json` prints: the files that were written.
type recordedConnection struct {
	Written []string `json:"written"`
}
