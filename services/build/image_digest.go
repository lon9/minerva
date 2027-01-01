package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/distribution/reference"
	"github.com/lon9/minerva/pkg/netguard"
)

// ErrImageNotFound means the registry answered 404 for the image reference:
// retrying cannot help, so the Build fails.
var ErrImageNotFound = errors.New("image not found in registry")

// errRegistryDenied means the registry refused the credentials it was given
// (or none were possible). The anonymous resolver treats it as transient; the
// platform registry resolver reports it as ErrImageNotFound.
var errRegistryDenied = errors.New("registry denied access")

// ImageDigestResolver pins an existing_image to "<name>@sha256:<digest>"
// (ADR-0088). A permanent problem is reported with ErrImageNotFound or
// ErrImageRegistryNotAllowed; any other error is treated as transient.
type ImageDigestResolver interface {
	ResolveDigest(ctx context.Context, image string) (string, error)
}

const (
	resolveTimeout   = 15 * time.Second
	maxResolveBody   = 1 << 20
	dockerHubDomain  = "docker.io"
	dockerHubBackend = "registry-1.docker.io"
)

// manifestAccept lists every manifest type whose digest a runtime may pull.
const manifestAccept = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.docker.distribution.manifest.v2+json"

// RegistryEndpointHost maps an image domain to the host serving its v2 API
// (docker.io is served from registry-1.docker.io).
func RegistryEndpointHost(domain string) string {
	if domain == dockerHubDomain {
		return dockerHubBackend
	}
	return domain
}

// RegistryDigestResolver resolves tags to digests with an anonymous manifest
// HEAD. It only ever contacts hosts in Allowed (the tenant chooses the image,
// never the connection target), refuses redirects and never sends credentials,
// so only public images resolve.
type RegistryDigestResolver struct {
	// Allowed holds the registry domains (as in the image reference) that may
	// be contacted, e.g. "docker.io", "ghcr.io".
	Allowed map[string]struct{}
	// Transport overrides the HTTP transport; nil uses NewGuardedTransport.
	Transport http.RoundTripper
}

// ResolveDigest implements ImageDigestResolver.
func (r *RegistryDigestResolver) ResolveDigest(ctx context.Context, image string) (string, error) {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	domain := reference.Domain(named)
	if _, ok := r.Allowed[domain]; !ok {
		return "", registryNotAllowedError(domain, r.Allowed)
	}
	if digested, ok := named.(reference.Digested); ok {
		return named.Name() + "@" + digested.Digest().String(), nil
	}
	tag := "latest"
	if tagged, ok := reference.TagNameOnly(named).(reference.Tagged); ok {
		tag = tagged.Tag()
	}
	d, err := r.headManifest(ctx, RegistryEndpointHost(domain), reference.Path(named), tag)
	if err != nil {
		return "", err
	}
	return named.Name() + "@" + d, nil
}

func (r *RegistryDigestResolver) client() *http.Client {
	transport := r.Transport
	if transport == nil {
		transport = NewGuardedTransport()
	}
	return &http.Client{
		Transport: transport,
		Timeout:   resolveTimeout,
		// A redirect could carry the request to a host the allow-list never saw.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (r *RegistryDigestResolver) headManifest(ctx context.Context, host, path, tag string) (string, error) {
	c := r.client()
	return headManifest(ctx, c, "https", host, path, tag, "", func(challenge string) (string, error) {
		return r.anonymousToken(ctx, c, challenge)
	})
}

// headManifest asks for the digest of host/path:tag with a manifest HEAD. A
// 401 is answered once through onChallenge (nil means no second attempt is
// possible), which returns the Bearer token to retry with. bearer, when set, is
// sent from the first request.
func headManifest(ctx context.Context, c *http.Client, scheme, host, path, tag, bearer string, onChallenge func(challenge string) (string, error)) (string, error) {
	manifestURL := scheme + "://" + host + "/v2/" + path + "/manifests/" + url.PathEscape(tag)
	for attempt := range 2 {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, manifestURL, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Accept", manifestAccept)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := c.Do(req)
		if err != nil {
			return "", fmt.Errorf("resolve image digest: %w", err)
		}
		_ = resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK:
			d := resp.Header.Get("Docker-Content-Digest")
			if !digestSuffix.MatchString(d) {
				return "", fmt.Errorf("resolve image digest: registry returned no valid Docker-Content-Digest")
			}
			return d, nil
		case resp.StatusCode == http.StatusNotFound:
			return "", ErrImageNotFound
		case (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && (attempt > 0 || onChallenge == nil):
			return "", fmt.Errorf("%w: registry answered %d", errRegistryDenied, resp.StatusCode)
		case resp.StatusCode == http.StatusUnauthorized && attempt == 0:
			if bearer, err = onChallenge(resp.Header.Get("WWW-Authenticate")); err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("resolve image digest: registry answered %d", resp.StatusCode)
		}
	}
	return "", errors.New("resolve image digest: registry kept demanding authentication")
}

// anonymousToken follows a Bearer challenge without credentials (public
// images). The realm must be https.
func (r *RegistryDigestResolver) anonymousToken(ctx context.Context, c *http.Client, challenge string) (string, error) {
	params, ok := parseBearerChallenge(challenge)
	if !ok {
		return "", errors.New("resolve image digest: registry requires authentication that is not an anonymous Bearer token")
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" {
		return "", errors.New("resolve image digest: token realm is not an https URL")
	}
	q := realm.Query()
	for _, k := range []string{"service", "scope"} {
		if v := params[k]; v != "" {
			q.Set(k, v)
		}
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("resolve image digest: token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("resolve image digest: token endpoint answered %d", resp.StatusCode)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResolveBody)).Decode(&body); err != nil {
		return "", fmt.Errorf("resolve image digest: token response: %w", err)
	}
	token := body.Token
	if token == "" {
		token = body.AccessToken
	}
	if token == "" {
		return "", errors.New("resolve image digest: token response has no token")
	}
	return token, nil
}

// parseBearerChallenge reads `Bearer realm="...",service="...",scope="..."`.
func parseBearerChallenge(h string) (map[string]string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(h), "Bearer ")
	if !ok {
		return nil, false
	}
	params := map[string]string{}
	for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimLeft(rest, ", ") {
		key, after, found := strings.Cut(rest, "=\"")
		if !found {
			break
		}
		val, tail, found := strings.Cut(after, "\"")
		if !found {
			break
		}
		params[strings.TrimLeft(key, ", ")] = val
		rest = tail
	}
	return params, params["realm"] != ""
}

// NewGuardedTransport dials only public addresses, so a registry or token
// realm that resolves to the cluster, a node or the metadata service is
// refused even if DNS is pointed there.
func NewGuardedTransport() http.RoundTripper {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return err
			}
			if !netguard.IsPublic(ip) {
				return fmt.Errorf("refusing to connect to non-public address %s", ip)
			}
			return nil
		},
	}
	return &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second, Proxy: nil}
}
