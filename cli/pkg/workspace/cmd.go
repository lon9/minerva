// Package workspace implements the `minerva workspaces` command tree: the CLI UX over
// sdk/go/workspace for isolated places to run commands (docs/design/workspace-design.md).
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	sdkapplication "github.com/lon9/minerva/sdk/go/application"
	"github.com/lon9/minerva/sdk/go/status"
	sdkworkspace "github.com/lon9/minerva/sdk/go/workspace"
)

// syncExecLimit is the longest command ExecCommand takes; a longer --timeout uses StartExec.
const syncExecLimit = 45 * time.Second

// followWaitSeconds is how long each poll of a long command waits for it to end.
const followWaitSeconds = 25

// maxFileBytes is the largest file the server accepts.
const maxFileBytes = 4 << 20

// NewCommand builds the `minerva workspaces` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "workspaces",
		Short:         "Run commands in isolated, disposable containers",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newImagesCommand(f), newCreateCommand(f), newGetCommand(f), newListCommand(f), newDeleteCommand(f),
		newExecCommand(f), newWriteCommand(f), newReadCommand(f),
	)
	return root
}

func planName(p workspacev1.WorkspacePlan) string {
	return strings.ToLower(strings.TrimPrefix(p.String(), "WORKSPACE_PLAN_"))
}

func networkName(n workspacev1.WorkspaceNetwork) string {
	return strings.ToLower(strings.TrimPrefix(n.String(), "WORKSPACE_NETWORK_"))
}

var columns = []cmdutil.Column[*workspacev1.Workspace]{
	{Header: "ID", Value: func(w *workspacev1.Workspace) string { return w.WorkspaceId }},
	{Header: "NAME", Value: func(w *workspacev1.Workspace) string { return w.Name }},
	{Header: "IMAGE", Value: func(w *workspacev1.Workspace) string { return w.Image }},
	{Header: "PLAN", Value: func(w *workspacev1.Workspace) string { return planName(w.Plan) }},
	{Header: "NETWORK", Value: func(w *workspacev1.Workspace) string { return networkName(w.Network) }},
	{Header: "STATUS", Value: func(w *workspacev1.Workspace) string { return status.Label(w.GetStatus().GetPhase()) }},
	{Header: "REASON", Value: func(w *workspacev1.Workspace) string { return w.GetStatus().GetReason() }},
	{Header: "EXPIRES_AT", Value: func(w *workspacev1.Workspace) string { return cmdutil.FormatTime(w.ExpireTime) }},
}

func printWorkspaces(cmd *cobra.Command, items ...*workspacev1.Workspace) error {
	return cmdutil.PrintOutput(cmd, items, columns)
}

// resolve turns a workspace name or id into its id.
func resolve(ctx context.Context, c *sdkworkspace.Client, project, environment, ref string) (string, error) {
	// An id is used as is, so a caller who knows it needs no list permission.
	if isWorkspaceID(ref) {
		return ref, nil
	}
	return cmdutil.ResolveRef("workspace", ref,
		func() iter.Seq2[*workspacev1.Workspace, error] { return c.ListWorkspaces(ctx, project, environment) },
		(*workspacev1.Workspace).GetWorkspaceId, (*workspacev1.Workspace).GetName)
}

// withResolved opens a client for one command run and resolves ref to the workspace id.
func withResolved(f *cmdutil.Factory, cmd *cobra.Command, project, environment, ref string,
	run func(client *sdkworkspace.Client, id string) error,
) error {
	c, err := f.Client(cmd.Context())
	if err != nil {
		return err
	}
	defer c.Close()
	id, err := resolve(cmd.Context(), c.Workspace, project, environment, ref)
	if err != nil {
		return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	return run(c.Workspace, id)
}

func newImagesCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "images",
		Short: "List the images a workspace may use",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer c.Close()
			res, err := c.Workspace.ListWorkspaceImages(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if cmdutil.Structured(cmd) {
				return cmdutil.PrintDocument(cmd, res)
			}
			out := cmd.OutOrStdout()
			for _, image := range res.GetImages() {
				fmt.Fprintln(out, image)
			}
			if p := res.GetProjectImagePrefix(); p != "" {
				fmt.Fprintln(out, p+"<repository>")
			}
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, name, displayName, image, plan, taskID string
	var volumeSpecs, applicationSpecs []string
	var internet bool
	var ttl time.Duration
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace",
		Long: "Create a workspace. It has no network at all unless --internet is given, which needs the permission\n" +
			"workspace.workspaces.useInternet and cannot be changed later. --application opens TCP ports of Applications of\n" +
			"the Environment (a relay, Postgres, ...) and nothing else; it needs workspace.workspaces.useApplication. It is\n" +
			"deleted, with its files, after --ttl.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := &workspacev1.CreateWorkspaceRequest{
				ProjectId: project, EnvironmentId: environment, Name: name, DisplayName: displayName, Image: image,
				TtlSeconds: int32(ttl.Seconds()),
			}
			if plan != "" {
				v, ok := workspacev1.WorkspacePlan_value["WORKSPACE_PLAN_"+strings.ToUpper(plan)]
				if !ok || v == 0 {
					return fmt.Errorf("invalid --plan %q: want small, medium or large", plan)
				}
				req.Plan = workspacev1.WorkspacePlan(v)
			}
			if internet {
				req.Network = workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_INTERNET
			}
			req.TaskId = taskID
			specs, err := parseVolumeSpecs(volumeSpecs)
			if err != nil {
				return err
			}
			if req.ApplicationAccess, err = parseApplicationAccess(applicationSpecs); err != nil {
				return err
			}
			c, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer c.Close()
			if req.Volumes, err = resolveVolumes(cmd.Context(), c.Application, project, environment, specs); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ws, err := c.Workspace.CreateWorkspace(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !wait.Wait || !cmdutil.Structured(cmd) {
				if err := cmdutil.PrintOutputOne(cmd, ws, columns); err != nil || !wait.Wait {
					return err
				}
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, ws, func() (*workspacev1.Workspace, error) {
				return c.Workspace.WaitWorkspace(ctx, project, environment, ws.WorkspaceId, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for workspace %s: %w", ws.WorkspaceId, err)
			}
			if st := sdkworkspace.ResourceStatus(done); !status.Available(st) {
				return fmt.Errorf("workspace %s did not become available (%s)", ws.WorkspaceId, status.Summary(st))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Workspace %s is available.\n", ws.WorkspaceId)
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&name, "name", "", "unique name in the Environment (required)")
	cmd.Flags().StringVar(&displayName, "display-name", "", "human-readable name (defaults to --name)")
	cmd.Flags().StringVar(&image, "image", "", "image to run, as `minerva workspaces images` lists (required)")
	cmd.Flags().StringVar(&plan, "plan", "", "size: small (default), medium or large")
	cmd.Flags().BoolVar(&internet, "internet", false, "allow egress to the public internet and DNS")
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "lifetime, 1m to 24h (default 1h)")
	cmd.Flags().StringArrayVar(&volumeSpecs, "volume", nil,
		"show a ReadWriteMany Volume as <name-or-id>:<mount-path>[:<shared-mount-path>] (repeatable, at most 2; needs workspace.workspaces.mountVolume). "+
			"The workspace gets its own directory of the Volume, and shared/ appears read-only at the optional second path. File locks do not work between workspaces")
	cmd.Flags().StringArrayVar(&applicationSpecs, "application", nil,
		"let the workspace reach TCP ports of an Application of the Environment, as <name>:<port>[,<port>...] (repeatable, at most 4; needs workspace.workspaces.useApplication). "+
			"The workspace connects to <name>:<port>. Nothing else in the Environment is reachable; can be combined with --internet")
	cmd.Flags().StringVar(&taskID, "task-id", "", "id of the Task this workspace works for; it only names the Volume directory (tasks/<task-id>), with --volume")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("image")
	wait.Add(cmd, "the workspace to become available")
	return cmd
}

// parseApplicationAccess splits every --application (<name>:<port>[,<port>...]) without contacting
// the server.
func parseApplicationAccess(raw []string) ([]*workspacev1.WorkspaceApplicationAccess, error) {
	var out []*workspacev1.WorkspaceApplicationAccess
	for _, s := range raw {
		name, list, ok := strings.Cut(s, ":")
		if !ok || name == "" || list == "" {
			return nil, fmt.Errorf("invalid --application %q: want <name>:<port>[,<port>...]", s)
		}
		access := &workspacev1.WorkspaceApplicationAccess{Application: name}
		for _, p := range strings.Split(list, ",") {
			port, err := strconv.ParseInt(p, 10, 32)
			if err != nil {
				return nil, fmt.Errorf("invalid --application %q: port %q is not a number", s, p)
			}
			access.Ports = append(access.Ports, int32(port))
		}
		out = append(out, access)
	}
	return out, nil
}

type volumeSpec struct{ ref, mountPath, sharedPath string }

// parseVolumeSpecs splits every --volume without contacting the server.
func parseVolumeSpecs(raw []string) ([]volumeSpec, error) {
	out := make([]volumeSpec, 0, len(raw))
	for _, s := range raw {
		parts := strings.Split(s, ":")
		ok := (len(parts) == 2 || len(parts) == 3) && parts[0] != "" && strings.HasPrefix(parts[1], "/")
		if ok && len(parts) == 3 {
			ok = strings.HasPrefix(parts[2], "/")
		}
		if !ok {
			return nil, fmt.Errorf("invalid --volume %q: want <volume-name-or-id>:<absolute-mount-path>[:<absolute-shared-mount-path>]", s)
		}
		v := volumeSpec{ref: parts[0], mountPath: parts[1]}
		if len(parts) == 3 {
			v.sharedPath = parts[2]
		}
		out = append(out, v)
	}
	return out, nil
}

func resolveVolumes(ctx context.Context, c *sdkapplication.Client, project, environment string, specs []volumeSpec) ([]*workspacev1.WorkspaceVolume, error) {
	var out []*workspacev1.WorkspaceVolume
	for _, s := range specs {
		id, err := cmdutil.ResolveRef("Volume", s.ref,
			func() iter.Seq2[*applicationv1.Volume, error] { return c.ListVolumes(ctx, project, environment) },
			(*applicationv1.Volume).GetVolumeId, (*applicationv1.Volume).GetName)
		if err != nil {
			return nil, err
		}
		out = append(out, &workspacev1.WorkspaceVolume{VolumeId: id, MountPath: s.mountPath, SharedMountPath: s.sharedPath})
	}
	return out, nil
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkworkspace.Client, id string) error {
				ws, err := c.GetWorkspace(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return printWorkspaces(cmd, ws)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the workspaces in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer c.Close()
			items, err := cmdutil.Collect(c.Workspace.ListWorkspaces(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printWorkspaces(cmd, items...)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a workspace and its files",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkworkspace.Client, id string) error {
				ok, err := cmdutil.Confirm(f.IOStreams.In, cmdutil.Notes(cmd), f.IsInteractive(), yes,
					fmt.Sprintf("Delete workspace %q? Its files are lost.", args[0]))
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(cmdutil.Notes(cmd), "Aborted.")
					return nil
				}
				if err := c.DeleteWorkspace(cmd.Context(), project, environment, id); err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintResult(cmd, &workspacev1.DeleteWorkspaceResponse{}, "Deleted workspace %s.\n", args[0])
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newExecCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "exec <name-or-id> -- <command> [args...]",
		Short: "Run a command in a workspace",
		Long: "Run one command in a workspace and print its output. The command is killed after --timeout; start\n" +
			"longer work is started in the background and followed when --timeout is over 45s. The command line is recorded in the audit\n" +
			"log, so pass secrets in a file (`minerva workspaces write`) and not as arguments.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkworkspace.Client, id string) error {
				if timeout > syncExecLimit {
					return runLong(cmd, c, project, environment, id, args[1:], timeout)
				}
				res, err := c.ExecCommand(cmd.Context(), &workspacev1.ExecCommandRequest{
					ProjectId: project, EnvironmentId: environment, WorkspaceId: id, Command: args[1:],
					TimeoutSeconds: int32(timeout.Seconds()),
				})
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				fmt.Fprint(cmd.OutOrStdout(), res.GetStdout())
				fmt.Fprint(cmd.ErrOrStderr(), res.GetStderr())
				if res.GetStdoutTruncated() || res.GetStderrTruncated() {
					fmt.Fprintln(cmd.ErrOrStderr(), "(output was cut at 256 KiB)")
				}
				switch {
				case res.GetTimedOut():
					return errors.New("the command was killed: it ran past its time limit")
				case res.GetExitCode() != 0:
					return errors.New("the command exited with status " + strconv.Itoa(int(res.GetExitCode())))
				}
				return nil
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "time limit: 1s to 45s (default 30s) runs in one call; longer, up to 2h, runs in the background and is followed until it ends")
	return cmd
}

func newWriteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, from string
	cmd := &cobra.Command{
		Use:   "write <name-or-id> <path>",
		Short: "Write a file into a workspace (from --file or standard input)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readInput(f.IOStreams.In, from)
			if err != nil {
				return err
			}
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkworkspace.Client, id string) error {
				res, err := c.WriteFile(cmd.Context(), &workspacev1.WriteFileRequest{
					ProjectId: project, EnvironmentId: environment, WorkspaceId: id, Path: args[1],
					Content: &workspacev1.WriteFileRequest_Data{Data: content},
				})
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintResult(cmd, res, "Wrote %d bytes to %s.\n", res.GetSizeBytes(), res.GetPath())
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&from, "file", "", "local file to send (default: standard input)")
	return cmd
}

// readInput reads the file to send, refusing one over the server's limit before sending it.
func readInput(stdin io.Reader, from string) ([]byte, error) {
	in := stdin
	if from != "" {
		file, err := os.Open(from)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		in = file
	}
	content, err := io.ReadAll(io.LimitReader(in, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read the input: %w", err)
	}
	if len(content) > maxFileBytes {
		return nil, fmt.Errorf("the file is over %d bytes", maxFileBytes)
	}
	return content, nil
}

func newReadCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "read <name-or-id> <path>",
		Short: "Print a file of a workspace to standard output",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkworkspace.Client, id string) error {
				res, err := c.ReadFile(cmd.Context(), &workspacev1.ReadFileRequest{
					ProjectId: project, EnvironmentId: environment, WorkspaceId: id, Path: args[1],
				})
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				content := res.GetData()
				if text, ok := res.GetContent().(*workspacev1.ReadFileResponse_Text); ok {
					content = []byte(text.Text)
				}
				_, err = cmd.OutOrStdout().Write(content)
				return err
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

// runLong starts the command, then follows it: each poll waits for it to end and returns what it
// wrote since, which is printed as it comes.
func runLong(cmd *cobra.Command, c *sdkworkspace.Client, project, environment, id string, command []string, timeout time.Duration) error {
	ctx := cmd.Context()
	started, err := c.StartExec(ctx, &workspacev1.StartExecRequest{
		ProjectId: project, EnvironmentId: environment, WorkspaceId: id, Command: command,
		TimeoutSeconds: int32(timeout.Seconds()),
	})
	if err != nil {
		return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Started %s.\n", started.GetExecId())
	var outOffset, errOffset int64
	for {
		res, err := c.GetExec(ctx, &workspacev1.GetExecRequest{
			ProjectId: project, EnvironmentId: environment, WorkspaceId: id, ExecId: started.GetExecId(),
			StdoutOffset: outOffset, StderrOffset: errOffset, WaitSeconds: followWaitSeconds,
		})
		if err != nil {
			return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
		}
		fmt.Fprint(cmd.OutOrStdout(), res.GetStdout())
		fmt.Fprint(cmd.ErrOrStderr(), res.GetStderr())
		outOffset, errOffset = res.GetStdoutNextOffset(), res.GetStderrNextOffset()
		if !status.Settled(res.GetStatus()) || res.GetMoreOutput() {
			continue
		}
		switch {
		case status.Failed(res.GetStatus()):
			return errors.New("the command was killed: it ran past its time limit")
		case res.GetExitCode() != 0:
			return errors.New("the command exited with status " + strconv.Itoa(int(res.GetExitCode())))
		}
		return nil
	}
}
