package v1beta1_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newBuild(source paasv1beta1.BuildSource, builder paasv1beta1.Builder) *paasv1beta1.Build {
	return &paasv1beta1.Build{
		Name: "bld-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "web"},
			Source:      source,
			Builder:     builder,
		},
	}
}

func gitSource() paasv1beta1.BuildSource {
	return paasv1beta1.BuildSource{
		Type: paasv1beta1.BuildSourceGit,
		Git:  &paasv1beta1.GitSource{URL: "https://example.com/repo.git", Ref: "main"},
	}
}

func TestBuildCRD_acceptsGitSourceWithBuildpacks(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newBuild(gitSource(), paasv1beta1.BuilderBuildpacks)))
}

func TestBuildCRD_acceptsExistingImageSourceWithoutBuilder(t *testing.T) {
	c := startCRDEnvtest(t)
	src := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "registry.example.com/p/web:1"}

	require.NoError(t, c.Create(context.Background(), newBuild(src, "")))
}

func TestBuildCRD_rejectsGitTypeWithoutGitBlock(t *testing.T) {
	c := startCRDEnvtest(t)
	src := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit}

	err := c.Create(context.Background(), newBuild(src, paasv1beta1.BuilderBuildKit))

	require.ErrorContains(t, err, "source.git is required when source.type is Git")
}

func TestBuildCRD_rejectsImageTypeWithoutExistingImage(t *testing.T) {
	c := startCRDEnvtest(t)
	src := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage}

	err := c.Create(context.Background(), newBuild(src, ""))

	require.ErrorContains(t, err, "source.existingImage is required when source.type is Image")
}

func TestBuildCRD_rejectsTarballTypeWithoutObjectRef(t *testing.T) {
	c := startCRDEnvtest(t)
	src := paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball}

	err := c.Create(context.Background(), newBuild(src, paasv1beta1.BuilderBuildKit))

	require.ErrorContains(t, err, "source.tarballObjectRef is required when source.type is Tarball")
}

func inlineSource(files ...paasv1beta1.InlineFile) paasv1beta1.BuildSource {
	return paasv1beta1.BuildSource{
		Type:   paasv1beta1.BuildSourceInline,
		Inline: &paasv1beta1.InlineSource{Files: files},
	}
}

func TestBuildCRD_acceptsInlineSourceWithBuildpacks(t *testing.T) {
	c := startCRDEnvtest(t)
	src := inlineSource(
		paasv1beta1.InlineFile{Path: "index.js", Content: "exports.hello = () => 'hi'"},
		paasv1beta1.InlineFile{Path: "lib/util.js", Content: ""},
	)

	require.NoError(t, c.Create(context.Background(), newBuild(src, paasv1beta1.BuilderBuildpacks)))
}

func TestBuildCRD_rejectsMalformedInlineSource(t *testing.T) {
	longPath := strings.Repeat("a", 129)
	manyFiles := make([]paasv1beta1.InlineFile, 17)
	for i := range manyFiles {
		manyFiles[i] = paasv1beta1.InlineFile{Path: fmt.Sprintf("f%d.js", i), Content: "x"}
	}
	cases := map[string]paasv1beta1.BuildSource{
		"inline type without the inline block": {Type: paasv1beta1.BuildSourceInline},
		"inline block without files":           inlineSource(),
		"too many files":                       inlineSource(manyFiles...),
		"path longer than 128":                 inlineSource(paasv1beta1.InlineFile{Path: longPath, Content: "x"}),
		"empty path":                           inlineSource(paasv1beta1.InlineFile{Path: "", Content: "x"}),
		"content above 64 KiB":                 inlineSource(paasv1beta1.InlineFile{Path: "a.js", Content: strings.Repeat("a", 64*1024+1)}),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newBuild(src, paasv1beta1.BuilderBuildpacks)))
		})
	}
}

func TestBuildCRD_rejectsUnknownBuilder(t *testing.T) {
	c := startCRDEnvtest(t)

	err := c.Create(context.Background(), newBuild(gitSource(), "docker"))

	require.Error(t, err)
}

func TestBuildCRD_rejectsSourceBuildWithoutBuilder(t *testing.T) {
	c := startCRDEnvtest(t)

	err := c.Create(context.Background(), newBuild(gitSource(), ""))

	require.ErrorContains(t, err, "builder is required unless source.type is Image")
}

func TestBuildCRD_rejectsSpecUpdate(t *testing.T) {
	c := startCRDEnvtest(t)
	b := newBuild(gitSource(), paasv1beta1.BuilderBuildpacks)
	require.NoError(t, c.Create(context.Background(), b))

	b.Spec.Destination.Repository = "other"
	err := c.Update(context.Background(), b)

	require.ErrorContains(t, err, "spec is immutable")
}

func TestBuildCRD_rejectsUnknownPhase(t *testing.T) {
	c := startCRDEnvtest(t)
	b := newBuild(gitSource(), paasv1beta1.BuilderBuildpacks)
	require.NoError(t, c.Create(context.Background(), b))

	b.Status.Phase = "Weird"
	err := c.Status().Update(context.Background(), b)

	require.Error(t, err)
}

func TestBuildCRD_acceptsBuildEnv(t *testing.T) {
	c := startCRDEnvtest(t)
	b := newBuild(gitSource(), paasv1beta1.BuilderBuildpacks)
	b.Spec.BuildEnv = []paasv1beta1.BuildEnvVar{{Name: "GOOGLE_FUNCTION_TARGET", Value: "handler"}}

	require.NoError(t, c.Create(context.Background(), b))
}

func TestBuildCRD_rejectsMalformedBuildEnv(t *testing.T) {
	cases := map[string][]paasv1beta1.BuildEnvVar{
		"lowercase name":    {{Name: "target", Value: "x"}},
		"name with a quote": {{Name: "A'B", Value: "x"}},
		"empty name":        {{Name: "", Value: "x"}},
		"too many entries":  manyBuildEnv(33),
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)
			b := newBuild(gitSource(), paasv1beta1.BuilderBuildpacks)
			b.Spec.BuildEnv = env

			require.Error(t, c.Create(context.Background(), b))
		})
	}
}

func manyBuildEnv(n int) []paasv1beta1.BuildEnvVar {
	out := make([]paasv1beta1.BuildEnvVar, n)
	for i := range out {
		out[i] = paasv1beta1.BuildEnvVar{Name: "VAR_" + string(rune('A'+i%26)) + string(rune('A'+i/26)), Value: "x"}
	}
	return out
}
