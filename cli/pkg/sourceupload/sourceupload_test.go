package sourceupload_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/sourceupload"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func unpack(t *testing.T, data []byte) map[string]string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return got
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			got[h.Name] = string(content)
		}
	}
}

func TestPackLeavesOutRepositoryDataDependenciesAndEnvFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"main.js": "m", "lib/a.js": "a", "envoy.js": "e",
		".git/config": "g", "node_modules/x/i.js": "n", ".env": "SECRET=1", "lib/.env.local": "SECRET=2",
	})

	data, err := sourceupload.Pack(dir)

	if err != nil {
		t.Fatal(err)
	}
	want := []string{"envoy.js", "lib/a.js", "main.js"}
	if got := slices.Sorted(maps.Keys(unpack(t, data))); !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

// Following a link could upload a file from outside the directory.
func TestPackRefusesSymlinks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"main.js": "m"})
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}

	_, err := sourceupload.Pack(dir)

	if err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatalf("err = %v", err)
	}
}

func TestPackRefusesAnEmptyDirectory(t *testing.T) {
	if _, err := sourceupload.Pack(t.TempDir()); err == nil {
		t.Fatal("no error")
	}
}

type fakeCreator struct {
	url string
	got *buildv1.CreateSourceUploadRequest
}

func (f *fakeCreator) CreateSourceUpload(_ context.Context, req *buildv1.CreateSourceUploadRequest) (*buildv1.SourceUpload, error) {
	f.got = req
	return &buildv1.SourceUpload{TarballObjectRef: "ref-1", UploadUrl: f.url}, nil
}

func TestUploadDeclaresWhatItPuts(t *testing.T) {
	var body []byte
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		authorization = r.Header.Get("Authorization")
	}))
	defer server.Close()
	dir := t.TempDir()
	write(t, dir, map[string]string{"main.js": "m"})
	creator := &fakeCreator{url: server.URL + "/put?sig=s"}

	ref, err := sourceupload.Upload(context.Background(), creator, "p1", dir)

	if err != nil || ref != "ref-1" {
		t.Fatalf("ref=%q err=%v", ref, err)
	}
	sum := sha256.Sum256(body)
	if creator.got.GetProjectId() != "p1" || creator.got.GetSizeBytes() != int64(len(body)) || creator.got.GetSha256() != hex.EncodeToString(sum[:]) {
		t.Errorf("declared %v, put %d bytes", creator.got, len(body))
	}
	if authorization != "" || unpack(t, body)["main.js"] != "m" {
		t.Errorf("authorization=%q", authorization)
	}
}

// The URL is a credential: a failed upload must not print it.
func TestUploadFailuresDoNotRevealTheURL(t *testing.T) {
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "SignatureDoesNotMatch", http.StatusForbidden)
	}))
	defer refused.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	dir := t.TempDir()
	write(t, dir, map[string]string{"main.js": "m"})

	for _, url := range []string{refused.URL + "/put?sig=very-secret", gone.URL + "/put?sig=very-secret"} {
		_, err := sourceupload.Upload(context.Background(), &fakeCreator{url: url}, "p1", dir)

		if err == nil || strings.Contains(err.Error(), "very-secret") {
			t.Errorf("err = %v", err)
		}
	}
}
