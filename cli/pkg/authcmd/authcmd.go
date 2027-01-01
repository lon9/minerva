// Package authcmd implements `minerva auth login`/`minerva auth revoke`
// (docs/design/cli-sdk-design.md 4 章, ADR-0018). `login` resolves its OAuth2
// client id and endpoints from the named profile in config.yaml (design doc
// 5 章) by default, falling back to per-invocation flags only when a caller
// passes them explicitly (e.g. bootstrapping the very first profile, or
// pointing a single login at a non-default endpoint).
//
// It lives under cli/pkg (not cli/internal) solely so cli-operator, a
// separate command tree in this same Go module, can import it
// (docs/design/operator-cli-sdk-design.md 3-4 章) - not a commitment to
// external/cross-module compatibility.
package authcmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/sdk/go/auth"
)

// NewCommand builds the `minerva auth` command tree. credentialsPath
// resolves the credentials.json path (auth.DefaultCredentialsPath in
// production; tests inject a temp file). configPath resolves config.yaml's
// path (config.DefaultConfigPath in production; tests inject a temp file),
// used to read a profile's client id and login/token URLs. Equivalent to
// NewCommandWithDefaultClientID(credentialsPath, configPath, "minerva-cli").
func NewCommand(credentialsPath, configPath func() (string, error)) *cobra.Command {
	return NewCommandWithDefaultClientID(credentialsPath, configPath, "minerva-cli")
}

// NewCommandWithDefaultClientID is NewCommand with the --client-id flag's
// default value (on both login and revoke) overridable: minerva-operator
// uses this to keep its own default in sync with the tenant CLI's without
// duplicating the command tree (docs/design/operator-cli-sdk-design.md 3-4 章 - the
// value itself is currently the same "minerva-cli" for both CLIs, ADR-0027
// Decision 2, but the two are wired independently so they can diverge later
// without a signature change here).
func NewCommandWithDefaultClientID(credentialsPath, configPath func() (string, error), defaultClientID string) *cobra.Command {
	root := &cobra.Command{
		Use:           "auth",
		Short:         "Manage minerva CLI authentication",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newLoginCommand(credentialsPath, configPath, defaultClientID), newRevokeCommand(credentialsPath, defaultClientID))
	return root
}

// profileDefaults loads the named profile from config.yaml, returning
// (zero value, false) if config.yaml or the profile doesn't exist yet -
// callers then fall back to whatever their flags already hold.
func profileDefaults(configPath func() (string, error), name string) (config.Profile, bool) {
	path, err := configPath()
	if err != nil {
		return config.Profile{}, false
	}
	cfg, err := (&config.Store{Path: path}).Load()
	if err != nil {
		return config.Profile{}, false
	}
	p, ok := cfg.Profiles[name]
	return p, ok
}

func newLoginCommand(credentialsPath, configPath func() (string, error), defaultClientID string) *cobra.Command {
	var profile, clientID, deviceAuthURL, tokenURL, serviceAccountKeyFile, project, environment string

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate the minerva CLI (Device Authorization Grant, or a ServiceAccount key)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := credentialsPath()
			if err != nil {
				return fmt.Errorf("resolve credentials path: %w", err)
			}
			store := &auth.Store{Path: path}

			setScope := cmd.Flags().Changed("project") || cmd.Flags().Changed("environment")
			p, profileExists := profileDefaults(configPath, profile)
			if setScope && !profileExists {
				return fmt.Errorf("profile %q does not exist; create it with `config profiles create %s --url <public-url>` before setting its default scope", profile, profile)
			}
			if profileExists {
				if !cmd.Flags().Changed("client-id") && p.ClientID != "" {
					clientID = p.ClientID
				}
				deviceAuthURL = p.DeviceAuthURL
				tokenURL = p.TokenURL
			}

			if serviceAccountKeyFile != "" {
				err = loginServiceAccount(cmd, store, profile, tokenURL, serviceAccountKeyFile)
			} else {
				if deviceAuthURL == "" || tokenURL == "" {
					return fmt.Errorf("profile %q has no login URLs; create it with `config profiles create %s --url <public-url>`", profile, profile)
				}
				err = loginDeviceFlow(cmd, store, profile, clientID, deviceAuthURL, tokenURL)
			}
			if err != nil || !setScope {
				return err
			}
			return saveDefaultScope(cmd, configPath, profile, project, environment)
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "default", "profile name to save credentials under; also resolves its client id and login/token URLs from config.yaml")
	cmd.Flags().StringVar(&clientID, "client-id", defaultClientID, "CLI's public OAuth2 client id (ADR-0018); overrides the profile's client_id")
	cmd.Flags().StringVar(&serviceAccountKeyFile, "service-account-key", "", "path to a ServiceAccount key file ({\"client_id\":...,\"client_secret\":...}), for non-interactive login")
	cmd.Flags().StringVar(&project, "project", "", "also save this Project (name or id) as the profile's default, so --project can be omitted afterwards")
	cmd.Flags().StringVar(&environment, "environment", "", "also save this Environment (name or id) as the profile's default, so --environment can be omitted afterwards")
	return cmd
}

// saveDefaultScope stores the --project / --environment given to login as the
// profile's default scope. A flag that was not given keeps its current value.
func saveDefaultScope(cmd *cobra.Command, configPath func() (string, error), profile, project, environment string) error {
	path, err := configPath()
	if err != nil {
		return fmt.Errorf("resolve config path: %w", err)
	}
	var p, e *string
	var set []string
	if cmd.Flags().Changed("project") {
		p = &project
		set = append(set, fmt.Sprintf("project=%q", project))
	}
	if cmd.Flags().Changed("environment") {
		e = &environment
		set = append(set, fmt.Sprintf("environment=%q", environment))
	}
	if err := (&config.Store{Path: path}).SetScope(profile, p, e); err != nil {
		return fmt.Errorf("save default scope: %w", err)
	}
	fmt.Fprintf(cmdutil.Notes(cmd), "Default scope of profile %q set: %s.\n", profile, strings.Join(set, " "))
	return nil
}

func loginDeviceFlow(cmd *cobra.Command, store *auth.Store, profile, clientID, deviceAuthURL, tokenURL string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := auth.DeviceFlowConfig{
		ClientID:      clientID,
		DeviceAuthURL: deviceAuthURL,
		TokenURL:      tokenURL,
		Scopes:        []string{"openid", "offline_access"},
	}

	da, err := auth.StartDeviceLogin(ctx, cfg)
	if err != nil {
		return fmt.Errorf("start device login: %w", err)
	}

	out := cmdutil.Notes(cmd)
	if da.VerificationURIComplete != "" {
		fmt.Fprintf(out, "To sign in, open %s\n", da.VerificationURIComplete)
	} else {
		fmt.Fprintf(out, "To sign in, open %s and enter the code: %s\n", da.VerificationURI, da.UserCode)
	}
	fmt.Fprintf(out, "After signing in, check that the code on the confirmation page matches %s, then choose Allow.\n", da.UserCode)
	fmt.Fprintln(out, "Waiting for you to complete sign-in...")

	tok, err := auth.WaitForDeviceLogin(ctx, cfg, da)
	if err != nil {
		return fmt.Errorf("complete device login: %w", err)
	}

	if err := store.Save(profile, auth.Credentials{
		RefreshToken: tok.RefreshToken,
		AccessToken:  tok.AccessToken,
		Expiry:       tok.Expiry,
	}); err != nil {
		return fmt.Errorf("save credentials: %w", err)
	}

	fmt.Fprintf(out, "Logged in (profile %q).\n", profile)
	return nil
}

func loginServiceAccount(cmd *cobra.Command, store *auth.Store, profile, tokenURL, keyFile string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	data, err := os.ReadFile(keyFile)
	if err != nil {
		return fmt.Errorf("read service account key file: %w", err)
	}
	var key struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(data, &key); err != nil {
		return fmt.Errorf("parse service account key file: %w", err)
	}

	// Validate the credentials work before persisting anything, so a typo'd
	// key file fails loudly here rather than surfacing later as a confusing
	// Unauthenticated error from an unrelated command.
	if _, err := auth.GetServiceAccountToken(ctx, auth.ServiceAccountConfig{
		ClientID:     key.ClientID,
		ClientSecret: key.ClientSecret,
		TokenURL:     tokenURL,
	}); err != nil {
		return fmt.Errorf("validate service account credentials: %w", err)
	}

	if err := store.Save(profile, auth.Credentials{
		ServiceAccountClientID:     key.ClientID,
		ServiceAccountClientSecret: key.ClientSecret,
	}); err != nil {
		return fmt.Errorf("save credentials: %w", err)
	}

	fmt.Fprintf(cmdutil.Notes(cmd), "Logged in as service account (profile %q).\n", profile)
	return nil
}

func newRevokeCommand(credentialsPath func() (string, error), defaultClientID string) *cobra.Command {
	var profile, clientID, revocationURL string

	cmd := &cobra.Command{
		Use:   "revoke",
		Short: "Revoke the minerva CLI's saved credentials for a profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			path, err := credentialsPath()
			if err != nil {
				return fmt.Errorf("resolve credentials path: %w", err)
			}
			store := &auth.Store{Path: path}

			creds, err := store.Load(profile)
			if err != nil {
				fmt.Fprintf(cmdutil.Notes(cmd), "No saved credentials for profile %q.\n", profile)
				return nil
			}

			// Only a User login has a refresh_token to revoke server-side
			// (design doc 4.2 章); a ServiceAccount-only entry has nothing
			// for Hydra's /oauth2/revoke to act on.
			if creds.RefreshToken != "" {
				if err := auth.RevokeToken(ctx, revocationURL, clientID, creds.RefreshToken); err != nil {
					return fmt.Errorf("revoke token: %w", err)
				}
			}

			if err := store.Delete(profile); err != nil {
				return fmt.Errorf("delete local credentials: %w", err)
			}

			fmt.Fprintf(cmdutil.Notes(cmd), "Revoked credentials for profile %q.\n", profile)
			return nil
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "default", "profile name to revoke")
	cmd.Flags().StringVar(&clientID, "client-id", defaultClientID, "CLI's public OAuth2 client id (ADR-0018)")
	cmd.Flags().StringVar(&revocationURL, "revocation-url", "", "Hydra's /oauth2/revoke endpoint")
	return cmd
}
