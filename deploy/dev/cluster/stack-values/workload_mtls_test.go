package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// workload-mtls.sh issues the certificates for the Traefik workload entryPoint's mTLS gRPC route
// to IAM Authz: a server certificate, and one client certificate per workload cluster signed by a
// separate client CA. The tests run it with real openssl against a temporary directory.

func runWorkloadMTLS(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("needs openssl")
	}
	cmd := exec.Command("bash", append([]string{"../workload-mtls.sh"}, args...)...)
	cmd.Env = append(os.Environ(), "WORKLOAD_MTLS_DIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("workload-mtls.sh %v: %v\n%s", args, err, out)
	}
}

func opensslOK(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := exec.Command("openssl", args...).CombinedOutput()
	return string(out), err
}

func TestWorkloadMTLSServerCertificateIsForTheIAMAuthzHostAndSignedByItsOwnCA(t *testing.T) {
	dir := t.TempDir()
	runWorkloadMTLS(t, dir, "server")
	if out, err := opensslOK(t, "verify", "-CAfile", filepath.Join(dir, "server-ca.crt"), filepath.Join(dir, "server.crt")); err != nil {
		t.Fatalf("server.crt does not verify against server-ca.crt: %v\n%s", err, out)
	}
	text, _ := opensslOK(t, "x509", "-in", filepath.Join(dir, "server.crt"), "-noout", "-text")
	if !strings.Contains(text, "DNS:iam-authz.minerva.example") || !strings.Contains(text, "TLS Web Server Authentication") {
		t.Fatalf("server.crt lacks the SAN or the serverAuth usage:\n%s", text)
	}
}

// The same certificate fronts the OTLP trace export route (ADR-0131), so the
// controllers' exporters can verify the server by its own name.
func TestWorkloadMTLSServerCertificateAlsoCoversTheOTLPHost(t *testing.T) {
	dir := t.TempDir()
	runWorkloadMTLS(t, dir, "server")
	text, _ := opensslOK(t, "x509", "-in", filepath.Join(dir, "server.crt"), "-noout", "-text")
	if !strings.Contains(text, "DNS:otlp.minerva.example") {
		t.Fatalf("server.crt lacks the OTLP SAN:\n%s", text)
	}
}

func TestWorkloadMTLSClientCertificateIsSignedByTheClientCANotTheServerCA(t *testing.T) {
	dir := t.TempDir()
	runWorkloadMTLS(t, dir, "server")
	runWorkloadMTLS(t, dir, "client", "wl2")
	crt := filepath.Join(dir, "client-wl2.crt")
	if out, err := opensslOK(t, "verify", "-CAfile", filepath.Join(dir, "client-ca.crt"), "-purpose", "sslclient", crt); err != nil {
		t.Fatalf("client cert does not verify against client-ca.crt for client auth: %v\n%s", err, out)
	}
	if _, err := opensslOK(t, "verify", "-CAfile", filepath.Join(dir, "server-ca.crt"), crt); err == nil {
		t.Fatal("client cert verifies against the server CA: a node agent could pass as any CA's holder")
	}
	text, _ := opensslOK(t, "x509", "-in", crt, "-noout", "-subject")
	if !strings.Contains(text, "wl2") {
		t.Fatalf("client subject = %q, want the cluster id in it (the audit trail's only cluster label)", text)
	}
}

func TestWorkloadMTLSIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	runWorkloadMTLS(t, dir, "server")
	before, _ := os.ReadFile(filepath.Join(dir, "client-ca.crt"))
	runWorkloadMTLS(t, dir, "server")
	after, _ := os.ReadFile(filepath.Join(dir, "client-ca.crt"))
	if string(before) == "" || string(before) != string(after) {
		t.Fatal("a second run regenerated the CA; every issued client certificate would stop verifying")
	}
}

func TestWorkloadMTLSRejectsAClusterIDThatIsNotAPlainName(t *testing.T) {
	dir := t.TempDir()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("needs openssl")
	}
	cmd := exec.Command("bash", "../workload-mtls.sh", "client", "../etc")
	cmd.Env = append(os.Environ(), "WORKLOAD_MTLS_DIR="+dir)
	if err := cmd.Run(); err == nil {
		t.Fatal("accepted a cluster id with a path separator")
	}
}

// A workload-only cluster's node agent needs its own client certificate in the Secret the
// iam-nodeagent chart mounts (backendTLS.secretName). stack.sh creates it before the release,
// because the DaemonSet's Pods would otherwise sit in ContainerCreating on the missing Secret.
func TestStackShDistributesTheClusterClientCertificateToItsNodeAgent(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	i := strings.Index(s, "pre_install_iam_nodeagent()")
	if i < 0 {
		t.Fatal("stack.sh has no pre_install_iam_nodeagent hook")
	}
	hook := s[i:]
	if j := strings.Index(hook, "\n}\n"); j > 0 {
		hook = hook[:j]
	}
	for _, want := range []string{
		`workload-mtls.sh" server`,               // the server CA must exist before a client is issued for it
		`workload-mtls.sh" client "$CLUSTER_ID"`, // one certificate per cluster, named by its id
		"iam-nodeagent-backend-tls",
		"tls.crt=", "tls.key=", `ca.crt="$SECRETS_DIR/workload-mtls/server-ca.crt"`,
		"ensure_namespace iam",
	} {
		if !strings.Contains(hook, want) {
			t.Errorf("pre_install_iam_nodeagent lacks %q:\n%s", want, hook)
		}
	}
	if strings.Contains(hook, "client-ca.key") || strings.Contains(hook, "server.key") {
		t.Error("the hook must not copy a CA key or the Traefik server key into a workload cluster")
	}
	if !strings.Contains(hook, `"$CLUSTER" != minerva-dev`) {
		t.Error("the Platform cluster (minerva-dev) shares IAM Authz in-cluster and must not get a client certificate")
	}
}

// The chart mounts the client CA from its own Secret (key ca.crt), so stack.sh must create it
// next to the server pair, and the server pair's Secret no longer carries the client CA.
func TestStackShPublishesTheClientCAInItsOwnSecret(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "minerva-workload-client-ca") || !strings.Contains(s, `--from-file=ca.crt="$SECRETS_DIR/workload-mtls/client-ca.crt"`) {
		t.Error("stack.sh does not create minerva-workload-client-ca from client-ca.crt")
	}
	if strings.Contains(s, "--from-file=client-ca.crt=") {
		t.Error("minerva-workload-mtls must not carry client-ca.crt any more")
	}
}
