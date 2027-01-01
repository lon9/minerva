package clusters

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/client-go/kubernetes"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

const (
	// defaultVerifyWait covers several probe and scrape intervals of the
	// reachability metric.
	defaultVerifyWait = 3 * time.Minute
	verifyInterval    = 10 * time.Second
)

func newClustersVerifyCommand(f *opfactory.Factory) *cobra.Command {
	var file string
	opts := verify.Options{Interval: verifyInterval}
	cmd := &cobra.Command{
		Use:   "verify -f <cluster config file>",
		Short: "Run the acceptance checks of a joined cluster, and record a pass",
		Long: "So far it checks that the cluster is registered as configured; its composition, read with kubeconfigFile once its " +
			"issuer is the registered one (node architecture and readiness, required CRDs, components rolled out" +
			"); and that every replica of every Platform service reaches it, as the Platform's Prometheus reports " +
			"(the Platform kubeconfig must allow services/proxy in monitoring); and that the Platform and the other registered " +
			"workload clusters, reached at the addresses in valuesDir's connection.yaml files, refuse a token for the cluster's " +
			"audience: a 10 minute token of the Platform's default/default ServiceAccount, which has no rights in the cluster " +
			"(it must allow creating serviceaccounts/token in default). " +
			"With --probe-image it also checks isolation: it creates two test Environments in the cluster, marked with the label " +
			verify.LabelVerifyRun + ", runs cluster-verify-probe Pods under gVisor in them, tries that a Pod reaches its own " +
			"Environment and DNS and not the other Environment, the Kubernetes API, the cloud metadata address or the kubelets, " +
			"and removes them. It also checks that the cluster reaches the Platform, by completing TLS with each of its names and " +
			"verifying the certificate: the workload entry point under the cluster's platform-ca ConfigMaps (it must allow getting " +
			"them), from a Pod in a Namespace it makes, which has no tenant policy (it must allow creating, listing and deleting " +
			"namespaces); and the public API, registry, S3 and tenant NATS names under publicly trusted roots, from a Pod in a test " +
			"Environment. Routes, client certificates, tokens and requests are not tried. " +
			"With the flag it also runs end to end: in another test Environment it creates a Build of the probe image as an " +
			"existing image, a Release and a worker Application, waits for the Application to become ready, deletes it and sees " +
			"its Deployment go. The cluster's build-controller must accept the image: its registry has to be one it allows, and " +
			"the image pinned by digest or readable without credentials (it must allow creating builds, releases and " +
			"applications, deleting applications, and getting deployments and listing pods). " +
			"With the flag it also writes to a 1Gi claim of the default StorageClass, in a Namespace it makes (it must allow " +
			"creating persistentvolumeclaims; a volume the class retains stays). With or without it, it connects from this " +
			"machine to a name under the tenants' wildcard, *.<id>.apps.<domain>, on 443, which needs DNS, a publicly trusted " +
			"certificate and any answer. " +
			"With or without it, it checks monitoring: it sees Prometheus's Watchdog in the cluster's Alertmanager, sends one " +
			"test alert, which reaches the cluster's Discord or Slack receiver, sees the receiver accept a notification and " +
			"silences the alert (it must allow get and create on services/proxy in monitoring). Check that the message arrived. " +
			"What an interrupted run left is removed first. Do not run two verifies against one cluster at a time. " +
			"Without the flag it creates no Kubernetes object in the cluster. " +
			"It also checks identity: IAM must accept a token of the cluster's default ServiceAccount, issued for an audience that " +
			"only this check accepts (the kubeconfig must allow creating serviceaccounts/token in default). No Workload " +
			"Identity binding is exchanged and no tenant image is pulled, which need a Project on the cluster: check both after " +
			"activating it. " +
			"Only when every check passes, which needs --probe-image, does it record the pass, with the connection fingerprint " +
			"read before the checks, so that the cluster can be activated; otherwise it fails and records nothing. A change of " +
			"the cluster's connection voids the record.",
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
			result := verify.Run(cmd.Context(), cfg, opts, verifyDeps(f, cfg))
			if err := cmdutil.Print(cmd.OutOrStdout(), format, []preflight.Check(result.Checks), preflightColumns); err != nil {
				return err
			}
			err = verify.Record(cmd.Context(), cfg.ID, result, func(ctx context.Context, id, fingerprint string) error {
				client, err := f.Client(ctx)
				if err != nil {
					return err
				}
				defer client.Close()
				_, err = client.ProjectPlatform.RecordClusterVerification(ctx, id, fingerprint)
				return err
			})
			if err != nil {
				return err
			}
			// Standard error keeps the report's JSON whole.
			fmt.Fprintf(cmd.ErrOrStderr(), "Recorded the pass of %s. Activate it with: minerva-operator clusters activate %s\n",
				cfg.ID, cfg.ID)
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "cluster config file (required)")
	cmd.Flags().DurationVar(&opts.Wait, "wait", defaultVerifyWait, "how long each check waits, such as for the components to be ready or the Platform's services to reach the cluster")
	cmd.Flags().StringVar(&opts.AudiencePrefix, "audience-prefix", defaultAudiencePrefix,
		"prefix of the audience the cluster trusts, the charts' kubeClusters.tokenAudiencePrefix")
	cmd.Flags().StringVar(&opts.ProbeImage, "probe-image", "",
		"cluster-verify-probe image the cluster's nodes can pull; without it the checks that run Pods are skipped")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

// verifyDeps connects the checks to the operator's own credentials.
func verifyDeps(f *opfactory.Factory, cfg clusterconfig.Config) verify.Deps {
	return verify.Deps{
		ListClusters: preflightDeps(f, cfg).ListClusters,
		Platform: func() (kubernetes.Interface, error) {
			cluster, err := preflight.NewKubeCluster(cfg.Platform.KubeconfigFile)
			if err != nil {
				return nil, err
			}
			return cluster.Kube(), nil
		},
		Target: func() (verify.Target, error) {
			cluster, err := preflight.NewKubeCluster(cfg.KubeconfigFile)
			if err != nil {
				return verify.Target{}, err
			}
			extensions, err := cluster.Extensions()
			if err != nil {
				return verify.Target{}, fmt.Errorf("kubeconfig %s: %w", cfg.KubeconfigFile, err)
			}
			resources, err := cluster.Resources()
			if err != nil {
				return verify.Target{}, fmt.Errorf("kubeconfig %s: %w", cfg.KubeconfigFile, err)
			}
			return verify.Target{Kube: cluster.Kube(), Extensions: extensions, Resources: resources,
				Issuer: cluster.Issuer, UsernameOfToken: cluster.UsernameOfToken,
				Alertmanager: verify.AlertmanagerProxy(cluster.Kube())}, nil
		},
		PlatformUsernameOfToken: func(ctx context.Context, token string) (string, error) {
			cluster, err := preflight.NewKubeCluster(cfg.Platform.KubeconfigFile)
			if err != nil {
				return "", err
			}
			return cluster.UsernameOfToken(ctx, token)
		},
		UsernameAt:   preflight.UsernameAt,
		Reachability: verify.PrometheusReachability,
		Entrance:     verify.HTTPSEntrance(nil, nil),
		ClusterTokenTrust: func(ctx context.Context, token string) (*iamv1.CheckClusterTokenTrustResponse, error) {
			client, err := f.Client(ctx)
			if err != nil {
				return nil, err
			}
			defer client.Close()
			return client.PlatformAdmin.CheckClusterTokenTrust(ctx, token)
		},
	}
}
