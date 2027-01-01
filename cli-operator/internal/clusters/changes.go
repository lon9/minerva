package clusters

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/projectplatform"
)

// The sentences that close the Long text of the commands that change a
// cluster: who PlatformBindingPolicy lets through.
const (
	operatorOnly = " Only succeeds when the credential is an Operator (is_operator claim); " +
		"a trusted system service credential is refused. The change is audited."
	operatorOrAutomation = " Only succeeds when the credential is an Operator (is_operator claim) or the cluster automation " +
		"(a trusted system service in the service group cluster-automation). The change is audited."
)

// changeCluster asks for confirmation, runs change and prints the cluster as it
// is afterwards.
func changeCluster(cmd *cobra.Command, f *opfactory.Factory, yes bool, question string,
	change func(*projectplatform.Client) (*projectv1.ClusterInfo, error)) error {
	out := cmdutil.Notes(cmd)
	ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, question)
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

	cluster, err := change(client.ProjectPlatform)
	if err != nil {
		return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	return cmdutil.PrintOutputOne(cmd, cluster, clusterColumns)
}

func newClustersSetStateCommand(f *opfactory.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "set-state <cluster-id> <STANDBY|ACTIVE|DRAINING>",
		Short: "Change whether a workload cluster receives new Projects",
		Long: "ACTIVE clusters receive new Projects; DRAINING ones keep theirs but get no new ones; STANDBY is a spare that never had any. " +
			"Allowed changes: STANDBY to ACTIVE or DRAINING, ACTIVE to DRAINING, DRAINING to ACTIVE; asking for the current state does nothing. " +
			"Becoming ACTIVE needs a current acceptance check (see record-verification), and the cluster must be in project-admin's cluster list (default always counts). A Project placed on a cluster never moves." + operatorOrAutomation,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, state := args[0], strings.ToUpper(args[1])
			return changeCluster(cmd, f, yes, fmt.Sprintf("Set cluster %q to %s?", id, state),
				func(c *projectplatform.Client) (*projectv1.ClusterInfo, error) {
					return c.SetClusterState(cmd.Context(), id, state)
				})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

// newClustersActivateCommand is the last step of adding a cluster (ADR-0147).
// It changes the state and nothing else, as the automatic activation does
// (ADR-0146): no configuration is applied and nothing restarts.
func newClustersActivateCommand(f *opfactory.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "activate <cluster-id>",
		Short: "Let a verified workload cluster receive new Projects",
		Long: "Makes a STANDBY or DRAINING cluster ACTIVE. It needs a current acceptance check (see verify), and a cluster " +
			"in project-admin's cluster list (default always counts). " +
			"Only the state changes: nothing is applied or restarted. With automatic activation turned on (off by default), project-admin does " +
			"the same for the oldest verified STANDBY cluster when the ACTIVE ones run short of room. Placement is fill-first in registration order, " +
			"so activating an earlier cluster makes it take new Projects again. A Project placed on a cluster never moves." + operatorOrAutomation,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			return changeCluster(cmd, f, yes, fmt.Sprintf("Activate cluster %q?", id),
				func(c *projectplatform.Client) (*projectv1.ClusterInfo, error) {
					return c.SetClusterState(cmd.Context(), id, "ACTIVE")
				})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newClustersSetLimitsCommand(f *opfactory.Factory) *cobra.Command {
	var yes bool
	var placement, capacity, functionPlacement, functionCapacity int32
	cmd := &cobra.Command{
		Use:   "set-limits <cluster-id>",
		Short: "Change a workload cluster's placement and capacity lines",
		Long: "Changes only the lines given as flags. At a placement line no new Project is placed on the cluster; a reservation past a capacity line is refused, " +
			"so a capacity line below what is reserved stops existing Projects from growing. A placement line must not exceed its capacity line. " +
			"Check that the cluster really has room before raising a line: Projects cannot be moved." + operatorOnly,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resource := &projectv1.ClusterInfo{}
			var changes, paths []string
			for _, line := range []struct {
				flag  string
				path  string
				value *int32
				field *int32
			}{
				{"placement-units", "placement_units", &placement, &resource.PlacementUnits},
				{"capacity-units", "capacity_units", &capacity, &resource.CapacityUnits},
				{"function-placement", "function_placement", &functionPlacement, &resource.FunctionPlacement},
				{"function-capacity", "function_capacity", &functionCapacity, &resource.FunctionCapacity},
			} {
				if cmd.Flags().Changed(line.flag) {
					*line.field = *line.value
					paths = append(paths, line.path)
					changes = append(changes, fmt.Sprintf("%s=%d", line.flag, *line.value))
				}
			}
			req := &projectv1.UpdateClusterLimitsRequest{
				ClusterId: args[0], Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
			}
			if len(changes) == 0 {
				return fmt.Errorf("give at least one of --placement-units, --capacity-units, --function-placement, --function-capacity")
			}
			return changeCluster(cmd, f, yes, fmt.Sprintf("Set %s on cluster %q?", strings.Join(changes, " "), args[0]),
				func(c *projectplatform.Client) (*projectv1.ClusterInfo, error) {
					return c.UpdateClusterLimits(cmd.Context(), req)
				})
		},
	}
	cmd.Flags().Int32Var(&placement, "placement-units", 0, "units at which no new Project is placed")
	cmd.Flags().Int32Var(&capacity, "capacity-units", 0, "units past which reservations are refused")
	cmd.Flags().Int32Var(&functionPlacement, "function-placement", 0, "Functions at which no new Project is placed")
	cmd.Flags().Int32Var(&functionCapacity, "function-capacity", 0, "Functions past which Function reservations are refused")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newClustersRecordVerificationCommand(f *opfactory.Factory) *cobra.Command {
	var fingerprint string
	var yes bool
	cmd := &cobra.Command{
		Use:   "record-verification <cluster-id>",
		Short: "Record that a workload cluster passed its acceptance check",
		Long: "Records a check you ran: the Platform does not run or repeat it, and the record allows the cluster to become ACTIVE. " +
			"Read the cluster's connection_fingerprint (`clusters list -o json`) before the checks and pass it as --fingerprint; " +
			"the record is refused if the connection settings changed since, and stops counting when they change later." + operatorOrAutomation,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeCluster(cmd, f, yes, fmt.Sprintf("Record that cluster %q passed its acceptance check?", args[0]),
				func(c *projectplatform.Client) (*projectv1.ClusterInfo, error) {
					return c.RecordClusterVerification(cmd.Context(), args[0], fingerprint)
				})
		},
	}
	cmd.Flags().StringVar(&fingerprint, "fingerprint", "", "connection_fingerprint of the cluster when the checks ran (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("fingerprint")
	return cmd
}
