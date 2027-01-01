package k3snode

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const manifests = "/var/lib/rancher/k3s/server/manifests/"

func serverParams() Params {
	return Params{
		NodeName: "n1", APIHost: "api-platform.example.com", ClusterID: "platform", CiliumVersion: CiliumVersion,
		Servers: &Servers{NodeIP: "10.0.0.1", IPs: []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}, Token: "s3cret"},
	}
}

func mustFiles(t *testing.T, p Params) []File {
	t.Helper()
	files, err := Files(p)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func configOf(t *testing.T, files []File) map[string]any {
	t.Helper()
	config := map[string]any{}
	if err := yaml.Unmarshal(fileAt(t, files, "/etc/rancher/k3s/config.yaml").Content, &config); err != nil {
		t.Fatal(err)
	}
	return config
}

// clusters create refuses a node whose files differ from what it writes, and Tofu renders the same
// files, so what a single server gets must not change by accident.
func TestFilesOfASingleServerAreUnchanged(t *testing.T) {
	want := map[bool]string{
		true:  "d5d03518440ffba6c10a775e0e7008e295aef0b5ccb0d7d6883aa4abc92f85aa",
		false: "c943aed9be2f90006e625c6fb885af82880aecb41ef70d489ab633cadccb9993",
	}
	for workload, sum := range want {
		p := validParams()
		p.Workload = workload
		h := sha256.New()
		for _, f := range mustFiles(t, p) {
			h.Write([]byte(f.Path + "\x00" + f.Mode + "\x00" + string(f.Content) + "\x00"))
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != sum {
			t.Errorf("Workload=%v: the files of a single server changed (sha256 %s, want %s); update this on purpose only", workload, got, sum)
		}
	}
}

// An Application scales on CPU utilisation (services/orchestrator buildHPA), which the
// HorizontalPodAutoscaler reads from metrics-server: without it no Application ever scales.
func TestK3sKeepsMetricsServer(t *testing.T) {
	for name, p := range map[string]Params{"one server": validParams(), "three servers": serverParams()} {
		disabled, ok := configOf(t, mustFiles(t, p))["disable"].([]any)
		if !ok {
			t.Fatalf("%s: no list of disabled components", name)
		}
		if slices.Contains(disabled, any("metrics-server")) {
			t.Errorf("%s: metrics-server is disabled", name)
		}
	}
}

func TestTheFirstServerStartsAClusterAndTheOthersJoinIt(t *testing.T) {
	// Arrange
	first, second := serverParams(), serverParams()
	second.NodeName, second.Servers.NodeIP, second.Servers.JoinIP = "n2", "10.0.0.2", "10.0.0.1"

	// Act
	fc, sc := configOf(t, mustFiles(t, first)), configOf(t, mustFiles(t, second))

	// Assert
	if fc["cluster-init"] != true || fc["server"] != nil {
		t.Errorf("the first server must start the cluster: %v", fc)
	}
	if sc["cluster-init"] != nil || sc["server"] != "https://10.0.0.1:6443" {
		t.Errorf("the second server must join the first: %v", sc)
	}
	if fc["node-ip"] != "10.0.0.1" || sc["node-ip"] != "10.0.0.2" {
		t.Errorf("node-ip = %v and %v: etcd must use the private addresses", fc["node-ip"], sc["node-ip"])
	}
	for _, c := range []map[string]any{fc, sc} {
		for _, san := range []string{"api-platform.example.com", "10.0.0.1", "10.0.0.2", "10.0.0.3"} {
			if !slices.Contains(c["tls-san"].([]any), any(san)) {
				t.Errorf("tls-san lacks %s: %v", san, c["tls-san"])
			}
		}
	}
}

// k3s refuses a server whose critical settings differ, and wire.sh appends to the last list.
func TestServersShareTheirSettingsAndEndWithTheAPIServerArguments(t *testing.T) {
	first, second := serverParams(), serverParams()
	second.NodeName, second.Servers.NodeIP, second.Servers.JoinIP = "n2", "10.0.0.2", "10.0.0.1"
	ff, sf := mustFiles(t, first), mustFiles(t, second)

	fc, sc := configOf(t, ff), configOf(t, sf)
	for _, own := range []string{"node-name", "node-ip", "cluster-init", "server"} {
		delete(fc, own)
		delete(sc, own)
	}
	a, _ := yaml.Marshal(fc)
	b, _ := yaml.Marshal(sc)
	if string(a) != string(b) {
		t.Errorf("settings differ:\n%s\n%s", a, b)
	}
	if fc["secrets-encryption"] != true {
		t.Error("secrets-encryption is off")
	}
	if c := string(fileAt(t, ff, "/etc/rancher/k3s/config.yaml").Content); !strings.HasSuffix(c, "  - anonymous-auth=true\n") {
		t.Errorf("config.yaml must end with the apiserver arguments:\n%s", c)
	}
}

// Every server applies its own manifests directory: a difference would make them undo each other.
func TestServersShareTheirManifests(t *testing.T) {
	first, second := serverParams(), serverParams()
	second.NodeName, second.Servers.NodeIP, second.Servers.JoinIP = "n2", "10.0.0.2", "10.0.0.1"
	ff, sf := mustFiles(t, first), mustFiles(t, second)
	for _, f := range ff {
		if strings.HasPrefix(f.Path, manifests) && string(fileAt(t, sf, f.Path).Content) != string(f.Content) {
			t.Errorf("%s differs between servers", f.Path)
		}
	}
}

func TestCiliumOfSeveralServersDependsOnNoSingleOne(t *testing.T) {
	// Act
	raw := fileAt(t, mustFiles(t, serverParams()), manifests+AllServersCiliumFile).Content

	// Assert
	var chart struct {
		Kind     string
		Metadata struct{ Name, Namespace string }
		Spec     struct {
			ValuesContent string `yaml:"valuesContent"`
		}
	}
	if err := yaml.Unmarshal(raw, &chart); err != nil {
		t.Fatal(err)
	}
	if chart.Kind != "HelmChartConfig" || chart.Metadata.Name != "cilium" || chart.Metadata.Namespace != "kube-system" {
		t.Fatalf("not the Cilium chart's config:\n%s", raw)
	}
	var values struct {
		K8sServiceHost string `yaml:"k8sServiceHost"`
		K8sServicePort int    `yaml:"k8sServicePort"`
		Operator       struct{ Replicas int }
		Encryption     struct {
			Enabled bool
			Type    string
		}
	}
	if err := yaml.Unmarshal([]byte(chart.Spec.ValuesContent), &values); err != nil {
		t.Fatal(err)
	}
	if values.K8sServiceHost != "127.0.0.1" || values.K8sServicePort != 6443 {
		t.Errorf("Cilium goes to %s:%d, want each server's own apiserver", values.K8sServiceHost, values.K8sServicePort)
	}
	if values.Operator.Replicas != 2 || !values.Encryption.Enabled || values.Encryption.Type != "wireguard" {
		t.Errorf("want 2 operators and WireGuard between nodes: %+v", values)
	}
}

// Two HelmChartConfigs of one chart are the same object, so the script must not write its own.
func TestInstallScriptLeavesTheCiliumOfSeveralServersAlone(t *testing.T) {
	if script := string(InstallScript()); !strings.Contains(script, "if [ ! -e /var/lib/rancher/k3s/server/manifests/"+AllServersCiliumFile+" ]; then") {
		t.Error("the install script writes 03-cilium-apiserver.yaml beside " + AllServersCiliumFile)
	}
}

func TestTheServerTokenIsOnlyInItsOwnPrivateFile(t *testing.T) {
	files := mustFiles(t, serverParams())
	for _, f := range files {
		if f.Path == TokenPath {
			if f.Mode != "0600" || string(f.Content) != "s3cret\n" {
				t.Errorf("token file mode %s", f.Mode)
			}
			continue
		}
		if strings.Contains(string(f.Content), "s3cret") {
			t.Errorf("%s holds the token", f.Path)
		}
	}
	if got := configOf(t, files)["token-file"]; got != TokenPath {
		t.Errorf("token-file = %v", got)
	}
}

func TestFilesRejectsServersThatCannotFormACluster(t *testing.T) {
	cases := map[string]func(*Params){
		"two servers":                   func(p *Params) { p.Servers.IPs = p.Servers.IPs[:2] },
		"an even number":                func(p *Params) { p.Servers.IPs = append(p.Servers.IPs, "10.0.0.4") },
		"the same address twice":        func(p *Params) { p.Servers.IPs[2] = "10.0.0.2" },
		"an address that is not one":    func(p *Params) { p.Servers.IPs[2] = "n3" },
		"a node outside the list":       func(p *Params) { p.Servers.NodeIP = "10.0.0.9" },
		"joining outside the list":      func(p *Params) { p.Servers.JoinIP = "10.0.0.9" },
		"joining itself":                func(p *Params) { p.Servers.JoinIP = "10.0.0.1" },
		"no token":                      func(p *Params) { p.Servers.Token = "" },
		"a token of two lines":          func(p *Params) { p.Servers.Token = "a\nb" },
		"a workload cluster (not made)": func(p *Params) { p.Workload = true },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := serverParams()
			mutate(&p)
			if _, err := Files(p); err == nil {
				t.Error("want an error")
			}
		})
	}
}
