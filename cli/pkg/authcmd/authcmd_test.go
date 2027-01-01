package authcmd_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/authcmd"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/sdk/go/auth"
)

func tempCredentialsPath(t *testing.T) func() (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.json")
	return func() (string, error) { return path, nil }
}

// tempConfigPath returns a configPath pointing at a config.yaml that does not
// exist yet, matching how a fresh CLI install behaves: no profile means
// login/revoke fall back purely to their flags.
func tempConfigPath(t *testing.T) func() (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	return func() (string, error) { return path, nil }
}

func execCommand(t *testing.T, credentialsPath, configPath func() (string, error), args ...string) string {
	t.Helper()
	root := authcmd.NewCommand(credentialsPath, configPath)
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(%v): %v\noutput:\n%s", args, err, buf.String())
	}
	return buf.String()
}

func TestLogin_DeviceFlow_ShowsUserCodeAndPersistsCredentials(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/device/auth"):
			json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "device-code-value",
				"user_code":        "ABCD-EFGH",
				"verification_uri": "https://gateway.example/device",
				"expires_in":       600,
				"interval":         1,
			})
		default:
			json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "access-token-value",
				"refresh_token": "refresh-token-value",
				"expires_in":    600,
			})
		}
	}))
	defer srv.Close()
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)
	saveProfile(t, configPath, "default", config.Profile{Endpoint: "gw:443", DeviceAuthURL: srv.URL + "/device/auth", TokenURL: srv.URL + "/token"})

	// Act
	out := execCommand(t, credentialsPath, configPath, "login",
		"--profile", "default",
		"--client-id", "minerva-cli")

	// Assert
	if !strings.Contains(out, "ABCD-EFGH") {
		t.Errorf("output = %q, want it to contain the user_code %q", out, "ABCD-EFGH")
	}
	if !strings.Contains(out, "https://gateway.example/device") {
		t.Errorf("output = %q, want it to contain the verification_uri", out)
	}

	path, _ := credentialsPath()
	store := &auth.Store{Path: path}
	creds, err := store.Load("default")
	if err != nil {
		t.Fatalf("Load(default) after login: %v", err)
	}
	if creds.RefreshToken != "refresh-token-value" {
		t.Errorf("creds.RefreshToken = %q, want %q", creds.RefreshToken, "refresh-token-value")
	}
	if creds.AccessToken != "access-token-value" {
		t.Errorf("creds.AccessToken = %q, want %q", creds.AccessToken, "access-token-value")
	}
}

func TestLogin_ServiceAccountKey_ValidatesAndPersistsCredentials(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "sa-token", "expires_in": 600})
	}))
	defer srv.Close()
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)

	keyFile := filepath.Join(t.TempDir(), "sa-key.json")
	keyData, err := json.Marshal(map[string]string{"client_id": "sa-id", "client_secret": "sa-secret"})
	if err != nil {
		t.Fatalf("marshal key file: %v", err)
	}
	if err := os.WriteFile(keyFile, keyData, 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}

	saveProfile(t, configPath, "ci", config.Profile{Endpoint: "gw:443", TokenURL: srv.URL})

	// Act
	out := execCommand(t, credentialsPath, configPath, "login",
		"--profile", "ci",
		"--service-account-key", keyFile)

	// Assert
	if !strings.Contains(strings.ToLower(out), "ci") {
		t.Errorf("output = %q, want it to mention the profile %q", out, "ci")
	}

	path, _ := credentialsPath()
	store := &auth.Store{Path: path}
	creds, err := store.Load("ci")
	if err != nil {
		t.Fatalf("Load(ci) after login: %v", err)
	}
	if creds.ServiceAccountClientID != "sa-id" {
		t.Errorf("creds.ServiceAccountClientID = %q, want %q", creds.ServiceAccountClientID, "sa-id")
	}
	if creds.ServiceAccountClientSecret != "sa-secret" {
		t.Errorf("creds.ServiceAccountClientSecret = %q, want %q", creds.ServiceAccountClientSecret, "sa-secret")
	}
}

func TestLogin_ServiceAccountKey_InvalidCredentialsFailsWithoutPersisting(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)

	keyFile := filepath.Join(t.TempDir(), "sa-key.json")
	keyData, _ := json.Marshal(map[string]string{"client_id": "sa-id", "client_secret": "wrong"})
	if err := os.WriteFile(keyFile, keyData, 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}

	saveProfile(t, configPath, "ci", config.Profile{Endpoint: "gw:443", TokenURL: srv.URL})

	// Act
	root := authcmd.NewCommand(credentialsPath, configPath)
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"login", "--profile", "ci", "--service-account-key", keyFile})
	err := root.Execute()

	// Assert
	if err == nil {
		t.Fatal("Execute() with invalid service account credentials: want error, got nil")
	}
	path, _ := credentialsPath()
	if _, statErr := os.Stat(path); statErr == nil {
		t.Error("credentials file was created despite validation failure")
	}
}

func TestRevoke_CallsRevocationEndpointThenDeletesLocalCredentials(t *testing.T) {
	// Arrange
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		gotToken = r.Form.Get("token")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)
	path, _ := credentialsPath()
	store := &auth.Store{Path: path}
	if err := store.Save("default", auth.Credentials{RefreshToken: "refresh-token-value"}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Act
	execCommand(t, credentialsPath, configPath, "revoke",
		"--profile", "default",
		"--client-id", "minerva-cli",
		"--revocation-url", srv.URL)

	// Assert
	if gotToken != "refresh-token-value" {
		t.Errorf("revocation request token = %q, want %q", gotToken, "refresh-token-value")
	}
	if _, err := store.Load("default"); err == nil {
		t.Error("Load(default) after revoke: want error (deleted), got nil")
	}
}

func TestRevoke_NoSavedCredentialsSucceedsWithoutCallingRevocationEndpoint(t *testing.T) {
	// Arrange
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)

	// Act
	execCommand(t, credentialsPath, configPath, "revoke",
		"--profile", "default",
		"--client-id", "minerva-cli",
		"--revocation-url", srv.URL)

	// Assert
	if called {
		t.Error("revocation endpoint was called despite no saved credentials for the profile")
	}
}

func TestLogin_DeviceFlow_UsesProfileDeviceAuthURLAndTokenURLWhenFlagsOmitted(t *testing.T) {
	// Arrange
	var gotClientID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/device/auth"):
			r.ParseForm()
			gotClientID = r.Form.Get("client_id")
			json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "device-code-value",
				"user_code":        "ABCD-EFGH",
				"verification_uri": "https://gateway.example/device",
				"expires_in":       600,
				"interval":         1,
			})
		default:
			json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "access-token-value",
				"refresh_token": "refresh-token-value",
				"expires_in":    600,
			})
		}
	}))
	defer srv.Close()
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)
	path, _ := configPath()
	cfgStore := &config.Store{Path: path}
	if err := cfgStore.CreateProfile("default", config.Profile{
		Endpoint:      "gateway.example:443",
		ClientID:      "profile-client-id",
		DeviceAuthURL: srv.URL + "/device/auth",
		TokenURL:      srv.URL + "/token",
	}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	// Act: no --client-id/--device-auth-url/--token-url flags given, so the
	// command must resolve them from the "default" profile in config.yaml.
	out := execCommand(t, credentialsPath, configPath, "login", "--profile", "default")

	// Assert
	if !strings.Contains(out, "ABCD-EFGH") {
		t.Errorf("output = %q, want it to contain the user_code %q", out, "ABCD-EFGH")
	}
	if gotClientID != "profile-client-id" {
		t.Errorf("device auth request client_id = %q, want the profile's client_id %q", gotClientID, "profile-client-id")
	}

	credsPath, _ := credentialsPath()
	store := &auth.Store{Path: credsPath}
	creds, err := store.Load("default")
	if err != nil {
		t.Fatalf("Load(default) after login: %v", err)
	}
	if creds.RefreshToken != "refresh-token-value" {
		t.Errorf("creds.RefreshToken = %q, want %q", creds.RefreshToken, "refresh-token-value")
	}
}

// clientIDFlagDefault returns the --client-id flag's default value on
// name's subcommand of root (design doc 4 章: both login and revoke each
// declare their own --client-id flag with the same default).
func clientIDFlagDefault(t *testing.T, root *cobra.Command, name string) string {
	t.Helper()
	cmd, _, err := root.Find([]string{name})
	if err != nil {
		t.Fatalf("Find(%q): %v", name, err)
	}
	f := cmd.Flags().Lookup("client-id")
	if f == nil {
		t.Fatalf("%s command has no --client-id flag", name)
	}
	return f.DefValue
}

// TestNewCommandWithDefaultClientID_OverridesLoginAndRevokeDefault pins
// minerva-operator's escape hatch (docs/todo/operator-cli-sdk-implementation-todo.md
// Phase 0): a caller-supplied default --client-id, applied to both login and
// revoke, without minerva CLI's own NewCommand call site changing.
func TestNewCommandWithDefaultClientID_OverridesLoginAndRevokeDefault(t *testing.T) {
	// Arrange
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)

	// Act
	root := authcmd.NewCommandWithDefaultClientID(credentialsPath, configPath, "minerva-operator-cli")

	// Assert
	if got := clientIDFlagDefault(t, root, "login"); got != "minerva-operator-cli" {
		t.Errorf("login --client-id default = %q, want %q", got, "minerva-operator-cli")
	}
	if got := clientIDFlagDefault(t, root, "revoke"); got != "minerva-operator-cli" {
		t.Errorf("revoke --client-id default = %q, want %q", got, "minerva-operator-cli")
	}
}

// TestNewCommand_DefaultClientIDIsMinervaCLI pins NewCommand as exactly
// NewCommandWithDefaultClientID(..., "minerva-cli") - not a separately
// maintained implementation that could drift from it.
func TestNewCommand_DefaultClientIDIsMinervaCLI(t *testing.T) {
	// Arrange
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)

	// Act
	root := authcmd.NewCommand(credentialsPath, configPath)

	// Assert
	if got := clientIDFlagDefault(t, root, "login"); got != "minerva-cli" {
		t.Errorf("login --client-id default = %q, want %q", got, "minerva-cli")
	}
	if got := clientIDFlagDefault(t, root, "revoke"); got != "minerva-cli" {
		t.Errorf("revoke --client-id default = %q, want %q", got, "minerva-cli")
	}
}

func saveProfile(t *testing.T, configPath func() (string, error), name string, p config.Profile) {
	t.Helper()
	path, _ := configPath()
	if err := (&config.Store{Path: path}).CreateProfile(name, p); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
}

func TestLogin_FailsWithHintWhenProfileHasNoLoginURLs(t *testing.T) {
	credentialsPath := tempCredentialsPath(t)
	configPath := tempConfigPath(t)
	root := authcmd.NewCommand(credentialsPath, configPath)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"login", "--profile", "default"})

	err := root.Execute()

	if err == nil || !strings.Contains(err.Error(), "--url") {
		t.Fatalf("err = %v, want a hint to use config profiles create --url", err)
	}
}

func deviceFlowServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/device/auth") {
			json.NewEncoder(w).Encode(map[string]any{
				"device_code": "d", "user_code": "ABCD-EFGH",
				"verification_uri": "https://gateway.example/device", "expires_in": 600, "interval": 1,
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "refresh_token": "r", "expires_in": 600})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func loadProfile(t *testing.T, configPath func() (string, error), name string) config.Profile {
	t.Helper()
	path, _ := configPath()
	cfg, err := (&config.Store{Path: path}).Load()
	if err != nil {
		t.Fatalf("Load config: %v", err)
	}
	return cfg.Profiles[name]
}

func TestLogin_ProjectAndEnvironmentFlags_SaveTheDefaultScopeOfTheProfile(t *testing.T) {
	// Arrange
	srv := deviceFlowServer(t)
	configPath := tempConfigPath(t)
	path, _ := configPath()
	if err := (&config.Store{Path: path}).CreateProfile("default", config.Profile{
		DeviceAuthURL: srv.URL + "/device/auth", TokenURL: srv.URL + "/token",
	}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	// Act
	out := execCommand(t, tempCredentialsPath(t), configPath, "login", "--project", "my-project", "--environment", "prod")

	// Assert
	p := loadProfile(t, configPath, "default")
	if p.Project != "my-project" || p.Environment != "prod" {
		t.Errorf("scope = %q/%q, want my-project/prod", p.Project, p.Environment)
	}
	if !strings.Contains(out, "my-project") {
		t.Errorf("output = %q, want it to report the default scope", out)
	}
}

func TestLogin_WithoutScopeFlags_KeepsTheExistingDefaultScope(t *testing.T) {
	// Arrange
	srv := deviceFlowServer(t)
	configPath := tempConfigPath(t)
	path, _ := configPath()
	if err := (&config.Store{Path: path}).CreateProfile("default", config.Profile{
		DeviceAuthURL: srv.URL + "/device/auth", TokenURL: srv.URL + "/token",
		Project: "kept", Environment: "dev",
	}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	// Act
	execCommand(t, tempCredentialsPath(t), configPath, "login")

	// Assert
	p := loadProfile(t, configPath, "default")
	if p.Project != "kept" || p.Environment != "dev" {
		t.Errorf("scope = %q/%q, want kept/dev", p.Project, p.Environment)
	}
}
