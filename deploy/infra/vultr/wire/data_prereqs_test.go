package wire_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// prereqs with dedicated Storage and NATS clusters: what runs where. Every cluster call is a stub
// that records itself in $CALLS.

type prereqsRun struct {
	repo, state, calls string
}

func newPrereqsRun(t *testing.T) prereqsRun {
	t.Helper()
	r := prereqsRun{repo: t.TempDir(), state: t.TempDir()}
	r.calls = filepath.Join(r.repo, "calls")
	dir := filepath.Join(r.repo, "deploy", "dev", "cluster")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\necho \"storage.sh kubeconfig=$DEV_CLUSTER_KUBECONFIG skip=$SKIP_STORAGE_CELL values=$SEAWEEDFS_VALUES_FILE\" >>" + r.calls + "\n"
	if err := os.WriteFile(filepath.Join(dir, "storage.sh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r prereqsRun) run(t *testing.T, call string) (string, error) {
	t.Helper()
	mustRead(t, "prereqs.sh")
	mustRead(t, "data.sh")
	script := `set -euo pipefail
. ./wire.sh
REPO=$1 STATE=$2 CALLS=$3 PD=mc.example.com IDS=w1
MC_STORAGE_ID=storage MC_STORAGE_IP=203.0.113.5 MC_NATS_ID=nats MC_NATS_IP=203.0.113.6
rec() { echo "$*" >>"$CALLS"; }
log() { :; }; kc() { echo "$STATE/kc-$1"; }; touch "$STATE/kc-platform" "$STATE/kc-storage" "$STATE/kc-nats"
node() { case $2 in ip) echo 203.0.113.1 ;; private_ip) echo 10.0.0.11 ;; esac; }
k() { local id=$1; shift; rec "k $id $*"; [ "$*" != "-n kube-system get configmap coredns-custom" ] || [ -n "${HAS_COREDNS:-}" ]; [ -t 0 ] || cat >/dev/null; }
ensure_namespaces() { rec "ns $*"; }; manifest_namespaces() { :; }
install_cert_manager() { rec "cert-manager $1"; }; apply_dns01_issuer() { rec "issuer $*"; }
vendor_charts() { :; }; merge_bootstrap() { :; }; wait_certificate() { rec "wait $*"; }
dev_stack() { rec "dev_stack $*"; }
install_data_traefik() { rec "traefik $1"; }
split_nats_secrets() { rec "split_nats_secrets"; }
mc_nats_certificate() { rec "nats-certificate"; }; mc_platform_coredns() { rec "platform-coredns"; }
` + call + ` </dev/null`
	out, err := exec.Command("bash", "-c", script, "bash", r.repo, r.state, r.calls).CombinedOutput()
	return string(out), err
}

func (r prereqsRun) recorded(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(r.calls)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestSeparatedPlatformPrereqsLeaveSeaweedFSAndTheTenantNATSToTheirClusters(t *testing.T) {
	// Arrange
	r := newPrereqsRun(t)
	if err := os.MkdirAll(filepath.Join(r.state, "bootstrap"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(r.state, "bootstrap"), "seaweedfs.env", "S3_ACCESS_KEY=x\n")

	// Act
	out, err := r.run(t, `HAS_COREDNS=1 prereqs_platform`)

	// Assert
	if err != nil {
		t.Fatalf("prereqs_platform: %v\n%s", err, out)
	}
	calls := r.recorded(t)
	for _, unwanted := range []string{"storage.sh", "pre_install_nats_tenant", "nats-certificate", "platform-coredns", "paas-storage"} {
		if strings.Contains(calls, unwanted) {
			t.Errorf("the Platform still does %q:\n%s", unwanted, calls)
		}
	}
	for _, want := range []string{"dev_stack platform provision_secrets", "dev_stack platform pre_install_valkey", "split_nats_secrets",
		"k platform -n kube-system delete configmap coredns-custom", "k platform -n kube-system rollout restart deploy/coredns"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q:\n%s", want, calls)
		}
	}
}

// The Platform's storage-cell-default Secret is made from SeaweedFS's keys, which the Storage
// cluster's prereqs create: in the other order the Secret would hold keys SeaweedFS never had.
func TestSeparatedPlatformPrereqsStopBeforeTheStorageClusterHasItsKeys(t *testing.T) {
	// Arrange
	r := newPrereqsRun(t)

	// Act
	out, err := r.run(t, `prereqs_platform`)

	// Assert
	if err == nil || !strings.Contains(out, "run 'wire.sh prereqs storage' first") {
		t.Errorf("want a stop naming the Storage cluster's prereqs: %v\n%s", err, out)
	}
	if strings.Contains(r.recorded(t), "provision_secrets") {
		t.Error("Secrets were made before the stop")
	}
}

func TestStorageClusterPrereqsInstallSeaweedFSBehindItsOwnEntrance(t *testing.T) {
	// Arrange
	r := newPrereqsRun(t)

	// Act
	out, err := r.run(t, `MINERVA_ACME_EMAIL=a@mc.example.com step_prereqs storage`)

	// Assert
	if err != nil {
		t.Fatalf("prereqs storage: %v\n%s", err, out)
	}
	calls := r.recorded(t)
	for _, want := range []string{"cert-manager storage", "issuer storage https://acme-v02.api.letsencrypt.org/directory", "traefik storage",
		"storage.sh kubeconfig=" + r.state + "/kc-storage skip=1 values=" + r.repo + "/deploy/cluster/storage-cluster/seaweedfs-values.yaml",
		"wait storage traefik storage-s3", "wait storage traefik federate", "dev_stack storage ensure_alertmanager_webhook_secret"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "kc-platform") || strings.Contains(calls, "k platform") {
		t.Errorf("the Storage cluster's prereqs touched the Platform:\n%s", calls)
	}
}

func TestNATSClusterPrereqsIssueTheTenantNATSCertificateThere(t *testing.T) {
	// Arrange
	r := newPrereqsRun(t)

	// Act
	out, err := r.run(t, `MINERVA_ACME_EMAIL=a@mc.example.com step_prereqs nats`)

	// Assert
	if err != nil {
		t.Fatalf("prereqs nats: %v\n%s", err, out)
	}
	calls := r.recorded(t)
	for _, want := range []string{"cert-manager nats", "issuer nats https://acme-v02.api.letsencrypt.org/directory", "traefik nats", "nats-certificate", "k nats apply -f -",
		"wait nats nats-tenant nats-tenant", "wait nats traefik federate"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "storage.sh") || strings.Contains(calls, "k platform") {
		t.Errorf("the NATS cluster's prereqs did more than its own:\n%s", calls)
	}
}

// s3., nats. and federate-*. are called by the Platform's services with the system roots, which a
// staging certificate fails (Phase 0 decision): the data clusters ignore MINERVA_ACME_SERVER.
func TestDataClustersIssueFromProductionACMEEvenWhileTheRunUsesStaging(t *testing.T) {
	for _, id := range []string{"storage", "nats"} {
		// Arrange
		r := newPrereqsRun(t)

		// Act
		out, err := r.run(t, `ACME_SERVER=https://acme-staging-v02.api.letsencrypt.org/directory MINERVA_ACME_EMAIL=a@mc.example.com step_prereqs `+id)

		// Assert
		if err != nil {
			t.Fatalf("prereqs %s: %v\n%s", id, err, out)
		}
		if calls := r.recorded(t); !strings.Contains(calls, "issuer "+id+" https://acme-v02.api.letsencrypt.org/directory") || strings.Contains(calls, "staging") {
			t.Errorf("%s: the issuer must be production's:\n%s", id, calls)
		}
	}
}

// A token file written by an editor or `echo` ends in a newline, which cert-manager refuses as an
// invalid Cloudflare API token: the Secret must hold the token alone.
func TestDNS01SecretHoldsTheCloudflareTokenWithoutTheFilesNewline(t *testing.T) {
	// Arrange
	r := newPrereqsRun(t)
	writeFile(t, r.state, "cloudflare.token", "cf-token-value\r\n")

	// Act
	out, err := r.run(t, `CF_TOKEN_FILE=$STATE/cloudflare.token MINERVA_ACME_EMAIL=a@mc.example.com
. ./prereqs.sh
CF_TOKEN_FILE=$STATE/cloudflare.token
k() { local arg; for arg in "$@"; do case $arg in --from-file=api-token=*) cat "${arg#--from-file=api-token=}" >"$STATE/secret-value" ;; esac; done; [ -t 0 ] || cat >/dev/null; }
apply_dns01_issuer storage`)

	// Assert
	if err != nil {
		t.Fatalf("apply_dns01_issuer: %v\n%s", err, out)
	}
	if got := mustRead(t, filepath.Join(r.state, "secret-value")); got != "cf-token-value" {
		t.Errorf("Secret value = %q, want the token alone", got)
	}
}
