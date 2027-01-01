package kubeclient

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewFromKubeconfigKeepsTokenFileForRotation(t *testing.T) {
	// Arrange: a kubeconfig that points at a projected ServiceAccount token file.
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte("t1"), 0o600); err != nil {
		t.Fatal(err)
	}
	kubeconfig := filepath.Join(dir, "kubeconfig")
	body := "apiVersion: v1\nkind: Config\ncurrent-context: c\n" +
		"clusters:\n- name: c\n  cluster: {server: \"https://127.0.0.1:1\"}\n" +
		"users:\n- name: u\n  user: {tokenFile: " + tokenPath + "}\n" +
		"contexts:\n- name: c\n  context: {cluster: c, user: u}\n"
	if err := os.WriteFile(kubeconfig, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	cfg, err := restConfigFromKubeconfig(kubeconfig)

	// Assert: the file reference survives, so client-go re-reads the token as
	// it is rotated instead of pinning the value read at startup.
	if err != nil {
		t.Fatalf("restConfigFromKubeconfig: %v", err)
	}
	if cfg.BearerTokenFile != tokenPath {
		t.Fatalf("BearerTokenFile = %q, want %q", cfg.BearerTokenFile, tokenPath)
	}
}
