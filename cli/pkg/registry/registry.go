package registry

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
)

var (
	nameColumns = []cmdutil.Column[string]{{Header: "NAME", Value: func(s string) string { return s }}}
	tagColumns  = []cmdutil.Column[string]{{Header: "TAG", Value: func(s string) string { return s }}}
)

func addYesFlag(cmd *cobra.Command, yes *bool) {
	cmd.Flags().BoolVarP(yes, "yes", "y", false, "skip the confirmation prompt")
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List a Project's repositories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			repos, err := cmdutil.Collect(client.Registry.ListRepositories(cmd.Context(), project), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, repos, nameColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <repository>",
		Short: "Permanently delete every tag of a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete every tag of repository %q? This cannot be undone.", args[0]))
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

			n, err := client.Registry.DeleteRepository(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &registryv1.DeleteRepositoryResponse{DeletedTagCount: n}, "Deleted repository %q (%d tag(s)); image data is reclaimed later by garbage collection.\n", args[0], n)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	addYesFlag(cmd, &yes)
	return cmd
}

func newTagsCommand(f *cmdutil.Factory) *cobra.Command {
	tags := &cobra.Command{
		Use:           "tags",
		Short:         "Inspect and delete the tags of a repository",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	tags.AddCommand(newTagsListCommand(f), newTagsDeleteCommand(f))
	return tags
}

func newTagsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "list <repository>",
		Short: "List the tags of a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			tags, err := cmdutil.Collect(client.Registry.ListTags(cmd.Context(), project, args[0]), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, tags, tagColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newTagsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <repository> <tag>",
		Short: "Permanently delete one tag of a repository",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete tag %q of repository %q? This cannot be undone.", args[1], args[0]))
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

			if err := client.Registry.DeleteTag(cmd.Context(), project, args[0], args[1]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &registryv1.DeleteTagResponse{}, "Deleted tag %q of repository %q.\n", args[1], args[0])
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	addYesFlag(cmd, &yes)
	return cmd
}
