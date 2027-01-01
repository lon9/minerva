package configcmd_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/cli/pkg/configcmd"
	"github.com/spf13/cobra"
)

// discoveryServer serves IAM Admin's /iam/device/config with the given
// gateway endpoints and returns its URL.
func discoveryServer(t *testing.T, endpoint, operatorEndpoint string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/iam/device/config" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{
			"client_id":                     "minerva-cli",
			"device_authorization_endpoint": "https://hydra.example/oauth2/device/auth",
			"token_endpoint":                "https://hydra.example/oauth2/token",
			"endpoint":                      endpoint,
			"operator_endpoint":             operatorEndpoint,
		})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func tempConfigPath(t *testing.T) func() (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	return func() (string, error) { return path, nil }
}

func execCommand(t *testing.T, configPath func() (string, error), args ...string) string {
	t.Helper()
	root := configcmd.NewCommand(configPath)
	cmdutil.AddGlobalFlags(root)
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(%v): %v\noutput:\n%s", args, err, buf.String())
	}
	return buf.String()
}

func TestProfilesCreate_PersistsProfileAndReportsDefault(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)

	// Act
	out := execCommand(t, configPath, "profiles", "create", "default", "--url="+discoveryServer(t, "gateway.example.com:443", ""))

	// Assert
	if !strings.Contains(out, "default") {
		t.Errorf("output = %q, want it to mention the profile name", out)
	}
	path, _ := configPath()
	store := &config.Store{Path: path}
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Profiles["default"].Endpoint; got != "gateway.example.com:443" {
		t.Errorf("Profiles[default].Endpoint = %q, want %q", got, "gateway.example.com:443")
	}
	if cfg.DefaultProfile != "default" {
		t.Errorf("DefaultProfile = %q, want %q", cfg.DefaultProfile, "default")
	}
}

func TestProfilesCreate_RequiresURLFlag(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)
	root := configcmd.NewCommand(configPath)
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"profiles", "create", "default"})

	// Act
	err := root.Execute()

	// Assert
	if err == nil {
		t.Fatal("Execute() without --url: want error, got nil")
	}
}

func TestProfilesList_ShowsCreatedProfilesAndMarksDefault(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)
	execCommand(t, configPath, "profiles", "create", "default", "--url="+discoveryServer(t, "a.example.com:443", ""))
	execCommand(t, configPath, "profiles", "create", "staging", "--url="+discoveryServer(t, "b.example.com:443", ""))

	// Act
	out := execCommand(t, configPath, "profiles", "list")

	// Assert
	if !strings.Contains(out, "default") || !strings.Contains(out, "a.example.com:443") {
		t.Errorf("output = %q, want it to list the default profile", out)
	}
	if !strings.Contains(out, "staging") || !strings.Contains(out, "b.example.com:443") {
		t.Errorf("output = %q, want it to list the staging profile", out)
	}
}

func TestProfilesList_EmptyWhenNoProfilesConfigured(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)

	// Act
	out := execCommand(t, configPath, "profiles", "list")

	// Assert
	if strings.TrimSpace(out) == "" {
		t.Error("output is empty, want at least a header or an explanatory message")
	}
}

func TestProfilesUse_SwitchesDefaultProfile(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)
	execCommand(t, configPath, "profiles", "create", "default", "--url="+discoveryServer(t, "a.example.com:443", ""))
	execCommand(t, configPath, "profiles", "create", "staging", "--url="+discoveryServer(t, "b.example.com:443", ""))

	// Act
	execCommand(t, configPath, "profiles", "use", "staging")

	// Assert
	path, _ := configPath()
	cfg, err := (&config.Store{Path: path}).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultProfile != "staging" {
		t.Errorf("DefaultProfile = %q, want %q", cfg.DefaultProfile, "staging")
	}
}

func TestProfilesUse_UnknownProfileFails(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)
	execCommand(t, configPath, "profiles", "create", "default", "--url="+discoveryServer(t, "a.example.com:443", ""))
	root := configcmd.NewCommand(configPath)
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"profiles", "use", "no-such-profile"})

	// Act
	err := root.Execute()

	// Assert
	if err == nil {
		t.Fatal("Execute(profiles use no-such-profile): want error, got nil")
	}
}

func TestProfilesCreate_SavesDiscoveredSettings(t *testing.T) {
	configPath := tempConfigPath(t)

	execCommand(t, configPath, "profiles", "create", "default", "--url="+discoveryServer(t, "gw:443", "op:443"))

	path, _ := configPath()
	cfg, _ := (&config.Store{Path: path}).Load()
	p := cfg.Profiles["default"]
	if p.ClientID != "minerva-cli" || p.DeviceAuthURL != "https://hydra.example/oauth2/device/auth" || p.TokenURL != "https://hydra.example/oauth2/token" || p.Endpoint != "gw:443" {
		t.Errorf("profile = %+v", p)
	}
}

func TestOperatorProfilesCreate_UsesOperatorEndpoint(t *testing.T) {
	configPath := tempConfigPath(t)
	root := configcmd.NewOperatorCommand(configPath)
	root.SetOut(&bytes.Buffer{})
	root.SetArgs([]string{"profiles", "create", "default", "--url=" + discoveryServer(t, "gw:443", "op:443")})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	path, _ := configPath()
	cfg, _ := (&config.Store{Path: path}).Load()
	if got := cfg.Profiles["default"].Endpoint; got != "op:443" {
		t.Errorf("Endpoint = %q, want op:443", got)
	}
}

func TestProfilesCreate_FailsWhenNoGatewayPublishedAndNoOverride(t *testing.T) {
	configPath := tempConfigPath(t)
	root := configcmd.NewCommand(configPath)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"profiles", "create", "default", "--url=" + discoveryServer(t, "", "")})

	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "--endpoint") {
		t.Fatalf("err = %v, want a hint about --endpoint", err)
	}
}

func TestProfilesCreate_ReportsUnreachableDiscovery(t *testing.T) {
	configPath := tempConfigPath(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	root := configcmd.NewCommand(configPath)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"profiles", "create", "default", "--url=" + srv.URL})

	err := root.Execute()

	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err = %v, want HTTP 404 mentioned", err)
	}
}

// set-scope without a profile argument must follow the global --profile flag,
// not silently write to config.yaml's default_profile.
func TestProfilesSetScope_FollowsGlobalProfileFlag(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)
	url := discoveryServer(t, "gw:443", "")
	execCommand(t, configPath, "profiles", "create", "default", "--url="+url)
	execCommand(t, configPath, "profiles", "create", "staging", "--url="+url)
	root := &cobra.Command{Use: "minerva", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("profile", "", "")
	root.AddCommand(configcmd.NewCommand(configPath))
	root.SetOut(&bytes.Buffer{})
	root.SetArgs([]string{"--profile", "staging", "config", "profiles", "set-scope", "--project", "my-project"})

	// Act
	err := root.Execute()

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	path, _ := configPath()
	cfg, _ := (&config.Store{Path: path}).Load()
	if got := cfg.Profiles["staging"].Project; got != "my-project" {
		t.Errorf("staging.Project = %q, want my-project", got)
	}
	if got := cfg.Profiles["default"].Project; got != "" {
		t.Errorf("default.Project = %q, want it untouched", got)
	}
}

func TestProfiles_PrintAProfileAsADocument(t *testing.T) {
	// Arrange
	configPath := tempConfigPath(t)
	execCommand(t, configPath, "profiles", "create", "default", "--url="+discoveryServer(t, "a.example.com:443", ""))

	// Act
	doc := clitest.Document(t, execCommand(t, configPath, "profiles", "use", "default", "-o", "json"))

	// Assert
	if doc["name"] != "default" || doc["endpoint"] != "a.example.com:443" || doc["default"] != true {
		t.Errorf("document = %v", doc)
	}
}
