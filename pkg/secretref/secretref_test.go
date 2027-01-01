package secretref

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolve_EnvScheme(t *testing.T) {
	// Arrange
	t.Setenv("SECRETREF_TEST_VALUE", "s3cr3t")
	r := NewResolver()

	// Act
	got, err := r.Resolve(context.Background(), "env:SECRETREF_TEST_VALUE")

	// Assert
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != "s3cr3t" {
		t.Fatalf("got %q, want s3cr3t", got)
	}
}

func TestResolve_FileSchemeTrimsTrailingNewline(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewResolver()

	// Act
	got, err := r.Resolve(context.Background(), "file:"+path)

	// Assert
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != "from-file" {
		t.Fatalf("got %q, want from-file", got)
	}
}

func TestResolve_FailsWhenValueMissingOrEmpty(t *testing.T) {
	t.Setenv("SECRETREF_EMPTY", "")
	emptyFile := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(emptyFile, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewResolver()

	for _, ref := range []string{
		"env:SECRETREF_UNSET_NEVER",
		"env:SECRETREF_EMPTY",
		"file:/nonexistent/secretref/path",
		"file:" + emptyFile,
	} {
		if _, err := r.Resolve(context.Background(), ref); err == nil {
			t.Errorf("Resolve(%q): want error, got nil", ref)
		}
	}
}

func TestResolve_RejectsMalformedAndUnknownScheme(t *testing.T) {
	r := NewResolver()

	for _, ref := range []string{"", "plain-value", "kms:projects/x", "env:", "file:"} {
		if _, err := r.Resolve(context.Background(), ref); err == nil {
			t.Errorf("Resolve(%q): want error, got nil", ref)
		}
	}
}

func TestResolve_ErrorDoesNotLeakSecretValue(t *testing.T) {
	// A bare secret passed by mistake (no scheme) must not be echoed back.
	r := NewResolver()

	_, err := r.Resolve(context.Background(), "hunter2-actual-secret")

	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("error leaks the value: %v", err)
	}
}

func TestRegister_AddsCustomScheme(t *testing.T) {
	r := NewResolver()
	r.Register("kms", func(_ context.Context, ref string) (string, error) { return "unwrapped:" + ref, nil })

	got, err := r.Resolve(context.Background(), "kms:key/1")

	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != "unwrapped:key/1" {
		t.Fatalf("got %q", got)
	}
}
