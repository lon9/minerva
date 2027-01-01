package preflight

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	apiextensionsclient "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

// KubeCluster is a cluster reached with the current context of a kubeconfig
// file.
type KubeCluster struct {
	config *rest.Config
	client *kubernetes.Clientset
}

// NewKubeCluster reads the kubeconfig. It does not contact the cluster.
func NewKubeCluster(kubeconfigFile string) (*KubeCluster, error) {
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfigFile)
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig %s: %w", kubeconfigFile, err)
	}
	// Bounds the calls that take no context, such as discovery.
	config.Timeout = checkTimeout
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("kubeconfig %s: %w", kubeconfigFile, err)
	}
	return &KubeCluster{config: config, client: client}, nil
}

// Kube is the typed client with the file's own credential.
func (c *KubeCluster) Kube() kubernetes.Interface { return c.client }

// Extensions reads the cluster's CRDs with the file's own credential.
func (c *KubeCluster) Extensions() (apiextensionsclient.Interface, error) {
	return apiextensionsclient.NewForConfig(c.config)
}

// Resources reads and writes the cluster's paas.dev objects with the file's own
// credential.
func (c *KubeCluster) Resources() (ctrlclient.Client, error) {
	scheme := runtime.NewScheme()
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("register the paas.dev types: %w", err)
	}
	return ctrlclient.New(c.config, ctrlclient.Options{Scheme: scheme})
}

// CAData is the PEM of the CA the file trusts the apiserver by.
func (c *KubeCluster) CAData() (string, error) {
	config := rest.CopyConfig(c.config)
	if err := rest.LoadTLSFiles(config); err != nil {
		return "", fmt.Errorf("read the kubeconfig's certificates: %w", err)
	}
	if len(config.CAData) == 0 {
		return "", errors.New("the kubeconfig has no certificate-authority or certificate-authority-data for the apiserver")
	}
	return string(config.CAData), nil
}

// Issuer reads the cluster's OIDC discovery document.
func (c *KubeCluster) Issuer(ctx context.Context) (string, error) {
	raw, err := c.client.Discovery().RESTClient().Get().AbsPath("/.well-known/openid-configuration").DoRaw(ctx)
	if err != nil {
		return "", err
	}
	var document struct {
		Issuer string `json:"issuer"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return "", fmt.Errorf("parse the discovery document: %w", err)
	}
	if document.Issuer == "" {
		return "", errors.New("the discovery document has no issuer")
	}
	return document.Issuer, nil
}

// UsernameOfToken sends a SelfSubjectReview with token as the only credential.
// The file's client certificate would otherwise be the one authenticated.
func (c *KubeCluster) UsernameOfToken(ctx context.Context, token string) (string, error) {
	config := rest.AnonymousClientConfig(c.config)
	config.BearerToken = token
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return "", err
	}
	review, err := client.AuthenticationV1().SelfSubjectReviews().Create(ctx,
		&authenticationv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return "", err
	}
	return review.Status.UserInfo.Username, nil
}

// UsernameAt presents token, and no other credential, to the apiserver at
// apiServerURL, which caData verifies. An apiserver that does not accept the
// token answers 401.
func UsernameAt(ctx context.Context, apiServerURL, caData, token string) (string, error) {
	cluster := &KubeCluster{config: &rest.Config{Host: apiServerURL, Timeout: checkTimeout,
		TLSClientConfig: rest.TLSClientConfig{CAData: []byte(caData)}}}
	return cluster.UsernameOfToken(ctx, token)
}

// AnonymousJWKS fetches the keys with the file's CA and no credential.
func (c *KubeCluster) AnonymousJWKS(ctx context.Context) (int, error) {
	client, err := kubernetes.NewForConfig(rest.AnonymousClientConfig(c.config))
	if err != nil {
		return 0, err
	}
	var status int
	result := client.Discovery().RESTClient().Get().AbsPath("/openid/v1/jwks").Do(ctx).StatusCode(&status)
	raw, err := result.Raw()
	if err != nil {
		if status != 0 {
			return 0, fmt.Errorf("HTTP %d: %w", status, err)
		}
		return 0, err
	}
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		return 0, fmt.Errorf("parse the key set: %w", err)
	}
	if len(set.Keys) == 0 {
		return 0, errors.New("the key set has no key")
	}
	return len(set.Keys), nil
}

// sshConnectTimeoutSeconds keeps an unreachable machine within checkTimeout.
const sshConnectTimeoutSeconds = 10

// ExecSSH runs commands with the system's ssh. It never prompts, so the
// machine's host key must already be known to ssh.
type ExecSSH struct{}

// Run executes command on node and returns its standard output.
func (s ExecSSH) Run(ctx context.Context, node clusterconfig.Node, command string) (string, error) {
	return s.RunInput(ctx, node, command, nil)
}

// RunInput is Run with stdin, if it is not nil, as the command's input.
func (ExecSSH) RunInput(ctx context.Context, node clusterconfig.Node, command string, stdin io.Reader) (string, error) {
	args := []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", sshConnectTimeoutSeconds),
		"-o", "IdentitiesOnly=yes",
		"-i", node.SSHKeyFile,
		"-l", node.SSHUser,
		// A host that starts with "-" must not be read as an option.
		"--", node.Host, command,
	}
	cmd := exec.CommandContext(ctx, "ssh", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ssh %s@%s: %w: %s", node.SSHUser, node.Host, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
