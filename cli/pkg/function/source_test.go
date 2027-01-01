package function_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

// sourceServer records DeployFunction and answers GetFunctionSource.
type sourceServer struct {
	functionv1.UnimplementedFunctionServiceServer

	deployed *functionv1.DeployFunctionRequest
	asked    *functionv1.GetFunctionSourceRequest
	source   *functionv1.GetFunctionSourceResponse
	err      error
}

func (s *sourceServer) DeployFunction(_ context.Context, r *functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error) {
	s.deployed = r
	return &functionv1.DeployFunctionResponse{BuildId: "b-1"}, nil
}

func (s *sourceServer) GetFunctionSource(_ context.Context, r *functionv1.GetFunctionSourceRequest) (*functionv1.GetFunctionSourceResponse, error) {
	s.asked = r
	return s.source, s.err
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	return dir
}

func deployFromDir(t *testing.T, dir string, extra ...string) (*sourceServer, error) {
	t.Helper()
	srv := &sourceServer{}
	f, stdout := newTestFactory(t, srv)
	args := append([]string{"functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1",
		"--source-dir", dir, "--runtime", "nodejs", "--entry-point", "hello"}, extra...)
	return srv, execFunctionCommand(t, f, stdout, args...)
}

func TestDeploy_FromSourceDirSendsTheFilesAsAnInlineSource(t *testing.T) {
	// Arrange
	dir := writeTree(t, map[string]string{
		"index.js":                 "exports.hello = () => 'hi'",
		"lib/util.js":              "module.exports = {}",
		"node_modules/dep/main.js": "skipped",
		".git/config":              "skipped",
	})

	// Act
	srv, err := deployFromDir(t, dir)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	got := srv.deployed
	if got.Runtime != "nodejs" || got.EntryPoint != "hello" {
		t.Errorf("runtime/entry point: %+v", got)
	}
	var paths []string
	contents := map[string]string{}
	for _, f := range got.GetSource().GetInline().GetFiles() {
		paths = append(paths, f.GetPath())
		contents[f.GetPath()] = f.GetContent()
	}
	if strings.Join(paths, ",") != "index.js,lib/util.js" {
		t.Errorf("paths = %v, want index.js,lib/util.js (sorted, without node_modules and .git)", paths)
	}
	if contents["lib/util.js"] != "module.exports = {}" {
		t.Errorf("content = %q", contents["lib/util.js"])
	}
}

func TestDeploy_SourceDirRejectsWhatTheServerWouldRefuseBeforeTheRoundTrip(t *testing.T) {
	seventeen := map[string]string{}
	for i := range 17 {
		seventeen[fmt.Sprintf("f%d.js", i)] = "x"
	}
	tests := map[string]map[string]string{
		"empty directory":     {},
		"more than 16 files":  seventeen,
		"more than 64 KiB":    {"a.js": strings.Repeat("a", 40*1024), "b.js": strings.Repeat("b", 40*1024)},
		"content not UTF-8":   {"a.js": "\xff\xfe"},
		"only skipped trees":  {"node_modules/x.js": "x"},
		"NUL byte in content": {"a.js": "a\x00b"},
	}
	for name, files := range tests {
		t.Run(name, func(t *testing.T) {
			srv, err := deployFromDir(t, writeTree(t, files))

			if err == nil || srv.deployed != nil {
				t.Errorf("err=%v deployed=%v, want a local error and no call", err, srv.deployed)
			}
		})
	}
}

func TestDeploy_SourceDirRefusesSymlinks(t *testing.T) {
	dir := writeTree(t, map[string]string{"index.js": "x"})
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "secret.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	srv, err := deployFromDir(t, dir)

	if err == nil || srv.deployed != nil {
		t.Errorf("err=%v deployed=%v, want a symlink error and no call", err, srv.deployed)
	}
}

func TestDeploy_SourceDirIsMutuallyExclusiveWithOtherSources(t *testing.T) {
	dir := writeTree(t, map[string]string{"index.js": "x"})

	srv, err := deployFromDir(t, dir, "--git-url", "https://git.example.com/a.git")

	if err == nil || srv.deployed != nil {
		t.Errorf("err=%v deployed=%v, want a source error and no call", err, srv.deployed)
	}
}

func TestDeploy_NoLongerOffersATarballFlag(t *testing.T) {
	srv := &sourceServer{}
	f, stdout := newTestFactory(t, srv)

	err := execFunctionCommand(t, f, stdout, "functions", "deploy", fnID, "--project", "p-1", "--environment", "e-1", "--tarball", "b/o")

	if err == nil || srv.deployed != nil {
		t.Errorf("err=%v deployed=%v, want an unknown-flag error", err, srv.deployed)
	}
}

func sampleSource() *functionv1.GetFunctionSourceResponse {
	return &functionv1.GetFunctionSourceResponse{
		FunctionVersionId: "v-1", Runtime: "nodejs", EntryPoint: "hello",
		Files: []*buildv1.InlineFile{
			{Path: "index.js", Content: "exports.hello = () => 'hi'"},
			{Path: "lib/util.js", Content: "module.exports = {}"},
		},
	}
}

func TestSourceGet_PrintsEachFileUnderItsPath(t *testing.T) {
	// Arrange
	srv := &sourceServer{source: sampleSource()}
	f, stdout := newTestFactory(t, srv)

	// Act
	err := execFunctionCommand(t, f, stdout, "functions", "source", "get", fnID, "--project", "p-1", "--environment", "e-1", "--version", "v-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	if srv.asked.GetFunctionId() != fnID || srv.asked.GetFunctionVersionId() != "v-1" || srv.asked.GetProjectId() != "p-1" {
		t.Errorf("request = %+v", srv.asked)
	}
	out := stdout.String()
	for _, want := range []string{"index.js", "exports.hello = () => 'hi'", "lib/util.js", "module.exports = {}"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestSourceGet_OutDirWritesTheFilesAndKeepsTheDirectoryLayout(t *testing.T) {
	srv := &sourceServer{source: sampleSource()}
	f, stdout := newTestFactory(t, srv)
	out := filepath.Join(t.TempDir(), "src")

	err := execFunctionCommand(t, f, stdout, "functions", "source", "get", fnID, "--project", "p-1", "--environment", "e-1", "--out-dir", out)

	if err != nil {
		t.Fatalf("exec: %v\n%s", err, stdout.String())
	}
	b, err := os.ReadFile(filepath.Join(out, "lib", "util.js"))
	if err != nil || string(b) != "module.exports = {}" {
		t.Errorf("lib/util.js = %q, err=%v", b, err)
	}
}

func TestSourceGet_OutDirRefusesAPathThatEscapesTheDirectory(t *testing.T) {
	// A server (or a proxy in between) must not be able to write outside --out-dir.
	srv := &sourceServer{source: &functionv1.GetFunctionSourceResponse{Files: []*buildv1.InlineFile{
		{Path: "ok.js", Content: "x"}, {Path: "../escaped.js", Content: "x"},
	}}}
	f, stdout := newTestFactory(t, srv)
	parent := t.TempDir()
	out := filepath.Join(parent, "src")

	err := execFunctionCommand(t, f, stdout, "functions", "source", "get", fnID, "--project", "p-1", "--environment", "e-1", "--out-dir", out)

	if err == nil {
		t.Fatalf("want an error for a path outside --out-dir")
	}
	if _, statErr := os.Stat(filepath.Join(parent, "escaped.js")); statErr == nil {
		t.Errorf("a file was written outside --out-dir")
	}
	if _, statErr := os.Stat(filepath.Join(out, "ok.js")); statErr == nil {
		t.Errorf("nothing may be written when any path is unsafe")
	}
}

func TestSourceGet_SurfacesAVersionWithoutInlineSource(t *testing.T) {
	srv := &sourceServer{err: status.Error(codes.FailedPrecondition, "not built from an inline source")}
	f, stdout := newTestFactory(t, srv)

	err := execFunctionCommand(t, f, stdout, "functions", "source", "get", fnID, "--project", "p-1", "--environment", "e-1")

	if err == nil {
		t.Errorf("want the server's error")
	}
}
