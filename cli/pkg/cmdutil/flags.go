package cmdutil

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// Names of the global flags every service command package reads (design doc
// 7 章): registered once as persistent flags on the root command
// (cli/cmd/minerva/main.go) and inherited by every subcommand cobra builds
// on top of it.
const (
	FlagOutput  = "output"
	FlagVerbose = "verbose"
)

// OutputFormat reads and validates cmd's --output/-o flag (design doc 7 章).
func OutputFormat(cmd *cobra.Command) (Format, error) {
	s, err := cmd.Flags().GetString(FlagOutput)
	if err != nil {
		return "", err
	}
	return ParseFormat(s)
}

// Verbose reads cmd's --verbose flag, used by FriendlyError to decide
// whether to include the raw gRPC status (design doc 7 章).
func Verbose(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool(FlagVerbose)
	return v
}

// AddProjectFlag registers --project. It is filled from the active profile's
// default scope when omitted, and a name is resolved to the Project's id before
// RunE runs (see scope.go).
func AddProjectFlag(cmd *cobra.Command, f *Factory, project *string) {
	cmd.Flags().StringVar(project, "project", "", "owning Project name or ID (default: the profile's default Project)")
	var unused string
	addScopeResolution(cmd, f, project, &unused, false)
}

// AddOptionalProjectFlag registers a --project that only widens or selects
// (an extra set of custom roles, a credential's owner). It takes a name or an
// ID like AddProjectFlag, but an omitted value stays empty instead of falling
// back to the profile's default Project.
func AddOptionalProjectFlag(cmd *cobra.Command, f *Factory, project *string, usage string) {
	cmd.Flags().StringVar(project, "project", "", usage+" (name or ID)")
	prev := cmd.PreRunE
	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		if prev != nil {
			if err := prev(c, args); err != nil {
				return err
			}
		}
		if *project == "" {
			return nil
		}
		id, err := ResolveProjectRef(c, f, *project)
		if err != nil {
			return err
		}
		*project = id
		return nil
	}
}

// AddScopeFlags registers --project/--environment, which every
// Environment-scoped RPC needs. Both take a name or an ID and fall back to the
// active profile's default scope (`minerva config profiles set-scope`).
func AddScopeFlags(cmd *cobra.Command, f *Factory, project, environment *string) {
	cmd.Flags().StringVar(project, "project", "", "owning Project name or ID (default: the profile's default Project)")
	cmd.Flags().StringVar(environment, "environment", "", "owning Environment name or ID (default: the profile's default Environment)")
	addScopeResolution(cmd, f, project, environment, true)
}

// AddOptionalEnvironmentFlag registers an --environment that only narrows or
// annotates the command (a filter, an informational link). It takes a name or
// an ID like AddScopeFlags, but an omitted value stays empty instead of
// falling back to the profile's default Environment. Register it after
// AddProjectFlag/AddScopeFlags so the Project is already resolved to an id.
func AddOptionalEnvironmentFlag(cmd *cobra.Command, f *Factory, project, environment *string, usage string) {
	cmd.Flags().StringVar(environment, "environment", "", usage+" (name or ID)")
	addScopeResolution(cmd, f, project, environment, false)
}

// EnvPair is one NAME=VALUE entry from a repeated --env flag.
type EnvPair struct{ Name, Value string }

// ParseEnvPairs turns repeated --env NAME=VALUE flags into EnvPairs, splitting
// on the first '=' so values may contain '='.
func ParseEnvPairs(pairs []string) ([]EnvPair, error) {
	env := make([]EnvPair, 0, len(pairs))
	for _, p := range pairs {
		name, value, ok := strings.Cut(p, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("invalid --env %q: want NAME=VALUE", p)
		}
		env = append(env, EnvPair{Name: name, Value: value})
	}
	return env, nil
}
