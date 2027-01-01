package cmdutil

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/lon9/minerva/cli/pkg/config"
	paas "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/sdk/go/auth"
)

// IOStreams groups the standard streams a Factory-built command reads from
// and writes to, letting tests substitute buffers (design doc 10 章)
// instead of every command package wiring os.Stdin/Stdout/Stderr itself.
type IOStreams struct {
	In     io.Reader
	Out    io.Writer
	ErrOut io.Writer
}

// Factory is the shared context every service's CLI command package builds
// its SDK client from (design doc 6.3 章): profile resolution -> SDK Client
// construction. Adding a new service (e.g. Project) never requires changing
// Factory itself; its command package just calls f.Client(ctx) and reaches
// into the returned *paas.Client's own field for that service.
type Factory struct {
	// ConfigPath resolves config.yaml's location (config.DefaultConfigPath
	// in production; tests inject a temp file).
	ConfigPath func() (string, error)
	// CredentialsPath resolves credentials.json's location
	// (auth.DefaultCredentialsPath in production; tests inject a temp
	// file).
	CredentialsPath func() (string, error)
	// Profile overrides config.yaml's default_profile for this invocation
	// (the global --profile flag, design doc 5 章). Empty uses the config's
	// default.
	Profile string

	IOStreams IOStreams
}

// resolve loads the active profile (Profile if set, else config.yaml's
// default_profile) and the credential resolver backed by its saved
// credentials, following the design doc 4.1 章 resolution order.
func (f *Factory) resolve() (config.Profile, *auth.Resolver, error) {
	cfgPath, err := f.ConfigPath()
	if err != nil {
		return config.Profile{}, nil, fmt.Errorf("cmdutil: resolve config path: %w", err)
	}
	cfg, err := (&config.Store{Path: cfgPath}).Load()
	if err != nil {
		return config.Profile{}, nil, fmt.Errorf("cmdutil: load config; run `minerva config profiles create`: %w", err)
	}

	profileName := f.Profile
	if profileName == "" {
		profileName = cfg.DefaultProfile
	}
	if profileName == "" {
		return config.Profile{}, nil, fmt.Errorf("cmdutil: no profile configured; run `minerva config profiles create`")
	}
	profile, ok := cfg.Profiles[profileName]
	if !ok {
		return config.Profile{}, nil, fmt.Errorf("cmdutil: no such profile %q; run `minerva config profiles list`", profileName)
	}

	credsPath, err := f.CredentialsPath()
	if err != nil {
		return config.Profile{}, nil, fmt.Errorf("cmdutil: resolve credentials path: %w", err)
	}

	return profile, &auth.Resolver{
		Profile:            profileName,
		Store:              &auth.Store{Path: credsPath},
		DeviceFlowClientID: profile.ClientID,
		DeviceFlowTokenURL: profile.TokenURL,
	}, nil
}

// Client returns an SDK Client authenticated via the active profile's saved
// credentials.
func (f *Factory) Client(ctx context.Context) (*paas.Client, error) {
	profile, resolver, err := f.resolve()
	if err != nil {
		return nil, err
	}
	return paas.NewClient(ctx, paas.WithEndpoint(profile.Endpoint), paas.WithTokenSource(resolver))
}

// Token returns a valid bearer access token for the active profile, for the
// few commands that call a tenant HTTP endpoint directly instead of the
// Gateway's gRPC API (e.g. `functions invoke`).
func (f *Factory) Token(ctx context.Context) (string, error) {
	_, resolver, err := f.resolve()
	if err != nil {
		return "", err
	}
	return resolver.Token(ctx)
}

// TokenSource is Token for long-running commands: one resolver serves every call, so concurrent
// requests share a single refresh instead of racing to rotate the refresh token.
func (f *Factory) TokenSource() (func(context.Context) (string, error), error) {
	_, resolver, err := f.resolve()
	if err != nil {
		return nil, err
	}
	return resolver.Token, nil
}

// IsInteractive reports whether f's input stream is an interactive terminal,
// for deciding whether a destructive-operation command should prompt via
// Confirm (design doc 7 章). Only a real *os.File can be a terminal; tests
// that substitute a bytes/strings Reader for IOStreams.In correctly get
// false, matching Confirm's auto-skip behavior for non-interactive use.
func (f *Factory) IsInteractive() bool {
	file, ok := f.IOStreams.In.(*os.File)
	return ok && IsTerminal(file)
}

// DefaultScope returns the active profile's default Project and Environment
// (names or ids), empty when the profile has none or cannot be loaded.
func (f *Factory) DefaultScope() (project, environment string) {
	profile, _, err := f.resolve()
	if err != nil {
		return "", ""
	}
	return profile.Project, profile.Environment
}
