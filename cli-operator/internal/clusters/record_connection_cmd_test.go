package clusters_test

import (
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const testIssuer = "https://issuer.w3.test"

// apiServer is a cluster's apiserver as far as record-connection asks: the discovery document, over
// TLS. It returns its URL and the PEM of the CA of its certificate.
func apiServer(t *testing.T, issuer string) (url, ca string) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"issuer":%q}`, issuer)
	}))
	t.Cleanup(server.Close)
	return server.URL, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
}

// joinedClusterConfig is the config of a cluster that was registered without join.
func joinedClusterConfig(t *testing.T, url, ca string) (path, dir string) {
	t.Helper()
	path = existingClusterConfig(t)
	dir = filepath.Dir(path)
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: a
clusters: [{name: c, cluster: {server: %q, certificate-authority-data: %s}}]
users: [{name: u, user: {token: t}}]
contexts: [{name: a, context: {cluster: c, user: u}}]
`, url, base64.StdEncoding.EncodeToString([]byte(ca)))
	if err := os.WriteFile(filepath.Join(dir, "target.kubeconfig"), []byte(kubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func registeredW3() *fakeAdmin {
	return &fakeAdmin{clusters: []*projectv1.ClusterInfo{{
		ClusterId: "w3", Arch: "amd64", State: "ACTIVE", OidcIssuer: testIssuer, ApiServerUrl: "https://w3-from-the-platform:6443",
	}}}
}

func TestClustersRecordConnection_WritesTheFilesAndNothingElse(t *testing.T) {
	url, ca := apiServer(t, testIssuer)
	config, dir := joinedClusterConfig(t, url, ca)
	admin := registeredW3()
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "record-connection", "-f", config, "--default-runs-workloads=true")

	if err != nil {
		t.Fatalf("record-connection: %v", err)
	}
	cluster, err := os.ReadFile(filepath.Join(dir, "w3", "connection.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// The URL is the registered one, which the Platform uses, not the one the operator reaches.
	for _, want := range []string{"apiServerURL: https://w3-from-the-platform:6443", "BEGIN CERTIFICATE", "distribution: existing", "tenantDomain: minerva.invalid"} {
		if !strings.Contains(string(cluster), want) {
			t.Errorf("connection.yaml lacks %q:\n%s", want, cluster)
		}
	}
	platform, err := os.ReadFile(filepath.Join(dir, "platform", "connection.yaml"))
	if err != nil || !strings.Contains(string(platform), "defaultRunsWorkloads: true") {
		t.Errorf("platform/connection.yaml = %s, %v", platform, err)
	}
	if !strings.Contains(stdout.String(), filepath.Join(dir, "w3", "connection.yaml")) {
		t.Errorf("output does not name the file:\n%s", stdout.String())
	}
	if admin.gotClusterState != nil || admin.gotClusterLimits != nil || admin.gotClusterVerification != nil {
		t.Error("the Platform was changed")
	}
}

func TestClustersRecordConnection_RefusesAConfigWithAnotherAPIServerURL(t *testing.T) {
	url, ca := apiServer(t, testIssuer)
	config, dir := joinedClusterConfig(t, url, ca)
	admin := registeredW3()
	admin.clusters[0].ApiServerUrl = "https://moved.test:6443"
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "record-connection", "-f", config, "--default-runs-workloads=true")

	if err == nil || !strings.Contains(err.Error(), "https://moved.test:6443") {
		t.Fatalf("err = %v, want both URLs named", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "w3")); !os.IsNotExist(statErr) {
		t.Errorf("it wrote files: %v", statErr)
	}
}

// A kubeconfig of another cluster would record the wrong CA, and the next apply would cut the
// Platform's services off this one.
func TestClustersRecordConnection_RefusesAKubeconfigOfAnotherCluster(t *testing.T) {
	url, ca := apiServer(t, "https://issuer.other.test")
	config, dir := joinedClusterConfig(t, url, ca)
	f, stdout := newTestFactory(t, registeredW3())

	err := execCommand(t, f, stdout, "clusters", "record-connection", "-f", config, "--default-runs-workloads=false")

	if err == nil || !strings.Contains(err.Error(), "issuer.other.test") || !strings.Contains(err.Error(), testIssuer) {
		t.Fatalf("err = %v, want both issuers", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "w3")); !os.IsNotExist(err) {
		t.Errorf("files were written: %v", err)
	}
}

// join registers new clusters; this only fills in what is already registered.
func TestClustersRecordConnection_NeedsARegisteredClusterOfTheSameArch(t *testing.T) {
	for name, tc := range map[string]struct {
		clusters []*projectv1.ClusterInfo
		want     string
	}{
		"not registered": {nil, "not registered"},
		"another arch":   {[]*projectv1.ClusterInfo{{ClusterId: "w3", Arch: "arm64"}}, "arm64"},
	} {
		t.Run(name, func(t *testing.T) {
			url, ca := apiServer(t, testIssuer)
			config, dir := joinedClusterConfig(t, url, ca)
			f, stdout := newTestFactory(t, &fakeAdmin{clusters: tc.clusters})

			err := execCommand(t, f, stdout, "clusters", "record-connection", "-f", config, "--default-runs-workloads=false")

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "w3")); !os.IsNotExist(err) {
				t.Errorf("files were written: %v", err)
			}
		})
	}
}

// The CA may be known only from a file.
func TestClustersRecordConnection_TakesTheCAFromAFile(t *testing.T) {
	_, ca := apiServer(t, testIssuer)
	// The kubeconfig points at a closed port: with --ca-file it is not used.
	config := existingClusterConfig(t)
	dir := filepath.Dir(config)
	caFile := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caFile, []byte(ca), 0o600); err != nil {
		t.Fatal(err)
	}
	f, stdout := newTestFactory(t, registeredW3())

	err := execCommand(t, f, stdout, "clusters", "record-connection", "-f", config, "--ca-file", caFile, "--default-runs-workloads=false")

	if err != nil {
		t.Fatalf("record-connection: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "w3", "connection.yaml")); err != nil {
		t.Error(err)
	}
	// The operator has to know that nothing checked the file against the cluster.
	if !strings.Contains(stdout.String(), "not checked") {
		t.Errorf("output does not say the CA is unchecked:\n%s", stdout.String())
	}
}

// A kubeconfig that skips verification, or relies on the system's roots, has no CA to record.
func TestClustersRecordConnection_RefusesAKubeconfigWithoutACA(t *testing.T) {
	config := existingClusterConfig(t)
	f, stdout := newTestFactory(t, registeredW3())

	err := execCommand(t, f, stdout, "clusters", "record-connection", "-f", config, "--default-runs-workloads=false")

	if err == nil || !strings.Contains(err.Error(), "certificate-authority") {
		t.Fatalf("err = %v", err)
	}
}

// Two clusters built with default settings share an issuer, which then does not tell their
// kubeconfigs apart. Nothing keeps registrations from doing so.
func TestClustersRecordConnection_RefusesAnIssuerThatAnotherClusterShares(t *testing.T) {
	url, ca := apiServer(t, testIssuer)
	config, dir := joinedClusterConfig(t, url, ca)
	admin := registeredW3()
	admin.clusters = append(admin.clusters, &projectv1.ClusterInfo{ClusterId: "w4", Arch: "amd64", OidcIssuer: testIssuer})
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "record-connection", "-f", config, "--default-runs-workloads=false")

	if err == nil || !strings.Contains(err.Error(), "w4") || !strings.Contains(err.Error(), "--ca-file") {
		t.Fatalf("err = %v, want it to name the other cluster and --ca-file", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "w3")); !os.IsNotExist(err) {
		t.Errorf("files were written: %v", err)
	}
}
