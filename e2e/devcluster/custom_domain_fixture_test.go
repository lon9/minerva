package devcluster

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	routingdbtest "github.com/lon9/minerva/db/routing/dbtest"
	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/orchestrator"
	"github.com/lon9/minerva/services/routing"
)

const (
	// customDomainSuffix is the zone routing.sh points at the tenant Traefik;
	// Pebble and cert-manager resolve every name under it through CoreDNS.
	customDomainSuffix = "custom-e2e.test"
	// probeAddr stands in for the cluster's public entry point. The fake DNS
	// hands it to routing-probe and to every domain whose owner "pointed" it at us.
	probeAddr = "192.0.2.10"
	probeHost = "routing-probe.apps.example.test"

	routingControllerSA = "routing-controller"
	// traefikAppsPort and traefikAppsHTTPPort are the container ports behind
	// the Service's 443 and 80 (deploy/dev/traefik/apps/values.yaml).
	traefikAppsPort     = 9443
	traefikAppsHTTPPort = 9080

	pebbleIssuerName = "Pebble"
	domainTimeout    = 4 * time.Minute
)

// fakeDNS is the public DNS as the domain owners would configure it. The
// Checker resolves through it; everything else (cert-manager, Pebble, Traefik)
// is real and resolves through the cluster's CoreDNS.
type fakeDNS struct {
	mu    sync.Mutex
	txt   map[string][]string
	addrs map[string][]netip.Addr
}

func newFakeDNS() *fakeDNS {
	d := &fakeDNS{txt: map[string][]string{}, addrs: map[string][]netip.Addr{}}
	d.addrs[probeHost] = []netip.Addr{netip.MustParseAddr(probeAddr)}
	return d
}

// addTXT publishes one more TXT value at name; owners of competing claims
// publish different values at the same name.
func (d *fakeDNS) addTXT(name, value string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.txt[name] = append(d.txt[name], value)
}

func (d *fakeDNS) removeTXT(name, value string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	kept := make([]string, 0, len(d.txt[name]))
	for _, v := range d.txt[name] {
		if v != value {
			kept = append(kept, v)
		}
	}
	d.txt[name] = kept
}

// pointAtPlatform is the owner's CNAME to the Application's default hostname,
// which resolves to the entry-point addresses.
func (d *fakeDNS) pointAtPlatform(host string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.addrs[host] = []netip.Addr{netip.MustParseAddr(probeAddr)}
}

func notFound(name string) error { return &net.DNSError{Name: name, IsNotFound: true} }

func (d *fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if v, ok := d.txt[name]; ok {
		return v, nil
	}
	return nil, notFound(name)
}

func (d *fakeDNS) LookupAddrs(_ context.Context, host string) ([]netip.Addr, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if v, ok := d.addrs[host]; ok {
		return v, nil
	}
	return nil, notFound(host)
}

func (d *fakeDNS) LookupCAA(context.Context, string) ([]routing.CAARecord, error) { return nil, nil }

// onlyCluster serves one workload cluster, whatever its id.
type onlyCluster struct{ c client.Client }

func (o onlyCluster) Client(string) (client.Client, error) { return o.c, nil }

type staticClusterResolver struct{}

func (staticClusterResolver) ClusterID(context.Context, string) (string, error) { return "dev", nil }

// domainStack is the Routing Service as one cluster sees it: the real Service,
// Verifier and Syncer on a real Postgres, the real KubeRealizer and Kubernetes
// adapters on the dev cluster, and the real routing-controller binary running
// with its own ServiceAccount's RBAC. Only DNS is faked.
type domainStack struct {
	c        *cluster
	dns      *fakeDNS
	service  *routing.Service
	store    *routingrepo.CustomDomainRepository
	verifier *routing.Verifier
	syncer   *routing.Syncer
	logs     *bytes.Buffer
}

// requireCustomDomainInfra skips unless `make dev-cluster-up FEATURES=routing` was run.
func (c *cluster) requireCustomDomainInfra(ctx context.Context, t *testing.T) {
	t.Helper()
	c.requireNoInClusterController(t, "paas-system", "orchestrator")
	c.requireNoInClusterController(t, "routing", "routing-controller")
	var issuer unstructured.Unstructured
	issuer.SetGroupVersionKind(schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "ClusterIssuer"})
	err := c.ctrl.Get(ctx, types.NamespacedName{Name: routing.DefaultIssuerName}, &issuer)
	if err != nil {
		t.Skipf("ClusterIssuer %s not found (%v); run `make dev-cluster-up FEATURES=routing`", routing.DefaultIssuerName, err)
	}
	server, _, _ := unstructured.NestedString(issuer.Object, "spec", "acme", "server")
	if !strings.Contains(server, "pebble") {
		t.Skipf("ClusterIssuer %s does not point at Pebble (%s); run `make dev-cluster-up FEATURES=routing`", routing.DefaultIssuerName, server)
	}
	var crd paasv1beta1.CustomDomainList
	if err := c.ctrl.List(ctx, &crd, client.Limit(1)); err != nil {
		t.Skipf("CustomDomain CRD unavailable (%v); run `make dev-cluster-up`", err)
	}
}

func (c *cluster) newDomainStack(ctx context.Context, t *testing.T) *domainStack {
	t.Helper()
	c.requireCustomDomainInfra(ctx, t)

	pool := routingdbtest.NewPostgres(t)
	store := routingrepo.NewCustomDomainRepository(pool)
	dns := newFakeDNS()
	kube := onlyCluster{c.ctrl}
	checker := &routing.Checker{Resolver: dns, ProbeHost: probeHost, AllowedCAA: "pebble.test", Now: time.Now}
	realizer := &routing.KubeRealizer{Kube: kube}
	targets := &routing.KubeTargetDirectory{Clusters: staticClusterResolver{}, Kube: kube}
	service := &routing.Service{
		Store: store, Targets: targets, Clusters: staticClusterResolver{}, Certs: &routing.KubeCertificateReader{Kube: kube},
		Blocklist: routingrepo.NewBlockedHostnameRepository(pool),
		Policy:    routing.HostnamePolicy{AppsBaseDomain: "apps.example.test"},
		Checker:   checker, Realizer: realizer, Now: time.Now,
	}
	s := &domainStack{
		c: c, dns: dns, service: service, store: store,
		verifier: &routing.Verifier{Store: store, Checker: checker, Realizer: realizer, Now: time.Now},
		syncer: &routing.Syncer{
			Store: store, Reader: &routing.KubeRealizationReader{Kube: kube}, Realizer: realizer, Targets: targets, Now: time.Now,
		},
	}
	s.startRoutingController(ctx, t)
	return s
}

// startRoutingController compiles cmd/routing-controller and runs it as a
// subprocess under the routing-controller ServiceAccount (workload-rbac/routing),
// the way it runs in a workload cluster, so a missing RBAC rule fails the test.
func (s *domainStack) startRoutingController(ctx context.Context, t *testing.T) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "routing-controller")
	out, err := exec.Command("go", "build", "-o", bin, "../../cmd/routing-controller").CombinedOutput()
	require.NoError(t, err, string(out))

	// workload-rbac/routing assumes the control-plane namespace exists (the Helm chart makes it).
	_, err = s.c.typed.CoreV1().Namespaces().Create(ctx,
		&corev1.Namespace{Name: webhookNamespace}, metav1.CreateOptions{})
	require.True(t, err == nil || apierrors.IsAlreadyExists(err), "create namespace %s: %v", webhookNamespace, err)

	cfg := s.c.serviceAccountConfig(ctx, t, routingControllerSA, "routing")
	s.logs = &bytes.Buffer{}
	cmd := exec.CommandContext(ctx, bin)
	cmd.Stdout, cmd.Stderr = s.logs, s.logs
	cmd.Env = append(os.Environ(),
		"KUBECONFIG="+controllerKubeconfig(t, cfg),
		"ROUTING_CONTROLLER_METRICS_ADDR=127.0.0.1:0",
	)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	// Registered after the kill, so it runs before it (and after the Environment
	// cleanups): the controller must still be alive while the CRDs are deleted, and a
	// leftover CRD would keep its Namespace Terminating.
	t.Cleanup(func() { s.c.drainCustomDomains(t) })
}

// drainCustomDomains deletes the test zone's CustomDomains and waits for
// routing-controller to finalize them, stripping the finalizer of any that
// outlive the wait (a failed test may leave one the controller cannot finish).
func (c *cluster) drainCustomDomains(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var list paasv1beta1.CustomDomainList
	if err := c.ctrl.List(ctx, &list); err != nil {
		t.Logf("drain custom domains: %v", err)
		return
	}
	var mine []paasv1beta1.CustomDomain
	for _, d := range list.Items {
		if strings.HasSuffix(d.Spec.Hostname, "."+customDomainSuffix) {
			mine = append(mine, d)
			_ = c.ctrl.Delete(ctx, d.DeepCopy())
		}
	}
	for _, d := range mine {
		key := client.ObjectKeyFromObject(&d)
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			var got paasv1beta1.CustomDomain
			if apierrors.IsNotFound(c.ctrl.Get(ctx, key, &got)) {
				break
			}
			time.Sleep(time.Second)
		}
		var got paasv1beta1.CustomDomain
		if err := c.ctrl.Get(ctx, key, &got); err == nil {
			got.Finalizers = nil
			_ = c.ctrl.Update(ctx, &got)
		}
	}
}

// advance runs one pass of the workers routing-admin runs on a timer.
func (s *domainStack) advance(ctx context.Context) error {
	if _, err := s.verifier.RunOnce(ctx); err != nil {
		return err
	}
	return s.syncer.SyncOnce(ctx)
}

// waitState drives the workers until the domain reaches want. On timeout it
// fails with the claim's state and what cert-manager says about the
// certificate, which is where an issuance problem shows first.
func (s *domainStack) waitState(ctx context.Context, t *testing.T, projectID, domainID string, want routing.State) routing.DomainView {
	t.Helper()
	var view routing.DomainView
	deadline := time.Now().Add(domainTimeout)
	for {
		if err := s.advance(ctx); err != nil {
			t.Logf("advance: %v", err)
		}
		v, err := s.service.GetCustomDomain(ctx, projectID, domainID)
		if err != nil {
			t.Logf("get: %v", err)
		} else if view = v; v.State == want {
			return v
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			t.Fatalf("domain %s did not reach %s: state %s %q\n%s\nrouting-controller log:\n%s",
				domainID, want, view.State, view.FailureReason, s.c.describeCertificates(context.WithoutCancel(ctx), view.EnvironmentID), s.logs.String())
		}
		time.Sleep(2 * time.Second)
	}
}

// describeCertificates summarizes the cert-manager objects of an Environment's
// Namespace: each Certificate, Order and Challenge with its reason and state.
func (c *cluster) describeCertificates(ctx context.Context, environmentID string) string {
	ns := paasv1beta1.NamespaceName(environmentID)
	var b strings.Builder
	for _, kind := range []string{"Certificate", "Order", "Challenge"} {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: kind + "List"})
		if kind != "Certificate" {
			list.SetGroupVersionKind(schema.GroupVersionKind{Group: "acme.cert-manager.io", Version: "v1", Kind: kind + "List"})
		}
		if err := c.ctrl.List(ctx, list, client.InNamespace(ns)); err != nil {
			fmt.Fprintf(&b, "%s: list: %v\n", kind, err)
			continue
		}
		for _, item := range list.Items {
			status, _, _ := unstructured.NestedMap(item.Object, "status")
			fmt.Fprintf(&b, "%s %s: %v\n", kind, item.GetName(), status)
		}
	}
	return b.String()
}

// publish makes the owner's DNS records exist, as dns_instructions told them to.
func (s *domainStack) publish(v routing.DomainView) {
	for _, r := range v.DNSRecords {
		switch r.Type {
		case "TXT":
			s.dns.addTXT(r.Name, r.Value)
		case "CNAME", "A":
			s.dns.pointAtPlatform(r.Name)
		}
	}
}

// unpublishOwnership removes the domain's ownership TXT, as an owner who lost
// or gave up the hostname would.
func (s *domainStack) unpublishOwnership(v routing.DomainView) {
	for _, r := range v.DNSRecords {
		if r.Type == "TXT" {
			s.dns.removeTXT(r.Name, r.Value)
		}
	}
}

// webApp is a running web Application in an Environment of its own, deployed by
// the real ApplicationReconciler, so Application.status.route and the default
// hostname's IngressRoute are exactly what the Orchestrator publishes.
type webApp struct {
	ProjectID, EnvironmentID, Namespace, ID string
	// DefaultHost is the Application's default hostname under the apps domain.
	DefaultHost string
	// Body is what the Application answers, so a request shows who served it.
	Body string
}

// deployWebApp creates an Environment, an Application with an active Release,
// and runs the ApplicationReconciler against them until the Deployment is Ready.
func (c *cluster) deployWebApp(ctx context.Context, t *testing.T, label string) webApp {
	t.Helper()
	projectID, environmentID := c.environmentIDs(ctx, t)
	return c.deployWebAppIn(ctx, t, projectID, environmentID, label)
}

func (c *cluster) deployWebAppIn(ctx context.Context, t *testing.T, projectID, environmentID, label string) webApp {
	t.Helper()
	// PUBLIC: the fixture probes the route directly, with no workload-auth in the cluster.
	return c.deployWebAppWithAccess(ctx, t, projectID, environmentID, label, paasv1beta1.ApplicationAuthPublic, "")
}

// deployWebAppWithAccess is deployWebAppIn with the Application's access mode and,
// for IAM, the workload-auth address the Orchestrator wires into the route.
func (c *cluster) deployWebAppWithAccess(ctx context.Context, t *testing.T, projectID, environmentID, label string, auth paasv1beta1.ApplicationAuth, authAddress string) webApp {
	t.Helper()
	ns := paasv1beta1.NamespaceName(environmentID)
	appID, relID, buildID := workloadid.New(workloadid.Application), workloadid.New(workloadid.Release), workloadid.New(workloadid.Build)
	hostLabel := label + "-" + strings.TrimPrefix(appID, "app-")
	body := "hello-from-" + hostLabel

	// An image Build records an existing image, so no build Pod is needed.
	build := &paasv1beta1.Build{
		Name: buildID, Namespace: ns,
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "web"},
			Source:      paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: webImage},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, build))
	build.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: webImage}
	require.NoError(t, c.ctrl.Status().Update(ctx, build))

	app := &paasv1beta1.Application{
		Name: appID, Namespace: ns,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID,
			paasv1beta1.LabelHostname: hostLabel,
		},
		Spec: paasv1beta1.ApplicationSpec{
			Name: label, DisplayName: label, Kind: paasv1beta1.ApplicationKindWeb, ActiveReleaseRef: relID,
			Access: &paasv1beta1.ApplicationAccess{Auth: auth},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))
	rel := &paasv1beta1.Release{
		Name: relID, Namespace: ns,
		Spec: paasv1beta1.ReleaseSpec{
			ApplicationRef: appID, BuildRef: buildID,
			Container: paasv1beta1.ContainerSpec{
				Port:    8080,
				Command: []string{"sh", "-c", `printf '%s' "$NGINX_CONF" > /tmp/nginx.conf && exec nginx -c /tmp/nginx.conf -g 'daemon off; pid /tmp/nginx.pid;'`},
				Env:     []paasv1beta1.EnvVar{{Name: "NGINX_CONF", Value: nginxReturning(body)}},
			},
			RolloutStrategy: paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, rel))

	cfg := c.config
	cfg.WorkloadAuthAddress = authAddress
	reconciler := &orchestrator.ApplicationReconciler{Client: c.ctrl, Config: cfg}
	req := ctrl.Request{Namespace: ns, Name: appID}
	require.Eventuallyf(t, func() bool {
		if _, err := reconciler.Reconcile(ctx, req); err != nil {
			t.Logf("reconcile %s: %v", appID, err)
			return false
		}
		var got paasv1beta1.Application
		if err := c.ctrl.Get(ctx, req.NamespacedName, &got); err != nil {
			return false
		}
		return got.Status.Route != nil && got.Status.ReadyReplicas > 0
	}, 3*time.Minute, 2*time.Second, "Application %s/%s did not become ready", ns, appID)
	return webApp{
		ProjectID: projectID, EnvironmentID: environmentID, Namespace: ns, ID: appID,
		DefaultHost: hostLabel + "." + c.config.AppsBaseDomain, Body: body,
	}
}

// reply is what one HTTP(S) request to Traefik returned.
type reply struct {
	Status   int
	Body     string
	Location string
	// Issuer is the common name of the certificate Traefik presented; "" for plain HTTP.
	Issuer string
}

// traefikPort forwards a local port to a container port of the Traefik Pod,
// since a test process cannot reach the ClusterIP. Requests carry the real
// hostname as SNI and Host, so Traefik routes them as it would from the internet.
func (c *cluster) traefikPort(ctx context.Context, t *testing.T, containerPort int) int {
	t.Helper()
	key := fmt.Sprintf("%s/%d", t.Name(), containerPort)
	if local, ok := traefikForwards.Load(key); ok {
		return local.(int)
	}
	pods, err := c.typed.CoreV1().Pods("traefik").List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=traefik"})
	require.NoError(t, err)
	require.NotEmpty(t, pods.Items, "no Traefik Pod")
	pod := pods.Items[0]

	transport, upgrader, err := spdy.RoundTripperFor(c.cfg)
	require.NoError(t, err)
	u := c.typed.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("portforward").URL()
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, u)

	stop, ready := make(chan struct{}), make(chan struct{})
	fw, err := portforward.NewOnAddresses(dialer, []string{"127.0.0.1"}, []string{fmt.Sprintf("0:%d", containerPort)}, stop, ready, io.Discard, io.Discard)
	require.NoError(t, err)
	errc := make(chan error, 1)
	go func() { errc <- fw.ForwardPorts() }()
	select {
	case <-ready:
	case err := <-errc:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("port-forward to Traefik timed out")
	}
	t.Cleanup(func() {
		traefikForwards.Delete(key)
		close(stop)
	})
	ports, err := fw.GetPorts()
	require.NoError(t, err)
	traefikForwards.Store(key, int(ports[0].Local))
	return int(ports[0].Local)
}

// traefikForwards remembers each test's port-forward, keyed by test name and
// container port, so polling does not open one per request.
var traefikForwards sync.Map

// get requests https://host/ from Traefik's apps entryPoint (or http://host/
// from appshttp when plain is set) without following redirects.
func (c *cluster) get(ctx context.Context, t *testing.T, host string, plain bool) (reply, error) {
	t.Helper()
	return c.getWithHeader(ctx, t, host, plain, nil)
}

// getWithHeader is get with extra request headers (e.g. Authorization).
func (c *cluster) getWithHeader(ctx context.Context, t *testing.T, host string, plain bool, header http.Header) (reply, error) {
	t.Helper()
	scheme, port := "https", c.traefikPort(ctx, t, traefikAppsPort)
	if plain {
		scheme, port = "http", c.traefikPort(ctx, t, traefikAppsHTTPPort)
	}
	var issuer string
	httpClient := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, fmt.Sprintf("127.0.0.1:%d", port))
			},
			// The certificate is checked below, by issuer: Pebble's root is not
			// in any trust store, and the default wildcard is self-signed.
			TLSClientConfig: &tls.Config{
				ServerName: host, InsecureSkipVerify: true, //nolint:gosec // the issuer is asserted by the caller
				VerifyConnection: func(cs tls.ConnectionState) error {
					issuer = cs.PeerCertificates[0].Issuer.CommonName
					return nil
				},
			},
			DisableKeepAlives: true,
		},
	}
	u := url.URL{Scheme: scheme, Host: host, Path: "/"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return reply{}, err
	}
	maps.Copy(req.Header, header)
	resp, err := httpClient.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return reply{}, err
	}
	return reply{Status: resp.StatusCode, Body: strings.TrimSpace(string(body)), Location: resp.Header.Get("Location"), Issuer: issuer}, nil
}

// eventuallyServes waits until https://host/ answers 200 with body.
func (c *cluster) eventuallyServes(ctx context.Context, t *testing.T, host, body string) reply {
	t.Helper()
	var last reply
	var lastErr error
	require.Eventuallyf(t, func() bool {
		last, lastErr = c.get(ctx, t, host, false)
		return lastErr == nil && last.Status == http.StatusOK && last.Body == body
	}, time.Minute, 2*time.Second, "https://%s/ did not serve %q (last %+v, err %v)", host, body, last, lastErr)
	return last
}

// customHostname is a unique hostname under the zone routing.sh resolves.
func customHostname(prefix string) string {
	return prefix + "-" + uuid.New().String()[:8] + "." + customDomainSuffix
}

// requireGone waits until the named object is absent.
func (c *cluster) requireGone(ctx context.Context, t *testing.T, obj client.Object, key types.NamespacedName) {
	t.Helper()
	require.Eventuallyf(t, func() bool {
		return apierrors.IsNotFound(c.ctrl.Get(ctx, key, obj))
	}, 2*time.Minute, time.Second, "%T %s was not deleted", obj, key)
}

// nginxReturning is an nginx config that answers every request with body and
// needs no writable document root.
func nginxReturning(body string) string {
	return fmt.Sprintf("events {}\nhttp { server { listen 8080; location / { return 200 %q; } } }\n", body)
}
