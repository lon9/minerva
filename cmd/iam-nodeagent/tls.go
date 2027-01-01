package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"

	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

// backendTLS is the mutual-TLS setup for the connection to the real IAM Authz.
// A workload cluster's Node Agent reaches the Platform's IAM Authz through the
// Traefik workload entryPoint (RequireAndVerifyClientCert); IAM Authz itself
// speaks plaintext gRPC and has no caller authentication, so this connection
// is the only place the cluster proves who it is. Same-cluster deployments
// leave every variable unset and keep the plaintext connection.
type backendTLS struct {
	CertFile   string
	KeyFile    string
	CAFile     string
	ServerName string
}

// loadBackendTLS reads IAM_NODEAGENT_BACKEND_TLS_{CERT,KEY,CA}_FILE and
// _SERVER_NAME. None set returns nil (plaintext). A partial setup is an error:
// falling back to plaintext when someone meant to configure mTLS would send
// authorization checks unauthenticated and unencrypted.
func loadBackendTLS() (*backendTLS, error) {
	t := backendTLS{
		CertFile:   os.Getenv("IAM_NODEAGENT_BACKEND_TLS_CERT_FILE"),
		KeyFile:    os.Getenv("IAM_NODEAGENT_BACKEND_TLS_KEY_FILE"),
		CAFile:     os.Getenv("IAM_NODEAGENT_BACKEND_TLS_CA_FILE"),
		ServerName: os.Getenv("IAM_NODEAGENT_BACKEND_TLS_SERVER_NAME"),
	}
	if t == (backendTLS{}) {
		return nil, nil
	}
	for name, v := range map[string]string{
		"IAM_NODEAGENT_BACKEND_TLS_CERT_FILE": t.CertFile,
		"IAM_NODEAGENT_BACKEND_TLS_KEY_FILE":  t.KeyFile,
		"IAM_NODEAGENT_BACKEND_TLS_CA_FILE":   t.CAFile,
	} {
		if v == "" {
			return nil, fmt.Errorf("iam-nodeagent: %s is required when any IAM_NODEAGENT_BACKEND_TLS_* variable is set", name)
		}
	}
	return &t, nil
}

// backendCredentials builds the gRPC transport credentials for the backend.
// A nil cfg is plaintext. Unreadable or invalid files fail here, at startup.
func backendCredentials(cfg *backendTLS) (credentials.TransportCredentials, error) {
	if cfg == nil {
		return insecure.NewCredentials(), nil
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("iam-nodeagent: load backend client certificate: %w", err)
	}
	caPEM, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		return nil, fmt.Errorf("iam-nodeagent: read backend CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("iam-nodeagent: backend CA file %s has no PEM certificate", cfg.CAFile)
	}
	return credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		ServerName:   cfg.ServerName,
		MinVersion:   tls.VersionTLS13,
	}), nil
}
