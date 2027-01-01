package devcluster

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	paas "github.com/lon9/minerva/sdk/go"
	sdkaudit "github.com/lon9/minerva/sdk/go/audit"
	sdkauth "github.com/lon9/minerva/sdk/go/auth"
	sdkiam "github.com/lon9/minerva/sdk/go/iam"
	sdkstatus "github.com/lon9/minerva/sdk/go/status"
)

const (
	secretName         = "wi-key"
	secretValue        = "s3cret-from-the-secret-service"
	secretReadMarker   = "SECRET-OK"
	secretDeniedMarker = "SECRET-ERR permission_denied"
	// An image with a shell and curl, run as it is (existing_image). Its USER is a non-root
	// number, which the tenant Pod security settings require.
	secretProbeImage = "docker.io/nginxinc/nginx-unprivileged:alpine"
	secretPoll       = 3 * time.Second
	secretWait       = 4 * time.Minute
	// The Kind profile's Gateway, as `stack.sh forward` publishes it.
	secretGatewayEndpoint = "localhost:8000"
)

// secretProbeJS reads the Secret from inside a tenant Pod with nothing but what the platform
// injects (MINERVA_API_URL, MINERVA_PROJECT_ID and the projected token) and says whether it got the
// expected value, never the value itself.
const secretProbeJS = `const fs = require('fs');
async function call(procedure, body, token) {
  const headers = { 'Content-Type': 'application/json' };
  if (token) headers.Authorization = 'Bearer ' + token;
  const res = await fetch(process.env.MINERVA_API_URL + '/' + procedure,
    { method: 'POST', headers, body: JSON.stringify(body), signal: AbortSignal.timeout(10000) });
  const text = await res.text();
  if (!res.ok) { let code = 'http_' + res.status; try { code = JSON.parse(text).code || code; } catch {} throw new Error(code); }
  return JSON.parse(text);
}
let accessToken;
async function probe() {
  try {
    // A projected token can be exchanged once, so the access token is kept.
    if (!accessToken) {
      const projected = fs.readFileSync('/var/run/secrets/minerva/workload-identity/token', 'utf8').trim();
      ({ accessToken } = await call('paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken', { projectedToken: projected }));
    }
    const got = await call('paas.secret.v1.SecretService/AccessSecretVersion', { projectId: process.env.MINERVA_PROJECT_ID, name: '` + secretName + `' }, accessToken);
    return Buffer.from(got.data, 'base64').toString() === '` + secretValue + `' ? '` + secretReadMarker + `' : 'SECRET-ERR wrong_value';
  } catch (e) {
    return 'SECRET-ERR ' + e.message;
  }
}
`

// secretProbeSh is the same read with a shell and curl, for the Job and the Application.
const secretProbeSh = `call() {
  curl -sS --max-time 10 -H 'Content-Type: application/json' ${3:+-H "Authorization: Bearer $3"} -d "$2" "$MINERVA_API_URL/$1"
}
field() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }
# A projected token can be exchanged once, so the access token is kept.
token=
probe() {
  if [ -z "$token" ]; then
    projected=$(cat /var/run/secrets/minerva/workload-identity/token) || { echo 'SECRET-ERR no_token'; return 1; }
    token=$(call paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken "{\"projectedToken\":\"$projected\"}" | field accessToken)
    [ -n "$token" ] || { echo 'SECRET-ERR exchange'; return 1; }
  fi
  res=$(call paas.secret.v1.SecretService/AccessSecretVersion "{\"projectId\":\"$MINERVA_PROJECT_ID\",\"name\":\"` + secretName + `\"}" "$token")
  data=$(printf '%s' "$res" | field data)
  [ -n "$data" ] || { echo "SECRET-ERR $(printf '%s' "$res" | field code)"; return 1; }
  [ "$(printf '%s' "$data" | base64 -d)" = '` + secretValue + `' ] || { echo 'SECRET-ERR wrong_value'; return 1; }
  echo '` + secretReadMarker + `'
}
`

const (
	secretJobSh = secretProbeSh + `probe`
	// The Application keeps its latest answer in a file next to the web server it has to run.
	secretServerSh = secretProbeSh + `(while true; do probe > /tmp/next; mv /tmp/next /tmp/answer; sleep 5; done) &
exec nginx -g 'daemon off;'`
	secretFuncJS = secretProbeJS + `require('@google-cloud/functions-framework').http('hello', async (q, r) => r.send(await probe()));`
)

// ADR-0153 on the Kind stack: an Application, a Function and a Job read a Secret from inside their
// own Pods through the Gateway with Workload Identity. Each is refused until its ServiceAccount has
// secret.accessor. The Go SDK reads with the Function Pod's token, and both the refusals and the
// reads are in the audit log; a ConfigRevision's copy is audited under the caller who created it.
func TestSecretOnKindStack_WorkloadsReadWithWorkloadIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	c := connectCluster(t)
	s := connectPubsubStack(ctx, t)

	// Arrange: a Project with the services, a Secret and one ServiceAccount for all three workloads.
	projectID := s.newProject(ctx, t)
	for _, name := range []string{"registry", "build", "application", "config", "release", functionServiceName, "secret"} {
		_, err := s.api.Project.EnableService(ctx, projectID, name)
		require.NoError(t, err, name)
	}
	env, err := s.api.Project.CreateEnvironment(connecttest.WithRequest(t, ctx, &projectv1.CreateEnvironmentRequest{ProjectId: projectID, Name: "dev"}))
	require.NoError(t, err)
	environmentID := env.EnvironmentId
	namespace := "env-" + environmentID

	var secretID string
	untilEnabled(t, "secret", func() error {
		created, err := s.api.Secret.CreateSecret(connecttest.WithRequest(t, ctx, &secretv1.CreateSecretRequest{ProjectId: projectID, Name: secretName}))
		secretID = created.GetSecretId()
		return err
	})
	_, err = s.api.Secret.AddSecretVersion(ctx, projectID, secretID, []byte(secretValue))
	require.NoError(t, err)
	sa, err := s.api.IAM.CreateServiceAccount(ctx, projectID, "secret-reader", sdkiam.WithoutClientCredentials())
	require.NoError(t, err)
	saID := sa.GetServiceAccount().GetServiceAccountId()

	var app *applicationv1.Application
	untilEnabled(t, "application", func() error {
		var err error
		app, err = s.api.Application.CreateApplication(connecttest.WithRequest(t, ctx, &applicationv1.CreateApplicationRequest{
			ProjectId: projectID, EnvironmentId: environmentID, Name: "reader", DisplayName: "reader",
		}))
		return err
	})
	var buildID string
	untilEnabled(t, "build", func() error {
		b, err := s.api.Build.TriggerBuild(connecttest.WithRequest(t, ctx, &buildv1.TriggerBuildRequest{
			ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: app.ApplicationId,
			Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: secretProbeImage}},
		}))
		buildID = b.GetBuildId()
		return err
	})
	require.Eventually(t, func() bool {
		b, err := s.api.Build.GetBuild(ctx, projectID, environmentID, buildID)
		require.NoError(t, err)
		require.False(t, sdkstatus.Failed(b.GetStatus()), "the existing_image Build failed: %v", b)
		return sdkstatus.Available(b.GetStatus())
	}, secretWait, secretPoll, "the Build never succeeded")

	// The Job runs the probe once and exits with its result.
	job, err := s.api.Application.CreateJob(connecttest.WithRequest(t, ctx, &applicationv1.CreateJobRequest{
		ProjectId: projectID, EnvironmentId: environmentID, Name: "probe",
		Settings: &applicationv1.JobSettings{DisplayName: "probe", BuildId: buildID,
			Container: &applicationv1.JobContainer{Command: []string{"sh"}, Args: []string{"-c", secretJobSh}}},
	}))
	require.NoError(t, err)

	var fn *functionv1.Function
	untilEnabled(t, "function", func() error {
		var err error
		fn, err = s.api.Function.CreateFunction(connecttest.WithRequest(t, ctx, &functionv1.CreateFunctionRequest{
			ProjectId: projectID, EnvironmentId: environmentID, Name: "reader-fn",
			Settings: &functionv1.FunctionSettings{DisplayName: "reader-fn", InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC},
		}))
		return err
	})
	_, err = s.api.Function.DeployFunction(connecttest.WithRequest(t, ctx, &functionv1.DeployFunctionRequest{
		ProjectId: projectID, EnvironmentId: environmentID, FunctionId: fn.FunctionId, EntryPoint: "hello", Runtime: "nodejs",
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: []*buildv1.InlineFile{
			helloNodeSource[0], {Path: "index.js", Content: secretFuncJS},
		}}}},
	}))
	require.NoError(t, err)

	_, err = s.api.IAM.CreateWorkloadIdentityBinding(ctx, projectID, saID, environmentID, app.ApplicationId)
	require.NoError(t, err)
	_, err = s.api.IAM.CreateFunctionWorkloadIdentityBinding(ctx, projectID, saID, environmentID, fn.FunctionId)
	require.NoError(t, err)
	_, err = s.api.IAM.CreateJobWorkloadIdentityBinding(ctx, projectID, saID, environmentID, job.JobId)
	require.NoError(t, err)

	var releaseID string
	untilEnabled(t, "release", func() error {
		r, err := s.api.Release.CreateRelease(connecttest.WithRequest(t, ctx, &releasev1.CreateReleaseRequest{
			ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: app.ApplicationId, BuildId: buildID,
			Container: &releasev1.Container{Port: 8080, Command: []string{"sh"}, Args: []string{"-c", secretServerSh}},
		}))
		releaseID = r.GetReleaseId()
		return err
	})
	untilEnabled(t, "promote", func() error {
		_, err := s.api.Release.PromoteRelease(ctx, projectID, environmentID, releaseID)
		return err
	})
	require.Eventually(t, func() bool {
		for v, err := range s.api.Function.ListFunctionVersions(ctx, projectID, environmentID, fn.FunctionId) {
			require.NoError(t, err)
			require.False(t, sdkstatus.Failed(v.GetStatus()), "the Build of the Function failed")
			return sdkstatus.Available(v.GetStatus())
		}
		return false
	}, functionBuildWait, secretPoll, "no FunctionVersion became Ready")

	gateway := portForwardService(t, functionGatewayNS, functionGatewaySvc, functionGatewayPort)
	fnHost := fmt.Sprintf("%s.%s.svc", fn.FunctionId, namespace)
	askFunction := func() string {
		body, code := httpGet(ctx, t, "http://"+gateway+"/", fnHost)
		if code != http.StatusOK {
			return fmt.Sprintf("http %d", code)
		}
		return strings.TrimSpace(body)
	}
	askApplication := func() string {
		pod := c.runningPod(ctx, t, namespace, app.ApplicationId)
		if pod == "" {
			return "no pod"
		}
		out, err := c.execOutput(ctx, namespace, pod, "app", "cat", "/tmp/answer")
		if err != nil {
			return err.Error()
		}
		return out
	}
	runJob := func() string {
		run, err := s.api.Application.RunJob(ctx, projectID, environmentID, job.JobId)
		if status.Code(err) == codes.FailedPrecondition {
			return "job not ready"
		}
		require.NoError(t, err)
		var logs string
		require.Eventually(t, func() bool {
			logs = c.finishedPodLogs(ctx, t, namespace, run)
			return logs != ""
		}, secretWait, secretPoll, "the Job run %s never finished", run)
		return logs
	}
	answers := map[string]func() string{"application": askApplication, "function": askFunction, "job": runJob}
	kinds := []string{"function", "job", "application"}
	// A plain loop rather than require.Eventually, so a failure can say what was answered last.
	answer := func(kind, want string) {
		t.Helper()
		deadline := time.Now().Add(secretWait)
		got := answers[kind]()
		for got != want && time.Now().Before(deadline) {
			time.Sleep(secretPoll)
			got = answers[kind]()
		}
		require.Equal(t, want, got, kind)
		t.Logf("%s: %s", kind, got)
	}

	// Act and assert: bound but not granted, every workload is refused.
	for _, kind := range kinds {
		answer(kind, secretDeniedMarker)
	}

	// Granted, every workload reads.
	var accessor string
	for role, err := range s.api.IAM.ListRoles(ctx, projectID) {
		require.NoError(t, err)
		if role.Name == "secret.accessor" {
			accessor = role.RoleId
		}
	}
	require.NotEmpty(t, accessor, "the secret.accessor role is not in IAM")
	_, err = s.api.IAM.CreateRoleBinding(ctx, projectID,
		&iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: saID}, accessor)
	require.NoError(t, err)
	for _, kind := range kinds {
		answer(kind, secretReadMarker)
	}

	// The Go SDK, with a token like the Function Pod's. The Pod has already exchanged its own.
	require.Equal(t, secretReadMarker, askFunction()) // keeps a scaled-to-zero Function up
	token := c.freshProjectedToken(ctx, t, namespace, c.runningPod(ctx, t, namespace, fn.FunctionId))
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte(token), 0o600))
	asWorkload, err := paas.NewClient(ctx, paas.WithEndpoint(secretGatewayEndpoint),
		paas.WithTokenSource(sdkauth.NewWorkloadIdentity("http://"+secretGatewayEndpoint, tokenFile)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = asWorkload.Close() })
	read, err := asWorkload.Secret.AccessSecretVersion(ctx, projectID, secretName, 0)
	require.NoError(t, err)
	require.Equal(t, secretValue, string(read.GetData()))

	// A ConfigRevision copies the value with the caller's own token.
	caller, err := s.api.IAM.GetCurrentUser(ctx)
	require.NoError(t, err)
	untilEnabled(t, "config", func() error {
		_, err := s.api.Config.CreateConfigRevision(connecttest.WithRequest(t, ctx, &configv1.CreateConfigRevisionRequest{
			ProjectId: projectID, EnvironmentId: environmentID, ConfigName: "app",
			SecretRefs: []*configv1.SecretRef{{Name: "API_KEY", Secret: secretName, Version: 1}},
		}))
		return err
	})

	// Assert: the audit log has the refusal and the read of the workload, and the read config-admin
	// made for the ConfigRevision under the caller's own name.
	denied := saID + " " + auditv1.Outcome_OUTCOME_DENIED.String()
	succeeded := saID + " " + auditv1.Outcome_OUTCOME_SUCCESS.String()
	copied := caller.GetUserId() + " " + auditv1.Outcome_OUTCOME_SUCCESS.String()
	var seen map[string]bool
	require.Eventually(t, func() bool {
		seen = map[string]bool{}
		for e, err := range s.api.Audit.ListAuditEvents(ctx, sdkaudit.ListAuditEventsFilter{ProjectID: projectID, Action: "secret.versions.access"}) {
			require.NoError(t, err)
			seen[e.GetActorId()+" "+e.GetOutcome().String()] = true
		}
		return seen[denied] && seen[succeeded] && seen[copied]
	}, secretWait, secretPoll, "audit events missing")
	t.Logf("audit: %v", seen)
}

// untilEnabled retries call while the Project's service enablement has not reached the service.
func untilEnabled(t *testing.T, what string, call func() error) {
	t.Helper()
	require.Eventually(t, func() bool {
		err := call()
		if status.Code(err) == codes.FailedPrecondition {
			return false
		}
		require.NoError(t, err, what)
		return true
	}, secretWait, secretPoll, "%s never became usable", what)
}

func (c *cluster) runningPod(ctx context.Context, t *testing.T, namespace, workloadID string) string {
	t.Helper()
	pods, err := c.typed.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "paas.dev/workload-id=" + workloadID})
	require.NoError(t, err)
	for _, p := range pods.Items {
		if p.Status.Phase == corev1.PodRunning && p.DeletionTimestamp == nil {
			return p.Name
		}
	}
	return ""
}

// finishedPodLogs is the output of a finished Pod of the Kubernetes Job run, or "" while it runs.
func (c *cluster) finishedPodLogs(ctx context.Context, t *testing.T, namespace, run string) string {
	t.Helper()
	pods, err := c.typed.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + run})
	require.NoError(t, err)
	for _, p := range pods.Items {
		if p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			continue
		}
		raw, err := c.typed.CoreV1().Pods(namespace).GetLogs(p.Name, &corev1.PodLogOptions{Container: "app"}).DoRaw(ctx)
		require.NoError(t, err)
		return strings.TrimSpace(string(raw))
	}
	return ""
}

// freshProjectedToken issues a token with the same ServiceAccount and audience as the one projected
// into pod.
func (c *cluster) freshProjectedToken(ctx context.Context, t *testing.T, namespace, pod string) string {
	t.Helper()
	p, err := c.typed.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	require.NoError(t, err)
	var audience string
	for _, v := range p.Spec.Volumes {
		if v.Projected == nil {
			continue
		}
		for _, source := range v.Projected.Sources {
			if source.ServiceAccountToken != nil && source.ServiceAccountToken.Audience != "" {
				audience = source.ServiceAccountToken.Audience
			}
		}
	}
	require.NotEmpty(t, audience, "%s has no projected token", pod)
	issued, err := c.typed.CoreV1().ServiceAccounts(namespace).CreateToken(ctx, p.Spec.ServiceAccountName,
		&authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{Audiences: []string{audience}}}, metav1.CreateOptions{})
	require.NoError(t, err)
	return issued.Status.Token
}
