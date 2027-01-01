package application

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

const (
	gitCredentialTypeHTTPSToken = "https-token"
	gitCredentialTypeSSHKey     = "ssh-key"
	gitCredentialTypeGitHubApp  = "github-app"
	defaultGitUsername          = "x-access-token"
	stdinFileName               = "-"
	// maxSecretFileBytes keeps a wrong path (a device, a huge file) from being read
	// whole; the server enforces the real limits.
	maxSecretFileBytes = 64 * 1024
)

var gitCredentialColumns = []cmdutil.Column[*applicationv1.GitCredential]{
	{Header: "ID", Value: func(g *applicationv1.GitCredential) string { return g.GitCredentialId }},
	{Header: "NAME", Value: func(g *applicationv1.GitCredential) string { return g.DisplayName }},
	{Header: "TYPE", Value: func(g *applicationv1.GitCredential) string { return gitCredentialTypeName(g.Type) }},
	{Header: "HOST", Value: func(g *applicationv1.GitCredential) string { return g.Host }},
	{Header: "REPOSITORY", Value: func(g *applicationv1.GitCredential) string { return g.GetGithubRepository().GetRepositoryFullName() }},
	{Header: "CREATED_AT", Value: func(g *applicationv1.GitCredential) string { return cmdutil.FormatTime(g.CreateTime) }},
}

func gitCredentialTypeName(t applicationv1.GitCredentialType) string {
	switch t {
	case applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN:
		return gitCredentialTypeHTTPSToken
	case applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_SSH_KEY:
		return gitCredentialTypeSSHKey
	case applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_GITHUB_APP:
		return gitCredentialTypeGitHubApp
	}
	return ""
}

// NewGitCredentialsCommand builds the `minerva git-credentials` command tree
// (ADR-0121). Git credentials belong to the same service as Applications, so the
// tree lives in this package.
func NewGitCredentialsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "git-credentials",
		Short:         "Register and manage Git credentials for cloning private repositories",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newGitCredentialCreateCommand(f),
		newGitCredentialGetCommand(f),
		newGitCredentialListCommand(f),
		newGitCredentialDeleteCommand(f),
	)
	return root
}

// gitCredentialFlags are the inputs of `git-credentials create`. Secret values
// are read from files (or stdin), never from flags, so they stay out of the
// shell history and the process list.
type gitCredentialFlags struct {
	name, credType, host, username        string
	tokenFile, sshKeyFile, knownHostsFile string
	githubInstallation, githubRepository  int64
}

func (g *gitCredentialFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&g.name, "name", "", "display name")
	cmd.Flags().StringVar(&g.credType, "type", gitCredentialTypeHTTPSToken, "https-token, ssh-key or github-app")
	cmd.Flags().StringVar(&g.host, "host", "", "the only Git host the credential may be sent to, e.g. github.com (not for github-app)")
	cmd.Flags().StringVar(&g.username, "username", defaultGitUsername, "https-token: username sent with the token")
	cmd.Flags().StringVar(&g.tokenFile, "token-file", "", "https-token: file holding the access token, or - to read it from stdin")
	cmd.Flags().StringVar(&g.sshKeyFile, "ssh-key-file", "", "ssh-key: file holding the deploy key, or - to read it from stdin")
	cmd.Flags().StringVar(&g.knownHostsFile, "known-hosts-file", "", "ssh-key: file holding the Git host's known_hosts line(s)")
	cmd.Flags().Int64Var(&g.githubInstallation, "github-installation", 0, "github-app: id of a linked GitHub App installation (see `minerva github-app installations list`)")
	cmd.Flags().Int64Var(&g.githubRepository, "github-repository", 0, "github-app: GitHub's id of the repository (see `minerva github-app repositories list`)")
	cmd.MarkFlagRequired("name")
}

// request validates the flag combination for the chosen type and reads the
// secret files, so a wrong invocation fails before any call is made.
func (g *gitCredentialFlags) request(cmd *cobra.Command, f *cmdutil.Factory) (applicationv1.GitCredentialType, *applicationv1.GitCredentialSecret, error) {
	if g.credType != gitCredentialTypeGitHubApp && g.host == "" {
		return 0, nil, fmt.Errorf("--host is required for --type %s", g.credType)
	}
	if g.credType != gitCredentialTypeGitHubApp && (g.githubInstallation != 0 || g.githubRepository != 0) {
		return 0, nil, fmt.Errorf("--github-installation and --github-repository are only for --type %s", gitCredentialTypeGitHubApp)
	}
	switch g.credType {
	case gitCredentialTypeGitHubApp:
		if g.githubInstallation <= 0 || g.githubRepository <= 0 {
			return 0, nil, fmt.Errorf("--github-installation and --github-repository are required for --type %s", gitCredentialTypeGitHubApp)
		}
		if g.tokenFile != "" || g.sshKeyFile != "" || g.knownHostsFile != "" || cmd.Flags().Changed("username") || (g.host != "" && g.host != "github.com") {
			return 0, nil, fmt.Errorf("--type %s takes no secret file, username or host other than github.com", gitCredentialTypeGitHubApp)
		}
		return applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_GITHUB_APP, nil, nil
	case gitCredentialTypeHTTPSToken:
		if g.tokenFile == "" {
			return 0, nil, fmt.Errorf("--token-file is required for --type %s", gitCredentialTypeHTTPSToken)
		}
		if g.sshKeyFile != "" || g.knownHostsFile != "" {
			return 0, nil, fmt.Errorf("--ssh-key-file and --known-hosts-file are only for --type %s", gitCredentialTypeSSHKey)
		}
		token, err := readSecretFile(f, g.tokenFile)
		if err != nil {
			return 0, nil, err
		}
		return applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN,
			&applicationv1.GitCredentialSecret{Username: g.username, Token: strings.TrimSpace(token)}, nil
	case gitCredentialTypeSSHKey:
		if g.sshKeyFile == "" || g.knownHostsFile == "" {
			return 0, nil, fmt.Errorf("--ssh-key-file and --known-hosts-file are required for --type %s", gitCredentialTypeSSHKey)
		}
		if g.tokenFile != "" || cmd.Flags().Changed("username") {
			return 0, nil, fmt.Errorf("--token-file and --username are only for --type %s", gitCredentialTypeHTTPSToken)
		}
		if g.sshKeyFile == stdinFileName && g.knownHostsFile == stdinFileName {
			return 0, nil, fmt.Errorf("only one of --ssh-key-file and --known-hosts-file can read stdin")
		}
		key, err := readSecretFile(f, g.sshKeyFile)
		if err != nil {
			return 0, nil, err
		}
		hosts, err := readSecretFile(f, g.knownHostsFile)
		if err != nil {
			return 0, nil, err
		}
		return applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_SSH_KEY,
			&applicationv1.GitCredentialSecret{SshPrivateKey: key, KnownHosts: hosts}, nil
	}
	return 0, nil, fmt.Errorf("unknown --type %q: want %s, %s or %s", g.credType, gitCredentialTypeHTTPSToken, gitCredentialTypeSSHKey, gitCredentialTypeGitHubApp)
}

// githubRef is the repository of a github-app credential, nil for other types.
func (g *gitCredentialFlags) githubRef() *applicationv1.GitHubRepositoryRef {
	if g.credType != gitCredentialTypeGitHubApp {
		return nil
	}
	return &applicationv1.GitHubRepositoryRef{GithubInstallationId: g.githubInstallation, RepositoryId: g.githubRepository}
}

// readSecretFile reads a secret from path, or from stdin for "-". An empty file
// is an error: it would only fail later on the server with a vaguer message.
func readSecretFile(f *cmdutil.Factory, path string) (string, error) {
	var r io.Reader
	if path == stdinFileName {
		r = f.IOStreams.In
	} else {
		file, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("read secret file: %w", err)
		}
		defer file.Close()
		r = file
	}
	data, err := io.ReadAll(io.LimitReader(r, maxSecretFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read secret %q: %w", path, err)
	}
	if len(data) > maxSecretFileBytes {
		return "", fmt.Errorf("secret %q is larger than %d bytes", path, maxSecretFileBytes)
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("secret %q is empty", path)
	}
	return string(data), nil
}

func newGitCredentialCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var gf gitCredentialFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Register a Git credential for cloning a private repository",
		Long: "Register a Git credential in an Environment. Pass the returned ID as --git-credential\n" +
			"(or credential_ref) when building or deploying from a private repository.\n" +
			"The secret is read from files or stdin and can never be read back. The credential\n" +
			"is only ever sent to --host.",
		Example: "  printf %s \"$GITHUB_TOKEN\" | minerva git-credentials create --project p --environment e \\\n" +
			"      --name github-pat --host github.com --token-file -\n" +
			"  minerva git-credentials create --project p --environment e --name acme-web \\\n" +
			"      --type github-app --github-installation 7 --github-repository 99",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			credType, secret, err := gf.request(cmd, f)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			gc, err := client.Application.CreateGitCredential(cmd.Context(), &applicationv1.CreateGitCredentialRequest{
				ProjectId: project, EnvironmentId: environment, DisplayName: gf.name,
				Type: credType, Host: gf.host, Secret: secret, GithubRepository: gf.githubRef(),
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, gc, "Created git credential %q (id %s).\n", gc.DisplayName, gc.GitCredentialId)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	gf.register(cmd)
	return cmd
}

func newGitCredentialGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Get a Git credential's metadata",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			gc, err := client.Application.GetGitCredential(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, gc, gitCredentialColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newGitCredentialListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Git credentials in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Application.ListGitCredentials(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, gitCredentialColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newGitCredentialDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a Git credential and its stored secret",
		Long:  "Delete a Git credential. It is refused while an Application's auto-build or a retained Build still refers to it.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete git credential %q?", args[0]))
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

			if err := client.Application.DeleteGitCredential(cmd.Context(), project, environment, args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &applicationv1.DeleteGitCredentialResponse{}, "Deleted git credential %q.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
