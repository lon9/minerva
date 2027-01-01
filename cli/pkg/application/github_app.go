package application

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

var githubInstallationColumns = []cmdutil.Column[*applicationv1.GitHubInstallation]{
	{Header: "INSTALLATION_ID", Value: func(i *applicationv1.GitHubInstallation) string { return strconv.FormatInt(i.GithubInstallationId, 10) }},
	{Header: "ACCOUNT", Value: func(i *applicationv1.GitHubInstallation) string { return i.AccountLogin }},
	{Header: "TYPE", Value: func(i *applicationv1.GitHubInstallation) string { return i.AccountType }},
	{Header: "REPOSITORIES", Value: func(i *applicationv1.GitHubInstallation) string { return i.RepositorySelection }},
	{Header: "STATE", Value: func(i *applicationv1.GitHubInstallation) string { return githubInstallationStateName(i.State) }},
	{Header: "CREATED_AT", Value: func(i *applicationv1.GitHubInstallation) string { return cmdutil.FormatTime(i.CreateTime) }},
}

var githubRepositoryColumns = []cmdutil.Column[*applicationv1.GitHubRepository]{
	{Header: "REPOSITORY_ID", Value: func(r *applicationv1.GitHubRepository) string { return strconv.FormatInt(r.RepositoryId, 10) }},
	{Header: "NAME", Value: func(r *applicationv1.GitHubRepository) string { return r.FullName }},
	{Header: "PRIVATE", Value: func(r *applicationv1.GitHubRepository) string { return strconv.FormatBool(r.Private) }},
}

func githubInstallationStateName(s applicationv1.GitHubInstallationState) string {
	switch s {
	case applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_ACTIVE:
		return "active"
	case applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_SUSPENDED:
		return "suspended"
	case applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_DELETED:
		return "deleted"
	}
	return ""
}

// NewGitHubAppCommand builds the `minerva github-app` command tree (ADR-0121): linking
// the platform's GitHub App installation to a Project so private repositories can be
// deployed without a personal access token.
func NewGitHubAppCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "github-app",
		Short:         "Link a GitHub App installation to a Project to deploy private repositories",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	installations := &cobra.Command{Use: "installations", Short: "Manage the GitHub App installations linked to a Project", SilenceUsage: true, SilenceErrors: true}
	installations.AddCommand(newGitHubInstallationsListCommand(f), newGitHubInstallationsDeleteCommand(f))
	repositories := &cobra.Command{Use: "repositories", Short: "List the repositories a linked installation can reach", SilenceUsage: true, SilenceErrors: true}
	repositories.AddCommand(newGitHubRepositoriesListCommand(f))
	root.AddCommand(newGitHubInstallURLCommand(f), newGitHubCompleteCommand(f), installations, repositories)
	return root
}

func newGitHubInstallURLCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "install-url",
		Short: "Print the GitHub URL where you install the App for a Project",
		Long: "Print the GitHub URL where you install the platform's GitHub App. The URL carries a state\n" +
			"valid for 10 minutes and bound to you. After installing, GitHub redirects your browser to the\n" +
			"platform; run `minerva github-app complete --callback-url <that URL>` if the redirect did not\n" +
			"finish the link for you.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			u, err := client.Application.GetGitHubInstallURL(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &applicationv1.GetGitHubInstallUrlResponse{InstallUrl: u}, "%s\n", u)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newGitHubCompleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, callbackURL string
	cmd := &cobra.Command{
		Use:   "complete",
		Short: "Link the installation GitHub redirected back with to a Project",
		Long: "Link the installation to the Project, from the URL GitHub redirected your browser to after\n" +
			"the installation (it carries installation_id, code and state). You must be the user who ran\n" +
			"`install-url`, and GitHub must show you as having access to the installation.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := completeRequest(project, callbackURL)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			gi, err := client.Application.CompleteGitHubInstallation(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, gi, "Linked GitHub account %q (installation %d) to the project.\n", gi.AccountLogin, gi.GithubInstallationId)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&callbackURL, "callback-url", "", "the URL GitHub redirected your browser to (quote it)")
	cmd.MarkFlagRequired("callback-url")
	return cmd
}

// completeRequest reads installation_id, code and state out of the redirect URL, so
// nothing has to be copied by hand.
func completeRequest(project, callbackURL string) (*applicationv1.CompleteGitHubInstallationRequest, error) {
	u, err := url.Parse(callbackURL)
	if err != nil {
		return nil, fmt.Errorf("--callback-url is not a URL: %w", err)
	}
	q := u.Query()
	installationID, err := strconv.ParseInt(q.Get("installation_id"), 10, 64)
	if err != nil || installationID <= 0 {
		return nil, fmt.Errorf("--callback-url has no valid installation_id")
	}
	if q.Get("code") == "" || q.Get("state") == "" {
		return nil, fmt.Errorf("--callback-url needs both code and state; GitHub sends code only when the App asks for user authorization during installation")
	}
	return &applicationv1.CompleteGitHubInstallationRequest{ProjectId: project, GithubInstallationId: installationID, Code: q.Get("code"), State: q.Get("state")}, nil
}

func newGitHubInstallationsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the GitHub App installations linked to a Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.Application.ListGitHubInstallations(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, githubInstallationColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newGitHubInstallationsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <installation-id>",
		Short: "Unlink a GitHub App installation from a Project",
		Long: "Unlink the installation. It is refused while a github-app Git credential uses it. The installation\n" +
			"stays on GitHub: uninstall the App there to revoke its access.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id <= 0 {
				return fmt.Errorf("installation id %q must be a positive integer", args[0])
			}
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Unlink GitHub installation %d?", id))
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

			if err := client.Application.DeleteGitHubInstallation(cmd.Context(), project, id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &applicationv1.DeleteGitHubInstallationResponse{}, "Unlinked GitHub installation %d.\n", id)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newGitHubRepositoriesListCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var installationID int64
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the repositories a linked installation can reach",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := client.Application.ListGitHubRepositories(cmd.Context(), project, installationID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, githubRepositoryColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().Int64Var(&installationID, "installation-id", 0, "id of a linked installation")
	cmd.MarkFlagRequired("installation-id")
	return cmd
}
