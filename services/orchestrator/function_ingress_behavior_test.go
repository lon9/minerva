package orchestrator

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const verifiedPrincipal = "verified-principal"

// Behavioral companion to function_ingress_test.go and application_access_test.go (IMP-12,
// CF-02): the unit tests prove the reconciler puts "-noprincipal" first in the chain; this feeds the middlewares it generates
// to a real Traefik, with a ForwardAuth stub that sets X-Minerva-Principal-Id the way
// workload-auth does, and checks what the Function actually receives.
func TestFunctionIngress_RealTraefikNeverPassesACallerSuppliedPrincipal(t *testing.T) {
	// A distinct name keeps the Application's middlewares apart from the Function's in one file.
	app := appWith(relA, nil)
	app.Name = "app-" + app.Name
	base := startFunctionIngressTraefik(context.Background(), t, testFunction(), app)

	get := func(host string, headers map[string]string) (int, string) {
		req, err := http.NewRequest(http.MethodGet, base+"/", nil)
		require.NoError(t, err)
		req.Host = host
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	// File-provider routes register after a throttle window; wait instead of asserting on a 404.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if status, _ := get("public.test", nil); status != http.StatusNotFound || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	forged := map[string]string{"X-Minerva-Principal-Id": "attacker"}

	t.Run("PUBLIC mode: a forged principal reaches the Function as nothing", func(t *testing.T) {
		status, body := get("public.test", forged)
		require.Equal(t, http.StatusOK, status)
		require.NotContains(t, strings.ToLower(body), "x-minerva-principal-id", body)
	})

	t.Run("IAM mode: the Function sees the verified principal, never the forged one", func(t *testing.T) {
		status, body := get("iam.test", forged)
		require.Equal(t, http.StatusOK, status)
		require.Contains(t, body, "X-Minerva-Principal-Id: "+verifiedPrincipal)
		require.NotContains(t, body, "attacker")
	})

	t.Run("Application PUBLIC mode: a forged principal reaches the Application as nothing", func(t *testing.T) {
		status, body := get("app-public.test", forged)
		require.Equal(t, http.StatusOK, status)
		require.NotContains(t, strings.ToLower(body), "x-minerva-principal-id", body)
	})

	t.Run("Application IAM mode: sees the verified principal, never the forged one", func(t *testing.T) {
		status, body := get("app-iam.test", forged)
		require.Equal(t, http.StatusOK, status)
		require.Contains(t, body, "X-Minerva-Principal-Id: "+verifiedPrincipal)
		require.NotContains(t, body, "attacker")
	})

	for _, host := range []string{"app-public.test", "app-iam.test"} {
		t.Run(host+": the applications proxy token never reaches the Application", func(t *testing.T) {
			status, body := get(host, map[string]string{"X-Minerva-Authorization": "Bearer platform-token"})
			require.Equal(t, http.StatusOK, status)
			require.NotContains(t, body, "platform-token", body)
		})
	}

	t.Run("internal route: a forged principal reaches the Function as nothing", func(t *testing.T) {
		status, body := get("internal.test", forged)
		require.Equal(t, http.StatusOK, status)
		require.NotContains(t, strings.ToLower(body), "x-minerva-principal-id", body)
	})
}

// imagePullAttempts bounds startContainer's retries.
const imagePullAttempts = 3

// startContainer starts a container, again when its image did not arrive. testcontainers does not
// read the pull's progress stream for errors, so a pull the registry aborts halfway looks like a
// success and only shows up as "No such image" when the container is created.
func startContainer(ctx context.Context, t *testing.T, req testcontainers.GenericContainerRequest) (testcontainers.Container, error) {
	t.Helper()
	for attempt := 1; ; attempt++ {
		c, err := testcontainers.GenericContainer(ctx, req)
		if err == nil || attempt == imagePullAttempts || !strings.Contains(err.Error(), "No such image") {
			return c, err
		}
		t.Logf("image %s is missing after its pull, attempt %d of %d: %v", req.Image, attempt, imagePullAttempts, err)
		time.Sleep(time.Duration(attempt) * 2 * time.Second)
	}
}

// startFunctionIngressTraefik renders the Function's generated Middlewares (public chains for
// PUBLIC and IAM mode, plus the internal route's chain) as a Traefik file-provider config and
// returns the base URL of its only entryPoint. Routers match on Host: public.test, iam.test,
// internal.test. The Function backend is whoami, which echoes the headers it receives.
func startFunctionIngressTraefik(ctx context.Context, t *testing.T, fn *paasv1beta1.Function, app *paasv1beta1.Application) string {
	t.Helper()
	net, err := network.New(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = net.Remove(context.Background()) })

	backend, err := startContainer(ctx, t, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "traefik/whoami:v1.12.0", ExposedPorts: []string{"80/tcp"},
			Networks: []string{net.Name}, NetworkAliases: map[string][]string{net.Name: {"fn-backend"}},
			WaitingFor: wait.ForListeningPort("80/tcp"),
		},
		Started: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = backend.Terminate(context.Background()) })

	dir := t.TempDir()
	// workload-auth stand-in: allows the request and sets the verified principal.
	authConf := filepath.Join(dir, "default.conf")
	require.NoError(t, os.WriteFile(authConf, []byte(fmt.Sprintf(
		"server { listen 80; location / { add_header X-Minerva-Principal-Id %s always; return 200; } }\n", verifiedPrincipal)), 0o644))
	auth, err := startContainer(ctx, t, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "nginx:1.27-alpine", ExposedPorts: []string{"80/tcp"},
			Networks: []string{net.Name}, NetworkAliases: map[string][]string{net.Name: {"fn-auth"}},
			Files:      []testcontainers.ContainerFile{{HostFilePath: authConf, ContainerFilePath: "/etc/nginx/conf.d/default.conf", FileMode: 0o644}},
			WaitingFor: wait.ForListeningPort("80/tcp"),
		},
		Started: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = auth.Terminate(context.Background()) })

	cfgPath := filepath.Join(dir, "function.yml")
	require.NoError(t, os.WriteFile(cfgPath, functionTraefikFileConfig(t, fn, app), 0o644))

	tr, err := startContainer(ctx, t, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "traefik:v3.8.3",
			Cmd:          []string{"--providers.file.directory=/etc/traefik/dynamic", "--entrypoints.web.address=:80"},
			ExposedPorts: []string{"80/tcp"}, Networks: []string{net.Name},
			Files:      []testcontainers.ContainerFile{{HostFilePath: cfgPath, ContainerFilePath: "/etc/traefik/dynamic/function.yml", FileMode: 0o644}},
			WaitingFor: wait.ForListeningPort("80/tcp"),
		},
		Started: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = tr.Terminate(context.Background()) })

	host, err := tr.Host(ctx)
	require.NoError(t, err)
	port, err := tr.MappedPort(ctx, "80/tcp")
	require.NoError(t, err)
	return fmt.Sprintf("http://%s:%s", host, port.Port())
}

// functionTraefikFileConfig turns the reconciler's Middleware objects into file-provider
// middlewares (the CRD spec and the file schema agree) and chains them exactly as
// functionPublicMiddlewares and buildFunctionInternalRoute do.
func functionTraefikFileConfig(t *testing.T, fn *paasv1beta1.Function, app *paasv1beta1.Application) []byte {
	t.Helper()
	const revision = "rev-1"
	middlewares := map[string]any{}
	add := func(o *unstructured.Unstructured) {
		spec, _, err := unstructured.NestedMap(o.Object, "spec")
		require.NoError(t, err)
		middlewares[o.GetName()] = spec
	}
	add(buildFunctionNoPrincipal(fn))
	add(buildFunctionRateLimit(fn))
	add(buildFunctionBodyLimit(fn))
	add(buildFunctionHeaders(fn, revision, true))
	// Same ForwardAuth spec as production, aimed at the stub.
	add(buildFunctionAuth(fn, "http://fn-auth:80"))
	add(buildApplicationNoPrincipal(app))
	add(buildApplicationNoToken(app))
	add(buildApplicationAuth(app, "http://fn-auth:80"))
	add(buildApplicationHeaders(app))

	service := map[string]any{"fn-backend": map[string]any{"loadBalancer": map[string]any{
		"servers": []any{map[string]any{"url": "http://fn-backend:80"}}}}}
	router := func(host string, chain []string) map[string]any {
		return map[string]any{
			"rule": fmt.Sprintf("Host(`%s`)", host), "service": "fn-backend", "middlewares": chain,
		}
	}
	internalChain := []string{fn.Name + functionNoPrincipalSuffix, fn.Name + functionHeadersSuffix}
	doc := map[string]any{"http": map[string]any{
		"middlewares": middlewares,
		"services":    service,
		"routers": map[string]any{
			"public":   router("public.test", functionPublicMiddlewares(fn, false)),
			"iam":      router("iam.test", functionPublicMiddlewares(fn, true)),
			"internal": router("internal.test", internalChain),
			// The Application's chains, from the same function the IngressRoute is built from.
			"app-public": router("app-public.test", applicationPublicMiddlewares(app, false)),
			"app-iam":    router("app-iam.test", applicationPublicMiddlewares(app, true)),
		},
	}}
	out, err := yaml.Marshal(doc)
	require.NoError(t, err)
	return out
}
