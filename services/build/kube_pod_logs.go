package build

import (
	"context"
	"fmt"
	"io"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// maxLogBytesPerContainer caps one container's log so a runaway build cannot
// make the controller buffer (and the bucket store) an unbounded amount. The
// head is kept: that is where a failing step's first error appears.
const maxLogBytesPerContainer int64 = 4 << 20

// KubePodLogReader reads Pod logs through the Kubernetes API (pods/log).
type KubePodLogReader struct {
	clientset kubernetes.Interface
}

func NewKubePodLogReader(clientset kubernetes.Interface) *KubePodLogReader {
	return &KubePodLogReader{clientset: clientset}
}

// PodLogs returns the init containers' then the containers' logs, each under a
// "==> name <==" header, in the order the Pod ran them.
func (k *KubePodLogReader) PodLogs(ctx context.Context, namespace, name string) ([]byte, error) {
	pod, err := k.clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get pod %s/%s: %w", namespace, name, err)
	}
	var out strings.Builder
	containers := append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...)
	for _, c := range containers {
		fmt.Fprintf(&out, "==> %s <==\n", c.Name)
		log, err := k.containerLog(ctx, namespace, name, c.Name)
		if err != nil {
			// A step that never started (an earlier one failed) has no log; say
			// so rather than losing the logs of the steps that did run.
			fmt.Fprintf(&out, "(log unavailable: %v)\n", err)
			continue
		}
		out.WriteString(log)
		if !strings.HasSuffix(log, "\n") {
			out.WriteString("\n")
		}
	}
	return []byte(out.String()), nil
}

func (k *KubePodLogReader) containerLog(ctx context.Context, namespace, pod, container string) (string, error) {
	limit := maxLogBytesPerContainer
	stream, err := k.clientset.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{Container: container, LimitBytes: &limit}).Stream(ctx)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	data, err := io.ReadAll(stream)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
