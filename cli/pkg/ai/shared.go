package ai

import (
	"io"

	"github.com/spf13/cobra"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// The helpers below let cli-operator's `minerva-operator ai credentials ...`
// share the tenant CLI's input parsing and output shape (no key field, the
// same columns), so the two cannot drift.

// ParseProvider maps the --provider flag value to the enum.
func ParseProvider(s string) (aiv1.AiProvider, error) { return parseProvider(s) }

// ReadAPIKey reads an API key from stdin (trimmed, non-empty, size-bounded).
func ReadAPIKey(in io.Reader) (string, error) { return readAPIKey(in) }

// PrintCredential prints a credential in the --output format, with its
// warnings. The output never contains the key.
func PrintCredential(cmd *cobra.Command, cred *aiv1.AiCredential) error {
	return printCredential(cmd, cred)
}
