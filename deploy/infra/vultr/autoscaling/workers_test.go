package autoscaling_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/pkg/k3snode"
)

type document struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Template struct {
			Spec struct {
				PreK3sCommands []string `yaml:"preK3sCommands"`
				Files          []struct {
					Path     string `yaml:"path"`
					Encoding string `yaml:"encoding"`
					Content  string `yaml:"content"`
				} `yaml:"files"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func documents(t *testing.T) map[string]document {
	t.Helper()
	raw, err := os.ReadFile("workers.yaml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]document{}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc document
		if err := decoder.Decode(&doc); errors.Is(err, io.EOF) {
			return found
		} else if err != nil {
			t.Fatalf("decode the template: %v", err)
		}
		found[doc.Kind] = doc
	}
}

func TestWorkers_TheVultrClusterIsPausedSoThatNoLoadBalancerIsMade(t *testing.T) {
	got := documents(t)["VultrCluster"].Metadata.Annotations["cluster.x-k8s.io/paused"]
	if got != "true" {
		t.Errorf("paused annotation = %q, want \"true\"", got)
	}
}

func TestWorkers_NodesGetTheFilesOfOurNodes(t *testing.T) {
	// Arrange
	files, err := k3snode.Files(k3snode.Params{NodeName: "n", APIHost: "h", ClusterID: "w1", CiliumVersion: "1"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range documents(t)["KThreesConfigTemplate"].Spec.Template.Spec.Files {
		// Bootstrap data is a Jinja template, which would read a file's braces.
		if f.Encoding != "base64" {
			t.Fatalf("%s: encoding = %q, want base64", f.Path, f.Encoding)
		}
		content, err := base64.StdEncoding.DecodeString(f.Content)
		if err != nil {
			t.Fatal(err)
		}
		got[f.Path] = string(content)
	}

	// Act and assert
	compared := 0
	for _, f := range files {
		if !strings.HasSuffix(f.Path, "config-v3.toml.tmpl") && !strings.HasPrefix(f.Path, "/etc/sysctl.d/") {
			continue
		}
		compared++
		if got[f.Path] != string(f.Content) {
			t.Errorf("%s differs from pkg/k3snode:\n%s", f.Path, got[f.Path])
		}
	}
	if compared != 2 {
		t.Errorf("compared %d files of pkg/k3snode, want the containerd template and the sysctls", compared)
	}
}

func TestWorkers_NodesInstallGVisorAsOurNodesDo(t *testing.T) {
	// Arrange: install.sh from the apt settings, with their first-boot retry, to the end of
	// the gVisor install.
	script := string(k3snode.InstallScript())
	start := strings.Index(script, "export DEBIAN_FRONTEND")
	end := strings.Index(script, "# Cilium reaches the apiserver")
	if start < 0 || end < start {
		t.Fatal("install.sh no longer has the gVisor block")
	}
	block := strings.TrimSpace(script[start:end])

	// Act
	commands := strings.Join(documents(t)["KThreesConfigTemplate"].Spec.Template.Spec.PreK3sCommands, "\n")

	// Assert
	if !strings.Contains(commands, block) {
		t.Error("preK3sCommands do not hold install.sh's gVisor block")
	}
	if want := "GVISOR_RELEASE=" + k3snode.GVisorRelease + "\n"; !strings.Contains(commands, want) {
		t.Errorf("preK3sCommands lack %q", want)
	}
}

func TestWorkers_PreK3sCommandsAreShell(t *testing.T) {
	for _, command := range documents(t)["KThreesConfigTemplate"].Spec.Template.Spec.PreK3sCommands {
		check := exec.Command("sh", "-n")
		check.Stdin = strings.NewReader(command)
		if out, err := check.CombinedOutput(); err != nil {
			t.Errorf("sh -n: %v\n%s\n%s", err, out, command)
		}
	}
}

// A worker cannot reach the Platform, Storage or NATS (per-address Firewall), so nothing but the
// test Pod may be scheduled on it.
func TestWorkers_OnlyTheTestPodIsScheduledOnAWorker(t *testing.T) {
	const key = "minerva.dev/autoscaled"
	for file, want := range map[string]string{
		"workers.yaml.tmpl":  `nodeTaints: ["` + key + `=true:NoSchedule"]`,
		"scale-up-test.yaml": "{key: " + key + ", operator: Exists, effect: NoSchedule}",
	} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s lacks %s", file, want)
		}
	}
	// Cluster Autoscaler must know the taint to scale from 0.
	got := documents(t)["MachineDeployment"].Metadata.Annotations["capacity.cluster-autoscaler.kubernetes.io/taints"]
	if got != key+"=true:NoSchedule" {
		t.Errorf("taints annotation = %q", got)
	}
}
