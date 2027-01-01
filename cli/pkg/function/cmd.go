// Package function implements the `minerva functions` command tree (design
// doc cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming) for the Function Service's Functions and FunctionVersions. It is
// CLI-only UX (flag-to-request mapping, confirmation, output formatting)
// built on top of sdk/go/function; it never calls gRPC directly (design doc
// 1/6.2 章).
package function

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

// NewCommand builds the `minerva functions` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "functions",
		Short:         "Manage Functions and their versions",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newUpdateCommand(f),
		newDeleteCommand(f),
		newDeployCommand(f),
		newActivateCommand(f),
		newInvokeCommand(f),
		newVersionsCommand(f),
		newSourceCommand(f),
	)
	return root
}

const (
	authIAM    = "iam"
	authPublic = "public"
)

// authName is the CLI spelling of an invocation auth; unspecified means IAM.
func authName(a functionv1.FunctionAuth) string {
	if a == functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC {
		return authPublic
	}
	return authIAM
}
