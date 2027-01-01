package auth_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lon9/minerva/sdk/go/auth"
)

func TestStore_SaveThenLoad_RoundTripsCredentials(t *testing.T) {
	// Arrange
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	expiry := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := auth.Credentials{
		RefreshToken: "refresh-token-value",
		AccessToken:  "access-token-value",
		Expiry:       expiry,
	}

	// Act
	if err := store.Save("default", want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load("default")

	// Assert
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != want {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestStore_Save_CreatesFileWithOwnerOnlyPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions don't apply on windows")
	}

	// Arrange
	path := filepath.Join(t.TempDir(), "credentials.json")
	store := &auth.Store{Path: path}

	// Act
	if err := store.Save("default", auth.Credentials{RefreshToken: "x"}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Assert
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat credentials file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("credentials file permissions = %o, want %o", perm, 0o600)
	}
}

func TestStore_Save_PreservesOtherProfiles(t *testing.T) {
	// Arrange
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("work", auth.Credentials{RefreshToken: "work-token"}); err != nil {
		t.Fatalf("Save(work): %v", err)
	}

	// Act
	if err := store.Save("home", auth.Credentials{RefreshToken: "home-token"}); err != nil {
		t.Fatalf("Save(home): %v", err)
	}

	// Assert
	work, err := store.Load("work")
	if err != nil {
		t.Fatalf("Load(work): %v", err)
	}
	if work.RefreshToken != "work-token" {
		t.Errorf("Load(work).RefreshToken = %q, want %q (overwritten by saving a different profile)", work.RefreshToken, "work-token")
	}
	home, err := store.Load("home")
	if err != nil {
		t.Fatalf("Load(home): %v", err)
	}
	if home.RefreshToken != "home-token" {
		t.Errorf("Load(home).RefreshToken = %q, want %q", home.RefreshToken, "home-token")
	}
}

func TestStore_Load_MissingFileReturnsNotExistError(t *testing.T) {
	// Arrange
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "does-not-exist.json")}

	// Act
	_, err := store.Load("default")

	// Assert
	if err == nil {
		t.Fatal("Load() on a missing file: want error, got nil")
	}
}

func TestStore_Load_UnknownProfileReturnsError(t *testing.T) {
	// Arrange
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("default", auth.Credentials{RefreshToken: "x"}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Act
	_, err := store.Load("no-such-profile")

	// Assert
	if err == nil {
		t.Fatal("Load() of an unknown profile: want error, got nil")
	}
}

func TestStore_Delete_RemovesOnlyTheNamedProfile(t *testing.T) {
	// Arrange
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "credentials.json")}
	if err := store.Save("work", auth.Credentials{RefreshToken: "work-token"}); err != nil {
		t.Fatalf("Save(work): %v", err)
	}
	if err := store.Save("home", auth.Credentials{RefreshToken: "home-token"}); err != nil {
		t.Fatalf("Save(home): %v", err)
	}

	// Act
	if err := store.Delete("work"); err != nil {
		t.Fatalf("Delete(work): %v", err)
	}

	// Assert
	if _, err := store.Load("work"); err == nil {
		t.Error("Load(work) after Delete(work): want error, got nil")
	}
	if _, err := store.Load("home"); err != nil {
		t.Errorf("Load(home) after Delete(work): unexpected error %v", err)
	}
}

func TestDefaultCredentialsPath_ReturnsPathUnderMinervaConfigDir(t *testing.T) {
	// Act
	path, err := auth.DefaultCredentialsPath()

	// Assert
	if err != nil {
		t.Fatalf("DefaultCredentialsPath: %v", err)
	}
	if got := filepath.Base(path); got != "credentials.json" {
		t.Errorf("DefaultCredentialsPath() base = %q, want %q", got, "credentials.json")
	}
	if got := filepath.Base(filepath.Dir(path)); got != "minerva" {
		t.Errorf("DefaultCredentialsPath() parent dir = %q, want %q", got, "minerva")
	}
}
