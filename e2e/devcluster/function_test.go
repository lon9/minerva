package devcluster

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	sdkstatus "github.com/lon9/minerva/sdk/go/status"
)

const (
	functionServiceName = "function"
	// Cold start of a scaled-to-zero Function includes pulling the image onto the node.
	functionBuildWait   = 8 * time.Minute
	functionInvokeWait  = 2 * time.Minute
	functionPoll        = 3 * time.Second
	functionGatewayNS   = "traefik"
	functionGatewaySvc  = "traefik-fn-internal"
	functionGatewayPort = 80
)

// The smallest Node source the Functions Framework runs.
var helloNodeSource = []*buildv1.InlineFile{
	{Path: "package.json", Content: `{"name":"hello","version":"1.0.0","dependencies":{"@google-cloud/functions-framework":"^3.4.0"}}`},
	{Path: "index.js", Content: "const ff = require('@google-cloud/functions-framework');\n" +
		"ff.http('hello', (req, res) => res.send('hello from kind e2e'));\n"},
}

// TestFunctionOnKindStack_DeployedInlineSourceAnswersThroughTheInternalGateway drives the real
// Gateway, function-admin, build-controller (BuildKit/Buildpacks), orchestrator and Knative Serving
// of the Kind stack through the SDK: an inline Node source is built, activated and called.
func TestFunctionOnKindStack_DeployedInlineSourceAnswersThroughTheInternalGateway(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)

	// Act
	d := deployHelloFunction(ctx, t, s)

	// Assert
	fn, environment := d.function, d.environment
	// The internal route (ExternalName <function-id>.<namespace>.svc -> fninternal, ADR-0111) is what
	// a sibling workload calls; the Host header selects the Function.
	gateway := portForwardService(t, functionGatewayNS, functionGatewaySvc, functionGatewayPort)
	host := fmt.Sprintf("%s.env-%s.svc", fn.FunctionId, environment.EnvironmentId)
	require.Eventually(t, func() bool {
		body, code := httpGet(ctx, t, "http://"+gateway+"/", host)
		return code == http.StatusOK && strings.Contains(body, "hello from kind e2e")
	}, functionInvokeWait, functionPoll, "the Function never answered 200 with its body")
}

type kindHelloFunction struct {
	projectID   string
	environment *projectv1.Environment
	function    *functionv1.Function
}

// startHelloFunctionDeploy creates a Project with a Function and starts its deploy from
// helloNodeSource, without waiting for the result.
func startHelloFunctionDeploy(ctx context.Context, t *testing.T, s *pubsubStack) kindHelloFunction {
	t.Helper()

	projectID := s.newProject(ctx, t)
	// Deploying from source needs build and registry, which Function lists only as optional
	// (an existing image needs neither); function itself requires pubsub, which newProject enables.
	for _, name := range []string{"registry", "build", functionServiceName} {
		_, err := s.api.Project.EnableService(ctx, projectID, name)
		require.NoError(t, err)
	}
	environment, err := s.api.Project.CreateEnvironment(connecttest.WithRequest(t, ctx, &projectv1.CreateEnvironmentRequest{ProjectId: projectID, Name: "dev"}))
	require.NoError(t, err)

	var fn *functionv1.Function
	require.Eventually(t, func() bool {
		var err error
		fn, err = s.api.Function.CreateFunction(connecttest.WithRequest(t, ctx, &functionv1.CreateFunctionRequest{
			ProjectId: projectID, EnvironmentId: environment.EnvironmentId, Name: "hello",
			Settings: &functionv1.FunctionSettings{DisplayName: "hello", InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC},
		}))
		if status.Code(err) == codes.FailedPrecondition {
			return false
		}
		require.NoError(t, err)
		return true
	}, serviceEnabledWait, pubsubPoll, "function never became enabled on project %s", projectID)

	_, err = s.api.Function.DeployFunction(connecttest.WithRequest(t, ctx, &functionv1.DeployFunctionRequest{
		ProjectId: projectID, EnvironmentId: environment.EnvironmentId, FunctionId: fn.FunctionId, EntryPoint: "hello", Runtime: "nodejs",
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: helloNodeSource}}},
	}))
	require.NoError(t, err)
	return kindHelloFunction{projectID: projectID, environment: environment, function: fn}
}

// deployHelloFunction deploys the hello Function and waits until its FunctionVersion is Ready.
func deployHelloFunction(ctx context.Context, t *testing.T, s *pubsubStack) kindHelloFunction {
	t.Helper()
	d := startHelloFunctionDeploy(ctx, t, s)
	require.Eventually(t, func() bool {
		for v, err := range s.api.Function.ListFunctionVersions(ctx, d.projectID, d.environment.EnvironmentId, d.function.FunctionId) {
			require.NoError(t, err)
			require.False(t, sdkstatus.Failed(v.GetStatus()), "the Build of the Function failed")
			return sdkstatus.Available(v.GetStatus())
		}
		return false
	}, functionBuildWait, functionPoll, "no FunctionVersion became Ready")
	return d
}

func httpGet(ctx context.Context, t *testing.T, url, host string) (string, int) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	require.NoError(t, err)
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(body), resp.StatusCode
}
