// Package secret implements the `minerva secrets` command tree on top of
// sdk/go/secret. A value never appears as a command-line argument (it would stay
// in shell history and the process list): it is read from a file or stdin, and
// only `access` writes one out.
package secret

import (
	"context"
	"fmt"
	"io"
	"iter"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	sdksecret "github.com/lon9/minerva/sdk/go/secret"
)

// maxReadBytes bounds what --data-file reads into memory; the server enforces
// the real limit (64 KiB by default).
const maxReadBytes = 1 << 20

// NewCommand builds the `minerva secrets` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "secrets",
		Short:         "Manage secrets and their versions",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	versions := &cobra.Command{Use: "versions", Short: "Manage the versions of a secret"}
	versions.AddCommand(
		newVersionAddCommand(f),
		newVersionListCommand(f),
		newVersionStateCommand(f, "enable", "Enable a disabled version", (*sdksecret.Client).EnableSecretVersion, ""),
		newVersionStateCommand(f, "disable", "Stop a version from being read (can be enabled again)", (*sdksecret.Client).DisableSecretVersion, ""),
		newVersionStateCommand(f, "destroy", "Erase a version's value for good", (*sdksecret.Client).DestroySecretVersion,
			"Destroy version %s of secret %q? Its value is erased and cannot be recovered."),
	)
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newUpdateCommand(f),
		newDeleteCommand(f),
		newRestoreCommand(f),
		newAccessCommand(f),
		versions,
	)
	return root
}

var secretColumns = []cmdutil.Column[*secretv1.Secret]{
	{Header: "ID", Value: func(s *secretv1.Secret) string { return s.SecretId }},
	{Header: "NAME", Value: func(s *secretv1.Secret) string { return s.Name }},
	{Header: "DESCRIPTION", Value: func(s *secretv1.Secret) string { return s.Description }},
	{Header: "CREATED_AT", Value: func(s *secretv1.Secret) string { return cmdutil.FormatTime(s.CreateTime) }},
	{Header: "PURGE_AT", Value: func(s *secretv1.Secret) string { return cmdutil.FormatTime(s.PurgeTime) }},
}

var versionColumns = []cmdutil.Column[*secretv1.SecretVersion]{
	{Header: "VERSION", Value: func(v *secretv1.SecretVersion) string { return strconv.Itoa(int(v.Version)) }},
	{Header: "STATE", Value: func(v *secretv1.SecretVersion) string {
		return strings.ToLower(strings.TrimPrefix(v.State.String(), "SECRET_VERSION_STATE_"))
	}},
	{Header: "CREATED_AT", Value: func(v *secretv1.SecretVersion) string { return cmdutil.FormatTime(v.CreateTime) }},
	{Header: "DESTROYED_AT", Value: func(v *secretv1.SecretVersion) string { return cmdutil.FormatTime(v.DestroyTime) }},
}

func printSecrets(cmd *cobra.Command, items ...*secretv1.Secret) error {
	return cmdutil.PrintOutput(cmd, items, secretColumns)
}

func friendly(cmd *cobra.Command, err error) error {
	return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
}

// withClient opens a client for one command run.
func withClient(f *cmdutil.Factory, cmd *cobra.Command, run func(*sdksecret.Client) error) error {
	c, err := f.Client(cmd.Context())
	if err != nil {
		return err
	}
	defer c.Close()
	return run(c.Secret)
}

func resolve(ctx context.Context, c *sdksecret.Client, project, ref string, includeDeleted bool) (string, error) {
	return cmdutil.ResolveRef("secret", ref,
		func() iter.Seq2[*secretv1.Secret, error] {
			return c.ListSecrets(ctx, &secretv1.ListSecretsRequest{ProjectId: project, ShowDeleted: includeDeleted})
		},
		(*secretv1.Secret).GetSecretId, (*secretv1.Secret).GetName)
}

// withSecret resolves the <name-or-id> argument before running.
func withSecret(f *cmdutil.Factory, cmd *cobra.Command, project, ref string, includeDeleted bool, run func(*sdksecret.Client, string) error) error {
	return withClient(f, cmd, func(c *sdksecret.Client) error {
		id, err := resolve(cmd.Context(), c, project, ref, includeDeleted)
		if err != nil {
			return friendly(cmd, err)
		}
		return run(c, id)
	})
}

// confirm asks the question unless --yes.
func confirm(f *cmdutil.Factory, cmd *cobra.Command, yes bool, question string) (bool, error) {
	out := cmdutil.Notes(cmd)
	ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, question)
	if err != nil {
		return false, err
	}
	if !ok {
		fmt.Fprintln(out, "Aborted.")
	}
	return ok, nil
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, description, task string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create an empty secret; add its value with `secrets versions add`",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(f, cmd, func(c *sdksecret.Client) error {
				out, err := c.CreateSecret(cmd.Context(), &secretv1.CreateSecretRequest{ProjectId: project, Name: args[0], Description: description, TaskId: task})
				if err != nil {
					return friendly(cmd, err)
				}
				return printSecrets(cmd, out)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&description, "description", "", "what the secret is for (never put the value here)")
	cmd.Flags().StringVar(&task, "task", "", "id of the Task that owns the secret and deletes it when it ends")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a secret's metadata (never its value)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withSecret(f, cmd, project, args[0], true, func(c *sdksecret.Client, id string) error {
				out, err := c.GetSecret(cmd.Context(), project, id)
				if err != nil {
					return friendly(cmd, err)
				}
				return printSecrets(cmd, out)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var showDeleted bool
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the Project's secrets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(f, cmd, func(c *sdksecret.Client) error {
				items, err := cmdutil.Collect(c.ListSecrets(cmd.Context(), &secretv1.ListSecretsRequest{ProjectId: project, ShowDeleted: showDeleted}), limit)
				if err != nil {
					return friendly(cmd, err)
				}
				return printSecrets(cmd, items...)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVar(&showDeleted, "show-deleted", false, "include deleted secrets that can still be restored")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, description string
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a secret's description",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("description") {
				return fmt.Errorf("no setting flag given: nothing to update")
			}
			return withSecret(f, cmd, project, args[0], false, func(c *sdksecret.Client, id string) error {
				var out *secretv1.Secret
				err := cmdutil.RetryOnStale(cmd.Context(), func() error {
					current, err := c.GetSecret(cmd.Context(), project, id)
					if err != nil {
						return err
					}
					out, err = c.UpdateSecret(cmd.Context(), &secretv1.UpdateSecretRequest{
						ProjectId: project, SecretId: id,
						Resource: &secretv1.Secret{Description: description, Etag: current.Etag}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"description"}},
					})
					return err
				})
				if err != nil {
					return friendly(cmd, err)
				}
				return printSecrets(cmd, out)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&description, "description", "", "new description")
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a secret (restorable until it is purged)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withSecret(f, cmd, project, args[0], false, func(c *sdksecret.Client, id string) error {
				ok, err := confirm(f, cmd, yes, fmt.Sprintf("Delete secret %q? Applications can no longer read it.", args[0]))
				if err != nil || !ok {
					return err
				}
				out, err := c.DeleteSecret(cmd.Context(), project, id)
				if err != nil {
					return friendly(cmd, err)
				}
				return printSecrets(cmd, out)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newRestoreCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "restore <name-or-id>",
		Short: "Restore a deleted secret",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withSecret(f, cmd, project, args[0], true, func(c *sdksecret.Client, id string) error {
				out, err := c.RestoreSecret(cmd.Context(), project, id)
				if err != nil {
					return friendly(cmd, err)
				}
				return printSecrets(cmd, out)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newAccessCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var version int32
	cmd := &cobra.Command{
		Use:   "access <name>",
		Short: "Write a secret's value to stdout, and nothing else",
		Long: "Write the value of a secret to stdout exactly as stored: no header, no trailing newline, and --output\n" +
			"is ignored. Without --version it is the highest enabled version. Needs secret.versions.access.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(f, cmd, func(c *sdksecret.Client) error {
				res, err := c.AccessSecretVersion(cmd.Context(), project, args[0], version)
				if err != nil {
					return friendly(cmd, err)
				}
				_, err = cmd.OutOrStdout().Write(res.Data)
				return err
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().Int32Var(&version, "version", 0, "version number (0 = latest enabled)")
	return cmd
}

// readValue reads --data-file, "-" meaning stdin, byte for byte.
func readValue(stdin io.Reader, path string) ([]byte, error) {
	in := stdin
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		in = file
	}
	data, err := io.ReadAll(io.LimitReader(in, maxReadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxReadBytes {
		return nil, fmt.Errorf("--data-file is larger than %d bytes", maxReadBytes)
	}
	return data, nil
}

func newVersionAddCommand(f *cmdutil.Factory) *cobra.Command {
	var project, dataFile string
	cmd := &cobra.Command{
		Use:   "add <name-or-id> --data-file <path|->",
		Short: "Add a new value to a secret, read from a file or stdin",
		Example: "  printf %s \"$PASSWORD\" | minerva secrets versions add db-password --data-file -\n" +
			"  minerva secrets versions add tls-key --data-file ./server.key",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if dataFile == "" {
				return fmt.Errorf("--data-file is required (use - for stdin)")
			}
			return withSecret(f, cmd, project, args[0], false, func(c *sdksecret.Client, id string) error {
				data, err := readValue(f.IOStreams.In, dataFile)
				if err != nil {
					return err
				}
				out, err := c.AddSecretVersion(cmd.Context(), project, id, data)
				if err != nil {
					return friendly(cmd, err)
				}
				return cmdutil.PrintOutputOne(cmd, out, versionColumns)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&dataFile, "data-file", "", "file holding the value, or - for stdin")
	return cmd
}

func newVersionListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list <name-or-id>",
		Short: "List a secret's versions, newest first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withSecret(f, cmd, project, args[0], false, func(c *sdksecret.Client, id string) error {
				items, err := cmdutil.Collect(c.ListSecretVersions(cmd.Context(), project, id), limit)
				if err != nil {
					return friendly(cmd, err)
				}
				return cmdutil.PrintOutput(cmd, items, versionColumns)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

type stateChange func(c *sdksecret.Client, ctx context.Context, projectID, secretID string, version int32) (*secretv1.SecretVersion, error)

// newVersionStateCommand builds enable, disable and destroy. A non-empty
// question (given the version and the secret) makes the command ask first.
func newVersionStateCommand(f *cmdutil.Factory, verb, short string, change stateChange, question string) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   verb + " <name-or-id> <version>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			version, err := strconv.ParseInt(args[1], 10, 32)
			if err != nil || version < 1 {
				return fmt.Errorf("invalid version %q: want a positive number", args[1])
			}
			return withSecret(f, cmd, project, args[0], false, func(c *sdksecret.Client, id string) error {
				if question != "" {
					ok, err := confirm(f, cmd, yes, fmt.Sprintf(question, args[1], args[0]))
					if err != nil || !ok {
						return err
					}
				}
				out, err := change(c, cmd.Context(), project, id, int32(version))
				if err != nil {
					return friendly(cmd, err)
				}
				return cmdutil.PrintOutputOne(cmd, out, versionColumns)
			})
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	if question != "" {
		cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	}
	return cmd
}
