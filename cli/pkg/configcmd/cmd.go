// Package configcmd builds the `config` command tree over cli/pkg/config. It is separate because
// cmdutil, which prints the results, reads that package's profiles itself.
package configcmd

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
)

// NewCommand builds the `minerva config` command tree
// (docs/design/cli-sdk-design.md 5 章). configPath resolves the config.yaml path
// (DefaultConfigPath in production; tests inject a temp file).
func NewCommand(configPath func() (string, error)) *cobra.Command {
	return newCommand(configPath, false)
}

// NewOperatorCommand is NewCommand for minerva-operator: `profiles create`
// takes the operator gateway address from the discovered settings.
func NewOperatorCommand(configPath func() (string, error)) *cobra.Command {
	return newCommand(configPath, true)
}

func newCommand(configPath func() (string, error), operator bool) *cobra.Command {
	root := &cobra.Command{
		Use:           "config",
		Short:         "Manage minerva CLI configuration",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	profiles := &cobra.Command{
		Use:   "profiles",
		Short: "Manage named minerva instance profiles",
	}
	profiles.AddCommand(
		newProfilesCreateCommand(configPath, operator),
		newProfilesListCommand(configPath),
		newProfilesUseCommand(configPath),
		newProfilesSetScopeCommand(configPath),
	)
	root.AddCommand(profiles)
	return root
}

func newProfilesCreateCommand(configPath func() (string, error), operator bool) *cobra.Command {
	var url, endpoint string

	cmd := &cobra.Command{
		Use:   "create <name> --url <public-url>",
		Short: "Create (or replace) a named profile from this instance's public URL",
		Long: "Fetches the instance's connection settings (OAuth2 client, login and token URLs, gateway\n" +
			"address) from <public-url>/iam/device/config and saves them in the profile.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			path, err := configPath()
			if err != nil {
				return fmt.Errorf("resolve config path: %w", err)
			}
			d, err := config.Discover(cmd.Context(), nil, url)
			if err != nil {
				return err
			}
			gateway := d.Endpoint
			if operator {
				gateway = d.OperatorEndpoint
			}
			if endpoint != "" {
				gateway = endpoint
			}
			if gateway == "" {
				return fmt.Errorf("the instance does not publish a gateway address; pass --endpoint <host:port or https://host[:port]>")
			}
			store := &config.Store{Path: path}

			wasFirst := isFirstProfile(store)
			if err := store.CreateProfile(name, config.Profile{
				URL:           url,
				Endpoint:      gateway,
				ClientID:      d.ClientID,
				DeviceAuthURL: d.DeviceAuthorizationEndpoint,
				TokenURL:      d.TokenEndpoint,
			}); err != nil {
				return fmt.Errorf("create profile: %w", err)
			}

			if err := printProfile(cmd, store, name, "Created profile %q (endpoint %s).\n", name, gateway); err != nil {
				return err
			}
			if wasFirst {
				fmt.Fprintf(cmdutil.Notes(cmd), "Profile %q is now the default.\n", name)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&url, "url", "", "This instance's public URL, e.g. https://iam.example (required)")
	cmd.Flags().StringVar(&endpoint, "endpoint", "", "gRPC gateway: host:port (plaintext) or https://host[:port] (TLS); only needed when the instance does not publish one")
	cmd.MarkFlagRequired("url")
	return cmd
}

// isFirstProfile reports whether store currently has no profiles, i.e.
// whether the profile about to be created will become the default
// (config.Store.CreateProfile's rule). Used only to word the confirmation
// message; the actual default-selection logic lives in CreateProfile.
func isFirstProfile(store *config.Store) bool {
	cfg, err := store.ListProfiles()
	return err == nil && len(cfg.Profiles) == 0
}

func newProfilesListCommand(configPath func() (string, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List configured profiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := configPath()
			if err != nil {
				return fmt.Errorf("resolve config path: %w", err)
			}
			cfg, err := (&config.Store{Path: path}).ListProfiles()
			if err != nil {
				return fmt.Errorf("list profiles: %w", err)
			}

			names := make([]string, 0, len(cfg.Profiles))
			for name := range cfg.Profiles {
				names = append(names, name)
			}
			sort.Strings(names)

			rows := make([]profileRow, 0, len(names))
			for _, name := range names {
				rows = append(rows, newProfileRow(cfg, name))
			}
			return cmdutil.PrintOutput(cmd, rows, profileColumns)
		},
	}
}

func newProfilesUseCommand(configPath func() (string, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "use <name>",
		Short: "Set the default profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			path, err := configPath()
			if err != nil {
				return fmt.Errorf("resolve config path: %w", err)
			}
			store := &config.Store{Path: path}
			if err := store.UseProfile(name); err != nil {
				return fmt.Errorf("use profile: %w", err)
			}
			return printProfile(cmd, store, name, "Now using profile %q.\n", name)
		},
	}
}

func newProfilesSetScopeCommand(configPath func() (string, error)) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "set-scope [profile]",
		Short: "Set the default Project / Environment used when --project / --environment are omitted",
		Long: "Sets the default Project and Environment (names or ids) of a profile (the --profile one, else the\n" +
			"default profile, when none is given). A flag that is not given keeps its current value; pass an empty string to clear it.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := configPath()
			if err != nil {
				return fmt.Errorf("resolve config path: %w", err)
			}
			store := &config.Store{Path: path}
			name := ""
			if len(args) == 1 {
				name = args[0]
			} else if global, _ := cmd.Flags().GetString("profile"); global != "" {
				// The root's global --profile selects the profile for this invocation.
				name = global
			} else {
				cfg, err := store.Load()
				if err != nil {
					return fmt.Errorf("load config: %w", err)
				}
				name = cfg.DefaultProfile
			}
			var p, e *string
			if cmd.Flags().Changed("project") {
				p = &project
			}
			if cmd.Flags().Changed("environment") {
				e = &environment
			}
			if p == nil && e == nil {
				return fmt.Errorf("give --project and/or --environment")
			}
			if err := store.SetScope(name, p, e); err != nil {
				return fmt.Errorf("set scope: %w", err)
			}
			return printProfile(cmd, store, name, "Updated the default scope of profile %q.\n", name)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "default Project (name or id)")
	cmd.Flags().StringVar(&environment, "environment", "", "default Environment (name or id)")
	return cmd
}

// profileRow is a profile as the config commands print it: no credential is in it.
type profileRow struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Endpoint    string `json:"endpoint"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Default     bool   `json:"default"`
}

var profileColumns = []cmdutil.Column[profileRow]{
	{Header: "NAME", Value: func(r profileRow) string { return r.Name }},
	{Header: "ENDPOINT", Value: func(r profileRow) string { return r.Endpoint }},
	{Header: "DEFAULT", Value: func(r profileRow) string {
		if r.Default {
			return "*"
		}
		return ""
	}},
}

func newProfileRow(cfg config.Config, name string) profileRow {
	p := cfg.Profiles[name]
	return profileRow{
		Name: name, URL: p.URL, Endpoint: p.Endpoint, Project: p.Project, Environment: p.Environment,
		Default: name == cfg.DefaultProfile,
	}
}

// printProfile reports what a command did to a profile: the sentence, or the profile as it now is.
func printProfile(cmd *cobra.Command, store *config.Store, name, sentence string, args ...any) error {
	cfg, err := store.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	return cmdutil.PrintResult(cmd, newProfileRow(cfg, name), sentence, args...)
}
