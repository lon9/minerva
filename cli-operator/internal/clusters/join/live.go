package join

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

const (
	apiTimeout = 30 * time.Second
	// fetchTimeout and maxManifestBytes bound a download of an upstream
	// manifest; Knative's core is under 1 MiB.
	fetchTimeout     = 2 * time.Minute
	maxManifestBytes = 16 << 20
	// commandWaitDelay ends the wait for the output of a command that was
	// stopped but left a child holding it.
	commandWaitDelay = 10 * time.Second
)

// LiveCluster is a cluster reached with the current context of a kubeconfig
// file.
type LiveCluster struct {
	// KubeCluster reads the issuer and the CA.
	*preflight.KubeCluster
	endpoint string
	client   dynamic.Interface
	mapper   meta.ResettableRESTMapper
}

// NewLiveCluster reads the kubeconfig. It does not contact the cluster.
func NewLiveCluster(kubeconfigFile string) (*LiveCluster, error) {
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfigFile)
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig %s: %w", kubeconfigFile, err)
	}
	config.Timeout = apiTimeout
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("kubeconfig %s: %w", kubeconfigFile, err)
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("kubeconfig %s: %w", kubeconfigFile, err)
	}
	kube, err := preflight.NewKubeCluster(kubeconfigFile)
	if err != nil {
		return nil, err
	}
	return &LiveCluster{
		KubeCluster: kube, endpoint: config.Host, client: client,
		mapper: restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(discoveryClient)),
	}, nil
}

// Endpoint is the apiserver's URL.
func (c *LiveCluster) Endpoint() string { return c.endpoint }

// resource is the client of one kind in a namespace, which is "default" for a
// namespaced object that names none.
func (c *LiveCluster) resource(apiVersion, kind, namespace string) (dynamic.ResourceInterface, error) {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return nil, err
	}
	mapping, err := c.mapper.RESTMapping(gv.WithKind(kind).GroupKind(), gv.Version)
	if meta.IsNoMatchError(err) {
		// A CRD that was applied after the discovery was cached.
		c.mapper.Reset()
		mapping, err = c.mapper.RESTMapping(gv.WithKind(kind).GroupKind(), gv.Version)
	}
	if err != nil {
		return nil, fmt.Errorf("find %s %s: %w", apiVersion, kind, err)
	}
	client := c.client.Resource(mapping.Resource)
	if mapping.Scope.Name() != meta.RESTScopeNameNamespace {
		return client, nil
	}
	if namespace == "" {
		namespace = metav1.NamespaceDefault
	}
	return client.Namespace(namespace), nil
}

// Apply applies obj server-side. It takes over the fields it names from other
// managers, such as kubectl's after a wiring by hand.
func (c *LiveCluster) Apply(ctx context.Context, manager string, obj *unstructured.Unstructured) error {
	client, err := c.resource(obj.GetAPIVersion(), obj.GetKind(), obj.GetNamespace())
	if err != nil {
		return err
	}
	body, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	force := true
	_, err = client.Patch(ctx, obj.GetName(), types.ApplyPatchType, body, metav1.PatchOptions{FieldManager: manager, Force: &force})
	return err
}

// Create creates obj, and leaves one that exists alone.
func (c *LiveCluster) Create(ctx context.Context, obj *unstructured.Unstructured) (bool, error) {
	client, err := c.resource(obj.GetAPIVersion(), obj.GetKind(), obj.GetNamespace())
	if err != nil {
		return false, err
	}
	_, err = client.Create(ctx, obj, metav1.CreateOptions{FieldManager: fieldManager})
	if apierrors.IsAlreadyExists(err) {
		return false, nil
	}
	return err == nil, err
}

// Delete deletes the object, and succeeds if it is not there.
func (c *LiveCluster) Delete(ctx context.Context, apiVersion, kind, namespace, name string) error {
	client, err := c.resource(apiVersion, kind, namespace)
	if err != nil {
		return err
	}
	if err := client.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// List reads the objects of one kind in a namespace.
func (c *LiveCluster) List(ctx context.Context, apiVersion, kind, namespace string) ([]*unstructured.Unstructured, error) {
	client, err := c.resource(apiVersion, kind, namespace)
	if err != nil {
		return nil, err
	}
	list, err := client.List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]*unstructured.Unstructured, len(list.Items))
	for i := range list.Items {
		out[i] = &list.Items[i]
	}
	return out, nil
}

// Get reads one object.
func (c *LiveCluster) Get(ctx context.Context, apiVersion, kind, namespace, name string) (*unstructured.Unstructured, error) {
	client, err := c.resource(apiVersion, kind, namespace)
	if err != nil {
		return nil, err
	}
	return client.Get(ctx, name, metav1.GetOptions{})
}

// ExecRunner runs commands on this machine, with their output on out.
func ExecRunner(out io.Writer) func(ctx context.Context, command Command) error {
	return func(ctx context.Context, command Command) error { return execute(ctx, command, out, out) }
}

func execute(ctx context.Context, command Command, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, command.Name, command.Args...)
	cmd.Env = os.Environ()
	names := make([]string, 0, len(command.Env))
	for name := range command.Env {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		// The last of two settings of a name wins.
		cmd.Env = append(cmd.Env, name+"="+command.Env[name])
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = command.Stdin, stdout, stderr
	cmd.WaitDelay = commandWaitDelay
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w (%v)", command.Name, ctx.Err(), err)
		}
		return fmt.Errorf("%s: %w", command.Name, err)
	}
	return nil
}

// ExecOutput runs a command on this machine and returns its standard output.
func ExecOutput(ctx context.Context, command Command) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	if err := execute(ctx, command, &stdout, &stderr); err != nil {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return nil, fmt.Errorf("%w: %s", err, text)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// FetchHTTP downloads an upstream manifest.
func FetchHTTP(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %s", response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxManifestBytes {
		return nil, fmt.Errorf("larger than %d bytes", maxManifestBytes)
	}
	return body, nil
}
