package ai

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	sdkai "github.com/lon9/minerva/sdk/go/ai"
)

// maxAPIKeyBytes bounds what is read from stdin; the server rejects keys over
// 4 KiB, so anything much larger is a wrong input (such as a file), not a key.
const maxAPIKeyBytes = 8 * 1024

func newCredentialsCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:   "credentials",
		Short: "Manage the LLM credentials (bring your own key) of an Organization or Project",
		Long: "Manage the LLM credentials the AI features run on. A Project uses its own credential if it has one,\n" +
			"otherwise its Organization's. The API key is never accepted as a flag value (it would land in shell\n" +
			"history) and is never printed back: pass it on stdin with --api-key-stdin.",
	}
	root.AddCommand(
		newCredentialsCreateCommand(f),
		newCredentialsUpdateCommand(f),
		newCredentialsListCommand(f),
		newCredentialsGetCommand(f),
		newCredentialsDeleteCommand(f),
		newCredentialsSetEnabledCommand(f, "enable", true),
		newCredentialsSetEnabledCommand(f, "disable", false),
		newCredentialsVerifyCommand(f),
	)
	return root
}

// scopeFlags is the --project / --organization pair that picks which
// credential an operation addresses; exactly one must be set.
type scopeFlags struct{ project, organization string }

func (s *scopeFlags) add(cmd *cobra.Command, f *cmdutil.Factory) {
	cmdutil.AddOptionalProjectFlag(cmd, f, &s.project, "Project (use this or --organization)")
	cmd.Flags().StringVar(&s.organization, "organization", "", "Organization ID (use this or --project)")
}

func (s *scopeFlags) resolve() (aiv1.AiCredentialScope, string, error) {
	switch {
	case s.project != "" && s.organization != "":
		return 0, "", errors.New("use either --project or --organization, not both")
	case s.project != "":
		return aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT, s.project, nil
	case s.organization != "":
		return aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION, s.organization, nil
	default:
		return 0, "", errors.New("one of --project or --organization is required")
	}
}

// readAPIKey reads the key from stdin, trimmed. An empty result is an error so
// a forgotten pipe cannot turn into "keep the stored key" or a blank key.
func readAPIKey(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, maxAPIKeyBytes+1))
	if err != nil {
		return "", fmt.Errorf("read API key from stdin: %w", err)
	}
	if len(b) > maxAPIKeyBytes {
		return "", errors.New("stdin is too large to be an API key")
	}
	key := strings.TrimSpace(string(b))
	if key == "" {
		return "", errors.New("--api-key-stdin: stdin is empty")
	}
	return key, nil
}

func printCredentials(cmd *cobra.Command, creds []*aiv1.AiCredential) error {
	if err := cmdutil.PrintOutput(cmd, toRows(creds), credentialColumns); err != nil {
		return err
	}
	printWarnings(cmd, creds)
	return nil
}

func printCredential(cmd *cobra.Command, cred *aiv1.AiCredential) error {
	creds := []*aiv1.AiCredential{cred}
	if err := cmdutil.PrintOutputOne(cmd, toRows(creds)[0], credentialColumns); err != nil {
		return err
	}
	printWarnings(cmd, creds)
	return nil
}

// printWarnings repeats as text what a document holds in its own field.
func printWarnings(cmd *cobra.Command, creds []*aiv1.AiCredential) {
	for _, c := range creds {
		for _, w := range c.Warnings {
			fmt.Fprintf(cmdutil.Notes(cmd), "warning: %s\n", w)
		}
	}
}

func newCredentialsCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var scope scopeFlags
	var provider, baseURL, fastModel, smartModel string
	var keyStdin bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Register an LLM credential (verified against the provider before it is saved)",
		Example: "  echo \"$ANTHROPIC_API_KEY\" | minerva ai credentials create --organization ORG --provider anthropic \\\n" +
			"      --fast-model claude-haiku-5-5 --smart-model claude-sonnet-5-5 --api-key-stdin",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			sc, scID, err := scope.resolve()
			if err != nil {
				return err
			}
			p, err := parseProvider(provider)
			if err != nil {
				return err
			}
			if !keyStdin {
				return errors.New("--api-key-stdin is required: the API key is read from stdin, never from a flag")
			}
			key, err := readAPIKey(f.IOStreams.In)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AI.CreateCredential(cmd.Context(), sdkai.CreateCredentialInput{
				Scope: sc, ScopeID: scID, Provider: p, BaseURL: baseURL,
				APIKey: key, FastModel: fastModel, SmartModel: smartModel,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printCredential(cmd, cred)
		},
	}
	scope.add(cmd, f)
	cmd.Flags().StringVar(&provider, "provider", "", `provider: "anthropic" or "openai-compatible" (required)`)
	cmd.Flags().StringVar(&baseURL, "base-url", "", "https endpoint of the provider (required for openai-compatible; optional for anthropic, which defaults to api.anthropic.com)")
	cmd.Flags().StringVar(&fastModel, "fast-model", "", "model for light, frequent steps (required)")
	cmd.Flags().StringVar(&smartModel, "smart-model", "", "model for reasoning-heavy steps (required)")
	cmd.Flags().BoolVar(&keyStdin, "api-key-stdin", false, "read the API key from stdin")
	cmd.MarkFlagRequired("provider")
	cmd.MarkFlagRequired("fast-model")
	cmd.MarkFlagRequired("smart-model")
	return cmd
}

func newCredentialsUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var baseURL, fastModel, smartModel string
	var keyStdin bool
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Change a credential's endpoint or models, or replace its key",
		Long: "Change a credential. Without --api-key-stdin the stored key is kept. The server re-verifies the\n" +
			"credential when the key, endpoint or models change and saves nothing if that fails.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var key string
			if keyStdin {
				k, err := readAPIKey(f.IOStreams.In)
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

			var cred *aiv1.AiCredential
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.AI.GetCredential(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				cred, err = client.AI.UpdateCredential(cmd.Context(), sdkai.UpdateCredentialInput{
					ID: args[0], BaseURL: baseURL, APIKey: key, FastModel: fastModel, SmartModel: smartModel,
					ETag: current.GetEtag(),
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printCredential(cmd, cred)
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

func newCredentialsListCommand(f *cmdutil.Factory) *cobra.Command {
	var scope scopeFlags
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show the credential of an Organization or Project (a scope holds at most one)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			sc, scID, err := scope.resolve()
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			creds, err := client.AI.ListCredentials(cmd.Context(), sc, scID)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printCredentials(cmd, creds)
		},
	}
	scope.add(cmd, f)
	return cmd
}

func newCredentialsGetCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show one credential (the key itself is never returned)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AI.GetCredential(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printCredential(cmd, cred)
		},
	}
}

func newCredentialsDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a credential and its stored key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete AI credential %q? AI features that rely on it stop working.", args[0]))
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

			if err := client.AI.DeleteCredential(cmd.Context(), args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &aiv1.DeleteAiCredentialResponse{}, "Deleted AI credential %q.\n", args[0])
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newCredentialsSetEnabledCommand(f *cmdutil.Factory, verb string, enabled bool) *cobra.Command {
	short := "Stop using a credential without deleting it"
	if enabled {
		short = "Resume using a credential"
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

			cred, err := client.AI.SetCredentialEnabled(cmd.Context(), args[0], enabled)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printCredential(cmd, cred)
		},
	}
}

func newCredentialsVerifyCommand(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "verify <id>",
		Short: "Re-check a stored credential against its provider",
		Long: "Re-check a stored credential against its provider. A provider-side failure is not a command error:\n" +
			"it is shown in LAST ERROR so you can fix the key or endpoint.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			cred, err := client.AI.VerifyCredential(cmd.Context(), args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printCredential(cmd, cred)
		},
	}
}
