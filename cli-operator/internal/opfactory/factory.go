// Package opfactory is minerva-operator's counterpart to cli/pkg/cmdutil's
// Factory (docs/design/operator-cli-sdk-design.md 6-8 章): profile resolution ->
// operator.Client construction, mirroring cmdutil.Factory.Client() exactly
// except for which SDK entry point it builds. It is a separate type
// (rather than a field/option on cmdutil.Factory) so a command package
// under cli-operator can never end up holding a tenant-facing paas.Client
// by mistake - the same separation ADR-0017 draws between Tenant Users and
// Platform Operators, mirrored at the SDK layer by operator.Client itself.
package opfactory

import (
	"context"
	"fmt"
	"os"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/sdk/go/auth"
	"github.com/lon9/minerva/sdk/go/operator"
)

// Factory is the shared context every minerva-operator command package
// builds its SDK client from, mirroring cmdutil.Factory's own shape and
// field names so anyone already familiar with the tenant CLI's internals
// can read this one immediately.
type Factory struct {
	// ConfigPath resolves config.yaml's location (main.go's
	// defaultConfigPath in production; tests inject a temp file).
	ConfigPath func() (string, error)
	// CredentialsPath resolves credentials.json's location (main.go's
	// defaultCredentialsPath in production; tests inject a temp file).
	CredentialsPath func() (string, error)
	// Profile overrides config.yaml's default_profile for this invocation
	// (the global --profile flag). Empty uses the config's default.
	Profile string

	IOStreams cmdutil.IOStreams
}

// Client resolves the active profile (Profile if set, else config.yaml's
// default_profile) and returns an operator.Client authenticated via that
// profile's saved credentials - the profile's Endpoint must be Traefik's
// internal entryPoint (docs/design/operator-cli-sdk-design.md 5 章), not the
// public Gateway.
func (f *Factory) Client(ctx context.Context) (*operator.Client, error) {
	cfgPath, err := f.ConfigPath()
	if err != nil {
		return nil, fmt.Errorf("opfactory: resolve config path: %w", err)
	}
	cfg, err := (&config.Store{Path: cfgPath}).Load()
	if err != nil {
		return nil, fmt.Errorf("opfactory: load config; run `minerva-operator config profiles create`: %w", err)
	}

	profileName := f.Profile
	if profileName == "" {
		profileName = cfg.DefaultProfile
	}
	if profileName == "" {
		return nil, fmt.Errorf("opfactory: no profile configured; run `minerva-operator config profiles create`")
	}
	profile, ok := cfg.Profiles[profileName]
	if !ok {
		return nil, fmt.Errorf("opfactory: no such profile %q; run `minerva-operator config profiles list`", profileName)
	}

	credsPath, err := f.CredentialsPath()
	if err != nil {
		return nil, fmt.Errorf("opfactory: resolve credentials path: %w", err)
	}

	resolver := &auth.Resolver{
		Profile:            profileName,
		Store:              &auth.Store{Path: credsPath},
		DeviceFlowClientID: profile.ClientID,
		DeviceFlowTokenURL: profile.TokenURL,
	}

	return operator.NewClient(ctx, operator.WithEndpoint(profile.Endpoint), operator.WithTokenSource(resolver))
}

// IsInteractive reports whether f's input stream is an interactive
// terminal, for deciding whether a destructive-operation command (e.g.
// `trusted-system-services revoke`) should prompt via cmdutil.Confirm.
// Mirrors cmdutil.Factory.IsInteractive exactly.
func (f *Factory) IsInteractive() bool {
	file, ok := f.IOStreams.In.(*os.File)
	return ok && cmdutil.IsTerminal(file)
}
