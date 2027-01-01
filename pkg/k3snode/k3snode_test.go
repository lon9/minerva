package k3snode

import (
	"regexp"
	"strings"
	"testing"
)

func validParams() Params {
	return Params{
		NodeName: "minerva-w1", APIHost: "api-w1.example.com", ClusterID: "w1", Workload: true,
		CiliumVersion: "1.19.0",
	}
}

func fileAt(t *testing.T, files []File, path string) File {
	t.Helper()
	for _, f := range files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("no file at %s", path)
	return File{}
}

func TestFilesRendersEveryPlaceholder(t *testing.T) {
	// Arrange
	p := validParams()

	// Act
	files, err := Files(p)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.Contains(string(f.Content), "@@") {
			t.Errorf("%s still has a placeholder:\n%s", f.Path, f.Content)
		}
	}
}

func TestFilesWritesTheClusterSettings(t *testing.T) {
	// Arrange
	p := validParams()

	// Act
	files, err := Files(p)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	config := string(fileAt(t, files, "/etc/rancher/k3s/config.yaml").Content)
	for _, want := range []string{"node-name: minerva-w1", "- api-w1.example.com", "- anonymous-auth=true"} {
		if !strings.Contains(config, want) {
			t.Errorf("config.yaml lacks %q:\n%s", want, config)
		}
	}
	cilium := string(fileAt(t, files, "/var/lib/rancher/k3s/server/manifests/01-cilium.yaml").Content)
	if !strings.Contains(cilium, `version: "1.19.0"`) {
		t.Errorf("cilium chart version not set:\n%s", cilium)
	}
}

func TestFilesGivesWorkloadClustersTheirOwnIssuerAsTheLastArgument(t *testing.T) {
	// Arrange: wire.sh and clusters join append to the end of kube-apiserver-arg.
	workload, platform := validParams(), validParams()
	platform.Workload = false

	// Act
	wf, err := Files(workload)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := Files(platform)
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	wc := string(fileAt(t, wf, "/etc/rancher/k3s/config.yaml").Content)
	if !strings.HasSuffix(wc, "  - service-account-issuer=https://kubernetes.default.svc.w1\n") {
		t.Errorf("a workload config must end with its issuer argument:\n%s", wc)
	}
	pc := string(fileAt(t, pf, "/etc/rancher/k3s/config.yaml").Content)
	if strings.Contains(pc, "service-account-issuer") || !strings.HasSuffix(pc, "  - anonymous-auth=true\n") {
		t.Errorf("the Platform keeps the default issuer and ends with the anonymous-auth argument:\n%s", pc)
	}
}

func TestFilesKeepsTheConfigPrivate(t *testing.T) {
	files, err := Files(validParams())
	if err != nil {
		t.Fatal(err)
	}
	if got := fileAt(t, files, "/etc/rancher/k3s/config.yaml").Mode; got != "0600" {
		t.Errorf("config.yaml mode = %s, want 0600 (it holds the cluster token)", got)
	}
}

func TestFilesRejectsMissingParameters(t *testing.T) {
	cases := map[string]func(*Params){
		"node name":               func(p *Params) { p.NodeName = "" },
		"api host":                func(p *Params) { p.APIHost = "" },
		"cilium version":          func(p *Params) { p.CiliumVersion = "" },
		"cluster id":              func(p *Params) { p.ClusterID = "" },
		"api host with a newline": func(p *Params) { p.APIHost = "a\n- b" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := validParams()
			mutate(&p)
			if _, err := Files(p); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestInstallScriptTakesItsVersionsFromTheEnvironment(t *testing.T) {
	script := string(InstallScript())
	for _, want := range []string{"set -eu", "${K3S_VERSION:?", "${GVISOR_RELEASE:?", "sha512sum -c"} {
		if !strings.Contains(script, want) {
			t.Errorf("install script lacks %q", want)
		}
	}
}

func TestCiliumManifestDoesNotPinTheAPIServerToLoopback(t *testing.T) {
	// Arrange: an agent node has no apiserver on 127.0.0.1, and its Cilium pod uses this value.
	files, err := Files(validParams())
	if err != nil {
		t.Fatal(err)
	}

	// Act
	cilium := string(fileAt(t, files, "/var/lib/rancher/k3s/server/manifests/01-cilium.yaml").Content)

	// Assert
	for _, banned := range []string{"k8sServiceHost", "k8sServicePort"} {
		if strings.Contains(cilium, banned) {
			t.Errorf("01-cilium.yaml sets %s; the install script sets it from the node's own address", banned)
		}
	}
}

func TestInstallScriptPointsCiliumAtTheServersOwnAddress(t *testing.T) {
	// Arrange
	script := string(InstallScript())

	// Act and Assert: the value must reach every node, so it is the server's address, not 127.0.0.1.
	for _, want := range []string{"kind: HelmChartConfig", "name: cilium", "k8sServiceHost: ${node_ip}", "k8sServicePort: 6443", "ip -4 route get"} {
		if !strings.Contains(script, want) {
			t.Errorf("install script lacks %q", want)
		}
	}
	if strings.Contains(script, "127.0.0.1") {
		t.Error("install script points Cilium at loopback")
	}
}

// The installer runs as root, so it is the one of the pinned k3s release and is checked before it
// runs, never piped from the network.
func TestInstallScriptVerifiesTheK3sInstallerBeforeRunningIt(t *testing.T) {
	script := string(InstallScript())
	// Naming K3sVersion beside the hash makes a version bump revisit the hash.
	for _, want := range []string{"raw.githubusercontent.com/k3s-io/k3s/", "sha256sum -c", K3sVersion + "'s install.sh"} {
		if !strings.Contains(script, want) {
			t.Errorf("install script lacks %q", want)
		}
	}
	if regexp.MustCompile(`curl[^\n]*\|\s*(\S+=\S+\s+)*sh\b`).MatchString(script) || strings.Contains(script, "get.k3s.io") {
		t.Error("install script runs a downloaded script it has not verified")
	}
}
