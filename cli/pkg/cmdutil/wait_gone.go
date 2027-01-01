package cmdutil

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

// Gone runs wait under the wait timeout when --wait was given.
func (w *WaitFlags) Gone(cmd *cobra.Command, kind, name string, wait func(context.Context) error) error {
	if !w.Wait {
		return nil
	}
	ctx, cancel := w.Context(cmd.Context())
	defer cancel()
	if err := wait(ctx); err != nil {
		return fmt.Errorf("waiting for %s %s to be deleted: %w", kind, name, err)
	}
	fmt.Fprintf(Notes(cmd), "The %s is gone.\n", kind)
	return nil
}
