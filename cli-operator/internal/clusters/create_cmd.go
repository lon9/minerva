package clusters

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/create"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

func newClustersCreateCommand() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "create -f <cluster config file>",
		Short: "Set up k3s, Cilium and gVisor on a new machine over SSH",
		Long: "For distribution k3s with one server node. Over SSH it writes k3s' config, the gvisor RuntimeClass and the Cilium chart, " +
			"installs gVisor and k3s at the versions the dev cluster and the Vultr test environment use, waits for the node to be Ready, " +
			"and writes the administrator's kubeconfig to kubeconfigFile with apiServerURL as its server, mode 0600. " +
			"The machine must be a Debian or Ubuntu of the cluster's arch, with SSH and passwordless sudo, and its host key " +
			"known to ssh. Only id, arch, domain, distribution, nodes, kubeconfigFile and apiServerURL are read; join's settings " +
			"may be added later. Before changing anything it refuses a node that has settings of yours (files it would overwrite, or " +
			"k3s running without its files) and a kubeconfigFile that is already there while the node is not set up. " +
			"Running it again finishes what stopped and changes nothing that is done.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			cfg, err := clusterconfig.LoadForCreate(file)
			if err != nil {
				return err
			}
			result := create.Run(cmd.Context(), cfg, create.Options{},
				create.Deps{SSH: preflight.ExecSSH{}, Log: cmd.ErrOrStderr()})
			if err := cmdutil.Print(cmd.OutOrStdout(), format, []preflight.Check(result.Checks), preflightColumns); err != nil {
				return err
			}
			return result.Err()
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "cluster config file (required)")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}
