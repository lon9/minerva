package application

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	sdkapplication "github.com/lon9/minerva/sdk/go/application"
	"github.com/lon9/minerva/sdk/go/status"
)

const volumeFlag = "volume"

// NewVolumesCommand builds the `minerva volumes` command tree (ADR-0176).
func NewVolumesCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "volumes",
		Aliases:       []string{"volume"},
		Short:         "Manage persistent Volumes that Applications and Jobs mount",
		Long:          "A Volume is a disk of an Environment: single-writer (rwo, the default) or shared by Workspaces (rwx). It survives stopping an Application and is deleted only by `volumes delete`.\nThere is no backup, and a Volume is not for running a database (use `databases`).",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newVolumeCreateCommand(f), newVolumeGetCommand(f), newVolumeListCommand(f), newVolumeUpdateCommand(f), newVolumeDeleteCommand(f))
	return root
}

var volumeColumns = []cmdutil.Column[*applicationv1.Volume]{
	{Header: "ID", Value: func(v *applicationv1.Volume) string { return v.VolumeId }},
	{Header: "NAME", Value: func(v *applicationv1.Volume) string { return v.Name }},
	{Header: "ACCESS", Value: func(v *applicationv1.Volume) string { return accessModeLabel(v.AccessMode) }},
	{Header: "SIZE_GB", Value: func(v *applicationv1.Volume) string { return strconv.Itoa(int(v.SizeGb)) }},
	{Header: "PROTECTED", Value: func(v *applicationv1.Volume) string { return strconv.FormatBool(v.DeletionProtection) }},
	{Header: "STATUS", Value: func(v *applicationv1.Volume) string { return status.Label(v.GetStatus().GetPhase()) }},
	{Header: "REASON", Value: func(v *applicationv1.Volume) string { return v.GetStatus().GetReason() }},
	{Header: "USED_BY", Value: func(v *applicationv1.Volume) string { return strings.Join(v.UsedBy, ",") }},
	{Header: "CREATED_AT", Value: func(v *applicationv1.Volume) string { return cmdutil.FormatTime(v.CreateTime) }},
}

func printVolumes(cmd *cobra.Command, vs []*applicationv1.Volume) error {
	return cmdutil.PrintOutput(cmd, vs, volumeColumns)
}

func resolveVolume(ctx context.Context, c *sdkapplication.Client, project, environment, ref string) (string, error) {
	return cmdutil.ResolveRef("Volume", ref,
		func() iter.Seq2[*applicationv1.Volume, error] { return c.ListVolumes(ctx, project, environment) },
		(*applicationv1.Volume).GetVolumeId, (*applicationv1.Volume).GetName)
}

// volumeFlags is the repeatable --volume <name-or-id>:<mount-path> flag of Applications and Jobs.
type volumeFlags struct{ specs []string }

func (v *volumeFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&v.specs, volumeFlag, nil,
		"mount a Volume as <name-or-id>:<absolute-path> (repeatable; on update the given list replaces all mounts). An Application with a ReadWriteOnce Volume runs exactly one replica")
}

// parse splits and validates every spec without contacting the server.
func (v *volumeFlags) parse() ([][2]string, error) {
	out := make([][2]string, 0, len(v.specs))
	for _, s := range v.specs {
		ref, path, ok := strings.Cut(s, ":")
		if !ok || ref == "" || !strings.HasPrefix(path, "/") {
			return nil, fmt.Errorf("invalid --%s %q: want <volume-name-or-id>:<absolute-mount-path>", volumeFlag, s)
		}
		out = append(out, [2]string{ref, path})
	}
	return out, nil
}

// mounts resolves volume names to ids. It returns nil when no --volume was given.
func (v *volumeFlags) mounts(ctx context.Context, c *sdkapplication.Client, project, environment string) ([]*applicationv1.VolumeMount, error) {
	parsed, err := v.parse()
	if err != nil {
		return nil, err
	}
	var mounts []*applicationv1.VolumeMount
	for _, p := range parsed {
		id, err := resolveVolume(ctx, c, project, environment, p[0])
		if err != nil {
			return nil, err
		}
		mounts = append(mounts, &applicationv1.VolumeMount{VolumeId: id, MountPath: p[1]})
	}
	return mounts, nil
}

func newVolumeCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, name, displayName, accessMode, task string
	var sizeGB int32
	var protection bool
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Volume",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := &applicationv1.CreateVolumeRequest{ProjectId: project, EnvironmentId: environment, Name: name, DisplayName: displayName, SizeGb: sizeGB, TaskId: task}
			if cmd.Flags().Changed("deletion-protection") {
				req.DeletionProtection = &protection
			}
			mode, err := parseAccessMode(accessMode)
			if err != nil {
				return err
			}
			req.AccessMode = mode
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			vol, err := client.Application.CreateVolume(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !wait.Wait {
				return cmdutil.PrintOutputOne(cmd, vol, volumeColumns)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := client.Application.WaitVolume(ctx, project, environment, vol.VolumeId, 0)
			if err != nil {
				return errors.Join(cmdutil.PrintDocument(cmd, vol), fmt.Errorf("waiting for volume %s: %w", vol.Name, err))
			}
			if err := cmdutil.PrintOutputOne(cmd, done, volumeColumns); err != nil {
				return err
			}
			return cmdutil.CheckReady("volume", vol.Name, done.GetStatus(), "WaitingForFirstConsumer")
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&name, "name", "", "unique name in the Environment (required): a DNS-1035 label of at most 40 characters; immutable")
	cmd.Flags().StringVar(&displayName, "display-name", "", "human-readable name (defaults to --name)")
	cmd.Flags().Int32Var(&sizeGB, "size-gb", 0, "capacity in GiB, 1-10 (required)")
	cmd.Flags().BoolVar(&protection, "deletion-protection", true, "refuse deletion until cleared (default true; pass =false to allow delete)")
	cmd.Flags().StringVar(&accessMode, "access-mode", "", "rwo (default): one Application or non-overlapping Jobs; rwx: shared by several Workspaces and one Application, needs RWX enabled on the platform, file locks do not work across Workspaces; immutable")
	cmd.Flags().StringVar(&task, "task", "", "id of an open Task that owns the Volume and deletes it, with its data, when it ends (needs the permission to delete Volumes too; with --deletion-protection the Task stays open)")
	cmd.MarkFlagRequired("name")
	cmd.MarkFlagRequired("size-gb")
	wait.Add(cmd, "the Volume to be ready (an unused one may stay pending until first mounted)")
	return cmd
}

// parseAccessMode maps --access-mode to the proto enum; empty leaves the server default (rwo).
func parseAccessMode(s string) (applicationv1.VolumeAccessMode, error) {
	switch strings.ToLower(s) {
	case "":
		return applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_UNSPECIFIED, nil
	case "rwo":
		return applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_ONCE, nil
	case "rwx":
		return applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY, nil
	}
	return 0, fmt.Errorf("invalid --access-mode %q: want rwo or rwx", s)
}

func accessModeLabel(m applicationv1.VolumeAccessMode) string {
	if m == applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY {
		return "rwx"
	}
	return "rwo"
}

func newVolumeGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a Volume",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			id, err := resolveVolume(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			vol, err := client.Application.GetVolume(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, vol, volumeColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newVolumeListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Volumes in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			items, err := cmdutil.Collect(client.Application.ListVolumes(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printVolumes(cmd, items)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newVolumeUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, displayName string
	var sizeGB int32
	var protection bool
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a Volume's display name, size or deletion protection",
		Long:  "Change only the settings whose flags are given. The size can only grow, and only where the platform's storage supports expansion. The name cannot be changed.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res := &applicationv1.Volume{}
			mask := &fieldmaskpb.FieldMask{}
			if cmd.Flags().Changed("display-name") {
				res.DisplayName = displayName
				mask.Paths = append(mask.Paths, "display_name")
			}
			if cmd.Flags().Changed("size-gb") {
				res.SizeGb = sizeGB
				mask.Paths = append(mask.Paths, "size_gb")
			}
			if cmd.Flags().Changed("deletion-protection") {
				res.DeletionProtection = protection
				mask.Paths = append(mask.Paths, "deletion_protection")
			}
			if len(mask.Paths) == 0 {
				return fmt.Errorf("no setting flag given: nothing to update")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			id, err := resolveVolume(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var updated *applicationv1.Volume
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Application.GetVolume(cmd.Context(), project, environment, id)
				if err != nil {
					return err
				}
				res.Etag = current.Etag
				updated, err = client.Application.UpdateVolume(cmd.Context(), &applicationv1.UpdateVolumeRequest{
					ProjectId: project, EnvironmentId: environment, VolumeId: id, Resource: res, UpdateMask: mask,
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, updated, volumeColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&displayName, "display-name", "", "new display name")
	cmd.Flags().Int32Var(&sizeGB, "size-gb", 0, "new capacity in GiB (can only grow)")
	cmd.Flags().BoolVar(&protection, "deletion-protection", true, "refuse deletion until cleared")
	return cmd
}

func newVolumeDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a Volume and its data (clear deletion protection and unmount it first)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			id, err := resolveVolume(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete Volume %q? Its data is removed, there is no backup, and it cannot be recovered.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			if err := client.Application.DeleteVolume(cmd.Context(), project, environment, id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if err := cmdutil.PrintResult(cmd, &applicationv1.DeleteVolumeResponse{}, "Deleted Volume %s.\n", args[0]); err != nil {
				return err
			}
			return wait.Gone(cmd, "Volume", args[0], func(ctx context.Context) error {
				return client.Application.WaitVolumeDeleted(ctx, project, environment, id, 0)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	wait.Add(cmd, "the Volume to be gone")
	return cmd
}
