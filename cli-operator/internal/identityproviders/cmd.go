// Package identityproviders implements `minerva-operator identity-providers
// ...` (ADR-0120): create/update/enable/disable/delete/list for the login
// IdPs that IAM Admin offers on its login screen.
//
// client_secret is never accepted as a flag value (it would land in shell
// history and the process list); it is read from --client-secret-file, with
// "-" meaning stdin.
package identityproviders

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

const stdinSecretFile = "-"

var columns = []cmdutil.Column[*iamv1.IdentityProvider]{
	{Header: "ID", Value: func(p *iamv1.IdentityProvider) string { return p.GetIdentityProviderId() }},
	{Header: "TYPE", Value: func(p *iamv1.IdentityProvider) string { return p.GetType() }},
	{Header: "DISPLAY_NAME", Value: func(p *iamv1.IdentityProvider) string { return p.GetDisplayName() }},
	{Header: "SOURCE", Value: func(p *iamv1.IdentityProvider) string { return p.GetSource() }},
	{Header: "ENABLED", Value: func(p *iamv1.IdentityProvider) string { return fmt.Sprint(p.GetEnabled()) }},
	{Header: "ISSUER", Value: func(p *iamv1.IdentityProvider) string { return p.GetIssuer() }},
}

// NewCommand builds `minerva-operator identity-providers ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "identity-providers", Short: "Manage the login identity providers (ADR-0120)"}
	root.AddCommand(
		newCreateCommand(f), newUpdateCommand(f),
		newSetEnabledCommand(f, "enable", "Enable a login identity provider", true),
		newSetEnabledCommand(f, "disable", "Disable a login identity provider", false),
		newDeleteCommand(f), newListCommand(f),
	)
	return root
}

// readSecret reads the client secret from path ("-" = stdin), trimming the
// trailing newline. Errors never include the secret itself.
func readSecret(f *opfactory.Factory, path string) (string, error) {
	var raw []byte
	var err error
	if path == stdinSecretFile {
		raw, err = io.ReadAll(f.IOStreams.In)
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("read client secret: %w", err)
	}
	secret := strings.TrimRight(string(raw), "\r\n")
	if secret == "" {
		return "", errors.New("client secret is empty")
	}
	return secret, nil
}

func printProvider(cmd *cobra.Command, p *iamv1.IdentityProvider) error {
	return cmdutil.PrintOutputOne(cmd, p, columns)
}

func newCreateCommand(f *opfactory.Factory) *cobra.Command {
	req := &iamv1.CreateIdentityProviderRequest{}
	var secretFile string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Register a login identity provider (type oidc or github)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			secret, err := readSecret(f, secretFile)
			if err != nil {
				return err
			}
			req.ClientSecret = secret

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			created, err := client.PlatformAdmin.CreateIdentityProvider(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printProvider(cmd, created)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&req.IdentityProviderId, "id", "", "provider id, used in /iam/login?provider=<id> (required)")
	fl.StringVar(&req.Type, "type", "", "oidc or github (required)")
	fl.StringVar(&req.DisplayName, "display-name", "", "name shown on the login screen")
	fl.StringVar(&req.Issuer, "issuer", "", "OIDC issuer URL (oidc only)")
	fl.StringVar(&req.BaseUrl, "base-url", "", "GitHub Enterprise Server base URL (github only)")
	fl.StringVar(&req.ClientId, "client-id", "", "OAuth client id (required)")
	fl.StringVar(&secretFile, "client-secret-file", "", "file holding the OAuth client secret, or - for stdin (required)")
	fl.StringSliceVar(&req.Scopes, "scope", nil, "OAuth scope (repeatable)")
	fl.BoolVar(&req.Enabled, "enabled", true, "enable the provider immediately")
	for _, name := range []string{"id", "type", "client-id", "client-secret-file"} {
		cmd.MarkFlagRequired(name)
	}
	return cmd
}

// newUpdateCommand fetches the current provider and overlays only the flags
// the caller set: UpdateIdentityProvider replaces every field, so sending
// unset flags as zero values would blank them.
func newUpdateCommand(f *opfactory.Factory) *cobra.Command {
	var id, displayName, issuer, baseURL, clientID, secretFile string
	var scopes []string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update a login identity provider (source=api only)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var secret string
			if cmd.Flags().Changed("client-secret-file") {
				var err error
				if secret, err = readSecret(f, secretFile); err != nil {
					return err
				}
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			// Only the flags that were given are sent; the mask keeps every other
			// field (and the stored secret) as it is.
			resource := &iamv1.IdentityProvider{}
			var paths []string
			fl := cmd.Flags()
			if fl.Changed("display-name") {
				resource.DisplayName, paths = displayName, append(paths, "display_name")
			}
			if fl.Changed("issuer") {
				resource.Issuer, paths = issuer, append(paths, "issuer")
			}
			if fl.Changed("base-url") {
				resource.BaseUrl, paths = baseURL, append(paths, "base_url")
			}
			if fl.Changed("client-id") {
				resource.ClientId, paths = clientID, append(paths, "client_id")
			}
			if fl.Changed("scope") {
				resource.Scopes, paths = scopes, append(paths, "scopes")
			}
			if fl.Changed("client-secret-file") {
				resource.ClientSecret, paths = secret, append(paths, "client_secret")
			}
			if len(paths) == 0 {
				return errors.New("nothing to update: give at least one of --display-name, --issuer, --base-url, --client-id, --scope, --client-secret-file")
			}
			req := &iamv1.UpdateIdentityProviderRequest{
				IdentityProviderId: id, Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
			}

			// The server writes only over the version named here.
			providers, err := client.PlatformAdmin.ListIdentityProviders(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			i := slices.IndexFunc(providers, func(p *iamv1.IdentityProvider) bool {
				return p.GetIdentityProviderId() == id
			})
			if i < 0 {
				return fmt.Errorf("identity provider %q not found", id)
			}
			resource.Etag = providers[i].GetEtag()

			updated, err := client.PlatformAdmin.UpdateIdentityProvider(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printProvider(cmd, updated)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&id, "id", "", "provider id (required)")
	fl.StringVar(&displayName, "display-name", "", "name shown on the login screen")
	fl.StringVar(&issuer, "issuer", "", "OIDC issuer URL")
	fl.StringVar(&baseURL, "base-url", "", "GitHub Enterprise Server base URL")
	fl.StringVar(&clientID, "client-id", "", "OAuth client id")
	fl.StringVar(&secretFile, "client-secret-file", "", "file holding the new OAuth client secret, or - for stdin (omit to keep the stored secret)")
	fl.StringSliceVar(&scopes, "scope", nil, "OAuth scope (repeatable; replaces the current scopes)")
	cmd.MarkFlagRequired("id")
	return cmd
}

func newSetEnabledCommand(f *opfactory.Factory, use, short string, enabled bool) *cobra.Command {
	var id string
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			p, err := client.PlatformAdmin.SetIdentityProviderEnabled(cmd.Context(), id, enabled)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printProvider(cmd, p)
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "provider id (required)")
	cmd.MarkFlagRequired("id")
	return cmd
}

func newDeleteCommand(f *opfactory.Factory) *cobra.Command {
	var id string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete a login identity provider (source=api only)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, fmt.Sprintf("Delete identity provider %q? Users who sign in through it can no longer log in.", id))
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

			if err := client.PlatformAdmin.DeleteIdentityProvider(cmd.Context(), id); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &iamv1.DeleteIdentityProviderResponse{}, "Deleted identity provider %q.\n", id)
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "provider id (required)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.MarkFlagRequired("id")
	return cmd
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List login identity providers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			providers, err := client.PlatformAdmin.ListIdentityProviders(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, providers, columns)
		},
	}
}
