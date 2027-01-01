package project

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

var projectColumns = []cmdutil.Column[*projectv1.Project]{
	{Header: "ID", Value: func(p *projectv1.Project) string { return p.ProjectId }},
	{Header: "NAME", Value: func(p *projectv1.Project) string { return p.Name }},
	{Header: "STATE", Value: func(p *projectv1.Project) string { return stateName(p.State) }},
	{Header: "REASON", Value: func(p *projectv1.Project) string { return cmdutil.StatusReason(p.GetStatus()) }},
	{Header: "RESTORABLE_UNTIL", Value: func(p *projectv1.Project) string {
		if p.State != projectv1.ProjectState_PROJECT_STATE_DELETE_REQUESTED {
			return ""
		}
		return cmdutil.FormatTime(p.GracePeriodExpireTime)
	}},
	{Header: "ORGANIZATION_ID", Value: func(p *projectv1.Project) string { return p.OrganizationId }},
	{Header: "CREATED_BY", Value: func(p *projectv1.Project) string { return p.CreatedBy }},
	{Header: "CREATED_AT", Value: func(p *projectv1.Project) string { return cmdutil.FormatTime(p.CreateTime) }},
}

// stateName is the lowercase CLI spelling of a lifecycle state, e.g. delete-requested.
func stateName(s projectv1.ProjectState) string {
	name := strings.TrimPrefix(s.String(), "PROJECT_STATE_")
	if s == projectv1.ProjectState_PROJECT_STATE_UNSPECIFIED {
		return ""
	}
	return strings.ToLower(strings.ReplaceAll(name, "_", "-"))
}

// visibleProjects drops DELETED tombstones unless all is set.
func visibleProjects(items []*projectv1.Project, all bool) []*projectv1.Project {
	if all {
		return items
	}
	out := make([]*projectv1.Project, 0, len(items))
	for _, p := range items {
		if p.State != projectv1.ProjectState_PROJECT_STATE_DELETED {
			out = append(out, p)
		}
	}
	return out
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var name, organizationID string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			organizationID, err = cmdutil.ResolveOrganization(cmd.Context(), client.Organization, organizationID)
			if err != nil {
				return err
			}
			project, err := client.Project.CreateProject(cmd.Context(), name, organizationID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, project, "Created project %q (id %s).\n", project.Name, project.ProjectId)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Project name (required)")
	cmd.MarkFlagRequired("name")
	cmd.Flags().StringVar(&organizationID, "organization", "", "Organization (name or ID) to create the Project under (required); the caller must be a member of it")
	cmd.MarkFlagRequired("organization")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <project>",
		Short: "Get a Project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := cmdutil.ResolveProjectRef(cmd, f, args[0])
			if err != nil {
				return err
			}
			project, err := client.Project.GetProject(cmd.Context(), id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, project, projectColumns)
		},
	}
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var limit int
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Projects",
		Long:  "List Projects. Deleted tombstones are hidden unless --all is given; a Project pending deletion shows STATE delete-requested and RESTORABLE_UNTIL.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Project.ListProjects(cmd.Context()), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, visibleProjects(items, all), projectColumns)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	cmd.Flags().BoolVar(&all, "all", false, "include deleted Projects")
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <project>",
		Short: "Delete a Project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			id, err := cmdutil.ResolveProjectRef(cmd, f, args[0])
			if err != nil {
				return err
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete project %q?", args[0]))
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

			if err := client.Project.DeleteProject(cmd.Context(), id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &projectv1.DeleteProjectResponse{}, "Deletion of project %q accepted. Its workloads are stopped now; the data is kept and the project can be restored during the grace period: minerva projects undelete %s\n", args[0], args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "update <project>",
		Short: "Rename a Project",
		Long:  "Renames an ACTIVE Project. Only the name can change; a Project pending deletion cannot be renamed.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := cmdutil.ResolveProjectRef(cmd, f, args[0])
			if err != nil {
				return err
			}
			var project *projectv1.Project
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Project.GetProject(cmd.Context(), id)
				if err != nil {
					return err
				}
				project, err = client.Project.UpdateProject(cmd.Context(), id, name, current.GetEtag())
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, project, "Renamed project %s to %q.\n", project.ProjectId, project.Name)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new Project name (required)")
	cmd.MarkFlagRequired("name")
	return cmd
}

func newUndeleteCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "undelete <project>",
		Short: "Cancel the pending deletion of a Project",
		Long:  "Restores a Project scheduled for deletion to ACTIVE. Fails once the grace period has ended and cleanup has started.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := cmdutil.ResolveProjectRef(cmd, f, args[0])
			if err != nil {
				return err
			}
			project, err := client.Project.UndeleteProject(cmd.Context(), id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, project, "Restored project %q (id %s).\n", project.Name, project.ProjectId)
		},
	}
}
