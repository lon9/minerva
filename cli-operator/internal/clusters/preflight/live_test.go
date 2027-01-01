package preflight_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

// clientPair is a self-signed client certificate as PEM.
func clientPair(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "cluster-admin"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

// apiServer answers discovery of the issuer and SelfSubjectReview, and records
// which credentials each review came with.
type apiServer struct {
	*httptest.Server
	authorization string
	certificates  int
	// jwks is what the keys' path answers.
	jwks string
	// jwksStatus, if set, is the refusal it answers instead.
	jwksStatus int
}

func newAPIServer(t *testing.T) *apiServer {
	t.Helper()
	s := &apiServer{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fmt.Fprint(w, `{"issuer":"https://issuer.example"}`)
		case "/openid/v1/jwks":
			s.authorization = r.Header.Get("Authorization")
			s.certificates = len(r.TLS.PeerCertificates)
			if s.jwksStatus != 0 {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(s.jwksStatus)
				return
			}
			fmt.Fprint(w, s.jwks)
		case "/apis/authentication.k8s.io/v1/selfsubjectreviews":
			s.authorization = r.Header.Get("Authorization")
			s.certificates = len(r.TLS.PeerCertificates)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"apiVersion":"authentication.k8s.io/v1","kind":"SelfSubjectReview","status":{"userInfo":{"username":"someone"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	s.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

// adminKubeconfig holds a client certificate and a token, as an
// administrator's file may.
func adminKubeconfig(t *testing.T, s *apiServer) string {
	t.Helper()
	cert, key := clientPair(t)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	b64 := base64.StdEncoding.EncodeToString
	path := filepath.Join(t.TempDir(), "kubeconfig")
	content := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: a
clusters: [{name: c, cluster: {server: %q, certificate-authority-data: %s}}]
users: [{name: u, user: {client-certificate-data: %s, client-key-data: %s, token: admin-token}}]
contexts: [{name: a, context: {cluster: c, user: u}}]
`, s.URL, b64(ca), b64(cert), b64(key))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestKubeCluster_UsernameOfTokenSendsNoOtherCredential(t *testing.T) {
	server := newAPIServer(t)
	cluster, err := preflight.NewKubeCluster(adminKubeconfig(t, server))
	if err != nil {
		t.Fatalf("NewKubeCluster: %v", err)
	}

	username, err := cluster.UsernameOfToken(context.Background(), "probe-token")

	if err != nil || username != "someone" {
		t.Fatalf("username = %q, err = %v", username, err)
	}
	if server.authorization != "Bearer probe-token" || server.certificates != 0 {
		t.Errorf("sent authorization %q and %d client certificate(s), want only the probe token",
			server.authorization, server.certificates)
	}
}

func TestKubeCluster_IssuerComesFromDiscovery(t *testing.T) {
	cluster, err := preflight.NewKubeCluster(adminKubeconfig(t, newAPIServer(t)))
	if err != nil {
		t.Fatalf("NewKubeCluster: %v", err)
	}

	issuer, err := cluster.Issuer(context.Background())

	if err != nil || issuer != "https://issuer.example" {
		t.Errorf("issuer = %q, err = %v", issuer, err)
	}
}

// iam-admin fetches the keys with the cluster's CA alone, so the operator's
// credential must not be what opens them.
func TestKubeCluster_AnonymousJWKSSendsNoCredential(t *testing.T) {
	server := newAPIServer(t)
	server.jwks = `{"keys":[{"kid":"a"},{"kid":"b"}]}`
	cluster, err := preflight.NewKubeCluster(adminKubeconfig(t, server))
	if err != nil {
		t.Fatalf("NewKubeCluster: %v", err)
	}

	keys, err := cluster.AnonymousJWKS(context.Background())

	if err != nil || keys != 2 {
		t.Fatalf("keys = %d, err = %v", keys, err)
	}
	if server.authorization != "" || server.certificates != 0 {
		t.Errorf("sent authorization %q and %d client certificate(s)", server.authorization, server.certificates)
	}
}

func TestKubeCluster_AnonymousJWKSNeedsAKey(t *testing.T) {
	for _, answer := range []string{`{"keys":[]}`, `not json`} {
		server := newAPIServer(t)
		server.jwks = answer
		cluster, err := preflight.NewKubeCluster(adminKubeconfig(t, server))
		if err != nil {
			t.Fatalf("NewKubeCluster: %v", err)
		}

		if _, err := cluster.AnonymousJWKS(context.Background()); err == nil {
			t.Errorf("%s: no error", answer)
		}
	}
}

func TestNewKubeCluster_AMissingFileIsAnError(t *testing.T) {
	if _, err := preflight.NewKubeCluster(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("want an error")
	}
}

// fakeSSHBinary puts an `ssh` first on PATH that records its arguments.
func fakeSSHBinary(t *testing.T, script string) (argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	content := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" >%q\n%s\n", argsFile, script)
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return argsFile
}

func TestExecSSH_RunsWithoutPromptsAndEndsTheOptions(t *testing.T) {
	argsFile := fakeSSHBinary(t, "echo x86_64")
	node := clusterconfig.Node{Host: "192.0.2.10", SSHUser: "ubuntu", SSHKeyFile: "/keys/id"}

	out, err := preflight.ExecSSH{}.Run(context.Background(), node, "uname -m")

	if err != nil || strings.TrimSpace(out) != "x86_64" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Split(strings.TrimSpace(string(raw)), "\n"), " ")
	for _, want := range []string{"BatchMode=yes", "IdentitiesOnly=yes", "-i /keys/id", "-l ubuntu", "-- 192.0.2.10 uname -m"} {
		if !strings.Contains(got, want) {
			t.Errorf("ssh arguments %q lack %q", got, want)
		}
	}
}

func TestExecSSH_AFailureCarriesWhatSSHPrinted(t *testing.T) {
	fakeSSHBinary(t, "echo 'Permission denied (publickey).' >&2; exit 255")

	_, err := preflight.ExecSSH{}.Run(context.Background(), clusterconfig.Node{Host: "h", SSHUser: "u"}, "true")

	if err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("err = %v", err)
	}
}

// A refusal of a path that is no API reads as "unknown" alone.
func TestKubeCluster_AnonymousJWKSNamesTheStatusOfARefusal(t *testing.T) {
	server := newAPIServer(t)
	server.jwksStatus = http.StatusForbidden
	cluster, err := preflight.NewKubeCluster(adminKubeconfig(t, server))
	if err != nil {
		t.Fatalf("NewKubeCluster: %v", err)
	}

	_, err = cluster.AnonymousJWKS(context.Background())

	if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Errorf("err = %v, want the status", err)
	}
}
