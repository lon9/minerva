// Package pubsub implements the `minerva pubsub` command tree (design doc
// cli-sdk-design.md 6.1/6.3 章's `minerva <service> <resource> <verb>`
// naming) for the PubSub Service's Topics, Subscriptions and NATS
// credentials. It is CLI-only UX (flag-to-request mapping, NKey generation,
// output formatting) built on top of sdk/go/pubsub; it never calls gRPC
// directly (design doc 1/6.2 章).
package pubsub

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewCommand builds the `minerva pubsub` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "pubsub",
		Short:         "Manage Topics, Subscriptions and credentials of the managed message bus",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newTopicsCommand(f),
		newSubscriptionsCommand(f),
		newCredentialsCommand(f),
		newMessagesCommand(f),
		newUsageCommand(f),
	)
	return root
}
