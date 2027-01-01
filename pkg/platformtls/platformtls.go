// Package platformtls is how a controller in a workload cluster reaches the Platform's workload
// entryPoint, which terminates TLS with a certificate of the installation's private server CA
// (deploy/cluster/cert-manager/workload-mtls.yaml, ADR-0097).
//
// A process reads one CA file (<SERVICE>_PLATFORM_CA_FILE). Without it everything stays as it is
// inside one cluster: plaintext gRPC and the system's trust roots. With it, gRPC connections use
// TLS and HTTP clients also accept that CA; the system roots stay trusted, because the same process
// reaches publicly certified endpoints (the registry) too.
package platformtls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// tokenRequestTimeout bounds a token request made through Context's client.
const tokenRequestTimeout = 10 * time.Second

// Trust is the extra trust of one installation. A nil *Trust is valid and changes nothing.
type Trust struct {
	pool *x509.CertPool
}

// Load reads the PEM bundle at caFile and adds it to the system roots. An empty path returns a nil
// Trust; a file that holds no certificate is an error, so a broken mount cannot silently leave the
// process on plaintext.
func Load(caFile string) (*Trust, error) {
	if caFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("platformtls: read CA file: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("platformtls: load system roots: %w", err)
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("platformtls: CA file %s holds no PEM certificate", caFile)
	}
	return &Trust{pool: pool}, nil
}

func (t *Trust) tlsConfig() *tls.Config {
	return &tls.Config{RootCAs: t.pool, MinVersion: tls.VersionTLS12}
}

// DialOptions switches a gRPC connection to TLS. Pass it after the dialer's own options: the later
// transport credentials win over its plaintext default.
func (t *Trust) DialOptions() []grpc.DialOption {
	if t == nil {
		return nil
	}
	return []grpc.DialOption{grpc.WithTransportCredentials(credentials.NewTLS(t.tlsConfig()))}
}

// HTTPClient returns a client with the timeout (0 means none) that accepts the CA.
func (t *Trust) HTTPClient(timeout time.Duration) *http.Client {
	client := &http.Client{Timeout: timeout}
	if t != nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = t.tlsConfig()
		client.Transport = transport
	}
	return client
}

// Context makes golang.org/x/oauth2 fetch tokens through a client that accepts the CA.
func (t *Trust) Context(ctx context.Context) context.Context {
	if t == nil {
		return ctx
	}
	return context.WithValue(ctx, oauth2.HTTPClient, t.HTTPClient(tokenRequestTimeout))
}
