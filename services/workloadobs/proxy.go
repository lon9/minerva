package workloadobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/time/rate"
	"k8s.io/client-go/rest"

	"github.com/lon9/minerva/pkg/kubeclient"
)

// ProxyTarget names a Service reached through the apiserver's service proxy
// (ADR-0099). The RBAC of the credential is limited to exactly these Services.
type ProxyTarget struct {
	Namespace string
	Service   string
	Port      string
}

// path is the proxy prefix every request to the Service starts with.
func (t ProxyTarget) path() string {
	return fmt.Sprintf("/api/v1/namespaces/%s/services/%s:%s/proxy", t.Namespace, t.Service, t.Port)
}

var (
	proxyNamePart = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	proxyPortPart = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// Validate refuses a target whose parts could change the proxy path: they are put into it
// verbatim, so a "/" or "?" could reach a Service the credential's RBAC does not name.
func (t ProxyTarget) Validate() error {
	if !proxyNamePart.MatchString(t.Namespace) || !proxyNamePart.MatchString(t.Service) || !proxyPortPart.MatchString(t.Port) {
		return fmt.Errorf("proxy target %s/%s:%s: namespace and service must be DNS labels and port a number", t.Namespace, t.Service, t.Port)
	}
	return nil
}

// ClusterTransport hands out an HTTP client that authenticates to a workload
// cluster's apiserver, and the apiserver's base URL.
type ClusterTransport interface {
	HTTPClient(clusterID string) (*http.Client, *url.URL, error)
}

// RegistryTransport is a ClusterTransport over the per-cluster kubeconfigs the
// admin services already use (kubeclient.Registry).
type RegistryTransport struct {
	registry *kubeclient.Registry

	mu      sync.Mutex
	clients map[string]*clusterHTTP
}

type clusterHTTP struct {
	client      *http.Client
	base        *url.URL
	fingerprint string // of the kubeconfig the client was built from
}

// NewRegistryTransport serves the clusters in registry.
func NewRegistryTransport(registry *kubeclient.Registry) *RegistryTransport {
	return &RegistryTransport{registry: registry, clients: map[string]*clusterHTTP{}}
}

// HTTPClient builds the client on first use and reuses it until the cluster's
// kubeconfig changes, when it builds it again. The client carries
// no overall timeout: a follow stream is long-lived, so callers bound a call
// with its context instead.
func (r *RegistryTransport) HTTPClient(clusterID string) (*http.Client, *url.URL, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fingerprint := r.registry.Fingerprint(clusterID)
	if c, ok := r.clients[clusterID]; ok && c.fingerprint == fingerprint {
		return c.client, c.base, nil
	}
	cfg, err := r.registry.RESTConfig(clusterID)
	if err != nil {
		return nil, nil, err
	}
	cfg.Timeout = 0
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("build http client for cluster %q: %w", clusterID, err)
	}
	client := withoutRedirects(httpClient)
	client.Transport = newRateLimitedTransport(client.Transport, cfg.QPS, cfg.Burst)
	host := cfg.Host
	if !strings.Contains(host, "://") {
		host = "https://" + host
	}
	base, err := url.Parse(host)
	if err != nil {
		return nil, nil, fmt.Errorf("cluster %q apiserver address %q: %w", clusterID, cfg.Host, err)
	}
	r.clients[clusterID] = &clusterHTTP{client: client, base: base, fingerprint: fingerprint}
	return client, base, nil
}

// rateLimitedTransport holds each request until the client-side limiter admits
// it. rest.HTTPClientFor builds a client without the limiter that a rest client
// carries, so without this the service-proxy queries would be bounded only by
// the apiserver's own flow control. A follow stream counts once, at its start.
type rateLimitedTransport struct {
	next    http.RoundTripper
	limiter *rate.Limiter
}

func newRateLimitedTransport(next http.RoundTripper, qps float32, burst int) http.RoundTripper {
	if qps <= 0 || burst <= 0 {
		return next
	}
	return &rateLimitedTransport{next: next, limiter: rate.NewLimiter(rate.Limit(qps), burst)}
}

func (t *rateLimitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.limiter.Wait(req.Context()); err != nil {
		return nil, fmt.Errorf("client-side rate limit: %w", err)
	}
	return t.next.RoundTrip(req)
}

// withoutRedirects returns a copy of c that hands back a redirect response
// instead of following it, so the cluster credential only ever goes where
// proxyGet aimed it.
func withoutRedirects(c *http.Client) *http.Client {
	out := *c
	out.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &out
}

// errBodyTooLarge marks a response body that exceeded its cap.
var errBodyTooLarge = errors.New("response body too large")

// capReader fails, rather than silently truncating, once more than limit bytes
// have been read.
type capReader struct {
	r         io.Reader
	remaining int64
}

func capBody(r io.Reader, limit int64) io.Reader { return &capReader{r: r, remaining: limit} }

func (c *capReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.remaining -= int64(n)
	if c.remaining < 0 {
		return n, errBodyTooLarge
	}
	return n, err
}

// proxyGet issues a GET to path on target in clusterID. A non-200 status or a
// transport failure is ErrBackendUnavailable; the response body is never put
// in the error, since it comes from an internal service. The caller closes the
// returned body.
func proxyGet(ctx context.Context, transport ClusterTransport, clusterID string, target ProxyTarget, path string, params url.Values) (*http.Response, error) {
	client, base, err := transport.HTTPClient(clusterID)
	if err != nil {
		return nil, fmt.Errorf("%w: cluster %q: %w", ErrBackendUnavailable, clusterID, err)
	}
	u := *base
	u.Path = strings.TrimSuffix(base.Path, "/") + target.path() + path
	u.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrBackendUnavailable, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		// The *url.Error text carries the whole request URL, which includes the
		// caller's filter text; keep only the cause.
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("%w: %w", ErrBackendUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: %s%s returned HTTP %d", ErrBackendUnavailable, target.Service, path, resp.StatusCode)
	}
	return resp, nil
}
