package clustervalues

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What `clusters remove` asks of the values directory.

func withoutJoining(in PlatformInput) PlatformInput {
	in.JoiningID, in.JoiningArch, in.JoiningIssuer = "", "", ""
	return in
}

func TestRenderPlatform_WithNoClusterJoiningRendersTheRegisteredOnes(t *testing.T) {
	// Arrange: w3 is taken out of the inventory, as when it is removed.
	in := withoutJoining(platformInput(t, false))
	delete(in.Inventory.Clusters, "w3")

	wiring := mustRenderPlatform(t, in)

	clusters, _ := registeredBy(t, wiring)
	if len(clusters) != 2 || clusters["w2"] == nil || clusters["default"] == nil {
		t.Errorf("clusters = %v, want default and w2", clusters)
	}
	if _, ok := wiring.Kubeconfigs["w3.kubeconfig"]; ok || len(wiring.Kubeconfigs) != 1 {
		t.Errorf("kubeconfigs = %d, want w2's alone", len(wiring.Kubeconfigs))
	}
	if strings.Contains(string(wiring.Files["project-admin"]), "w3") {
		t.Errorf("project-admin = %s", wiring.Files["project-admin"])
	}
}

func TestRenderPlatform_RefusesAHalfDescribedJoiningCluster(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(*PlatformInput)
		want   string
	}{
		"no id":     {func(in *PlatformInput) { in.JoiningID = "" }, "joining id"},
		"no arch":   {func(in *PlatformInput) { in.JoiningArch = "" }, "joining arch"},
		"no issuer": {func(in *PlatformInput) { in.JoiningIssuer = "" }, "joining issuer"},
	} {
		t.Run(name, func(t *testing.T) {
			in := platformInput(t, false)
			tt.change(&in)

			_, err := RenderPlatform(in)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestFindConnection(t *testing.T) {
	dir := t.TempDir()
	if _, found, err := FindConnection(dir, "w3"); found || err != nil {
		t.Errorf("without a file: found = %v, err = %v", found, err)
	}

	want := connection(t, "w3")
	if err := WriteConnection(dir, "w3", want); err != nil {
		t.Fatal(err)
	}
	got, found, err := FindConnection(dir, "w3")
	if !found || err != nil || got.APIServerURL != want.APIServerURL {
		t.Errorf("found = %v, err = %v, got %q", found, err, got.APIServerURL)
	}

	if err := os.WriteFile(filepath.Join(dir, "w3", "connection.yaml"), []byte("nonsense: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FindConnection(dir, "w3"); err == nil {
		t.Error("an unreadable file is not a missing one")
	}
}

func TestRemoveJoinFiles_KeepsWhatTheOperatorWrites(t *testing.T) {
	dir := t.TempDir()
	if err := WriteConnection(dir, "w3", connection(t, "w3")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"generated/traefik.yaml", "values/traefik.yaml", "bootstrap/orchestrator.yaml"} {
		path := filepath.Join(dir, "w3", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("a: b\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Twice: a run that stopped is run again.
	for range 2 {
		if err := RemoveJoinFiles(dir, "w3"); err != nil {
			t.Fatalf("RemoveJoinFiles: %v", err)
		}
	}

	for name, kept := range map[string]bool{
		"connection.yaml": false, "generated": false, "values/traefik.yaml": true, "bootstrap/orchestrator.yaml": true,
	} {
		_, err := os.Stat(filepath.Join(dir, "w3", filepath.FromSlash(name)))
		if (err == nil) != kept {
			t.Errorf("%s: %v, want kept = %v", name, err, kept)
		}
	}
	if err := RemoveJoinFiles(dir, "../elsewhere"); err == nil {
		t.Error("an id that is not one must be refused")
	}
}
