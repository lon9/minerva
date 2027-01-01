// Package ai implements `minerva-operator ai ...` (ai-service-design.md 5.2):
// the Operator's own LLM credential, used by Operator-facing features and
// never to resolve a tenant's request. There is at most one, so the commands
// take no scope. Input parsing and output shape are shared with the tenant
// CLI (cli/pkg/ai); the API key is read from stdin only and never printed.
package ai

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	cliai "github.com/lon9/minerva/cli/pkg/ai"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/sdk/go/aiplatform"
)

// NewCommand builds `minerva-operator ai ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "ai", Short: "Manage the Operator's own LLM credential"}
	creds := &cobra.Command{
		Use:   "credentials",
		Short: "Manage the Operator LLM credential (bring your own key)",
		Long: "Manage the Operator's single LLM credential. The API key is never accepted as a flag value (it would\n" +
			"land in shell history) and is never printed back: pass it on stdin with --api-key-stdin.",
	}
	creds.AddCommand(
		newCreateCommand(f),
		newUpdateCommand(f),
		newGetCommand(f),
		newDeleteCommand(f),
		newSetEnabledCommand(f, "enable", true),
		newSetEnabledCommand(f, "disable", false),
		newVerifyCommand(f),
	)
	root.AddCommand(creds)
	return root
}

func newCreateCommand(f *opfactory.Factory) *cobra.Command {
	var provider, baseURL, fastModel, smartModel string
	var keyStdin bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Register the Operator credential (verified against the provider before it is saved)",
		Example: "  echo \"$ANTHROPIC_API_KEY\" | minerva-operator ai credentials create --provider anthropic \\\n" +
			"      --fast-model claude-haiku-5-5 --smart-model claude-sonnet-5-5 --api-key-stdin",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := cliai.ParseProvider(provider)
			if err != nil {
				return err
			}
			if !keyStdin {
				return errors.New("--api-key-stdin is required: the API key is read from stdin, never from a flag")
			}
			key, err := cliai.ReadAPIKey(f.IOStreams.In)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AIPlatform.CreateCredential(cmd.Context(), aiplatform.CreateCredentialInput{
				Provider: p, BaseURL: baseURL, APIKey: key, FastModel: fastModel, SmartModel: smartModel,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cliai.PrintCredential(cmd, cred)
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", `provider: "anthropic" or "openai-compatible" (required)`)
	cmd.Flags().StringVar(&baseURL, "base-url", "", "https endpoint of an openai-compatible provider (required for it, not allowed for anthropic)")
	cmd.Flags().StringVar(&fastModel, "fast-model", "", "model for light, frequent steps (required)")
	cmd.Flags().StringVar(&smartModel, "smart-model", "", "model for reasoning-heavy steps (required)")
	cmd.Flags().BoolVar(&keyStdin, "api-key-stdin", false, "read the API key from stdin")
	cmd.MarkFlagRequired("provider")
	cmd.MarkFlagRequired("fast-model")
	cmd.MarkFlagRequired("smart-model")
	return cmd
}

func newUpdateCommand(f *opfactory.Factory) *cobra.Command {
	var baseURL, fastModel, smartModel string
	var keyStdin bool
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Change the credential's endpoint or models, or replace its key",
		Long: "Change the credential. Without --api-key-stdin the stored key is kept. The server re-verifies the\n" +
			"credential when the key, endpoint or models change and saves nothing if that fails.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var key string
			if keyStdin {
				k, err := cliai.ReadAPIKey(f.IOStreams.In)
				if err != nil {
					return err
				}
				key = k
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AIPlatform.UpdateCredential(cmd.Context(), aiplatform.UpdateCredentialInput{
				ID: args[0], BaseURL: baseURL, APIKey: key, FastModel: fastModel, SmartModel: smartModel,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cliai.PrintCredential(cmd, cred)
		},
	}
	cmd.Flags().StringVar(&baseURL, "base-url", "", "https endpoint (openai-compatible only)")
	cmd.Flags().StringVar(&fastModel, "fast-model", "", "model for light, frequent steps (required)")
	cmd.Flags().StringVar(&smartModel, "smart-model", "", "model for reasoning-heavy steps (required)")
	cmd.Flags().BoolVar(&keyStdin, "api-key-stdin", false, "replace the API key with the one read from stdin")
	cmd.MarkFlagRequired("fast-model")
	cmd.MarkFlagRequired("smart-model")
	return cmd
}

func newGetCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get",
		Short: "Show the Operator credential (the key itself is never returned)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AIPlatform.GetCredential(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cliai.PrintCredential(cmd, cred)
		},
	}
}

func newDeleteCommand(f *opfactory.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete the Operator credential and its stored key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete Operator AI credential %q? Operator-facing AI features stop working.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.AIPlatform.DeleteCredential(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &aiv1.DeleteOperatorAiCredentialResponse{}, "Deleted Operator AI credential %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newSetEnabledCommand(f *opfactory.Factory, verb string, enabled bool) *cobra.Command {
	short := "Stop using the credential without deleting it"
	if enabled {
		short = "Resume using the credential"
	}
	return &cobra.Command{
		Use:   verb + " <id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AIPlatform.SetCredentialEnabled(cmd.Context(), args[0], enabled)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cliai.PrintCredential(cmd, cred)
		},
	}
}

func newVerifyCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "verify <id>",
		Short: "Re-check the stored credential against its provider",
		Long: "Re-check the stored credential against its provider. A provider-side failure is not a command error:\n" +
			"it is shown in LAST ERROR so you can fix the key or endpoint.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AIPlatform.VerifyCredential(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cliai.PrintCredential(cmd, cred)
		},
	}
}
