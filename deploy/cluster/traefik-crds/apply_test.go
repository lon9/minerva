// Package traefikcrds pins deploy/cluster/traefik-crds/apply.sh: the step that brings a cluster's
// Traefik CRDs to the ones of the vendored Traefik chart. Helm installs a chart's crds/ on the first
// install only and never upgrades them, so a chart bump leaves the old CRDs behind without it.
package traefikcrds

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// chartArchive writes a minimal Traefik chart archive holding the given crds/ files.
func chartArchive(t *testing.T, dir string, crds map[string]string) string {
	t.Helper()
	path := filepath.Join(dir, "traefik-9.9.9.tgz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, body := range crds {
		hdr := &tar.Header{Name: "traefik/crds/" + name, Mode: 0o644, Size: int64(len(body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// run executes apply.sh against a fake kubectl that records its arguments and the names of the
// files it was asked to apply. It returns the recorded calls, the output and the exit error.
func run(t *testing.T, archive string, env ...string) (calls []string, out string, err error) {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "kubectl.log")
	fake := "#!/usr/bin/env bash\n" +
		"echo \"$*\" >> " + log + "\n" +
		"while [ $# -gt 0 ]; do\n" +
		"  if [ \"$1\" = -f ]; then echo \"file $(basename \"$2\")\" >> " + log + "; fi\n" +
		"  shift\n" +
		"done\n"
	if werr := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(fake), 0o755); werr != nil {
		t.Fatal(werr)
	}
	cmd := exec.Command("bash", "apply.sh", archive)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	cmd.Env = append(cmd.Env, env...)
	b, err := cmd.CombinedOutput()
	raw, _ := os.ReadFile(log)
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l != "" {
			calls = append(calls, l)
		}
	}
	return calls, string(b), err
}

func appliedFiles(calls []string) []string {
	var files []string
	for _, c := range calls {
		if name, ok := strings.CutPrefix(c, "file "); ok {
			files = append(files, name)
		}
	}
	sort.Strings(files)
	return files
}

func TestApply_AppliesTheTraefikIoCRDsAndNotTheHubOnes(t *testing.T) {
	// Arrange
	archive := chartArchive(t, t.TempDir(), map[string]string{
		"traefik.io_middlewares.yaml":   "kind: CustomResourceDefinition\n",
		"traefik.io_ingressroutes.yaml": "kind: CustomResourceDefinition\n",
		"hub.traefik.io_apis.yaml":      "kind: CustomResourceDefinition\n",
	})

	// Act
	calls, out, err := run(t, archive)

	// Assert
	if err != nil {
		t.Fatalf("apply.sh: %v\n%s", err, out)
	}
	got := strings.Join(appliedFiles(calls), ",")
	if want := "traefik.io_ingressroutes.yaml,traefik.io_middlewares.yaml"; got != want {
		t.Errorf("applied files = %q, want %q (Traefik Hub's CRDs stay out: nothing here runs Hub)", got, want)
	}
}

func TestApply_AppliesServerSideWithItsOwnFieldManager(t *testing.T) {
	// Arrange
	archive := chartArchive(t, t.TempDir(), map[string]string{"traefik.io_middlewares.yaml": "kind: CustomResourceDefinition\n"})

	// Act
	calls, out, err := run(t, archive)

	// Assert
	if err != nil {
		t.Fatalf("apply.sh: %v\n%s", err, out)
	}
	apply := calls[0]
	// Server-side, because the CRDs are too large for the last-applied annotation of a client-side apply.
	for _, want := range []string{"apply", "--server-side", "--force-conflicts", "--field-manager=minerva-traefik-crds"} {
		if !strings.Contains(apply, want) {
			t.Errorf("kubectl call %q lacks %q", apply, want)
		}
	}
}

func TestApply_DryRunTouchesNothingOnTheServer(t *testing.T) {
	// Arrange
	archive := chartArchive(t, t.TempDir(), map[string]string{"traefik.io_middlewares.yaml": "kind: CustomResourceDefinition\n"})

	// Act
	calls, out, err := run(t, archive, "DRY_RUN=1")

	// Assert
	if err != nil {
		t.Fatalf("apply.sh: %v\n%s", err, out)
	}
	if !strings.Contains(calls[0], "--dry-run=server") {
		t.Errorf("kubectl call %q is not a server dry run", calls[0])
	}
}

func TestApply_FailsWhenTheArchiveHoldsNoTraefikCRDs(t *testing.T) {
	// Arrange: a chart archive without crds/traefik.io_*.yaml must not read as "nothing to update"
	archive := chartArchive(t, t.TempDir(), map[string]string{"hub.traefik.io_apis.yaml": "kind: CustomResourceDefinition\n"})

	// Act
	calls, out, err := run(t, archive)

	// Assert
	if err == nil {
		t.Fatalf("apply.sh succeeded on an archive with no traefik.io CRDs\n%s", out)
	}
	if len(calls) != 0 {
		t.Errorf("kubectl was called anyway: %v", calls)
	}
}

func TestApply_FailsWhenTheArchiveIsMissing(t *testing.T) {
	// Act
	_, out, err := run(t, filepath.Join(t.TempDir(), "missing.tgz"))

	// Assert
	if err == nil {
		t.Fatalf("apply.sh succeeded without an archive\n%s", out)
	}
}
