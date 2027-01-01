package function

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/sourceupload"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	paas "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/sdk/go/status"
)

// sourceFlags holds the mutually exclusive source flags of `functions deploy`.
type sourceFlags struct {
	gitURL, gitRef, gitContextDir, gitCredential, sourceDir, uploadDir, existingImage string
}

func (s *sourceFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.gitURL, "git-url", "", "build from this git repository (https or ssh); optional with a GitHub App --git-credential, which names the repository")
	cmd.Flags().StringVar(&s.gitRef, "git-ref", "", "branch, tag or commit for --git-url (default: the remote's default branch)")
	cmd.Flags().StringVar(&s.gitContextDir, "git-context-dir", "", "directory inside the --git-url repository to build (default: the repository root)")
	cmd.Flags().StringVar(&s.gitCredential, "git-credential", "", "GitCredential ID for a private repository; a GitHub App credential also supplies the --git-url")
	cmd.Flags().StringVar(&s.sourceDir, "source-dir", "", "build from the files in this directory (at most 16 UTF-8 text files, 64 KiB in total; .git and node_modules are skipped)")
	cmd.Flags().StringVar(&s.uploadDir, "upload-dir", "", "upload this local directory and build it, for code too large for --source-dir (at most 64 MiB compressed; .git, node_modules and .env files are left out)")
	cmd.Flags().StringVar(&s.existingImage, "existing-image", "", "use this existing image instead of building")
}

// toSource enforces "exactly one source" client-side so a misuse fails before
// the round trip; the server validates it again.
func (s *sourceFlags) toSource() (*buildv1.BuildSource, error) {
	// A GitHub App credential selects its repository, so --git-credential alone is a git source.
	gitSelected := s.gitURL != "" || s.gitCredential != ""
	var set int
	for _, selected := range []bool{gitSelected, s.sourceDir != "", s.uploadDir != "", s.existingImage != ""} {
		if selected {
			set++
		}
	}
	if set != 1 {
		return nil, fmt.Errorf("exactly one of --git-url (or a GitHub App --git-credential), --source-dir, --upload-dir or --existing-image is required")
	}
	switch {
	case gitSelected:
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_Git{Git: &buildv1.GitSource{
			Url: s.gitURL, Ref: s.gitRef, CredentialRef: s.gitCredential, ContextDir: s.gitContextDir,
		}}}, nil
	case s.sourceDir != "":
		files, err := readSourceDir(s.sourceDir)
		if err != nil {
			return nil, err
		}
		return &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: files}}}, nil
	case s.uploadDir != "":
		// The reference is filled in after the upload, which needs the client.
		return &buildv1.BuildSource{}, nil
	}
	return &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: s.existingImage}}, nil
}

// containerFlags holds the container override flags shared by `functions
// deploy` and `functions versions create`.
type containerFlags struct {
	command, args, env []string
}

func (c *containerFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&c.command, "command", nil, "override the image entrypoint (repeat per word)")
	cmd.Flags().StringArrayVar(&c.args, "arg", nil, "container argument (repeatable)")
	cmd.Flags().StringArrayVar(&c.env, "env", nil, "literal, non-secret NAME=VALUE environment variable (repeatable)")
}

// container returns nil when no container flag was given.
func (c *containerFlags) container() (*functionv1.FunctionContainer, error) {
	if len(c.command) == 0 && len(c.args) == 0 && len(c.env) == 0 {
		return nil, nil
	}
	pairs, err := cmdutil.ParseEnvPairs(c.env)
	if err != nil {
		return nil, err
	}
	env := make([]*applicationv1.EnvVar, 0, len(pairs))
	for _, p := range pairs {
		env = append(env, &applicationv1.EnvVar{Name: p.Name, Value: p.Value})
	}
	return &functionv1.FunctionContainer{Command: c.command, Args: c.args, Env: env}, nil
}

func newDeployCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, runtime, entryPoint, config, requestID string
	var src sourceFlags
	var ctr containerFlags
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "deploy <name-or-id>",
		Short: "Build a source, create a version from it and activate it",
		Long: "Build a source, create a FunctionVersion from it and activate it, as one operation. It returns at once\n" +
			"with the build ID unless --wait is given; follow the rollout with `functions get` and `functions versions get`.\n" +
			"With --wait it waits for the Build, then for the new version to be ready, and exits non-zero if either fails.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			source, err := src.toSource()
			if err != nil {
				return err
			}
			container, err := ctr.container()
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveFunction(cmd.Context(), client.Function, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if src.uploadDir != "" {
				ref, err := sourceupload.Upload(cmd.Context(), client.Build, project, src.uploadDir)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				source = &buildv1.BuildSource{Source: &buildv1.BuildSource_TarballObjectRef{TarballObjectRef: ref}}
			}
			resp, err := client.Function.DeployFunction(cmd.Context(), &functionv1.DeployFunctionRequest{
				ProjectId: project, EnvironmentId: environment, FunctionId: id, Source: source,
				EntryPoint: entryPoint, Runtime: runtime, Container: container, ConfigRef: config, RequestId: requestID,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Deploying Function %s: started build %s.\n", args[0], resp.BuildId)
			if !wait.Wait {
				return cmdutil.PrintDocument(cmd, resp)
			}
			version, err := waitForDeploy(cmd, client, wait, project, environment, id, resp.BuildId)
			if version != "" {
				resp.FunctionVersionId = version
			}
			return errors.Join(cmdutil.PrintDocument(cmd, resp), err)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	src.register(cmd)
	ctr.register(cmd)
	wait.Add(cmd, "the Build and the new version to finish")
	cmd.Flags().StringVar(&runtime, "runtime", "", "language runtime for a source that is built: nodejs, python or go (--source-dir: nodejs or python)")
	cmd.Flags().StringVar(&entryPoint, "entry-point", "", "Functions Framework function name (required for a source that is built)")
	cmd.Flags().StringVar(&config, "config", "", "ConfigRevision name in the same Environment")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value returns the build of the first deploy")
	return cmd
}

func newActivateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, version string
	cmd := &cobra.Command{
		Use:   "activate <name-or-id>",
		Short: "Run a version of a Function (deploy or roll back)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveFunction(cmd.Context(), client.Function, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fn, err := client.Function.ActivateFunctionVersion(cmd.Context(), project, environment, id, version)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, fn, "Activated version %s of Function %s.\n", fn.ActiveVersionRef, fn.FunctionId)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&version, "version", "", "FunctionVersion ID to run; a previous version is a rollback (required)")
	cmd.MarkFlagRequired("version")
	return cmd
}

// waitForDeploy follows a deploy to its end: the Build first (a failed Build
// never produces a version), then the FunctionVersion it produces, whose id it returns.
func waitForDeploy(cmd *cobra.Command, client *paas.Client, wait cmdutil.WaitFlags, project, environment, functionID, buildID string) (string, error) {
	ctx, cancel := wait.Context(cmd.Context())
	defer cancel()
	b, err := client.Build.WaitBuild(ctx, project, environment, buildID, 0)
	if err != nil {
		return "", fmt.Errorf("waiting for build %s: %w", buildID, err)
	}
	if !status.Available(b.GetStatus()) {
		return "", fmt.Errorf("build %s did not succeed (%s); see `minerva builds logs %s`", buildID, status.Summary(b.GetStatus()), buildID)
	}
	v, err := client.Function.WaitFunctionVersion(ctx, project, environment, functionID, buildID, 0)
	if err != nil {
		return "", fmt.Errorf("waiting for the version built by %s: %w", buildID, err)
	}
	if !status.Available(v.GetStatus()) {
		return v.GetFunctionVersionId(), fmt.Errorf("version %s did not become ready (%s)", v.GetFunctionVersionId(), status.Summary(v.GetStatus()))
	}
	fmt.Fprintf(cmdutil.Notes(cmd), "Function version %s is available.\n", v.GetFunctionVersionId())
	return v.GetFunctionVersionId(), nil
}
