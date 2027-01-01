// Command minerva-operator is the CLI for minerva Platform Operators
// (docs/design/operator-cli-sdk-design.md), the counterpart to cli/cmd/minerva for
// Platform Operators rather than Tenant Users (ADR-0017). It reuses
// cli/pkg's config/auth/output plumbing (design doc 3 章) but keeps its own
// config dir ("minerva-operator", separate from the tenant CLI's
// "minerva") and dials IamPlatformAdminService's Traefik internal
// entryPoint rather than the public Gateway (design doc 5 章).
package main

import (
	"fmt"
	"os"

	"github.com/go-logr/logr"
	"github.com/spf13/cobra"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/lon9/minerva/cli-operator/internal/rootcmd"
)

// version is overridden at build time via -ldflags, mirroring
// cli/cmd/minerva/main.go's own version variable
// (docs/todo/operator-cli-sdk-implementation-todo.md Phase 6).
var version = "dev"

func defaultCredentialsPath() (string, error) {
	return rootcmd.DefaultCredentialsPath()
}

func newRootCmd() *cobra.Command {
	return rootcmd.NewRootCommand(version)
}

// silenceControllerRuntime discards the library's logs, which a command does
// not show. Without a logger set, it prints a warning with a stack trace in the
// middle of a command that runs longer than half a minute, such as verify.
func silenceControllerRuntime() { ctrllog.SetLogger(logr.Discard()) }

func main() {
	silenceControllerRuntime()
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
