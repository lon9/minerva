package build_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/services/build"
)

func inlineBuildSource(files ...paasv1beta1.InlineFile) paasv1beta1.BuildSource {
	return paasv1beta1.BuildSource{
		Type:   paasv1beta1.BuildSourceInline,
		Inline: &paasv1beta1.InlineSource{Files: files},
	}
}

func inlineTriggerInput(files ...paasv1beta1.InlineFile) build.TriggerInput {
	in := triggerInput()
	in.Source = inlineBuildSource(files...)
	return in
}

func TestSourceFromProto_mapsInlineFilesInOrder(t *testing.T) {
	// Arrange
	src := &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: []*buildv1.InlineFile{
		{Path: "index.js", Content: "a"},
		{Path: "lib/b.js", Content: "b"},
	}}}}

	// Act
	got, err := build.SourceFromProto(src)

	// Assert
	require.NoError(t, err)
	require.Equal(t, inlineBuildSource(
		paasv1beta1.InlineFile{Path: "index.js", Content: "a"},
		paasv1beta1.InlineFile{Path: "lib/b.js", Content: "b"},
	), got)
}

func TestService_TriggerBuild_AcceptsAnInlineSourceAndStoresTheFiles(t *testing.T) {
	// Arrange
	svc := build.NewService(newClient(t, environment(testProject, true)))
	in := inlineTriggerInput(
		paasv1beta1.InlineFile{Path: "index.js", Content: "exports.hello = () => 'hi'"},
		paasv1beta1.InlineFile{Path: "package.json", Content: "{}"},
	)

	// Act
	got, err := svc.TriggerBuild(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, in.Source, got.Spec.Source)
}

func TestService_TriggerBuild_InlineSourceNeedsABuilder(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)))
	in := inlineTriggerInput(paasv1beta1.InlineFile{Path: "index.js", Content: "x"})
	in.Builder = ""

	_, err := svc.TriggerBuild(context.Background(), in)

	require.ErrorIs(t, err, build.ErrInvalidArgument)
}

func TestService_TriggerBuild_RejectsInvalidInlineSources(t *testing.T) {
	file := func(path, content string) paasv1beta1.InlineFile {
		return paasv1beta1.InlineFile{Path: path, Content: content}
	}
	seventeen := make([]paasv1beta1.InlineFile, 17)
	for i := range seventeen {
		seventeen[i] = file(fmt.Sprintf("f%d.js", i), "x")
	}
	// 2 files of 33 KiB: each under the per-file ceiling, together above 64 KiB.
	half := strings.Repeat("a", 33*1024)

	tests := []struct {
		name  string
		files []paasv1beta1.InlineFile
	}{
		{"no files", nil},
		{"seventeen files", seventeen},
		{"total above 64 KiB", []paasv1beta1.InlineFile{file("a.js", half), file("b.js", half)}},
		{"empty path", []paasv1beta1.InlineFile{file("", "x")}},
		{"path above 128 characters", []paasv1beta1.InlineFile{file(strings.Repeat("a", 129), "x")}},
		{"parent directory element", []paasv1beta1.InlineFile{file("../etc/passwd", "x")}},
		{"parent directory in the middle", []paasv1beta1.InlineFile{file("a/../b.js", "x")}},
		{"leading slash", []paasv1beta1.InlineFile{file("/etc/passwd", "x")}},
		{"backslash", []paasv1beta1.InlineFile{file(`a\b.js`, "x")}},
		{"NUL in the path", []paasv1beta1.InlineFile{file("a\x00.js", "x")}},
		{"dot element", []paasv1beta1.InlineFile{file("./a.js", "x")}},
		// A ConfigMap volume refuses an item path that starts with "..".
		{"element starting with two dots", []paasv1beta1.InlineFile{file("..hidden/a.js", "x")}},
		{"empty element", []paasv1beta1.InlineFile{file("a//b.js", "x")}},
		{"trailing slash", []paasv1beta1.InlineFile{file("a/", "x")}},
		{"duplicate path", []paasv1beta1.InlineFile{file("a.js", "x"), file("a.js", "y")}},
		{"file and directory of the same name", []paasv1beta1.InlineFile{file("a", "x"), file("a/b.js", "y")}},
		{"content that is not UTF-8", []paasv1beta1.InlineFile{file("a.js", "\xff\xfe")}},
		{"NUL in the content", []paasv1beta1.InlineFile{file("a.js", "a\x00b")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := build.NewService(newClient(t, environment(testProject, true)))

			_, err := svc.TriggerBuild(context.Background(), inlineTriggerInput(tt.files...))

			require.ErrorIs(t, err, build.ErrInvalidArgument)
		})
	}
}

func TestService_TriggerBuild_AcceptsInlineSourcesAtTheLimits(t *testing.T) {
	sixteen := make([]paasv1beta1.InlineFile, 16)
	for i := range sixteen {
		sixteen[i] = paasv1beta1.InlineFile{Path: fmt.Sprintf("d/f%d.js", i), Content: strings.Repeat("a", 4*1024)}
	}
	tests := map[string][]paasv1beta1.InlineFile{
		"sixteen files filling exactly 64 KiB": sixteen,
		"128 character path":                   {{Path: strings.Repeat("a", 128), Content: "x"}},
		"empty content":                        {{Path: "empty.txt", Content: ""}},
		"multibyte UTF-8 content":              {{Path: "a.py", Content: "print('こんにちは')"}},
		"dotfile":                              {{Path: ".gcloudignore", Content: "x"}},
		"element with two dots inside":         {{Path: "a..b/c.js", Content: "x"}},
	}
	for name, files := range tests {
		t.Run(name, func(t *testing.T) {
			svc := build.NewService(newClient(t, environment(testProject, true)))

			_, err := svc.TriggerBuild(context.Background(), inlineTriggerInput(files...))

			require.NoError(t, err)
		})
	}
}

func TestServer_GetBuild_ShowsTheNamesOfInlineFilesButNeverTheirContent(t *testing.T) {
	// The source is read through GetFunctionSource (function.sources.read); the
	// Build API must not become a second, differently-authorised way to read it.
	b := sampleBuild()
	b.Spec.Source = inlineBuildSource(
		paasv1beta1.InlineFile{Path: "index.js", Content: "SECRET_TOKEN=abc"},
		paasv1beta1.InlineFile{Path: "lib/util.js", Content: "module.exports = {}"},
	)
	s := build.NewServer(&fakeBuildOps{b: b}, authztest.NewAllowAllPermissionChecker())

	resp, err := s.GetBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.GetBuildRequest{ProjectId: testProject})))

	require.NoError(t, err)
	files := resp.GetSource().GetInline().GetFiles()
	require.Len(t, files, 2)
	require.Equal(t, "index.js", files[0].GetPath())
	require.Equal(t, "lib/util.js", files[1].GetPath())
	require.Empty(t, files[0].GetContent())
	require.Empty(t, files[1].GetContent())
}

func TestServer_TriggerBuild_RejectsAnInlineSource(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild()}
	s := build.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.TriggerBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.TriggerBuildRequest{
		ProjectId: testProject,
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{
			Files: []*buildv1.InlineFile{{Path: "index.js", Content: "x"}},
		}}},
		Builder: buildv1.Builder_BUILDER_BUILDPACKS,
	})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}
