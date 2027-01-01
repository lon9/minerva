package devcluster

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/application/webhook"
	"github.com/lon9/minerva/services/build"
)

const (
	webhookNamespace = "paas-system"
	webhookSA        = "application-webhook"
	pushCommit       = "0123456789abcdef0123456789abcdef01234567"
)

// serviceAccountClient is a client that authenticates as a paas-system
// ServiceAccount after installing the workload-rbac component that defines its rights, so
// code under test runs under exactly the permissions it would have in the
// cluster (and under the admission policies that single out these accounts).
func (c *cluster) serviceAccountClient(ctx context.Context, t *testing.T, serviceAccount, rbacComponent string) client.Client {
	t.Helper()
	cl, err := client.New(c.serviceAccountConfig(ctx, t, serviceAccount, rbacComponent), client.Options{Scheme: c.ctrl.Scheme()})
	require.NoError(t, err)
	return cl
}

// serviceAccountConfig is the rest.Config behind serviceAccountClient, for code that needs to
// build its own client or a controller-runtime Manager under the account's rights.
func (c *cluster) serviceAccountConfig(ctx context.Context, t *testing.T, serviceAccount, rbacComponent string) *rest.Config {
	t.Helper()
	kubeconfig := os.Getenv(kubeconfigEnv)
	if kubeconfig == "" {
		home, _ := os.UserHomeDir()
		kubeconfig = home + "/.local/state/minerva/dev-cluster/kubeconfig"
	}
	// Idempotent: grants only what the component defines.
	rendered, err := exec.Command("helm", "template", "workload-rbac", "../../deploy/helm/workload-rbac",
		"--set", "components."+rbacComponent+"=true").Output()
	require.NoError(t, err)
	apply := exec.Command("kubectl", "--kubeconfig", kubeconfig, "apply", "-f", "-")
	apply.Stdin = bytes.NewReader(rendered)
	out, err := apply.CombinedOutput()
	require.NoError(t, err, string(out))

	// The account lives in its service's namespace (build, routing, paas-system, ...), which the
	// workload-rbac chart decides; find it instead of assuming one.
	accounts, err := c.typed.CoreV1().ServiceAccounts(metav1.NamespaceAll).List(ctx,
		metav1.ListOptions{FieldSelector: "metadata.name=" + serviceAccount})
	require.NoError(t, err)
	require.Len(t, accounts.Items, 1, "ServiceAccount %s must exist in exactly one namespace", serviceAccount)

	exp := int64(3600)
	tok, err := c.typed.CoreV1().ServiceAccounts(accounts.Items[0].Namespace).CreateToken(ctx, serviceAccount,
		&authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &exp}}, metav1.CreateOptions{})
	require.NoError(t, err)
	cfg := rest.AnonymousClientConfig(c.cfg)
	cfg.BearerToken = tok.Status.Token
	cfg.CAData = c.cfg.CAData
	return cfg
}

func (c *cluster) webhookClient(ctx context.Context, t *testing.T) client.Client {
	t.Helper()
	return c.serviceAccountClient(ctx, t, webhookSA, "webhook")
}

func githubSignature(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (c *cluster) push(t *testing.T, srv *httptest.Server, appID, body, signature string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/webhooks/git/default/"+appID, bytes.NewBufferString(body))
	require.NoError(t, err)
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-Hub-Signature-256", signature)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

// A signed GitHub push reaches a real apiserver as the application-webhook
// ServiceAccount and becomes a webhook-triggered Build owned by its Application
// (ADR-0084). A bad signature and a repeated commit create nothing.
func TestApplicationWebhook_SignedPushCreatesOneBuildAsTheWebhookServiceAccount(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	app := &paasv1beta1.Application{
		Name: workloadid.New(workloadid.Application), Namespace: namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID},
		Spec: paasv1beta1.ApplicationSpec{
			Name: "webhook-check", DisplayName: "webhook-check", Kind: paasv1beta1.ApplicationKindWeb,
			AutoBuild: &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.test/acme/web.git", Branch: "main", Builder: paasv1beta1.BuilderBuildKit},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	// application-admin owns the secret's lifetime; the receiver only reads it.
	adminSecrets := webhook.NewSecretStore(c.ctrl, webhookNamespace)
	secret, err := adminSecrets.Rotate(ctx, app.Name)
	require.NoError(t, err)
	t.Cleanup(func() { _ = adminSecrets.Delete(context.Background(), app.Name) })

	wh := c.webhookClient(ctx, t)
	srv := httptest.NewServer(webhook.NewHandler(webhook.Config{
		Applications: webhook.NewClusterApplications(oneCluster{wh}),
		Secrets:      webhook.NewSecretStore(wh, webhookNamespace),
		Builds:       build.NewService(wh),
	}))
	defer srv.Close()
	body := `{"ref":"refs/heads/main","after":"` + pushCommit + `"}`
	listBuilds := func() []paasv1beta1.Build {
		var list paasv1beta1.BuildList
		require.NoError(t, c.ctrl.List(ctx, &list, client.InNamespace(namespace)))
		return list.Items
	}

	// Act + Assert: a forged signature is refused and creates nothing.
	require.Equal(t, http.StatusUnauthorized, c.push(t, srv, app.Name, body, githubSignature("not-the-secret", body)))
	require.Empty(t, listBuilds())

	// Act + Assert: the signed push is accepted and creates one Build.
	require.Equal(t, http.StatusAccepted, c.push(t, srv, app.Name, body, githubSignature(secret, body)))
	builds := listBuilds()
	require.Len(t, builds, 1)
	b := builds[0]
	require.Equal(t, paasv1beta1.BuildTriggerWebhook, b.Annotations[paasv1beta1.AnnotationBuildTrigger])
	require.Equal(t, app.Name, b.Spec.ApplicationRef)
	require.Equal(t, pushCommit, b.Spec.Source.Git.Ref)
	require.Equal(t, app.UID, b.OwnerReferences[0].UID)

	// Act + Assert: redelivery of the same commit is acknowledged without a second Build.
	require.Less(t, c.push(t, srv, app.Name, body, githubSignature(secret, body)), http.StatusBadRequest)
	require.Len(t, listBuilds(), 1)
}

// Only the webhook ServiceAccount may mark a Build as webhook-triggered; the
// admission policy refuses the same annotation from anyone else (ADR-0084).
func TestApplicationWebhook_OnlyItsServiceAccountCanSetTheTriggerAnnotation(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	forged := &paasv1beta1.Build{
		Name: workloadid.New(workloadid.Build), Namespace: namespace,
		Labels:      map[string]string{paasv1beta1.LabelProjectID: projectID},
		Annotations: map[string]string{paasv1beta1.AnnotationBuildTrigger: paasv1beta1.BuildTriggerWebhook},
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "web"},
			Source:      paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: "https://git.example.test/a.git", Ref: "main"}},
			Builder:     paasv1beta1.BuilderBuildKit,
		},
	}

	// Act: cluster-admin (not the webhook SA) tries to set the annotation.
	err := c.ctrl.Create(ctx, forged)

	// Assert
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "webhook") || strings.Contains(err.Error(), "Forbidden"), "unexpected error: %v", err)
}

// oneCluster serves the dev cluster as the cluster "default".
type oneCluster struct{ c client.Client }

func (o oneCluster) Client(string) (client.Client, error) { return o.c, nil }
