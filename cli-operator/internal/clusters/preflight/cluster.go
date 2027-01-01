package preflight

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

const (
	// gvisorRuntimeClass and gvisorHandler are what tenant Pods run under
	// (ADR-0070).
	gvisorRuntimeClass = "gvisor"
	gvisorHandler      = "runsc"

	ciliumGroupVersion = "cilium.io/v2"
	ciliumPolicies     = "ciliumnetworkpolicies"

	defaultStorageClassAnnotation = "storageclass.kubernetes.io/is-default-class"

	// The trust check signs in as one of the Platform services that reach the
	// workload clusters (deploy/dev/cluster/stack-values/kube-clusters.tsv).
	probeNamespace      = "application"
	probeServiceAccount = "application-admin"
	// platformUserPrefix is the username prefix the cluster must put on the
	// Platform's ServiceAccounts: workload-rbac binds their rights to it.
	platformUserPrefix = "platform:"

	// probeTokenSeconds is the shortest lifetime the TokenRequest API gives.
	probeTokenSeconds = 600
)

// cluster checks the cluster through its apiserver. What join does not set up
// must already be there (design 6.5). That is more for distribution existing,
// whose nodes and apiserver are the operator's to configure, the Platform's
// trust included.
func (r *runner) cluster() {
	target, connectErr := r.deps.Target()
	check := func(name string, fn func(context.Context, TargetCluster) (string, error)) {
		r.check(name, func(ctx context.Context) (string, error) {
			if connectErr != nil {
				return "", fmt.Errorf("not checked: %w", connectErr)
			}
			return fn(ctx, target)
		})
	}
	check("cluster.nodes", func(ctx context.Context, target TargetCluster) (string, error) {
		return CheckNodes(ctx, target.Kube(), r.cfg.Arch)
	})
	check("cluster.gvisor", gvisor)
	check("cluster.cilium", cilium)
	check("cluster.storage", defaultStorage)
	check("cluster.issuer", r.issuer)
	check("cluster.jwks", anonymousJWKS)
	if r.cfg.Distribution == clusterconfig.DistributionK3s {
		r.report = append(r.report, Check{Name: "cluster.trust", Status: StatusSkip,
			Detail: "join configures what a k3s apiserver trusts, over SSH, and checks it"})
		return
	}
	check("cluster.trust", r.trust)
}

// CheckNodes requires nodes, all of them Ready and of arch.
func CheckNodes(ctx context.Context, kube kubernetes.Interface, arch string) (string, error) {
	nodes, err := kube.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("list nodes: %w", err)
	}
	if len(nodes.Items) == 0 {
		return "", errors.New("the cluster has no node")
	}
	var problems []string
	for _, n := range nodes.Items {
		if got := n.Status.NodeInfo.Architecture; got != arch {
			problems = append(problems, fmt.Sprintf("%s is %s, not %s", n.Name, got, arch))
		}
		if !isReady(n) {
			problems = append(problems, n.Name+" is not Ready")
		}
	}
	if len(problems) > 0 {
		return "", errors.New(strings.Join(problems, "; "))
	}
	return fmt.Sprintf("%d node(s), all Ready and %s", len(nodes.Items), arch), nil
}

func isReady(n corev1.Node) bool {
	return slices.ContainsFunc(n.Status.Conditions, func(c corev1.NodeCondition) bool {
		return c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue
	})
}

// gvisor only sees that the RuntimeClass is declared; verify starts a Pod
// under it.
func gvisor(ctx context.Context, target TargetCluster) (string, error) {
	class, err := target.Kube().NodeV1().RuntimeClasses().Get(ctx, gvisorRuntimeClass, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", fmt.Errorf("there is no RuntimeClass %s", gvisorRuntimeClass)
	}
	if err != nil {
		return "", fmt.Errorf("get RuntimeClass %s: %w", gvisorRuntimeClass, err)
	}
	if class.Handler != gvisorHandler {
		return "", fmt.Errorf("RuntimeClass %s uses the handler %s, not %s", class.Name, class.Handler, gvisorHandler)
	}
	return fmt.Sprintf("RuntimeClass %s (%s) exists", class.Name, class.Handler), nil
}

// cilium only sees that its API is served; verify checks that the policies
// are enforced.
func cilium(_ context.Context, target TargetCluster) (string, error) {
	resources, err := target.Kube().Discovery().ServerResourcesForGroupVersion(ciliumGroupVersion)
	if err != nil {
		return "", fmt.Errorf("discover %s (is Cilium installed?): %w", ciliumGroupVersion, err)
	}
	for _, res := range resources.APIResources {
		if res.Name == ciliumPolicies {
			return ciliumGroupVersion + " is served", nil
		}
	}
	return "", fmt.Errorf("%s has no %s (is Cilium installed?)", ciliumGroupVersion, ciliumPolicies)
}

func defaultStorage(ctx context.Context, target TargetCluster) (string, error) {
	classes, err := target.Kube().StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("list StorageClasses: %w", err)
	}
	for _, c := range classes.Items {
		if c.Annotations[defaultStorageClassAnnotation] == "true" {
			return "default StorageClass " + c.Name, nil
		}
	}
	return "", errors.New("there is no default StorageClass")
}

// issuer checks that tokens of the new cluster cannot be mistaken for another
// cluster's: IAM tells the clusters apart by their issuers, which some
// distributions give the same default.
func (r *runner) issuer(ctx context.Context, target TargetCluster) (string, error) {
	issuer, err := target.Issuer(ctx)
	if err != nil {
		return "", fmt.Errorf("read the issuer: %w", err)
	}
	if r.platformErr != nil || r.registryErr != nil {
		return "", fmt.Errorf("issuer %s could not be compared: the Platform could not be read", issuer)
	}
	for _, c := range r.registered {
		// A rerun registers what the cluster says now: another issuer means
		// another cluster, or one that was rebuilt.
		if registered := c.GetOidcIssuer(); c.GetClusterId() == r.cfg.ID && registered != "" && registered != issuer {
			return "", fmt.Errorf("issuer %s differs from the registered %s: is kubeconfigFile cluster %s's?",
				issuer, registered, r.cfg.ID)
		}
	}
	if issuer == r.platformIssuer {
		return "", fmt.Errorf("issuer %s is the Platform's: give the cluster its own service-account-issuer", issuer)
	}
	for _, c := range r.registered {
		if c.GetClusterId() != r.cfg.ID && c.GetOidcIssuer() == issuer {
			return "", fmt.Errorf("issuer %s is already cluster %s's: give the cluster its own service-account-issuer",
				issuer, c.GetClusterId())
		}
	}
	return "issuer " + issuer + " is its own", nil
}

// anonymousJWKS sees what the Platform will do: iam-admin fetches the keys of
// a cluster's tokens (<apiServerURL>/openid/v1/jwks) with its CA alone, to
// exchange its workloads' tokens (ADR-0097). It reads them at the operator's
// URL, so only apiServerURL itself is left unseen.
func anonymousJWKS(ctx context.Context, target TargetCluster) (string, error) {
	keys, err := target.AnonymousJWKS(ctx)
	if err != nil {
		return "", fmt.Errorf("the cluster must serve /openid/v1/jwks without a credential (bind the ClusterRole "+
			"system:service-account-issuer-discovery to the group system:unauthenticated): %w", err)
	}
	return fmt.Sprintf("%d key(s) are served without a credential", keys), nil
}

func (r *runner) trust(ctx context.Context, target TargetCluster) (string, error) {
	if r.platformErr != nil {
		return "", errors.New("not checked: the Platform could not be read")
	}
	return CheckTrust(ctx, r.platform.Kube(), target, r.opts.AudiencePrefix+"-"+r.cfg.ID)
}

// CheckTrust asks the Platform for a short-lived token for the new cluster's
// audience, which stores no object, and presents it to the cluster. The token
// must not reach any output.
func CheckTrust(ctx context.Context, platform kubernetes.Interface, target TargetCluster, audience string) (string, error) {
	token, err := RequestToken(ctx, platform, probeNamespace, probeServiceAccount, audience)
	if err != nil {
		return "", err
	}
	want := PlatformUsername(probeNamespace, probeServiceAccount)
	username, err := target.UsernameOfToken(ctx, token)
	if err != nil {
		return "", fmt.Errorf("the cluster must accept the Platform's tokens for audience %s as user %s: %w", audience, want, err)
	}
	if username != want {
		return "", fmt.Errorf("the cluster takes the Platform token as user %s, not %s", username, want)
	}
	return fmt.Sprintf("a Platform token for audience %s is %s", audience, username), nil
}

// RequestToken asks a cluster for a short-lived token of one of its
// ServiceAccounts for audience. No object is stored. The token must not reach
// any output.
func RequestToken(ctx context.Context, cluster kubernetes.Interface,
	namespace, serviceAccount, audience string) (string, error) {
	seconds := int64(probeTokenSeconds)
	request, err := cluster.CoreV1().ServiceAccounts(namespace).CreateToken(ctx, serviceAccount,
		&authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{
			Audiences: []string{audience}, ExpirationSeconds: &seconds,
		}}, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("request a token of the ServiceAccount %s/%s: %w", namespace, serviceAccount, err)
	}
	return request.Status.Token, nil
}

// PlatformUsername is the user a workload cluster must take that
// ServiceAccount's token as.
func PlatformUsername(namespace, serviceAccount string) string {
	return platformUserPrefix + "system:serviceaccount:" + namespace + ":" + serviceAccount
}
