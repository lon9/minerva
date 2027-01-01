package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/streaming/pkg/httpstream"

	"github.com/lon9/minerva/pkg/kubeclient"
)

// workspaceContainer is the Orchestrator's container name in a workspace Pod.
const workspaceContainer = "workspace"

// clusterConfigs is the part of kubeclient.Registry exec needs.
type clusterConfigs interface {
	RESTConfig(clusterID string) (*rest.Config, error)
	ClusterIDs() []string
}

// KubeExecutor runs commands over the apiserver's exec subresource of the cluster the context is
// routed to. It needs only create on pods/exec, which admission confines to workspace Pods.
type KubeExecutor struct{ clusters clusterConfigs }

var _ Executor = KubeExecutor{}

// NewKubeExecutor wires a KubeExecutor over the workload clusters.
func NewKubeExecutor(clusters clusterConfigs) KubeExecutor { return KubeExecutor{clusters: clusters} }

// Exec implements Executor.
func (e KubeExecutor) Exec(ctx context.Context, namespace, pod string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	config, err := e.config(ctx)
	if err != nil {
		return 0, err
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return 0, fmt.Errorf("kube client: %w", err)
	}
	url := client.CoreV1().RESTClient().Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: workspaceContainer, Command: argv,
			Stdin: stdin != nil, Stdout: true, Stderr: true,
		}, scheme.ParameterCodec).URL()
	websocket, err := remotecommand.NewWebSocketExecutor(config, http.MethodGet, url.String())
	if err != nil {
		return 0, err
	}
	spdy, err := remotecommand.NewSPDYExecutor(config, http.MethodPost, url)
	if err != nil {
		return 0, err
	}
	executor, err := remotecommand.NewFallbackExecutor(websocket, spdy, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	if err != nil {
		return 0, err
	}
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr})
	var exit utilexec.CodeExitError
	if errors.As(err, &exit) {
		return exit.Code, nil
	}
	return 0, err
}

func (e KubeExecutor) config(ctx context.Context) (*rest.Config, error) {
	id, err := kubeclient.ClusterFromContext(ctx)
	if errors.Is(err, kubeclient.ErrNoClusterInContext) {
		if ids := e.clusters.ClusterIDs(); len(ids) == 1 {
			id, err = ids[0], nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("resolve workload cluster: %w", err)
	}
	config, err := e.clusters.RESTConfig(id)
	if err != nil {
		return nil, err
	}
	// The registry's request timeout would cut a stream; the context bounds it instead.
	config.Timeout = 0
	return config, nil
}
