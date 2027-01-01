package build_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/lon9/minerva/services/build"
)

func TestKubePodLogReader_concatenatesInitContainersThenContainersWithHeaders(t *testing.T) {
	pod := &corev1.Pod{
		Name: testBuildName, Namespace: testNS,
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: "clone"}, {Name: "build"}},
			Containers:     []corev1.Container{{Name: "push"}},
		},
	}
	reader := build.NewKubePodLogReader(k8sfake.NewSimpleClientset(pod))

	got, err := reader.PodLogs(context.Background(), testNS, testBuildName)

	require.NoError(t, err)
	text := string(got)
	require.Contains(t, text, "==> clone <==\nfake logs")
	require.Contains(t, text, "==> build <==\nfake logs")
	require.Contains(t, text, "==> push <==\nfake logs")
	require.Less(t, indexOf(text, "==> clone <=="), indexOf(text, "==> build <=="))
	require.Less(t, indexOf(text, "==> build <=="), indexOf(text, "==> push <=="))
}

func TestKubePodLogReader_missingPodIsAnError(t *testing.T) {
	reader := build.NewKubePodLogReader(k8sfake.NewSimpleClientset())

	_, err := reader.PodLogs(context.Background(), testNS, "nope")

	require.Error(t, err)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestKubePodLogFollower_sendsTheContainerLog(t *testing.T) {
	pod := &corev1.Pod{Name: testBuildName, Namespace: testNS, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "build"}}}}
	cs := k8sfake.NewSimpleClientset(pod)
	follower := build.NewKubePodLogFollower(func(context.Context) (kubernetes.Interface, error) { return cs, nil })
	var got string

	err := follower.FollowContainerLog(context.Background(), testNS, testBuildName, "build", func(p []byte) error {
		got += string(p)
		return nil
	})

	require.NoError(t, err)
	require.Equal(t, "fake logs", got)
}

func TestKubePodLogFollower_reportsAClientsetFailure(t *testing.T) {
	follower := build.NewKubePodLogFollower(func(context.Context) (kubernetes.Interface, error) { return nil, errors.New("no cluster") })

	err := follower.FollowContainerLog(context.Background(), testNS, testBuildName, "build", func([]byte) error { return nil })

	require.ErrorContains(t, err, "no cluster")
}

// kubeclient bounds every request of its rest.Config (30s by default), which would cut a
// follow of a Build that runs for minutes. Found on the Kind stack: the stream ended with
// DeadlineExceeded after ~30s. The stream is bounded by its context instead.
func TestStreamingRESTConfig_dropsTheRequestTimeoutWithoutChangingTheOriginal(t *testing.T) {
	original := &rest.Config{Host: "https://k", Timeout: 30 * time.Second, QPS: 20}

	got := build.StreamingRESTConfig(original)

	require.Zero(t, got.Timeout)
	require.Equal(t, "https://k", got.Host)
	require.Equal(t, float32(20), got.QPS)
	require.Equal(t, 30*time.Second, original.Timeout)
}
