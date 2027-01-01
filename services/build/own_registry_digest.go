package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/distribution/reference"
)

// PullTokenIssuer issues a short-lived credential limited to pulling one
// repository of a project on the platform registry.
type PullTokenIssuer interface {
	IssuePullToken(ctx context.Context, projectID, repository string) (string, error)
}

// OwnImageDigestResolver pins an existing_image on the platform registry to
// "<name>@sha256:<digest>" for one project (ADR-0088). ErrImageNotFound covers
// a missing repository and a refused pull alike.
type OwnImageDigestResolver interface {
	ResolveOwnDigest(ctx context.Context, projectID, image string) (string, error)
}

// OwnRegistryDigestResolver resolves tags on the platform registry. Unlike
// RegistryDigestResolver it authenticates with a pull token for the Build's own
// project repository, and it dials the operator-configured Host directly: the
// in-cluster registry is a private address the public guard would refuse, and
// the tenant never chooses the connection target.
type OwnRegistryDigestResolver struct {
	// Host is the platform registry as it appears in image references.
	Host   string
	Tokens PullTokenIssuer
	// PlainHTTP reaches the registry over http, for a development registry
	// without TLS. Never set it in production.
	PlainHTTP bool
	// Transport overrides the HTTP transport; nil uses a transport that ignores
	// proxy environment variables, so the pull token only goes to Host.
	Transport http.RoundTripper
}

var _ OwnImageDigestResolver = (*OwnRegistryDigestResolver)(nil)

// ResolveOwnDigest implements OwnImageDigestResolver.
func (r *OwnRegistryDigestResolver) ResolveOwnDigest(ctx context.Context, projectID, image string) (string, error) {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	if domain := reference.Domain(named); domain != r.Host {
		return "", fmt.Errorf("%w: registry %q is not the platform registry", ErrImageRegistryNotAllowed, domain)
	}
	if err := validateOwnRegistryScope(image, r.Host, projectID); err != nil {
		return "", err
	}
	if digested, ok := named.(reference.Digested); ok {
		return named.Name() + "@" + digested.Digest().String(), nil
	}
	tag := "latest"
	if tagged, ok := reference.TagNameOnly(named).(reference.Tagged); ok {
		tag = tagged.Tag()
	}
	repository := strings.TrimPrefix(reference.Path(named), projectID+"/")
	token, err := r.Tokens.IssuePullToken(ctx, projectID, repository)
	if err != nil {
		return "", err
	}
	scheme := "https"
	if r.PlainHTTP {
		scheme = "http"
	}
	transport := r.Transport
	if transport == nil {
		transport = &http.Transport{Proxy: nil, TLSHandshakeTimeout: 10 * time.Second}
	}
	c := &http.Client{
		Transport: transport,
		Timeout:   resolveTimeout,
		// A redirect could carry the pull token to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	d, err := headManifest(ctx, c, scheme, r.Host, reference.Path(named), tag, token, nil)
	if errors.Is(err, errRegistryDenied) {
		// The tenant sees only "not found"; keep the real answer for operators,
		// since a registry auth misconfiguration looks the same.
		slog.WarnContext(ctx, "build: platform registry refused the pull token", "project_id", projectID, "image", image, "error", err)
		return "", ErrImageNotFound
	}
	if err != nil {
		return "", err
	}
	return named.Name() + "@" + d, nil
}
