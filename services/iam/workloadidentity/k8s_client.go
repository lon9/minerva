package workloadidentity

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// NewInClusterClient returns an http.Client for the Kubernetes API server's
// JWKS endpoint, which requires authentication in-cluster. It authenticates
// with the pod's service account token and, when caFile is set, trusts only
// that CA (the API server's cert is not chained to a public root).
//
// The token is re-read on every request because the kubelet rotates the
// projected file in place. Redirects are not followed so the credential can
// never be forwarded to another host. The client is meant for the JWKS URL
// only: sharing it with other upstreams (e.g. Hydra) would leak the token.
func NewInClusterClient(tokenFile, caFile string, timeout time.Duration) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if caFile != "" {
		pool, err := loadCAPool(caFile)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{
		Timeout:       timeout,
		Transport:     &bearerFileTransport{base: transport, tokenFile: tokenFile},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func loadCAPool(caFile string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: read CA file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("workloadidentity: CA file contains no valid certificates")
	}
	return pool, nil
}

type bearerFileTransport struct {
	base      http.RoundTripper
	tokenFile string
}

func (t *bearerFileTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := os.ReadFile(t.tokenFile)
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: read service account token: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return nil, errors.New("workloadidentity: service account token file is empty")
	}
	// RoundTrippers must not mutate the caller's request.
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+token)
	return t.base.RoundTrip(clone)
}
