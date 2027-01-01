// Package ai implements the `minerva ai` command tree (cli-sdk-design.md
// 6.1/6.3 章's `minerva <service> <resource> <verb>` naming): BYOK LLM
// credential management, the availability check and the deploy-failure
// analysis (ai-service-design.md 5.1). It is CLI-only UX (flag parsing,
// reading the API key from stdin, output formatting) built on sdk/go/ai; it
// never calls gRPC directly (design doc 1/6.2 章).
package ai

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva ai` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "ai",
		Short:         "Use AI features and manage the LLM credentials behind them",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCredentialsCommand(f),
		newStatusCommand(f),
		newUsageCommand(f),
		newAnalyzeCommand(f),
		newDesignCommand(f),
		newChatCommand(f),
	)
	return root
}
