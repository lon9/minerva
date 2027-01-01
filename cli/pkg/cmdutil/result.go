package cmdutil

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// The output contract (docs/design/cli-sdk-design.md 7 章): with --output json or yaml a command
// writes exactly one document to stdout, and everything meant for a person goes to stderr.

// AddGlobalFlags registers the flags every command reads, and refuses an unknown --output before
// the command runs: after it, a created resource (or a secret shown once) would be lost.
func AddGlobalFlags(root *cobra.Command) {
	root.PersistentFlags().StringP(FlagOutput, "o", "", "Output format: table, json, or yaml (default table)")
	root.PersistentFlags().Bool(FlagVerbose, false, "show the raw gRPC status alongside friendly error messages")
	root.PersistentPreRunE = func(*cobra.Command, []string) error {
		value, err := root.PersistentFlags().GetString(FlagOutput)
		if err != nil {
			return err
		}
		_, err = ParseFormat(value)
		return err
	}
}

// Structured reports whether cmd's caller asked for a document rather than text.
func Structured(cmd *cobra.Command) bool {
	format, err := OutputFormat(cmd)
	return err == nil && format != FormatTable
}

// Notes is where a command writes what is for a person: prompts, progress and advice. It is
// stdout, unless stdout carries a document.
func Notes(cmd *cobra.Command) io.Writer {
	if Structured(cmd) {
		return cmd.ErrOrStderr()
	}
	return cmd.OutOrStdout()
}

// PrintResult reports what a command did: the sentence as text, or item as the document. item is
// the resource as `get` prints it, or the RPC's response when there is no resource to show.
func PrintResult[T any](cmd *cobra.Command, item T, sentence string, args ...any) error {
	if Structured(cmd) {
		return PrintDocument(cmd, item)
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), sentence, args...)
	return err
}

// PrintDocument writes item when a document was asked for, and nothing as text.
func PrintDocument[T any](cmd *cobra.Command, item T) error {
	if !Structured(cmd) {
		return nil
	}
	return PrintOutputOne(cmd, item, nil)
}

// AwaitResult runs wait and then writes the document of a --wait command once: the state it
// reached, or started when the wait failed, so that the caller still learns the id.
func AwaitResult[T any](cmd *cobra.Command, started T, wait func() (T, error)) (T, error) {
	done, err := wait()
	if err != nil {
		if printErr := PrintDocument(cmd, started); printErr != nil {
			return done, printErr
		}
		return done, err
	}
	return done, PrintDocument(cmd, done)
}

// PrintStreamItem writes one item of a command that prints items as they arrive. JSON documents
// follow each other as they are; YAML ones need a separator.
func PrintStreamItem[T any](cmd *cobra.Command, item T, columns []Column[T]) error {
	format, err := OutputFormat(cmd)
	if err != nil {
		return err
	}
	if format == FormatYAML {
		if _, err := io.WriteString(cmd.OutOrStdout(), "---\n"); err != nil {
			return err
		}
	}
	return PrintOne(cmd.OutOrStdout(), format, item, columns)
}
