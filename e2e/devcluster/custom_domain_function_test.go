package devcluster

import (
	"context"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/orchestrator"
	"github.com/lon9/minerva/services/routing"
)

const (
	// functionImageEnv names a Functions Framework image already pushed to the
	// dev cluster's registry (any Build.status.imageRef of a deployed Function).
	functionImageEnv = "MINERVA_E2E_FUNCTION_IMAGE"
	// functionEntryPointEnv is that image's entry point; defaults to "Hello".
	functionEntryPointEnv = "MINERVA_E2E_FUNCTION_ENTRYPOINT"

	authStubBearer = "Bearer good"
	// kindHostAddress is how Traefik, running in a kind node, reaches this process.
	kindHostAddress = "host.docker.internal"
)

// authStub stands in for workload-auth: a ForwardAuth target that lets through
// requests bearing authStubBearer. It records every request, so the test can
// tell whether a path (e.g. the ACME challenge) went through the auth hop.
type authStub struct {
	addr     string
	mu       sync.Mutex
	forwards []string
}

func newAuthStub(t *testing.T) *authStub {
	t.Helper()
	// tcp4: Docker Desktop only relays IPv4 listeners to host.docker.internal.
	lis, err := net.Listen("tcp4", "0.0.0.0:0")
	require.NoError(t, err)
	_, port, _ := net.SplitHostPort(lis.Addr().String())
	s := &authStub{addr: "http://" + net.JoinHostPort(kindHostAddress, port)}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.forwards = append(s.forwards, r.Header.Get("X-Forwarded-Host")+r.Header.Get("X-Forwarded-Uri"))
		s.mu.Unlock()
		if r.Header.Get("Authorization") != authStubBearer {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-Minerva-Principal-Id", "principal-e2e")
		w.WriteHeader(http.StatusOK)
	})}
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() { _ = srv.Close() })
	return s
}

// sawContaining reports whether any forwarded request contained fragment.
func (s *authStub) sawContaining(fragment string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.forwards {
		if strings.Contains(f, fragment) {
			return true
		}
	}
	return false
}

type deployedFunction struct {
	ProjectID, EnvironmentID, Namespace, ID, Hostname string
	Reconcile                                         func(context.Context) error
	Switch                                            func(context.Context) string
}

// deployFunction creates an IAM-mode Function from an already-built image. The
// returned Reconcile runs the real FunctionReconciler with the auth address
// currently held in authAddress.
func (c *cluster) deployFunction(ctx context.Context, t *testing.T, authAddress *atomic.Pointer[string]) deployedFunction {
	t.Helper()
	image := os.Getenv(functionImageEnv)
	if image == "" {
		t.Skipf("set %s to a Function image in the dev registry (e.g. a deployed Function's Build.status.imageRef)", functionImageEnv)
	}
	entryPoint := os.Getenv(functionEntryPointEnv)
	if entryPoint == "" {
		entryPoint = "Hello"
	}
	c.config.KnativeEnabled = true
	projectID, environmentID := c.environmentIDs(ctx, t)
	ns := paasv1beta1.NamespaceName(environmentID)
	fnID, buildID := workloadid.New(workloadid.Function), workloadid.New(workloadid.Build)
	hostLabel := "fncd-" + strings.TrimPrefix(fnID, "fn-")
	labels := map[string]string{
		paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID,
		paasv1beta1.LabelHostname: hostLabel,
	}

	build := &paasv1beta1.Build{
		Name: buildID, Namespace: ns, Labels: labels,
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "fn"},
			Source:      paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: image},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, build))
	build.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: image}
	require.NoError(t, c.ctrl.Status().Update(ctx, build))

	newVersion := func() *paasv1beta1.FunctionVersion {
		return &paasv1beta1.FunctionVersion{
			Name: workloadid.New(workloadid.FunctionVersion), Namespace: ns, Labels: labels,
			Spec: paasv1beta1.FunctionVersionSpec{FunctionRef: fnID, BuildRef: buildID, EntryPoint: entryPoint},
		}
	}
	first := newVersion()
	fn := &paasv1beta1.Function{
		Name: fnID, Namespace: ns, Labels: labels,
		Spec: paasv1beta1.FunctionSpec{
			DisplayName: "custom-domain", Name: hostLabel, ActiveVersionRef: first.Name,
			Concurrency: 1, TimeoutSeconds: 30,
			Scaling:    paasv1beta1.FunctionScaling{MinInstances: 0, MaxInstances: 3},
			Invocation: paasv1beta1.FunctionInvocation{Auth: paasv1beta1.FunctionAuthIAM},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, fn))
	require.NoError(t, c.ctrl.Create(ctx, first))
	t.Cleanup(func() { _ = c.ctrl.Delete(context.Background(), fn) })

	key := types.NamespacedName{Namespace: ns, Name: fnID}
	return deployedFunction{
		ProjectID: projectID, EnvironmentID: environmentID, Namespace: ns, ID: fnID,
		Hostname: hostLabel + "." + c.config.AppsBaseDomain,
		Reconcile: func(ctx context.Context) error {
			cfg := c.config
			cfg.WorkloadAuthAddress = *authAddress.Load()
			_, err := (&orchestrator.FunctionReconciler{Client: c.ctrl, Config: cfg}).Reconcile(ctx, ctrl.Request{NamespacedName: key})
			return err
		},
		Switch: func(ctx context.Context) string {
			next := newVersion()
			require.NoError(t, c.ctrl.Create(ctx, next))
			require.Eventually(t, func() bool {
				var got paasv1beta1.Function
				if err := c.ctrl.Get(ctx, key, &got); err != nil {
					return false
				}
				got.Spec.ActiveVersionRef = next.Name
				return c.ctrl.Update(ctx, &got) == nil
			}, 30*time.Second, 500*time.Millisecond)
			return next.Name
		},
	}
}

func (c *cluster) functionStatus(ctx context.Context, t *testing.T, fn deployedFunction) paasv1beta1.FunctionStatus {
	t.Helper()
	var got paasv1beta1.Function
	require.NoError(t, c.ctrl.Get(ctx, types.NamespacedName{Namespace: fn.Namespace, Name: fn.ID}, &got))
	return got.Status
}

func (c *cluster) reconcileUntil(ctx context.Context, t *testing.T, fn deployedFunction, what string, done func(paasv1beta1.FunctionStatus) bool) {
	t.Helper()
	require.Eventuallyf(t, func() bool {
		if err := fn.Reconcile(ctx); err != nil {
			t.Logf("reconcile %s: %v", fn.ID, err)
			return false
		}
		return done(c.functionStatus(ctx, t, fn))
	}, 4*time.Minute, 2*time.Second, "Function %s/%s: %s", fn.Namespace, fn.ID, what)
}

func (c *cluster) eventuallyOK(ctx context.Context, t *testing.T, host string, header http.Header) reply {
	t.Helper()
	var last reply
	var lastErr error
	require.Eventuallyf(t, func() bool {
		last, lastErr = c.getWithHeader(ctx, t, host, false, header)
		t.Logf("GET https://%s/ -> %+v (err %v)", host, last, lastErr)
		return lastErr == nil && last.Status == http.StatusOK
	}, 3*time.Minute, 2*time.Second, "https://%s/ never answered 200 (last %+v, err %v)", host, last, lastErr)
	return last
}

func conditionOf(conds []metav1.Condition, typ string) *metav1.Condition {
	for i := range conds {
		if conds[i].Type == typ {
			return &conds[i]
		}
	}
	return nil
}

// A Function with a custom domain, on the real data path: IAM mode keeps its
// ForwardAuth hop on the custom hostname (ADR-0112 2.), the ACME challenge is
// not stopped by it (4.), withdrawing the route (fail closed) takes the
// hostname off the air (3.), and switching the active version moves the
// custom hostname with it. workload-auth is a stub; everything else is real.
func TestCustomDomain_FunctionKeepsIAMAuthAndFollowsItsRoute(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	stack := c.newDomainStack(ctx, t)
	auth := newAuthStub(t)
	var authAddress atomic.Pointer[string]
	authAddress.Store(&auth.addr)
	fn := c.deployFunction(ctx, t, &authAddress)
	hostname := customHostname("fn")
	bearer := http.Header{"Authorization": []string{authStubBearer}}

	// Arrange: the Function is published with its middleware chain in status.route.
	c.reconcileUntil(ctx, t, fn, "publish status.route", func(s paasv1beta1.FunctionStatus) bool {
		return s.Route != nil && s.Hostname != ""
	})
	status := c.functionStatus(ctx, t, fn)
	require.Equal(t, []string{fn.ID + "-ratelimit", fn.ID + "-bodylimit", fn.ID + "-auth", fn.ID + "-headers"}, status.Route.Middlewares)
	reference := c.eventuallyOK(ctx, t, fn.Hostname, bearer)

	// Act: claim, verify and realize the custom domain.
	created, err := stack.service.CreateCustomDomain(ctx, routing.CreateInput{
		ProjectID: fn.ProjectID, EnvironmentID: fn.EnvironmentID,
		Target: routing.Target{Kind: routingrepo.TargetKindFunction, ID: fn.ID}, Hostname: hostname,
	})
	require.NoError(t, err)
	stack.publish(created)
	stack.waitState(ctx, t, fn.ProjectID, created.ID, routing.StateActive)

	// Assert: the certificate was issued over HTTP-01 on an IAM Function, and the
	// challenge never reached the auth hop.
	view, err := stack.service.GetCustomDomain(ctx, fn.ProjectID, created.ID)
	require.NoError(t, err)
	require.NotNil(t, view.CertificateNotAfter)
	require.False(t, auth.sawContaining("acme-challenge"), "ACME challenge went through ForwardAuth")

	// Assert: with a token the custom hostname serves what the default one
	// serves; without one the auth hop refuses it.
	served := c.eventuallyOK(ctx, t, hostname, bearer)
	require.True(t, issuedByPebble(served.Issuer), "certificate issuer %q", served.Issuer)
	require.Equal(t, reference.Body, served.Body)
	denied, err := c.get(ctx, t, hostname, false)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, denied.Status, "IAM auth must not be bypassed on the custom hostname")
	require.True(t, auth.sawContaining(hostname), "the custom hostname's request never reached ForwardAuth")

	// Act: the auth hook goes missing (fail closed): the Orchestrator withdraws the route.
	empty := ""
	authAddress.Store(&empty)
	c.reconcileUntil(ctx, t, fn, "withdraw status.route", func(s paasv1beta1.FunctionStatus) bool { return s.Route == nil })

	// Assert: routing-controller takes the IngressRoute down and reports TargetNotReady.
	require.Eventuallyf(t, func() bool {
		r, err := c.getWithHeader(ctx, t, hostname, false, bearer)
		return err == nil && r.Status == http.StatusNotFound
	}, time.Minute, 2*time.Second, "the withdrawn Function is still reachable on its custom hostname")
	cdKey := types.NamespacedName{Namespace: fn.Namespace, Name: routing.CustomDomainObjectName(created.ID)}
	require.Eventually(t, func() bool {
		var cd paasv1beta1.CustomDomain
		if err := c.ctrl.Get(ctx, cdKey, &cd); err != nil {
			return false
		}
		cond := conditionOf(cd.Status.Conditions, paasv1beta1.ConditionRouteReady)
		return cond != nil && cond.Status == metav1.ConditionFalse && cond.Reason == "TargetNotReady"
	}, 30*time.Second, time.Second, "RouteReady did not become False/TargetNotReady")
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(orchestrator.TraefikIngressRouteGVK)
	c.requireGone(ctx, t, route, cdKey)

	// Act: the auth hook returns; the route is published again.
	authAddress.Store(&auth.addr)
	c.reconcileUntil(ctx, t, fn, "republish status.route", func(s paasv1beta1.FunctionStatus) bool { return s.Route != nil })
	c.eventuallyOK(ctx, t, hostname, bearer)

	// Act: a new version becomes active, while the custom hostname is polled.
	before := c.functionStatus(ctx, t, fn).Route.Name
	c.traefikPort(ctx, t, traefikAppsPort) // opened here: the poller must not call t.FailNow
	var okCount, failCount atomic.Int64
	stop, polled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(polled)
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
			}
			r, err := c.getWithHeader(ctx, t, hostname, false, bearer)
			if err == nil && r.Status == http.StatusOK {
				okCount.Add(1)
				continue
			}
			failCount.Add(1)
			t.Logf("during switch: %+v err=%v", r, err)
		}
	}()
	next := fn.Switch(ctx)
	c.reconcileUntil(ctx, t, fn, "route moves to the new version", func(s paasv1beta1.FunctionStatus) bool {
		return s.Route != nil && strings.HasSuffix(s.Route.Name, next)
	})
	time.Sleep(10 * time.Second) // let routing-controller's Function watch catch up
	close(stop)
	<-polled

	// Assert: the custom IngressRoute follows the new Revision; the window the
	// ADR flags as a risk is measured rather than assumed away.
	after := c.functionStatus(ctx, t, fn).Route.Name
	require.NotEqual(t, before, after)
	t.Logf("version switch: %d ok, %d failed requests on the custom hostname", okCount.Load(), failCount.Load())
	c.eventuallyOK(ctx, t, hostname, bearer)
	var ir unstructured.Unstructured
	ir.SetGroupVersionKind(orchestrator.TraefikIngressRouteGVK)
	require.NoError(t, c.ctrl.Get(ctx, cdKey, &ir))
	services, _, _ := unstructured.NestedSlice(ir.Object, "spec", "routes")
	require.Contains(t, services[0].(map[string]any)["services"].([]any)[0].(map[string]any)["name"], after)
}
