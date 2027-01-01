package build_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

func tarballBuild(builder paasv1beta1.Builder) *paasv1beta1.Build {
	b := gitBuild(builder)
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball, TarballObjectRef: testSource}
	return b
}

type fakeDownloader struct{ projects []string }

func (f *fakeDownloader) DownloadURL(_ context.Context, projectID, ref string) (build.PresignedURL, error) {
	f.projects = append(f.projects, projectID)
	return build.PresignedURL{URL: "https://s3.example.com/sys-build-sources/sources/" + projectID + "/" + ref + ".tar.gz?X-Amz-Signature=abc"}, nil
}

func reconcileUpload(t *testing.T, c client.Client, fetchURL string) *fakeDownloader {
	t.Helper()
	sources := &fakeDownloader{}
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(), Sources: sources, SourceFetchURL: fetchURL}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	require.NoError(t, err)
	return sources
}

func uploadPod(t *testing.T, c client.Client) corev1.Pod {
	t.Helper()
	var pod corev1.Pod
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod))
	return pod
}

func TestBuildReconciler_fetchesAnUploadOfTheBuildsOwnProject(t *testing.T) {
	b := tarballBuild(paasv1beta1.BuilderBuildKit)
	c := reconcilerClient(t, b)

	sources := reconcileUpload(t, c, "")

	require.Equal(t, []string{b.Labels[paasv1beta1.LabelProjectID]}, sources.projects)
	pod := uploadPod(t, c)
	fetch := pod.Spec.InitContainers[0]
	require.Equal(t, "fetch", fetch.Name)
	require.Equal(t, "SOURCE_URL", fetch.Env[0].Name)
	require.Equal(t, testBuildName+"-source", fetch.Env[0].ValueFrom.SecretKeyRef.Name)
	require.Contains(t, fetch.Args, testSHA)
	// Only the fetch step can read the URL.
	for _, other := range append(pod.Spec.InitContainers[1:], pod.Spec.Containers...) {
		for _, e := range other.Env {
			require.NotEqual(t, "SOURCE_URL", e.Name, other.Name)
		}
	}
	var secret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-source"}, &secret))
	require.Contains(t, string(secret.Data["url"]), "https://s3.example.com/")
	require.Empty(t, secret.Data["host"])
	require.Equal(t, testBuildName, secret.OwnerReferences[0].Name)
}

// With an in-cluster address the Pod connects there and names the public host, which the URL is
// signed for.
func TestBuildReconciler_fetchesThroughTheConfiguredAddress(t *testing.T) {
	c := reconcilerClient(t, tarballBuild(paasv1beta1.BuilderBuildKit))

	reconcileUpload(t, c, "http://traefik.traefik.svc:8000")

	var secret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-source"}, &secret))
	require.Regexp(t, `^http://traefik\.traefik\.svc:8000/sys-build-sources/.*\?X-Amz-Signature=abc$`, string(secret.Data["url"]))
	require.Equal(t, "s3.example.com", string(secret.Data["host"]))
}

func TestBuildReconciler_dropsTheSourceURLOnceTheFetchStepHasExited(t *testing.T) {
	c := reconcilerClient(t, tarballBuild(paasv1beta1.BuilderBuildKit))
	reconcileUpload(t, c, "")
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: []corev1.ContainerStatus{
		{Name: "fetch", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}},
	}})

	reconcileUpload(t, c, "")

	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-source"}, &corev1.Secret{})
	require.True(t, apierrors.IsNotFound(err), "err = %v", err)
}

func TestBuildReconciler_aForeignLookingReferenceFailsTheBuild(t *testing.T) {
	b := tarballBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.TarballObjectRef = "../other/" + testSource
	c := reconcilerClient(t, b)

	sources := reconcileUpload(t, c, "")

	require.Empty(t, sources.projects)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, getBuild(t, c).Status.Phase)
}

// The script runs under busybox ash in the cluster; bash has the same options used here.
func TestFetchScript(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not available")
	}
	pod, err := build.NewPod(tarballBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig(), build.WithSourceSecret("s"))
	require.NoError(t, err)
	script := pod.Spec.InitContainers[0].Command[2]

	archive := func(t *testing.T, name string) []byte {
		t.Helper()
		path := filepath.Join(t.TempDir(), "a.tar.gz")
		f, err := os.Create(path)
		require.NoError(t, err)
		zw := gzip.NewWriter(f)
		tw := tar.NewWriter(zw)
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 2, ModTime: time.Unix(0, 0)}))
		_, err = tw.Write([]byte("hi"))
		require.NoError(t, err)
		require.NoError(t, tw.Close())
		require.NoError(t, zw.Close())
		require.NoError(t, f.Close())
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		return data
	}
	run := func(t *testing.T, served []byte, sum string, maxBytes, maxUnpacked int, wgetExit int) (string, string, error) {
		t.Helper()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "served"), served, 0o600))
		fake := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > %s/wget.args\ncat %s/served\nexit %d\n", dir, dir, wgetExit)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "wget"), []byte(fake), 0o700))
		dst := filepath.Join(dir, "workspace", "src")
		require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o700))
		cmd := exec.Command(bash, "-c", script, "fetch", dst, sum, strconv.Itoa(maxBytes), strconv.Itoa(maxUnpacked))
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "SOURCE_URL=http://example/x", "SOURCE_HOST=s3.example.com"}
		out, err := cmd.CombinedOutput()
		return dir, string(out), err
	}
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	good := archive(t, "app/index.js")

	t.Run("unpacks a matching upload", func(t *testing.T) {
		dir, out, err := run(t, good, sum(good), 1<<20, 1<<20, 0)

		require.NoError(t, err, out)
		data, err := os.ReadFile(filepath.Join(dir, "workspace", "src", "app", "index.js"))
		require.NoError(t, err)
		require.Equal(t, "hi", string(data))
		require.NoFileExists(t, filepath.Join(dir, "workspace", "source.tar.gz"))
		args, err := os.ReadFile(filepath.Join(dir, "wget.args"))
		require.NoError(t, err)
		require.Contains(t, string(args), "Host: s3.example.com")
	})
	for name, tc := range map[string]struct {
		served            []byte
		sum               string
		maxBytes, maxOpen int
		wgetExit          int
		want              string
	}{
		"replaced content": {good, sum([]byte("other")), 1 << 20, 1 << 20, 0, "does not match the sha256"},
		"download failure": {nil, sum(good), 1 << 20, 1 << 20, 1, "could not download"},
		"too large":        {good, sum(good), 10, 1 << 20, 0, "does not match the sha256"},
		"unpacks too big":  {good, sum(good), 1 << 20, 100, 0, "unpacks to more than"},
		"parent entry":     {archive(t, "../evil"), sum(archive(t, "../evil")), 1 << 20, 1 << 20, 0, "outside the source directory"},
		"absolute entry":   {archive(t, "/tmp/evil"), sum(archive(t, "/tmp/evil")), 1 << 20, 1 << 20, 0, "outside the source directory"},
	} {
		t.Run(name, func(t *testing.T) {
			_, out, err := run(t, tc.served, tc.sum, tc.maxBytes, tc.maxOpen, tc.wgetExit)

			require.Error(t, err)
			require.Contains(t, out, tc.want)
		})
	}
}
