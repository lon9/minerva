package application

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

// resolveApplication turns an Application name or id into its id.
func resolveApplication(ctx context.Context, c *application.Client, project, environment, ref string) (string, error) {
	return cmdutil.ResolveApplication(ctx, c, project, environment, ref)
}

var applicationColumns = []cmdutil.Column[*applicationv1.Application]{
	{Header: "ID", Value: func(a *applicationv1.Application) string { return a.ApplicationId }},
	{Header: "NAME", Value: func(a *applicationv1.Application) string { return a.Name }},
	{Header: "STATUS", Value: func(a *applicationv1.Application) string { return cmdutil.StatusLabel(a.GetStatus()) }},
	{Header: "REASON", Value: func(a *applicationv1.Application) string { return cmdutil.StatusReason(a.GetStatus()) }},
	{Header: "DISPLAY_NAME", Value: func(a *applicationv1.Application) string { return a.DisplayName }},
	{Header: "KIND", Value: func(a *applicationv1.Application) string { return kindName(a.Kind) }},
	{Header: "ACCESS", Value: func(a *applicationv1.Application) string { return accessName(a.AccessAuth) }},
	{Header: "ACTIVE_RELEASE", Value: func(a *applicationv1.Application) string { return a.ActiveReleaseRef }},
	{Header: "READY_REPLICAS", Value: func(a *applicationv1.Application) string { return strconv.Itoa(int(a.ReadyReplicas)) }},
	{Header: "SUSPENDED", Value: func(a *applicationv1.Application) string { return strconv.FormatBool(a.Suspended) }},
	{Header: "HOSTNAME", Value: func(a *applicationv1.Application) string { return a.Hostname }},
	{Header: "CREATED_AT", Value: func(a *applicationv1.Application) string { return cmdutil.FormatTime(a.CreateTime) }},
}

const (
	kindWeb    = "web"
	kindWorker = "worker"
)

// kindName is the CLI spelling of a kind; an unspecified one is a web Application.
func kindName(k applicationv1.ApplicationKind) string {
	if k == applicationv1.ApplicationKind_APPLICATION_KIND_WORKER {
		return kindWorker
	}
	return kindWeb
}

const (
	accessIAM    = "iam"
	accessPublic = "public"
)

// accessName is the CLI spelling of an access mode; a worker (unspecified) has none.
func accessName(a applicationv1.ApplicationAuth) string {
	switch a {
	case applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM:
		return "IAM"
	case applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC:
		return "PUBLIC"
	}
	return ""
}

// parseAccessAuth reads --access-auth; empty leaves the mode to the server
// (IAM on create, unchanged on update).
func parseAccessAuth(s string) (applicationv1.ApplicationAuth, error) {
	switch strings.ToLower(s) {
	case "":
		return applicationv1.ApplicationAuth_APPLICATION_AUTH_UNSPECIFIED, nil
	case accessIAM:
		return applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM, nil
	case accessPublic:
		return applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC, nil
	}
	return 0, fmt.Errorf("unknown --access-auth %q: want %s or %s", s, accessIAM, accessPublic)
}

const accessAuthUsage = "who may call the public endpoint of a web application: iam (the default; callers need a Bearer token holding application.applications.invoke, and Authorization is not forwarded to the app) or public (anyone; choose it for apps opened in a browser)"

// parseKind checks --kind.
func parseKind(kind string) (applicationv1.ApplicationKind, error) {
	switch kind {
	case kindWeb:
		return applicationv1.ApplicationKind_APPLICATION_KIND_WEB, nil
	case kindWorker:
		return applicationv1.ApplicationKind_APPLICATION_KIND_WORKER, nil
	}
	return 0, fmt.Errorf("--kind must be %s or %s", kindWeb, kindWorker)
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, name, displayName, kind, accessAuth, requestID string
	var sizing sizingFlags
	var volumes volumeFlags
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an Application",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			kindValue, err := parseKind(kind)
			if err != nil {
				return err
			}
			auth, err := parseAccessAuth(accessAuth)
			if err != nil {
				return err
			}
			scaling, err := sizing.scaling(cmd)
			if err != nil {
				return err
			}
			if _, err := volumes.parse(); err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			mounts, err := volumes.mounts(cmd.Context(), client.Application, project, environment)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			if displayName == "" {
				displayName = name
			}
			app, err := client.Application.CreateApplication(cmd.Context(), &applicationv1.CreateApplicationRequest{
				ProjectId: project, EnvironmentId: environment, Name: name, DisplayName: displayName, Kind: kindValue,
				Scaling: scaling, Resources: sizing.resources(), AccessAuth: auth, RequestId: requestID, Volumes: mounts,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "Created application %q (id %s).\n", app.DisplayName, app.ApplicationId)
			printAccess(cmdutil.Notes(cmd), app)
			if !wait.Wait {
				return cmdutil.PrintDocument(cmd, app)
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, app, func() (*applicationv1.Application, error) {
				return client.Application.WaitApplication(ctx, project, environment, app.ApplicationId, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for application %s: %w", app.ApplicationId, err)
			}
			return reportReady(cmdutil.Notes(cmd), "application", app.ApplicationId, done.GetStatus())
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&name, "name", "", "Unique name in the Environment, shared with Functions (required): a DNS-1035 label of at most 40 characters; immutable. For a web application it is the base of the default hostname")
	cmd.Flags().StringVar(&displayName, "display-name", "", "Human-readable name (defaults to --name)")
	cmd.Flags().StringVar(&kind, "kind", kindWeb, "web (exposed over HTTP with a default hostname) or worker (runs unexposed); immutable")
	cmd.Flags().StringVar(&accessAuth, "access-auth", "", accessAuthUsage)
	cmd.Flags().StringVar(&requestID, "request-id", "", "Idempotency key (at most 128 characters): retrying with the same value and --name returns the application the first call created instead of failing as already existing")
	sizing.register(cmd)
	volumes.register(cmd)
	wait.Add(cmd, "the Application to be set up (it serves nothing until a Release is promoted)")
	cmd.MarkFlagRequired("name")
	return cmd
}

// printAccess states the endpoint's auth mode so the choice is never silent: a
// browser app created without --access-auth would otherwise just look broken.
func printAccess(w io.Writer, app *applicationv1.Application) {
	switch app.AccessAuth {
	case applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM:
		fmt.Fprintln(w, "access: IAM (callers need a Bearer token with application.applications.invoke; use --access-auth public for an app opened in a browser)")
	case applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC:
		fmt.Fprintln(w, "access: PUBLIC (anyone can call the endpoint; the app must authenticate callers itself)")
	}
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Get an Application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveApplication(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			app, err := client.Application.GetApplication(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, app, applicationColumns)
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
		Short: "List Applications in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Application.ListApplications(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, applicationColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, displayName, accessAuth string
	var sizing sizingFlags
	var git gitFlags
	var volumes volumeFlags
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change an Application's display name, scaling policy, resources, access mode and Git-push builds",
		Long: "Change an Application's display name, scaling policy, resources, access mode and Git-push builds.\n" +
			"Only the settings you give are changed; the rest are kept. The name cannot be changed.\n\n" +
			"The scaling policy, the resources and the Git-push settings are each replaced as\n" +
			"a whole: give every scaling flag, every resource value to keep (resource values\n" +
			"left out are cleared), and --git-url with --git-branch for any git flag.\n" +
			"--auto-build given without any other git flag only turns building on or off.\n" +
			"Pushes are authenticated by the secret from `applications rotate-webhook-secret`.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			scaling, err := sizing.scaling(cmd)
			if err != nil {
				return err
			}
			resources := sizing.resources()
			toggleAutoBuild := git.togglesOnly(cmd)
			var autoBuild *applicationv1.AutoBuildSettings
			if !toggleAutoBuild {
				if autoBuild, err = git.settings(cmd); err != nil {
					return err
				}
			}
			auth, err := parseAccessAuth(accessAuth)
			if err != nil {
				return err
			}
			resource := &applicationv1.Application{}
			var paths []string
			if displayName != "" {
				resource.DisplayName = displayName
				paths = append(paths, "display_name")
			}
			if scaling != nil {
				resource.Scaling = scaling
				paths = append(paths, "scaling")
			}
			if resources != nil {
				resource.Resources = resources
				paths = append(paths, "resources")
			}
			if autoBuild != nil || toggleAutoBuild {
				resource.AutoBuild = autoBuild // filled from the stored settings below when toggling
				paths = append(paths, "auto_build")
			}
			if auth != applicationv1.ApplicationAuth_APPLICATION_AUTH_UNSPECIFIED {
				resource.AccessAuth = auth
				paths = append(paths, "access_auth")
			}
			if _, err := volumes.parse(); err != nil {
				return err
			}
			if cmd.Flags().Changed(volumeFlag) {
				paths = append(paths, "volumes")
			}
			if len(paths) == 0 {
				return fmt.Errorf("nothing to update: give --display-name, --access-auth, --volume, scaling, resource or git flags")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			if cmd.Flags().Changed(volumeFlag) {
				if resource.Volumes, err = volumes.mounts(cmd.Context(), client.Application, project, environment); err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
			}

			id, err := resolveApplication(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var app *applicationv1.Application
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Application.GetApplication(cmd.Context(), project, environment, id)
				if err != nil {
					return err
				}
				resource.Etag = current.Etag
				if toggleAutoBuild {
					if resource.AutoBuild, err = git.toggled(current); err != nil {
						return err
					}
				}
				app, err = client.Application.UpdateApplication(cmd.Context(), &applicationv1.UpdateApplicationRequest{
					ProjectId: project, EnvironmentId: environment, ApplicationId: id,
					Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, app, "Updated application %q (id %s).\n", app.DisplayName, app.ApplicationId)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&displayName, "display-name", "", "new Application display name (leave out to keep it)")
	cmd.Flags().StringVar(&accessAuth, "access-auth", "", accessAuthUsage+"; leave out to keep the current mode")
	sizing.register(cmd)
	git.register(cmd)
	volumes.register(cmd)
	return cmd
}

func newRotateWebhookSecretCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "rotate-webhook-secret <name-or-id>",
		Short: "Generate a new webhook secret for Git-push builds",
		Long: "Generate a new webhook secret for Git-push builds. The previous secret stops\n" +
			"verifying immediately. The new one is shown only once: paste it into the Git\n" +
			"provider's webhook settings (GitHub: Secret, GitLab: Secret token).",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveApplication(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			resp, err := client.Application.RotateWebhookSecret(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if err := cmdutil.PrintResult(cmd, resp, "Webhook path: %s\nSecret:       %s\n", resp.WebhookPath, resp.Secret); err != nil {
				return err
			}
			fmt.Fprintln(cmdutil.Notes(cmd), "Store the secret now; it cannot be shown again.")
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newAutoActivateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "auto-activate [on|off]",
		Short: "Show or switch automatic activation of Git-push Releases for an Environment",
		Long: "Turn automatic activation on or off for an Environment. When on, a Release\n" +
			"created by a successful Git-push build becomes the active Release by itself\n" +
			"(rolled out per its rollout strategy). When off (the default) it is only\n" +
			"created and must be promoted by hand. Applies to every Application in the\n" +
			"Environment. Without an argument it shows the current value.",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] != "on" && args[0] != "off" {
				return fmt.Errorf("argument must be \"on\" or \"off\", got %q", args[0])
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if len(args) == 0 {
				current, err := client.Application.GetAutoActivate(cmd.Context(), project, environment)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintResult(cmd, &applicationv1.GetAutoActivateResponse{AutoActivate: current}, "Auto-activate is %s for environment %s.\n", onOff(current), environment)
			}
			enabled, err := client.Application.SetAutoActivate(cmd.Context(), project, environment, args[0] == "on")
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &applicationv1.SetAutoActivateResponse{AutoActivate: enabled}, "Auto-activate is now %s for environment %s.\n", onOff(enabled), environment)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func onOff(enabled bool) string {
	if enabled {
		return "on"
	}
	return "off"
}

func newSuspendCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "suspend <name-or-id>",
		Short: "Stop an Application's Pods while keeping its configuration",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveApplication(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			app, err := client.Application.SuspendApplication(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, app, "Suspended application %q.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newResumeCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "resume <name-or-id>",
		Short: "Restart a suspended Application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveApplication(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			app, err := client.Application.ResumeApplication(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, app, "Resumed application %q.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete an Application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveApplication(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete application %q?", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			if err := client.Application.DeleteApplication(cmd.Context(), project, environment, id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &applicationv1.DeleteApplicationResponse{}, "Deleted application %q.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
