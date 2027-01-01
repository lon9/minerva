package cmdutil

import (
	"context"
	"time"

	"github.com/spf13/cobra"
)

// DefaultWaitTimeout bounds how long --wait polls before giving up.
const DefaultWaitTimeout = 30 * time.Minute

// WaitFlags are the --wait / --wait-timeout flags of commands that start an
// asynchronous operation.
type WaitFlags struct {
	Wait    bool
	Timeout time.Duration
}

// Add registers --wait and --wait-timeout on cmd. what names the operation in
// the help text, for example "the Build to finish".
func (w *WaitFlags) Add(cmd *cobra.Command, what string) {
	cmd.Flags().BoolVar(&w.Wait, "wait", false, "wait for "+what+"; exits non-zero if it fails")
	cmd.Flags().DurationVar(&w.Timeout, "wait-timeout", DefaultWaitTimeout, "how long --wait polls before giving up")
}

// Context returns ctx bounded by the wait timeout, and its cancel function.
func (w *WaitFlags) Context(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, w.Timeout)
}
