package cmdutil

import "github.com/spf13/cobra"

// PrintOutput renders items to cmd's stdout in the format chosen by --output.
// It is the common tail of the list/get commands: resolve the format, then
// Print. An unknown format is rejected before anything is written.
func PrintOutput[T any](cmd *cobra.Command, items []T, columns []Column[T]) error {
	format, err := OutputFormat(cmd)
	if err != nil {
		return err
	}
	return Print(cmd.OutOrStdout(), format, items, columns)
}

// PrintOutputOne is PrintOutput for a single resource (see PrintOne).
func PrintOutputOne[T any](cmd *cobra.Command, item T, columns []Column[T]) error {
	format, err := OutputFormat(cmd)
	if err != nil {
		return err
	}
	return PrintOne(cmd.OutOrStdout(), format, item, columns)
}
