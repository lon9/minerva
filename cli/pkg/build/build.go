package build

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/sourceupload"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

var buildColumns = slices.Concat(
	[]cmdutil.Column[*buildv1.Build]{
		{Header: "ID", Value: func(b *buildv1.Build) string { return b.BuildId }},
		{Header: "APPLICATION", Value: func(b *buildv1.Build) string { return b.ApplicationId }},
	},
	cmdutil.StatusColumns(func(b *buildv1.Build) *commonv1.ResourceStatus { return b.GetStatus() }),
	[]cmdutil.Column[*buildv1.Build]{
		{Header: "IMAGE", Value: func(b *buildv1.Build) string { return b.ImageRef }},
		{Header: "CREATED_AT", Value: func(b *buildv1.Build) string { return cmdutil.FormatTime(b.CreateTime) }},
	},
)

// parseBuilder maps the --builder flag to the proto enum. The empty string is
// valid: an existing-image source needs no builder.
func parseBuilder(s string) (buildv1.Builder, error) {
	switch strings.ToLower(s) {
	case "":
		return buildv1.Builder_BUILDER_UNSPECIFIED, nil
	case "buildpacks":
		return buildv1.Builder_BUILDER_BUILDPACKS, nil
	case "buildkit":
		return buildv1.Builder_BUILDER_BUILDKIT, nil
	}
	return 0, fmt.Errorf("unknown --builder %q: want buildpacks or buildkit", s)
}

const uploadDirUsage = "upload this local directory and build it (at most 64 MiB compressed; .git, node_modules and .env files are left out)"

// sourceFlags holds the mutually exclusive source flags of `builds trigger`.
type sourceFlags struct {
	gitURL, gitRef, gitContextDir, gitDockerfile, gitCredential, tarball, uploadDir, existingImage string
}

// toSource enforces "exactly one source" client-side so a misuse fails
// before the round trip; the server validates it again.
func (s sourceFlags) toSource() (*buildv1.BuildSource, error) {
	// A GitHub App credential selects its repository, so --git-credential alone is a git source.
	gitSelected := s.gitURL != "" || s.gitCredential != ""
	var set int
	for _, selected := range []bool{gitSelected, s.tarball != "", s.uploadDir != "", s.existingImage != ""} {
		if selected {
			set++
		}
	}
	if set != 1 {
		return nil, fmt.Errorf("exactly one of --git-url (or a GitHub App --git-credential), --upload-dir, --tarball or --existing-image is required")
	}
	switch {
	case gitSelected:
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_Git{Git: &buildv1.GitSource{
			Url: s.gitURL, Ref: s.gitRef, CredentialRef: s.gitCredential, ContextDir: s.gitContextDir, DockerfilePath: s.gitDockerfile,
		}}}, nil
	case s.tarball != "":
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_TarballObjectRef{TarballObjectRef: s.tarball}}, nil
	case s.uploadDir != "":
		// The reference is filled in after the upload, which needs the client.
		return &buildv1.BuildSource{}, nil
	}
	return &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: s.existingImage}}, nil
}

func newTriggerCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, application, repository, builder, requestID string
	var timeout int32
	var src sourceFlags
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "trigger",
		Short: "Start a Build",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			source, err := src.toSource()
			if err != nil {
				return err
			}
			b, err := parseBuilder(builder)
			if err != nil {
				return err
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if application != "" {
				if application, err = cmdutil.ResolveApplication(cmd.Context(), client.Application, project, environment, application); err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
			}
			if src.uploadDir != "" {
				ref, err := sourceupload.Upload(cmd.Context(), client.Build, project, src.uploadDir)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				source = &buildv1.BuildSource{Source: &buildv1.BuildSource_TarballObjectRef{TarballObjectRef: ref}}
			}
			build, err := client.Build.TriggerBuild(cmd.Context(), &buildv1.TriggerBuildRequest{
				ProjectId: project, EnvironmentId: environment, ApplicationId: application,
				DestinationRepository: repository, Source: source, Builder: b, TimeoutSeconds: timeout, RequestId: requestID,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Triggered build %s.\n", build.BuildId)
			if !wait.Wait {
				return cmdutil.PrintDocument(cmd, build)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, build, func() (*buildv1.Build, error) {
				return client.Build.WaitBuild(ctx, project, environment, build.BuildId, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for build %s: %w", build.BuildId, err)
			}
			if !status.Available(done.GetStatus()) {
				return fmt.Errorf("build %s did not succeed (%s); see `minerva builds logs %s`", build.BuildId, status.Summary(done.GetStatus()), build.BuildId)
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Build %s succeeded (%s).\n", build.BuildId, done.GetImageRef())
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&application, "application", "", "Application (name or id) the image is built for (optional)")
	cmd.Flags().StringVar(&repository, "repository", "", "destination repository name (defaults to the Application ID)")
	cmd.Flags().StringVar(&builder, "builder", "", "buildpacks or buildkit (not needed with --existing-image; arm64 clusters support only buildkit)")
	cmd.Flags().Int32Var(&timeout, "timeout", 0, "build time limit in seconds (0 = platform default)")
	cmd.Flags().StringVar(&src.gitURL, "git-url", "", "build from this git repository (https or ssh); optional with a GitHub App --git-credential, which names the repository")
	cmd.Flags().StringVar(&src.gitRef, "git-ref", "", "branch, tag or commit for --git-url (default: the remote's default branch)")
	cmd.Flags().StringVar(&src.gitContextDir, "git-context-dir", "", "directory inside the --git-url repository to build (default: the repository root)")
	cmd.Flags().StringVar(&src.gitDockerfile, "git-dockerfile", "", "Dockerfile in the --git-url repository, as a path from the repository root; needs --builder buildkit (default: <context dir>/Dockerfile)")
	cmd.Flags().StringVar(&src.gitCredential, "git-credential", "", "GitCredential ID for a private repository; a GitHub App credential also supplies the --git-url")
	cmd.Flags().StringVar(&src.tarball, "tarball", "", "build from this source tarball object reference")
	cmd.Flags().StringVar(&src.uploadDir, "upload-dir", "", uploadDirUsage)
	cmd.Flags().StringVar(&src.existingImage, "existing-image", "", "use this existing image instead of building")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value, --application and --repository returns the Build the first call created")
	wait.Add(cmd, "the Build to finish")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Get a Build",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			b, err := client.Build.GetBuild(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, b, buildColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newCancelCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "cancel <id>",
		Short: "Cancel a Build that has not finished",
		Long: "Cancel a PENDING or RUNNING Build. The Build Pod is stopped and the Build ends as Stopped (Cancelled); " +
			"it is not a failure. Cancelling is asynchronous, so check `builds get` for the final state. " +
			"A Build that already succeeded or failed cannot be cancelled.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			b, err := client.Build.CancelBuild(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, b, buildColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newLogsCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs <id>",
		Short: "Print the log of a Build",
		Long: "Print the archived log of a finished Build, verbatim. The log is archived shortly after the Build ends, " +
			"so this fails while the Build is still running or when it has no log (existing-image Builds). " +
			"With --follow, print the log as it is written and exit when the Build's containers have finished; " +
			"this also works while the Build is running, and on a finished Build it prints the archived log.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if follow {
				for piece, err := range client.Build.FollowBuildLogs(cmd.Context(), project, environment, args[0]) {
					if err != nil {
						return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
					}
					if _, err := io.WriteString(cmd.OutOrStdout(), piece); err != nil {
						return err
					}
				}
				return nil
			}
			logs, err := client.Build.GetBuildLogs(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			_, err = cmd.OutOrStdout().Write(logs)
			return err
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Stream the log as it is written, until the Build's containers have finished")
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, application string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Builds in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if application != "" {
				if application, err = cmdutil.ResolveApplication(cmd.Context(), client.Application, project, environment, application); err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
			}
			items, err := cmdutil.Collect(client.Build.ListBuilds(cmd.Context(), project, environment, application), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, buildColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&application, "application", "", "only list Builds made for this Application (name or id)")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}
