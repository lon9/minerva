package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lon9/minerva/cli/pkg/config"
)

func TestStore_Load_MissingFileReturnsNotExistError(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}

	// Act
	_, err := store.Load()

	// Assert
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load() error = %v, want wrapped os.ErrNotExist", err)
	}
}

func TestStore_CreateProfile_FirstProfileBecomesDefault(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}

	// Act
	err := store.CreateProfile("default", config.Profile{Endpoint: "gateway.example.com:443"})

	// Assert
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultProfile != "default" {
		t.Errorf("DefaultProfile = %q, want %q", cfg.DefaultProfile, "default")
	}
	if got := cfg.Profiles["default"].Endpoint; got != "gateway.example.com:443" {
		t.Errorf("Profiles[default].Endpoint = %q, want %q", got, "gateway.example.com:443")
	}
}

func TestStore_CreateProfile_SecondProfileDoesNotChangeDefault(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}
	if err := store.CreateProfile("default", config.Profile{Endpoint: "a.example.com:443"}); err != nil {
		t.Fatalf("CreateProfile(default): %v", err)
	}

	// Act
	err := store.CreateProfile("staging", config.Profile{Endpoint: "b.example.com:443"})

	// Assert
	if err != nil {
		t.Fatalf("CreateProfile(staging): %v", err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultProfile != "default" {
		t.Errorf("DefaultProfile = %q, want %q (unchanged)", cfg.DefaultProfile, "default")
	}
	if len(cfg.Profiles) != 2 {
		t.Errorf("len(Profiles) = %d, want 2", len(cfg.Profiles))
	}
}

func TestStore_CreateProfile_OverwritesExistingProfileOfSameName(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}
	if err := store.CreateProfile("default", config.Profile{Endpoint: "old.example.com:443"}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	// Act
	err := store.CreateProfile("default", config.Profile{Endpoint: "new.example.com:443"})

	// Assert
	if err != nil {
		t.Fatalf("CreateProfile (overwrite): %v", err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Profiles["default"].Endpoint; got != "new.example.com:443" {
		t.Errorf("Profiles[default].Endpoint = %q, want %q", got, "new.example.com:443")
	}
}

func TestStore_UseProfile_SwitchesDefaultProfile(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}
	if err := store.CreateProfile("default", config.Profile{Endpoint: "a.example.com:443"}); err != nil {
		t.Fatalf("CreateProfile(default): %v", err)
	}
	if err := store.CreateProfile("staging", config.Profile{Endpoint: "b.example.com:443"}); err != nil {
		t.Fatalf("CreateProfile(staging): %v", err)
	}

	// Act
	err := store.UseProfile("staging")

	// Assert
	if err != nil {
		t.Fatalf("UseProfile: %v", err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultProfile != "staging" {
		t.Errorf("DefaultProfile = %q, want %q", cfg.DefaultProfile, "staging")
	}
}

func TestStore_UseProfile_UnknownProfileReturnsError(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}
	if err := store.CreateProfile("default", config.Profile{Endpoint: "a.example.com:443"}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	// Act
	err := store.UseProfile("no-such-profile")

	// Assert
	if err == nil {
		t.Fatal("UseProfile(no-such-profile): want error, got nil")
	}
}

func TestStore_ListProfiles_EmptyWhenNoConfigFileExists(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}

	// Act
	cfg, err := store.ListProfiles()

	// Assert
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(cfg.Profiles) != 0 {
		t.Errorf("len(Profiles) = %d, want 0", len(cfg.Profiles))
	}
}

func TestStore_Load_MalformedYAMLReturnsError(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("default_profile: [this is not valid: yaml"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	store := &config.Store{Path: path}

	// Act
	_, err := store.Load()

	// Assert
	if err == nil {
		t.Fatal("Load() with malformed YAML: want error, got nil")
	}
}

func TestStore_Save_ParentPathNotADirectoryReturnsError(t *testing.T) {
	// Arrange
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	store := &config.Store{Path: filepath.Join(blocker, "config.yaml")}

	// Act
	err := store.Save(config.Config{DefaultProfile: "default"})

	// Assert
	if err == nil {
		t.Fatal("Save() with a file blocking the parent directory: want error, got nil")
	}
}

func TestDefaultConfigPath_EndsInMinervaConfigYAML(t *testing.T) {
	// Act
	path, err := config.DefaultConfigPath()

	// Assert
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	want := filepath.Join("minerva", "config.yaml")
	if filepath.Base(filepath.Dir(path))+string(filepath.Separator)+filepath.Base(path) != want {
		t.Errorf("DefaultConfigPath() = %q, want it to end in %q", path, want)
	}
}

// TestDefaultConfigPathIn_UsesGivenDirName pins the escape hatch
// docs/todo/operator-cli-sdk-implementation-todo.md Phase 0 needs:
// minerva-operator wants its own config dir ("minerva-operator", separate
// from the tenant CLI's "minerva") without minerva CLI's own
// DefaultConfigPath()/call sites changing at all.
func TestDefaultConfigPathIn_UsesGivenDirName(t *testing.T) {
	// Act
	path, err := config.DefaultConfigPathIn("minerva-operator")

	// Assert
	if err != nil {
		t.Fatalf("DefaultConfigPathIn: %v", err)
	}
	want := filepath.Join("minerva-operator", "config.yaml")
	if filepath.Base(filepath.Dir(path))+string(filepath.Separator)+filepath.Base(path) != want {
		t.Errorf("DefaultConfigPathIn(%q) = %q, want it to end in %q", "minerva-operator", path, want)
	}
}

// TestDefaultConfigPath_IsDefaultConfigPathInWithMinerva pins
// DefaultConfigPath as exactly DefaultConfigPathIn("minerva") - not a
// separately maintained implementation that could drift from it.
func TestDefaultConfigPath_IsDefaultConfigPathInWithMinerva(t *testing.T) {
	// Act
	got, gotErr := config.DefaultConfigPath()
	want, wantErr := config.DefaultConfigPathIn("minerva")

	// Assert
	if gotErr != nil || wantErr != nil {
		t.Fatalf("DefaultConfigPath: %v, DefaultConfigPathIn(minerva): %v", gotErr, wantErr)
	}
	if got != want {
		t.Errorf("DefaultConfigPath() = %q, want %q (DefaultConfigPathIn(\"minerva\"))", got, want)
	}
}

func TestStore_SetScope_StoresDefaultsOnTheNamedProfileAndKeepsUnsetOnes(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}
	if err := store.CreateProfile("dev", config.Profile{Endpoint: "gw:443"}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	project, environment := "shop", "staging"

	// Act
	err1 := store.SetScope("dev", &project, &environment)
	newEnv := "prod"
	err2 := store.SetScope("dev", nil, &newEnv)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("SetScope: %v / %v", err1, err2)
	}
	cfg, _ := store.Load()
	got := cfg.Profiles["dev"]
	if got.Project != "shop" || got.Environment != "prod" || got.Endpoint != "gw:443" {
		t.Errorf("profile = %+v, want project kept, environment replaced, endpoint kept", got)
	}
}

func TestStore_SetScope_UnknownProfileFails(t *testing.T) {
	// Arrange
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.yaml")}
	_ = store.CreateProfile("dev", config.Profile{Endpoint: "gw:443"})
	p := "shop"

	// Act
	err := store.SetScope("nope", &p, nil)

	// Assert
	if err == nil {
		t.Fatal("SetScope on an unknown profile succeeded")
	}
}
