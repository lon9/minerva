package clustervalues

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"

	"gopkg.in/yaml.v3"
)

func testCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func addresses(list ...string) clusterconfig.PublicAddresses {
	if len(list) == 0 {
		return clusterconfig.PublicAddresses{None: true}
	}
	return clusterconfig.PublicAddresses{List: list}
}

func registered(ids ...string) []*projectv1.ClusterInfo {
	var out []*projectv1.ClusterInfo
	for _, id := range ids {
		out = append(out, &projectv1.ClusterInfo{ClusterId: id, ApiServerUrl: "https://api-" + id + ".test:6443"})
	}
	return out
}

func connection(t *testing.T, id string, public ...string) Connection {
	t.Helper()
	return Connection{APIServerURL: "https://api-" + id + ".test:6443", CAData: testCA(t), PublicAddresses: addresses(public...),
		TenantDomain: "tenants.test", Distribution: clusterconfig.DistributionK3s}
}

func platformFile(public ...string) PlatformConnection {
	runs := false
	return PlatformConnection{Domain: "platform.test", PublicAddresses: addresses(public...), DefaultRunsWorkloads: &runs}
}

// valuesDir holds the Platform's addresses and the connection of each cluster named.
func valuesDir(t *testing.T, ids ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := WritePlatformConnection(dir, platformFile("198.51.100.1")); err != nil {
		t.Fatalf("WritePlatformConnection: %v", err)
	}
	for i, id := range ids {
		if err := WriteConnection(dir, id, connection(t, id, "192.0.2."+string(rune('1'+i)))); err != nil {
			t.Fatalf("WriteConnection: %v", err)
		}
	}
	return dir
}

func TestLoadInventory_ReadsBackWhatWasWritten(t *testing.T) {
	dir := t.TempDir()
	want := connection(t, "w1", "192.0.2.1", "2001:db8::1")
	if err := WritePlatformConnection(dir, platformFile()); err != nil {
		t.Fatal(err)
	}
	if err := WriteConnection(dir, "w1", want); err != nil {
		t.Fatal(err)
	}

	got, err := LoadInventory(dir, registered("w1"), "")

	if err != nil {
		t.Fatalf("LoadInventory: %v", err)
	}
	if !reflect.DeepEqual(got.Platform, platformFile()) || !reflect.DeepEqual(got.Clusters, map[string]Connection{"w1": want}) {
		t.Errorf("inventory = %+v", got)
	}
}

// A join from a directory that lacks a registered cluster would take its connection away from the
// Platform's services while it may be ACTIVE (ADR-0147 section 4).
func TestLoadInventory_RefusesADirectoryThatLacksARegisteredCluster(t *testing.T) {
	dir := valuesDir(t, "w1")

	_, err := LoadInventory(dir, registered("default", "w1", "w2", "w3"), "")

	if err == nil {
		t.Fatal("LoadInventory succeeded, want an error")
	}
	for _, want := range []string{"w2", "w3"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not name %s: %v", want, err)
		}
	}
}

// "default" is the Platform's own cluster: it is never joined, so it has no connection file.
func TestLoadInventory_NeedsNothingForTheBundledCluster(t *testing.T) {
	got, err := LoadInventory(valuesDir(t), registered("default"), "")

	if err != nil || len(got.Clusters) != 0 {
		t.Errorf("inventory = %+v, %v", got, err)
	}
}

// The cluster being joined is not registered yet when its values are rendered.
func TestLoadInventory_IncludesTheClusterBeingJoined(t *testing.T) {
	dir := valuesDir(t, "w1", "w2")

	got, err := LoadInventory(dir, registered("w1"), "w2")

	if err != nil || len(got.Clusters) != 2 {
		t.Fatalf("inventory = %+v, %v", got, err)
	}
	if _, err := LoadInventory(dir, registered("w1"), "w3"); err == nil || !strings.Contains(err.Error(), "w3") {
		t.Errorf("without the joining cluster's file: %v", err)
	}
}

// A directory left from before a cluster moved would point the Platform at the old address.
func TestLoadInventory_RefusesAConnectionThatDiffersFromTheRegistration(t *testing.T) {
	list := registered("w1")
	list[0].ApiServerUrl = "https://moved.test:6443"

	_, err := LoadInventory(valuesDir(t, "w1"), list, "")

	if err == nil || !strings.Contains(err.Error(), "moved.test") {
		t.Errorf("error = %v, want it to show both URLs", err)
	}
}

func TestLoadInventory_RefusesDamagedFiles(t *testing.T) {
	ca := testCA(t)
	indented := "  " + strings.ReplaceAll(strings.TrimSpace(ca), "\n", "\n  ")
	good := "apiServerURL: https://api-w1.test:6443\ncaData: |\n" + indented + "\npublicAddresses: [192.0.2.1]\n" +
		"tenantDomain: tenants.test\ndistribution: existing\n"
	goodPlatform := "domain: platform.test\npublicAddresses: none\ndefaultRunsWorkloads: true\n"
	for name, tc := range map[string]struct{ file, content, want string }{
		"no addresses":              {"w1", strings.Replace(good, "publicAddresses: [192.0.2.1]\n", "", 1), "publicAddresses"},
		"private address":           {"w1", strings.Replace(good, "192.0.2.1]", "10.0.0.1]", 1), "publicAddresses"},
		"no CA":                     {"w1", "apiServerURL: https://api-w1.test:6443\npublicAddresses: none\n", "caData"},
		"CA that is not PEM":        {"w1", "apiServerURL: https://api-w1.test:6443\ncaData: abc\npublicAddresses: none\n", "caData"},
		"key in place of the CA":    {"w1", strings.ReplaceAll(good, "CERTIFICATE", "EC PRIVATE KEY"), "caData"},
		"plain HTTP":                {"w1", strings.Replace(good, "https://", "http://", 1), "apiServerURL"},
		"unknown field":             {"w1", good + "token: x\n", "token"},
		"no tenant domain":          {"w1", strings.Replace(good, "tenantDomain: tenants.test\n", "", 1), "tenantDomain"},
		"unknown distribution":      {"w1", strings.Replace(good, "existing", "eks", 1), "distribution"},
		"platform without a list":   {"platform", strings.Replace(goodPlatform, "publicAddresses: none\n", "", 1), "publicAddresses"},
		"platform without a domain": {"platform", strings.Replace(goodPlatform, "domain: platform.test\n", "", 1), "domain"},
		// Omitting it must not read as "no": join would drop default's connection.
		"platform silent about default": {"platform", strings.Replace(goodPlatform, "defaultRunsWorkloads: true\n", "", 1), "defaultRunsWorkloads"},
		"platform with a CA":            {"platform", goodPlatform + "caData: x\n", "caData"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := valuesDir(t, "w1")
			put(t, filepath.Join(dir, tc.file, "connection.yaml"), tc.content)

			_, err := LoadInventory(dir, registered("w1"), "")

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to name %s", err, tc.want)
			}
		})
	}
	// The unchanged content is accepted, so each case fails for its own reason.
	dir := valuesDir(t, "w1")
	put(t, filepath.Join(dir, "w1", "connection.yaml"), good)
	put(t, filepath.Join(dir, "platform", "connection.yaml"), goodPlatform)
	if _, err := LoadInventory(dir, registered("w1"), ""); err != nil {
		t.Errorf("the undamaged file: %v", err)
	}
}

func TestLoadInventory_RefusesADirectoryWithoutThePlatformsAddresses(t *testing.T) {
	dir := valuesDir(t, "w1")
	if err := os.Remove(filepath.Join(dir, "platform", "connection.yaml")); err != nil {
		t.Fatal(err)
	}

	_, err := LoadInventory(dir, registered("w1"), "")

	if err == nil || !strings.Contains(err.Error(), "platform") {
		t.Errorf("error = %v", err)
	}
}

func TestWriteConnection_RefusesWhatLoadWouldRefuse(t *testing.T) {
	dir := t.TempDir()
	good := connection(t, "w1", "192.0.2.1")
	noAddresses, private := good, good
	noAddresses.PublicAddresses = clusterconfig.PublicAddresses{}
	private.PublicAddresses = addresses("192.168.1.1")
	for name, err := range map[string]error{
		"bad id":       WriteConnection(dir, "../w1", good),
		"reserved id":  WriteConnection(dir, "shared", good),
		"no addresses": WriteConnection(dir, "w1", noAddresses),
		"private":      WriteConnection(dir, "w1", private),
		"platform":     WritePlatformConnection(dir, PlatformConnection{}),
	} {
		if err == nil {
			t.Errorf("%s: written", name)
		}
	}
	if got := listFiles(t, dir); len(got) != 0 {
		t.Errorf("files = %v", got)
	}
}

// SEC-018: tenants get the public ports of every node, and on the Platform's also the tenant NATS.
func TestEgressPortLimits_CoverEveryClustersAddresses(t *testing.T) {
	inventory := Inventory{
		Platform: platformFile("198.51.100.1"),
		Clusters: map[string]Connection{
			"w2": {PublicAddresses: addresses("2001:db8::2")},
			"w1": {PublicAddresses: addresses("192.0.2.1", "192.0.2.2")},
			"w3": {PublicAddresses: addresses()},
		},
	}

	got := inventory.EgressPortLimits()

	want := []EgressPortLimit{
		{CIDR: "198.51.100.1/32", Ports: []int{80, 443, 4222}},
		{CIDR: "192.0.2.1/32", Ports: []int{80, 443}},
		{CIDR: "192.0.2.2/32", Ports: []int{80, 443}},
		{CIDR: "2001:db8::2/128", Ports: []int{80, 443}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("limits = %+v, want %+v", got, want)
	}
}

// Behind one NAT the Platform and a cluster share an address. The orchestrator refuses two limits
// on the same addresses, so they become one with both sets of ports.
func TestEgressPortLimits_MergeASharedAddress(t *testing.T) {
	inventory := Inventory{
		Platform: platformFile("198.51.100.1"),
		Clusters: map[string]Connection{
			"w1": {PublicAddresses: addresses("198.51.100.1", "2001:DB8::1")},
			"w2": {PublicAddresses: addresses("2001:db8:0::1")},
		},
	}

	got := inventory.EgressPortLimits()

	var cidrs []string
	for _, limit := range got {
		cidrs = append(cidrs, limit.CIDR)
	}
	if !slices.Equal(cidrs, []string{"198.51.100.1/32", "2001:db8::1/128"}) {
		t.Fatalf("limits = %+v", got)
	}
	if !slices.Equal(got[0].Ports, []int{80, 443, 4222}) {
		t.Errorf("ports of the shared address = %v", got[0].Ports)
	}
}

// The Storage and Tenant NATS clusters have one public port each, and a dedicated NATS cluster
// takes 4222 off the Platform (ADR-0149, ADR-0150). mc_egress_port_limits renders the same.
func TestEgressPortLimits_DedicatedClustersTakeTheirPorts(t *testing.T) {
	platform := platformFile("198.51.100.1")
	platform.Storage = &DataCluster{PublicAddresses: addresses("198.51.100.20")}
	platform.NATS = &DataCluster{PublicAddresses: addresses("198.51.100.30")}
	inventory := Inventory{Platform: platform, Clusters: map[string]Connection{"w1": {PublicAddresses: addresses("192.0.2.1")}}}

	got := inventory.EgressPortLimits()

	want := []EgressPortLimit{
		{CIDR: "198.51.100.1/32", Ports: []int{80, 443}},
		{CIDR: "192.0.2.1/32", Ports: []int{80, 443}},
		{CIDR: "198.51.100.20/32", Ports: []int{443}},
		{CIDR: "198.51.100.30/32", Ports: []int{4222}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("limits = %+v, want %+v", got, want)
	}
}

func TestTenantNATSValues_AdmitThePlatformAndEveryCluster(t *testing.T) {
	inventory := Inventory{
		Platform: platformFile("198.51.100.1"),
		Clusters: map[string]Connection{
			"w2": {PublicAddresses: addresses("2001:db8::2", "198.51.100.1")},
			"w1": {PublicAddresses: addresses("192.0.2.1")},
			"w3": {PublicAddresses: addresses()},
		},
	}

	got, err := inventory.TenantNATSValues()

	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		NetworkPolicy struct {
			ClusterClientCIDRs []string `yaml:"clusterClientCIDRs"`
		} `yaml:"networkPolicy"`
	}
	if err := yaml.Unmarshal(got, &values); err != nil {
		t.Fatal(err)
	}
	want := []string{"198.51.100.1/32", "192.0.2.1/32", "2001:db8::2/128"}
	if !slices.Equal(values.NetworkPolicy.ClusterClientCIDRs, want) {
		t.Errorf("clusterClientCIDRs = %v, want %v", values.NetworkPolicy.ClusterClientCIDRs, want)
	}
}

func TestNATSLayerConflicts_RefuseALayerThatOverridesTheAddresses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nats", "values", "nats-tenant.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("networkPolicy:\n  clientFrom: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := NATSLayerConflicts(dir); err != nil {
		t.Errorf("clientFrom is the operator's: %v", err)
	}
	if err := os.WriteFile(path, []byte("networkPolicy:\n  clusterClientCIDRs: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := NATSLayerConflicts(dir)

	if err == nil || !strings.Contains(err.Error(), "networkPolicy.clusterClientCIDRs") {
		t.Errorf("err = %v", err)
	}
}
