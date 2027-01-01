// Command minerva is the CLI for the minerva PaaS control plane
// (docs/design/cli-sdk-design.md). It registers one subcommand tree per control
// plane service on top of the sdk/go client; adding a new service should
// only require one new AddCommand call here (design doc 6.3).
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/rootcmd"
)

// version is overridden at build time via -ldflags (design doc 9,
// implementation todo Phase 6 "minerva version のビルド情報埋め込み").
var version = "dev"

func newRootCmd() *cobra.Command {
	return rootcmd.NewRootCommand(version)
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
