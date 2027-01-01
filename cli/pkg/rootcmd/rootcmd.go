// Package rootcmd builds the minerva CLI's command tree
// (docs/design/cli-sdk-design.md) so it can be reused both by cli/cmd/minerva
// (the real binary) and cli/cmd/minerva-docgen
// (docs/design/docs-portal-design.md 3.2, cobra/doc.GenMarkdownTree) without
// duplicating the AddCommand wiring.
package rootcmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/ai"
	"github.com/lon9/minerva/cli/pkg/application"
	"github.com/lon9/minerva/cli/pkg/audit"
	"github.com/lon9/minerva/cli/pkg/authcmd"
	"github.com/lon9/minerva/cli/pkg/build"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/cli/pkg/configcmd"
	"github.com/lon9/minerva/cli/pkg/configrevision"
	"github.com/lon9/minerva/cli/pkg/database"
	"github.com/lon9/minerva/cli/pkg/domain"
	"github.com/lon9/minerva/cli/pkg/function"
	"github.com/lon9/minerva/cli/pkg/iam"
	"github.com/lon9/minerva/cli/pkg/kv"
	"github.com/lon9/minerva/cli/pkg/manifestcmd"
	"github.com/lon9/minerva/cli/pkg/metering"
	"github.com/lon9/minerva/cli/pkg/notification"
	"github.com/lon9/minerva/cli/pkg/organization"
	"github.com/lon9/minerva/cli/pkg/project"
	"github.com/lon9/minerva/cli/pkg/pubsub"
	"github.com/lon9/minerva/cli/pkg/registry"
	"github.com/lon9/minerva/cli/pkg/release"
	"github.com/lon9/minerva/cli/pkg/secret"
	"github.com/lon9/minerva/cli/pkg/storage"
	"github.com/lon9/minerva/cli/pkg/templatecmd"
	"github.com/lon9/minerva/cli/pkg/workloadobs"
	"github.com/lon9/minerva/cli/pkg/workspace"
	"github.com/lon9/minerva/sdk/go/auth"
)

// NewRootCommand builds the minerva CLI's root *cobra.Command with every
// subcommand registered. version is embedded into the "version" subcommand's
// output; callers that only need the command tree for doc generation (not a
// real invocation) may pass any placeholder string.
func NewRootCommand(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "minerva",
		Short:         "minerva is the CLI for the minerva PaaS control plane",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	f := &cmdutil.Factory{
		ConfigPath:      config.DefaultConfigPath,
		CredentialsPath: auth.DefaultCredentialsPath,
		IOStreams:       cmdutil.IOStreams{In: os.Stdin, Out: os.Stdout, ErrOut: os.Stderr},
	}
	root.PersistentFlags().StringVar(&f.Profile, "profile", "", "profile to use for this invocation (default: config.yaml's default_profile)")
	cmdutil.AddGlobalFlags(root)

	root.AddCommand(newVersionCmd(version))
	root.AddCommand(authcmd.NewCommand(auth.DefaultCredentialsPath, config.DefaultConfigPath))
	root.AddCommand(configcmd.NewCommand(config.DefaultConfigPath))
	root.AddCommand(iam.NewCommand(f))
	root.AddCommand(project.NewCommand(f))
	root.AddCommand(audit.NewCommand(f))
	root.AddCommand(notification.NewCommand(f))
	root.AddCommand(ai.NewCommand(f))
	root.AddCommand(metering.NewCommand(f))
	root.AddCommand(workloadobs.NewCommand(f))
	root.AddCommand(application.NewCommand(f))
	root.AddCommand(application.NewJobsCommand(f))
	root.AddCommand(application.NewVolumesCommand(f))
	root.AddCommand(application.NewGitCredentialsCommand(f))
	root.AddCommand(application.NewGitHubAppCommand(f))
	root.AddCommand(build.NewCommand(f))
	root.AddCommand(registry.NewCommand(f))
	root.AddCommand(templatecmd.NewCommand(f))
	root.AddCommand(configrevision.NewCommand(f))
	root.AddCommand(release.NewCommand(f))
	root.AddCommand(domain.NewCommand(f))
	root.AddCommand(pubsub.NewCommand(f))
	root.AddCommand(database.NewCommand(f))
	root.AddCommand(kv.NewCommand(f))
	root.AddCommand(workspace.NewCommand(f))
	root.AddCommand(secret.NewCommand(f))
	root.AddCommand(function.NewCommand(f))
	root.AddCommand(manifestcmd.NewPlanCommand(f))
	root.AddCommand(manifestcmd.NewApplyCommand(f))
	root.AddCommand(manifestcmd.NewExportCommand(f))
	root.AddCommand(organization.NewCommand(f))
	root.AddCommand(storage.NewCommand(f))
	addSingularAliases(root)
	return root
}

// singularAliases maps a resource command to the singular spelling it also
// answers to (PX-13): the canonical name is the plural, `minerva project list`
// still works. A command that already declares aliases keeps them.
var singularAliases = map[string]string{
	"organizations":   "organization",
	"applications":    "application",
	"builds":          "build",
	"releases":        "release",
	"domains":         "domain",
	"functions":       "function",
	"buckets":         "bucket",
	"jobs":            "job",
	"git-credentials": "git-credential",
	"notifications":   "notification",
	"secrets":         "secret",
}

func addSingularAliases(root *cobra.Command) {
	for _, c := range root.Commands() {
		if singular, ok := singularAliases[c.Name()]; ok {
			c.Aliases = append(c.Aliases, singular)
		}
	}
}

func newVersionCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the minerva CLI version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), version)
			return nil
		},
	}
}
