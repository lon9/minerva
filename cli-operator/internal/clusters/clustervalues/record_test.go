package clustervalues

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

func joinedConfig(valuesDir string) clusterconfig.Config {
	return clusterconfig.Config{
		ID: "w1", Arch: "amd64", Domain: "tenants.test", Distribution: clusterconfig.DistributionExisting,
		APIServerURL: "https://api-w1.test:6443",
		ValuesDir:    valuesDir, PublicAddresses: addresses("192.0.2.1"),
		Platform: clusterconfig.Platform{Domain: "platform.test", PublicAddresses: addresses("198.51.100.1", "2001:db8::1")},
	}
}

func boolPointer(b bool) *bool { return &b }

func TestRecordConnection_WritesTheClustersAndTheFirstPlatformFile(t *testing.T) {
	dir, ca := t.TempDir(), testCA(t)

	written, err := RecordConnection(joinedConfig(dir), "https://api-w1.test:6443", ca, boolPointer(true))

	if err != nil {
		t.Fatalf("RecordConnection: %v", err)
	}
	if len(written) != 2 {
		t.Errorf("written = %v, want the cluster's and the Platform's", written)
	}
	got, err := LoadInventory(dir, registered("w1"), "")
	if err != nil {
		t.Fatalf("LoadInventory: %v", err)
	}
	want := Connection{APIServerURL: "https://api-w1.test:6443", CAData: ca, PublicAddresses: addresses("192.0.2.1"),
		TenantDomain: "tenants.test", Distribution: clusterconfig.DistributionExisting}
	if c := got.Clusters["w1"]; c.APIServerURL != want.APIServerURL || c.CAData != want.CAData ||
		c.TenantDomain != want.TenantDomain || c.Distribution != want.Distribution {
		t.Errorf("connection = %+v", c)
	}
	if p := got.Platform; p.Domain != "platform.test" || p.DefaultRunsWorkloads == nil || !*p.DefaultRunsWorkloads {
		t.Errorf("platform = %+v", p)
	}
}

// Nothing else says whether the Platform's own cluster runs workloads, so the first file needs it.
func TestRecordConnection_TheFirstPlatformFileNeedsToKnowAboutDefault(t *testing.T) {
	dir := t.TempDir()

	_, err := RecordConnection(joinedConfig(dir), "https://api-w1.test:6443", testCA(t), nil)

	if err == nil || !strings.Contains(err.Error(), "defaultRunsWorkloads") {
		t.Errorf("error = %v", err)
	}
	if got := listFiles(t, dir); len(got) != 0 {
		t.Errorf("files = %v", got)
	}
}

// Once written, the Platform's file is the truth: a config file that differs may be stale, and
// following it would lift the egress limits of the addresses it lacks.
func TestRecordConnection_RefusesAConfigThatDiffersFromThePlatformFile(t *testing.T) {
	for name, tc := range map[string]struct {
		change      func(*clusterconfig.Config)
		defaultRuns *bool
		want        []string
	}{
		"fewer addresses": {func(c *clusterconfig.Config) { c.Platform.PublicAddresses = addresses("198.51.100.1") }, nil,
			[]string{"publicAddresses", "2001:db8::1"}},
		"no addresses": {func(c *clusterconfig.Config) { c.Platform.PublicAddresses = addresses() }, nil,
			[]string{"publicAddresses", "none"}},
		"another domain": {func(c *clusterconfig.Config) { c.Platform.Domain = "other.test" }, nil,
			[]string{"domain", "other.test", "platform.test"}},
		"another place for S3": {func(c *clusterconfig.Config) { c.Platform.Storage = clusterAt("198.51.100.20") }, nil,
			[]string{"platform.storage"}},
		"another place for NATS": {func(c *clusterconfig.Config) { c.Platform.NATS = clusterAt("198.51.100.30") }, nil,
			[]string{"platform.nats"}},
		"another answer about default": {func(*clusterconfig.Config) {}, boolPointer(true),
			[]string{"defaultRunsWorkloads"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := RecordConnection(joinedConfig(dir), "https://api-w1.test:6443", testCA(t), boolPointer(false)); err != nil {
				t.Fatal(err)
			}
			before := readFile(t, filepath.Join(dir, "w1", "connection.yaml"))
			cfg := joinedConfig(dir)
			tc.change(&cfg)

			_, err := RecordConnection(cfg, "https://api-w1.test:6443", testCA(t), tc.defaultRuns)

			if err == nil {
				t.Fatal("recorded, want an error")
			}
			for _, want := range append(tc.want, "platform/connection.yaml") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error lacks %q: %v", want, err)
				}
			}
			if after := readFile(t, filepath.Join(dir, "w1", "connection.yaml")); after != before {
				t.Error("the cluster's file changed")
			}
		})
	}
}

// The same addresses in another order or spelling are the same. A new CA replaces the old one, and
// the Platform's file, which the operator may have edited, is left as it is.
func TestRecordConnection_ReplacesTheClustersFileAndKeepsThePlatforms(t *testing.T) {
	dir := t.TempDir()
	if _, err := RecordConnection(joinedConfig(dir), "https://api-w1.test:6443", testCA(t), boolPointer(false)); err != nil {
		t.Fatal(err)
	}
	platformPath := filepath.Join(dir, "platform", "connection.yaml")
	edited := "# edited by hand\n" + readFile(t, platformPath)
	put(t, platformPath, edited)
	cfg := joinedConfig(dir)
	cfg.Platform.PublicAddresses = addresses("2001:DB8:0::1", "198.51.100.1")
	renewed := testCA(t)

	written, err := RecordConnection(cfg, "https://api-w1.test:6443", renewed, nil)

	if err != nil {
		t.Fatalf("RecordConnection: %v", err)
	}
	if len(written) != 1 || written[0] != filepath.Join(dir, "w1", "connection.yaml") {
		t.Errorf("written = %v", written)
	}
	if readFile(t, platformPath) != edited {
		t.Error("the Platform's file was rewritten")
	}
	got, err := LoadInventory(dir, registered("w1"), "")
	if err != nil || got.Clusters["w1"].CAData != renewed {
		t.Errorf("connection = %+v, %v", got.Clusters["w1"], err)
	}
}

// A bad CA must not leave a Platform file behind from a run that failed.
func TestRecordConnection_WritesNothingIfTheConnectionIsInvalid(t *testing.T) {
	dir := t.TempDir()

	_, err := RecordConnection(joinedConfig(dir), "https://api-w1.test:6443", "not a certificate", boolPointer(false))

	if err == nil || !strings.Contains(err.Error(), "caData") {
		t.Errorf("error = %v", err)
	}
	if got := listFiles(t, dir); len(got) != 0 {
		t.Errorf("files = %v", got)
	}
}

// A damaged Platform file is not "no file": overwriting it would lose what it says.
func TestRecordConnection_RefusesADamagedPlatformFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "platform", "connection.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, path, "publicAddresses: none\n")

	_, err := RecordConnection(joinedConfig(dir), "https://api-w1.test:6443", testCA(t), boolPointer(false))

	if err == nil || !strings.Contains(err.Error(), "domain") {
		t.Errorf("error = %v", err)
	}
	if readFile(t, path) != "publicAddresses: none\n" {
		t.Error("the Platform's file was rewritten")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// The comparison parses the addresses, so an invalid one must be an error before it.
func TestRecordConnection_RefusesInvalidPlatformAddresses(t *testing.T) {
	dir := t.TempDir()
	if _, err := RecordConnection(joinedConfig(dir), "https://api-w1.test:6443", testCA(t), boolPointer(false)); err != nil {
		t.Fatal(err)
	}
	cfg := joinedConfig(dir)
	cfg.Platform.PublicAddresses = addresses("not-an-address")

	_, err := RecordConnection(cfg, "https://api-w1.test:6443", testCA(t), nil)

	if err == nil || !strings.Contains(err.Error(), "platform.publicAddresses") {
		t.Errorf("error = %v", err)
	}
}

func clusterAt(address string) *clusterconfig.DataCluster {
	return &clusterconfig.DataCluster{PublicAddresses: addresses(address)}
}

func TestRecordConnection_KeepsTheDedicatedClusters(t *testing.T) {
	dir := t.TempDir()
	cfg := joinedConfig(dir)
	cfg.Platform.Storage, cfg.Platform.NATS = clusterAt("198.51.100.20"), clusterAt("198.51.100.30")

	if _, err := RecordConnection(cfg, "https://api-w1.test:6443", testCA(t), boolPointer(false)); err != nil {
		t.Fatalf("RecordConnection: %v", err)
	}
	got, err := LoadInventory(dir, registered("w1"), "")

	if err != nil || got.Platform.Storage == nil || got.Platform.NATS == nil ||
		got.Platform.NATS.PublicAddresses.List[0] != "198.51.100.30" {
		t.Errorf("platform = %+v, err = %v", got.Platform, err)
	}
}
