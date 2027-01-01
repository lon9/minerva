package devcluster

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/application/webhook"
)

const (
	gitlabCommit = "fedcba9876543210fedcba9876543210fedcba98"
	deletedSHA   = "0000000000000000000000000000000000000000"
)

// githubPushPayload has the shape of a real GitHub push delivery: far more
// fields than the receiver reads, so a strict decoder or a size assumption
// would show up here.
func githubPushPayload(ref, after string) string {
	return fmt.Sprintf(`{"ref":%q,"before":"%s","after":%q,"created":false,"deleted":%t,"forced":false,
"compare":"https://github.com/acme/web/compare/a...b",
"commits":[{"id":%q,"message":"fix: thing","timestamp":"2026-10-06T00:00:00Z","url":"https://github.com/acme/web/commit/%s",
"author":{"name":"A","email":"a@example.test","username":"a"},"added":[],"removed":[],"modified":["main.go"]}],
"head_commit":{"id":%q,"tree_id":"t","distinct":true,"message":"fix: thing"},
"repository":{"id":1,"name":"web","full_name":"acme/web","private":true,"clone_url":"https://github.com/acme/web.git","default_branch":"main"},
"pusher":{"name":"a","email":"a@example.test"},"sender":{"login":"a","id":2,"type":"User"}}`,
		ref, "1111111111111111111111111111111111111111", after, after == deletedSHA, after, after, after)
}

func (c *cluster) startWebhookBinary(ctx context.Context, t *testing.T) (baseURL string, logs *bytes.Buffer) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "application-webhook")
	out, err := exec.Command("go", "build", "-o", bin, "../../cmd/application-webhook").CombinedOutput()
	require.NoError(t, err, string(out))

	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())

	cfg := c.serviceAccountConfig(ctx, t, webhookSA, "webhook")
	logs = &bytes.Buffer{}
	cmd := exec.CommandContext(ctx, bin)
	cmd.Stdout, cmd.Stderr = logs, logs
	cmd.Env = append(os.Environ(),
		"KUBECONFIG="+controllerKubeconfig(t, cfg),
		"APPLICATION_WEBHOOK_HTTP_ADDR="+addr,
		"APPLICATION_WEBHOOK_SECRET_NAMESPACE="+webhookNamespace,
	)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp4", addr, time.Second)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 30*time.Second, 200*time.Millisecond, "application-webhook never listened; log:\n%s", logs.String())
	return "http://" + addr, logs
}

func deliver(t *testing.T, url string, headers map[string]string, body string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

// The real cmd/application-webhook binary, running under the application-webhook
// ServiceAccount's RBAC against a real apiserver, accepts GitHub- and
// GitLab-shaped deliveries and turns exactly the relevant pushes into Builds.
// A real Git host cannot reach the dev machine, so the payloads are
// representative copies of what GitHub and GitLab send.
func TestApplicationWebhookBinary_HandlesGitHubAndGitLabDeliveries(t *testing.T) {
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
			Name: "webhook-binary", DisplayName: "webhook-binary", Kind: paasv1beta1.ApplicationKindWeb,
			AutoBuild: &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.test/acme/web.git", Branch: "main", Builder: paasv1beta1.BuilderBuildKit},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	secrets := webhook.NewSecretStore(c.ctrl, webhookNamespace)
	secret, err := secrets.Rotate(ctx, app.Name)
	require.NoError(t, err)
	t.Cleanup(func() { _ = secrets.Delete(context.Background(), app.Name) })
	base, logs := c.startWebhookBinary(ctx, t)
	url := base + "/webhooks/git/default/" + app.Name
	buildCount := func() int {
		var list paasv1beta1.BuildList
		require.NoError(t, c.ctrl.List(ctx, &list, client.InNamespace(namespace)))
		return len(list.Items)
	}
	github := func(event, body string) map[string]string {
		return map[string]string{"X-GitHub-Event": event, "X-GitHub-Delivery": workloadid.New(workloadid.Build), "X-Hub-Signature-256": githubSignature(secret, body)}
	}

	// Act + Assert: a non-push event and a push to another branch create nothing.
	ping := `{"zen":"Keep it logically awesome.","hook_id":1}`
	require.Less(t, deliver(t, url, github("ping", ping), ping), http.StatusBadRequest, "ping")
	other := githubPushPayload("refs/heads/feature", pushCommit)
	require.Less(t, deliver(t, url, github("push", other), other), http.StatusBadRequest, "other branch")
	deleted := githubPushPayload("refs/heads/main", deletedSHA)
	require.Less(t, deliver(t, url, github("push", deleted), deleted), http.StatusBadRequest, "branch deletion")
	require.Zero(t, buildCount(), "log:\n%s", logs.String())

	// Act + Assert: a real-shaped GitHub push to the tracked branch is accepted.
	push := githubPushPayload("refs/heads/main", pushCommit)
	require.Equal(t, http.StatusAccepted, deliver(t, url, github("push", push), push), "log:\n%s", logs.String())
	require.Equal(t, 1, buildCount())

	// Act + Assert: GitHub retries the same delivery; no second Build.
	require.Less(t, deliver(t, url, github("push", push), push), http.StatusBadRequest)
	require.Equal(t, 1, buildCount())

	// Act + Assert: a GitLab Push Hook (token header, checkout_sha) is accepted too.
	gitlab := fmt.Sprintf(`{"object_kind":"push","event_name":"push","ref":"refs/heads/main","checkout_sha":%q,"after":%q,"project":{"id":3,"path_with_namespace":"acme/web"},"total_commits_count":1}`, gitlabCommit, gitlabCommit)
	require.Equal(t, http.StatusUnauthorized, deliver(t, url, map[string]string{"X-Gitlab-Event": "Push Hook", "X-Gitlab-Token": "wrong"}, gitlab))
	require.Equal(t, http.StatusAccepted, deliver(t, url, map[string]string{"X-Gitlab-Event": "Push Hook", "X-Gitlab-Token": secret}, gitlab), "log:\n%s", logs.String())
	require.Equal(t, 2, buildCount())

	var list paasv1beta1.BuildList
	require.NoError(t, c.ctrl.List(ctx, &list, client.InNamespace(namespace)))
	refs := map[string]bool{}
	for _, b := range list.Items {
		refs[b.Spec.Source.Git.Ref] = true
		require.Equal(t, paasv1beta1.BuildTriggerWebhook, b.Annotations[paasv1beta1.AnnotationBuildTrigger])
	}
	require.Equal(t, map[string]bool{pushCommit: true, gitlabCommit: true}, refs)
}
