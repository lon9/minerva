package build

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/lon9/minerva/pkg/kubeclient"
)

// ClientsetFunc returns the clientset of the workload cluster ctx is routed to.
type ClientsetFunc func(ctx context.Context) (kubernetes.Interface, error)

// RoutedClientset builds a clientset for the cluster named by ctx (see
// kubeclient.WithClusterLookup), from the registry's rest configuration.
func RoutedClientset(configs interface {
	RESTConfig(clusterID string) (*rest.Config, error)
}) ClientsetFunc {
	return func(ctx context.Context) (kubernetes.Interface, error) {
		clusterID, err := kubeclient.ClusterFromContext(ctx)
		if err != nil {
			return nil, err
		}
		cfg, err := configs.RESTConfig(clusterID)
		if err != nil {
			return nil, err
		}
		return kubernetes.NewForConfig(StreamingRESTConfig(cfg))
	}
}

// StreamingRESTConfig returns a copy of cfg without the per-request timeout. kubeclient bounds
// every request (30s by default) so a call cannot hang on a dead apiserver, but that bound
// would cut a log follow that legitimately runs for the length of a Build; the stream is
// bounded by its context (the Server's maximum duration) instead.
func StreamingRESTConfig(cfg *rest.Config) *rest.Config {
	out := rest.CopyConfig(cfg)
	out.Timeout = 0
	return out
}

// KubePodLogFollower follows a container's log through the Kubernetes API
// (pods/log with follow), one line at a time, up to the per-container cap that
// the archived log has (ADR-0138).
type KubePodLogFollower struct {
	clientset ClientsetFunc
}

func NewKubePodLogFollower(clientset ClientsetFunc) *KubePodLogFollower {
	return &KubePodLogFollower{clientset: clientset}
}

var _ PodLogFollower = (*KubePodLogFollower)(nil)

// FollowContainerLog sends the container's log, line by line, until the container ends.
func (k *KubePodLogFollower) FollowContainerLog(ctx context.Context, namespace, pod, container string, send func([]byte) error) error {
	cs, err := k.clientset(ctx)
	if err != nil {
		return fmt.Errorf("build: clientset for log stream: %w", err)
	}
	limit := maxLogBytesPerContainer
	stream, err := cs.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{Container: container, Follow: true, LimitBytes: &limit}).Stream(ctx)
	if err != nil {
		return fmt.Errorf("build: open log of %s/%s: %w", pod, container, err)
	}
	defer stream.Close()
	reader := bufio.NewReader(stream)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			if err := send(line); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("build: read log of %s/%s: %w", pod, container, readErr)
		}
	}
}
