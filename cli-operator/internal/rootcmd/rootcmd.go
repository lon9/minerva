// Package rootcmd builds the minerva-operator CLI's command tree
// (docs/design/operator-cli-sdk-design.md), mirroring cli/pkg/rootcmd's role for
// the tenant CLI, so it can be reused both by cli-operator/cmd/minerva-operator
// (the real binary) and cli-operator/cmd/minerva-operator-docgen
// (docs/design/docs-portal-design.md 3.2, cobra/doc.GenMarkdownTree) without
// duplicating the AddCommand wiring.
package rootcmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/accessrequests"
	"github.com/lon9/minerva/cli-operator/internal/ai"
	"github.com/lon9/minerva/cli-operator/internal/auditplatform"
	"github.com/lon9/minerva/cli-operator/internal/bootstrap"
	"github.com/lon9/minerva/cli-operator/internal/catalog"
	"github.com/lon9/minerva/cli-operator/internal/clusters"
	"github.com/lon9/minerva/cli-operator/internal/databases"
	"github.com/lon9/minerva/cli-operator/internal/domains"
	"github.com/lon9/minerva/cli-operator/internal/functions"
	"github.com/lon9/minerva/cli-operator/internal/identityproviders"
	"github.com/lon9/minerva/cli-operator/internal/metering"
	"github.com/lon9/minerva/cli-operator/internal/notifications"
	"github.com/lon9/minerva/cli-operator/internal/operators"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/organizations"
	"github.com/lon9/minerva/cli-operator/internal/orphanedresources"
	"github.com/lon9/minerva/cli-operator/internal/projects"
	"github.com/lon9/minerva/cli-operator/internal/pubsub"
	"github.com/lon9/minerva/cli-operator/internal/serviceaccounts"
	"github.com/lon9/minerva/cli-operator/internal/systembuckets"
	"github.com/lon9/minerva/cli-operator/internal/templates"
	"github.com/lon9/minerva/cli-operator/internal/trustedgrants"
	"github.com/lon9/minerva/cli-operator/internal/trustedsystemservices"
	"github.com/lon9/minerva/cli-operator/internal/users"
	"github.com/lon9/minerva/cli/pkg/authcmd"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/cli/pkg/configcmd"
)

// configDirName is minerva-operator's own config.yaml/credentials.json
// directory name, separate from the tenant CLI's "minerva"
// (docs/design/operator-cli-sdk-design.md 3 章).
const configDirName = "minerva-operator"

// DefaultClientID is minerva-operator's OAuth2 client id default (ADR-0027
// Decision 2), exported so cli-operator/cmd/minerva-operator's own
// defaultClientID constant and cli-operator/cmd/minerva-operator-docgen can
// both reference the same value.
const DefaultClientID = "minerva-cli"

// DefaultConfigPath resolves minerva-operator's own config.yaml location,
// exported so cli-operator/cmd/minerva-operator/main.go's defaultConfigPath
// can delegate to it without duplicating the path-building logic.
func DefaultConfigPath() (string, error) {
	return config.DefaultConfigPathIn(configDirName)
}

// DefaultCredentialsPath returns
// "$XDG_CONFIG_HOME/minerva-operator/credentials.json"
// (os.UserConfigDir()-based), deliberately not
// sdk/go/auth.DefaultCredentialsPath (which hardcodes "minerva") - exported
// so cli-operator/cmd/minerva-operator/main.go's defaultCredentialsPath can
// delegate to it.
func DefaultCredentialsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(dir, configDirName, "credentials.json"), nil
}

// NewRootCommand builds the minerva-operator CLI's root *cobra.Command with
// every subcommand registered. version is embedded into the "version"
// subcommand's output; callers that only need the command tree for doc
// generation (not a real invocation) may pass any placeholder string.
func NewRootCommand(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "minerva-operator",
		Short:         "minerva-operator is the CLI for minerva Platform Operators",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	f := &opfactory.Factory{
		ConfigPath:      DefaultConfigPath,
		CredentialsPath: DefaultCredentialsPath,
		IOStreams:       cmdutil.IOStreams{In: os.Stdin, Out: os.Stdout, ErrOut: os.Stderr},
	}
	root.PersistentFlags().StringVar(&f.Profile, "profile", "", "profile to use for this invocation (default: config.yaml's default_profile)")
	cmdutil.AddGlobalFlags(root)

	root.AddCommand(newVersionCmd(version))
	root.AddCommand(authcmd.NewCommandWithDefaultClientID(DefaultCredentialsPath, DefaultConfigPath, DefaultClientID))
	root.AddCommand(configcmd.NewOperatorCommand(DefaultConfigPath))
	root.AddCommand(bootstrap.NewCommand(f))
	root.AddCommand(serviceaccounts.NewCommand(f))
	root.AddCommand(trustedsystemservices.NewCommand(f))
	root.AddCommand(identityproviders.NewCommand(f))
	root.AddCommand(operators.NewCommand(f))
	root.AddCommand(orphanedresources.NewCommand(f))
	root.AddCommand(domains.NewCommand(f))
	root.AddCommand(projects.NewCommand(f))
	root.AddCommand(clusters.NewCommand(f))
	root.AddCommand(organizations.NewCommand(f))
	root.AddCommand(systembuckets.NewCommand(f))
	root.AddCommand(metering.NewCommand(f))
	root.AddCommand(databases.NewCommand(f))
	root.AddCommand(functions.NewCommand(f))
	root.AddCommand(auditplatform.NewCommand(f))
	root.AddCommand(notifications.NewCommand(f))
	root.AddCommand(pubsub.NewCommand(f))
	root.AddCommand(catalog.NewCommand(f))
	root.AddCommand(accessrequests.NewCommand(f))
	root.AddCommand(users.NewCommand(f))
	root.AddCommand(trustedgrants.NewCommand(f))
	root.AddCommand(ai.NewCommand(f))
	root.AddCommand(templates.NewCommand(f))
	return root
}

func newVersionCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the minerva-operator CLI version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), version)
			return nil
		},
	}
}
