package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

func TestLoadConfig_BackendTLSIsOffWhenNoTLSVarIsSet(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.BackendTLS != nil {
		t.Errorf("BackendTLS = %+v, want nil (plaintext, the same-cluster default)", cfg.BackendTLS)
	}
}

func TestLoadConfig_BackendTLSRequiresCertKeyAndCATogether(t *testing.T) {
	all := map[string]string{
		"IAM_NODEAGENT_BACKEND_TLS_CERT_FILE": "/c.pem",
		"IAM_NODEAGENT_BACKEND_TLS_KEY_FILE":  "/k.pem",
		"IAM_NODEAGENT_BACKEND_TLS_CA_FILE":   "/ca.pem",
	}
	for missing := range all {
		t.Run("missing "+missing, func(t *testing.T) {
			setRequiredEnv(t)
			for k, v := range all {
				if k != missing {
					t.Setenv(k, v)
				}
			}
			if _, err := loadConfig(); err == nil {
				t.Fatalf("loadConfig succeeded with %s unset; a partial mTLS setup must fail fast, not silently fall back to plaintext", missing)
			}
		})
	}
}

func TestLoadConfig_BackendTLSIsReadFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_NODEAGENT_BACKEND_TLS_CERT_FILE", "/c.pem")
	t.Setenv("IAM_NODEAGENT_BACKEND_TLS_KEY_FILE", "/k.pem")
	t.Setenv("IAM_NODEAGENT_BACKEND_TLS_CA_FILE", "/ca.pem")
	t.Setenv("IAM_NODEAGENT_BACKEND_TLS_SERVER_NAME", "iam-authz.platform.example")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := backendTLS{CertFile: "/c.pem", KeyFile: "/k.pem", CAFile: "/ca.pem", ServerName: "iam-authz.platform.example"}
	if cfg.BackendTLS == nil || *cfg.BackendTLS != want {
		t.Errorf("BackendTLS = %+v, want %+v", cfg.BackendTLS, want)
	}
}

func TestBackendCredentials_NilConfigIsPlaintext(t *testing.T) {
	creds, err := backendCredentials(nil)
	if err != nil {
		t.Fatal(err)
	}
	if creds.Info().SecurityProtocol != insecure.NewCredentials().Info().SecurityProtocol {
		t.Errorf("security protocol = %q, want insecure", creds.Info().SecurityProtocol)
	}
}

func TestBackendCredentials_UnreadableFilesFailAtStartup(t *testing.T) {
	_, err := backendCredentials(&backendTLS{CertFile: "/nope/c", KeyFile: "/nope/k", CAFile: "/nope/ca"})
	if err == nil {
		t.Fatal("expected an error for missing cert files")
	}
}

type pki struct {
	caPEM                    []byte
	caCert                   *x509.Certificate
	caKey                    *ecdsa.PrivateKey
	dir                      string
	clientCert, clientKey    string
	caFile                   string
	serverCertPEM, serverKey []byte
}

func newPKI(t *testing.T) *pki {
	t.Helper()
	p := &pki{dir: t.TempDir()}
	var err error
	p.caKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &p.caKey.PublicKey, p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	p.caCert, _ = x509.ParseCertificate(der)
	p.caPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	p.caFile = filepath.Join(p.dir, "ca.pem")
	os.WriteFile(p.caFile, p.caPEM, 0o600)

	p.serverCertPEM, p.serverKey = p.issue(t, 2, "localhost", x509.ExtKeyUsageServerAuth)
	cc, ck := p.issue(t, 3, "cluster-wl2", x509.ExtKeyUsageClientAuth)
	p.clientCert, p.clientKey = filepath.Join(p.dir, "c.pem"), filepath.Join(p.dir, "k.pem")
	os.WriteFile(p.clientCert, cc, 0o600)
	os.WriteFile(p.clientKey, ck, 0o600)
	return p
}

func (p *pki) issue(t *testing.T, serial int64, cn string, usage x509.ExtKeyUsage) (certPEM, keyPEM []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn},
		DNSNames: []string{cn}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.caCert, &key.PublicKey, p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
}

// startMTLSServer serves the standard health service and requires a client
// certificate signed by the test CA, as Traefik's RequireAndVerifyClientCert does.
func startMTLSServer(t *testing.T, p *pki) string {
	t.Helper()
	return startServer(t, p, true)
}

func startServer(t *testing.T, p *pki, requireClientCert bool) string {
	t.Helper()
	cert, err := tlsKeyPair(p.serverCertPEM, p.serverKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(p.caPEM)
	tc := serverTLSConfig(cert, pool, requireClientCert)
	s := grpc.NewServer(grpc.Creds(credentials.NewTLS(tc)))
	healthpb.RegisterHealthServer(s, health.NewServer())
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(lis)
	t.Cleanup(s.Stop)
	return lis.Addr().String()
}

func check(t *testing.T, addr string, creds credentials.TransportCredentials) error {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	return err
}

func TestBackendCredentials_PresentsTheClusterCertificateToAnMTLSBackend(t *testing.T) {
	p := newPKI(t)
	addr := startMTLSServer(t, p)

	creds, err := backendCredentials(&backendTLS{CertFile: p.clientCert, KeyFile: p.clientKey, CAFile: p.caFile, ServerName: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(t, addr, creds); err != nil {
		t.Fatalf("call over mTLS: %v", err)
	}
}

func TestBackendCredentials_AnMTLSBackendRejectsAPlaintextClient(t *testing.T) {
	p := newPKI(t)
	addr := startMTLSServer(t, p)

	if err := check(t, addr, insecure.NewCredentials()); err == nil {
		t.Fatal("plaintext call to an mTLS backend succeeded")
	}
}

func TestBackendCredentials_AnMTLSBackendRejectsAClientWithoutACertificate(t *testing.T) {
	p := newPKI(t)
	addr := startMTLSServer(t, p)

	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(p.caPEM)
	noCert := credentials.NewClientTLSFromCert(pool, "localhost")
	if err := check(t, addr, noCert); err == nil {
		t.Fatal("TLS call without a client certificate succeeded against a RequireAndVerifyClientCert backend")
	}
}

func TestBackendCredentials_RejectsABackendNotSignedByTheConfiguredCA(t *testing.T) {
	p, other := newPKI(t), newPKI(t)
	addr := startMTLSServer(t, other)

	creds, err := backendCredentials(&backendTLS{CertFile: p.clientCert, KeyFile: p.clientKey, CAFile: p.caFile, ServerName: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(t, addr, creds); err == nil {
		t.Fatal("call to a backend signed by a different CA succeeded")
	}
}

func tlsKeyPair(certPEM, keyPEM []byte) (tls.Certificate, error) {
	return tls.X509KeyPair(certPEM, keyPEM)
}

func serverTLSConfig(cert tls.Certificate, clientCAs *x509.CertPool, requireClientCert bool) *tls.Config {
	c := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	if requireClientCert {
		c.ClientAuth = tls.RequireAndVerifyClientCert
		c.ClientCAs = clientCAs
	}
	return c
}
