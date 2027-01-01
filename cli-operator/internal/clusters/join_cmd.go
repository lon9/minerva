package clusters

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

const (
	networkAdmittedFlag = "network-admitted"
	connectedConfigFlag = "connected-config"
)

func newClustersJoinCommand(f *opfactory.Factory) *cobra.Command {
	var file string
	var defaultRunsWorkloads bool
	var opts join.Options
	var preflightOpts preflight.Options
	var connected []string
	cmd := &cobra.Command{
		Use:   "join -f <cluster config file>",
		Short: "Connect a cluster to the installation",
		Long: "Changes the cluster, the Platform's cluster and the values directory, and over SSH the nodes of a k3s cluster. " +
			"First it checks, changing nothing, that preflight passes, that the values directory has " +
			"base/ and shared/ and holds every other registered cluster, and that it agrees about the Platform. " +
			"Then: the cluster's prerequisites (cert-manager, DNS-01 issuers with a Cloudflare token, the tenant wildcard " +
			"certificate, Secrets, Knative), network admission, the mTLS client certificate, and the workload helmfile. " +
			"For distribution k3s it configures the nodes after the prerequisites, servers first: the apiservers trust the " +
			"Platform's tokens, and every node gets registry-credential-provider (credentialProviderFile) and, with " +
			"secrets.registryPullToken, the credential of the private registry. A node restarts k3s only when its files " +
			"change. That the cluster accepts the Platform's tokens is checked once the network is open. Before changing " +
			"anything it refuses a node it cannot reach, settings it would collide with and files it did not write. " +
			"For distribution existing, all of this is yours to set up. " +
			"Then it registers the cluster as STANDBY: it writes platform/generated, applies the Secrets kube-clusters and the " +
			"ConfigMap cluster-ca, applies only the releases of the Platform's helmfile that hold the clusters (project-admin, " +
			"iam-admin and those with kubeClusters), and rolls them. It first checks that no live connection would change. " +
			"The checkout and the values directory must hold those releases as installed. " +
			"Then it creates or finds the cluster's four trusted ServiceAccounts, stores their client secrets in the cluster " +
			"and their client ids in <id>/bootstrap, registers them, and applies the workload helmfile again. " +
			"A client secret is rotated only when none can be recovered. Registering gives authority, so that step needs a " +
			"human Operator: other callers pass it only after one has run it. " +
			"A dedicated Tenant NATS cluster (platform.nats) is made to admit the cluster's nodes, with platform.nats.kubeconfigFile. " +
			"Last, it updates the clusters joined before, whose tenants' egress limits cover the new cluster's addresses: " +
			"give each one's config file with --connected-config. Only its id, arch, domain, distribution, kubeconfigFile, " +
			"apiServerURL, publicAddresses and valuesDir are read and checked, so the rest may be left out. It writes their generated values and applies their " +
			"orchestrator release only. Where the Platform's cluster runs workloads too, its orchestrator is updated as " +
			"well, with the single-cluster helmfile and the platform layers, and IAM Admin keeps trusting that cluster's " +
			"CA. Before anything is changed it renders each orchestrator with helmfile template and refuses unless the " +
			"egress limits alone differ from what runs, and no running limit is lifted. " +
			"The cluster is left STANDBY. Running it again applies the same things again.",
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
			if cmd.Flags().Changed(defaultRunsWorkloadsFlag) {
				opts.DefaultRunsWorkloads = &defaultRunsWorkloads
			}
			opts.AudiencePrefix = preflightOpts.AudiencePrefix
			if opts.Connected, err = loadConnected(connected); err != nil {
				return err
			}
			result := join.Run(cmd.Context(), cfg, opts, joinDeps(cmd, f, cfg, preflightOpts))
			if err := cmdutil.Print(cmd.OutOrStdout(), format, []preflight.Check(result.Checks), preflightColumns); err != nil {
				return err
			}
			return result.Err()
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "cluster config file (required)")
	cmd.Flags().StringVar(&opts.RepoDir, "repo", ".", "checkout of the minerva repository: charts, helmfile and manifests")
	cmd.Flags().BoolVar(&defaultRunsWorkloads, defaultRunsWorkloadsFlag, false,
		"whether the Platform's own cluster also runs workloads; required while there is no platform/connection.yaml")
	cmd.Flags().BoolVar(&opts.NetworkAdmitted, networkAdmittedFlag, false,
		"with networkAdmission.mode manual: the connections are already allowed, so do not ask")
	cmd.Flags().StringVar(&preflightOpts.AudiencePrefix, "audience-prefix", defaultAudiencePrefix,
		"prefix of the audience the cluster trusts, the charts' kubeClusters.tokenAudiencePrefix")
	cmd.Flags().StringSliceVar(&opts.ReservedIDs, "reserve-cluster-ids", nil,
		"IDs of clusters not joined yet, to list with the joined ones in kubeClusters.tokenClusterIDs so that joining one "+
			"does not change the Pods' definition; give the same IDs on every join and remove")
	cmd.Flags().StringArrayVar(&connected, connectedConfigFlag, nil,
		"cluster config file of a cluster joined before, of which only what join uses is read; repeat it for every one")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

// loadConnected reads the files given with --connected-config.
func loadConnected(paths []string) ([]clusterconfig.Connected, error) {
	var connected []clusterconfig.Connected
	for _, path := range paths {
		other, err := clusterconfig.LoadConnected(path)
		if err != nil {
			return nil, fmt.Errorf("--%s %s: %w", connectedConfigFlag, path, err)
		}
		connected = append(connected, other)
	}
	return connected, nil
}

// joinDeps connects the join to the operator's own credentials and machine.
// Progress and the output of helm go to standard error, so that standard
// output holds the report alone.
func joinDeps(cmd *cobra.Command, f *opfactory.Factory, cfg clusterconfig.Config, opts preflight.Options) join.Deps {
	checks := preflightDeps(f, cfg)
	open := func(kubeconfig string) func() (join.Cluster, error) {
		return func() (join.Cluster, error) {
			cluster, err := join.NewLiveCluster(kubeconfig)
			if err != nil {
				return nil, err
			}
			return cluster, nil
		}
	}
	log := cmd.ErrOrStderr()
	deps := join.Deps{
		ListClusters: checks.ListClusters,
		Preflight: func(ctx context.Context) preflight.Report {
			return preflight.Run(ctx, cfg, opts, checks)
		},
		Platform: open(cfg.Platform.KubeconfigFile),
		Target:   open(cfg.KubeconfigFile),
		Connect: func(kubeconfig string) (join.Cluster, error) {
			return open(kubeconfig)()
		},
		AwaitConnections: awaitConnections(cfg.Platform.KubeconfigFile),
		Run:              join.ExecRunner(log),
		Output:           join.ExecOutput,
		SSH:              preflight.ExecSSH{},
		Trust: func(ctx context.Context) (string, error) {
			platform, err := preflight.NewKubeCluster(cfg.Platform.KubeconfigFile)
			if err != nil {
				return "", err
			}
			target, err := preflight.NewKubeCluster(cfg.KubeconfigFile)
			if err != nil {
				return "", err
			}
			return preflight.CheckTrust(ctx, platform.Kube(), target, opts.AudiencePrefix+"-"+cfg.ID)
		},
		IAM: func(ctx context.Context) (join.IAM, io.Closer, error) {
			client, err := f.Client(ctx)
			if err != nil {
				return nil, nil, err
			}
			return client.PlatformAdmin, client, nil
		},
		Fetch: join.FetchHTTP,
		Log:   log,
	}
	if f.IsInteractive() {
		deps.Confirm = func(context.Context) (bool, error) {
			return cmdutil.Confirm(cmd.InOrStdin(), log, true, false, "Are these connections allowed?")
		}
	}
	return deps
}

// awaitConnections checks, through the Platform's Prometheus, that the
// services hold the connections the Secrets were given.
func awaitConnections(platformKubeconfig string) func(context.Context, []verify.Service, map[string]string) error {
	return func(ctx context.Context, services []verify.Service, want map[string]string) error {
		platform, err := preflight.NewKubeCluster(platformKubeconfig)
		if err != nil {
			return err
		}
		return verify.CheckLoaded(ctx, platform.Kube(), services, verify.PrometheusLoaded(platform.Kube()), want)
	}
}
