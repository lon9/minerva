// Package nodeagent holds the Helm chart for the IAM Authz Node Agent
// DaemonSet and a test that guards its deployment posture (design doc
// 6.2-6.4章: DaemonSet placement, UDS-only exposure, and the two-layer
// hostPath mount + socket GID/permission defense described alongside the
// DB GRANT design in 6.3章).
package nodeagent

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type resourceList struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

type resourceRequirements struct {
	Requests resourceList `yaml:"requests"`
	Limits   resourceList `yaml:"limits"`
}

type podSpec struct {
	HostNetwork bool `yaml:"hostNetwork"`
	Containers  []struct {
		Name string `yaml:"name"`
		Env  []struct {
			Name  string `yaml:"name"`
			Value string `yaml:"value"`
		} `yaml:"env"`
		Resources       resourceRequirements `yaml:"resources"`
		SecurityContext struct {
			RunAsUser    *int64 `yaml:"runAsUser"`
			RunAsGroup   *int64 `yaml:"runAsGroup"`
			Capabilities struct {
				Drop []string `yaml:"drop"`
			} `yaml:"capabilities"`
		} `yaml:"securityContext"`
		VolumeMounts []struct {
			Name      string `yaml:"name"`
			MountPath string `yaml:"mountPath"`
			ReadOnly  bool   `yaml:"readOnly"`
		} `yaml:"volumeMounts"`
		Ports []struct {
			ContainerPort int `yaml:"containerPort"`
			HostPort      int `yaml:"hostPort"`
		} `yaml:"ports"`
	} `yaml:"containers"`
	Volumes []struct {
		Name     string `yaml:"name"`
		HostPath *struct {
			Path string `yaml:"path"`
			Type string `yaml:"type"`
		} `yaml:"hostPath"`
		Secret *struct {
			SecretName string `yaml:"secretName"`
		} `yaml:"secret"`
	} `yaml:"volumes"`
	SecurityContext struct {
		FSGroup *int64 `yaml:"fsGroup"`
	} `yaml:"securityContext"`
}

type daemonSet struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

// renderDaemonSet runs `helm template` against this chart with the given
// --set overrides and parses the single DaemonSet manifest it produces.
func renderDaemonSet(t *testing.T, setArgs ...string) daemonSet {
	t.Helper()
	args := []string{"template", "iam-nodeagent", "."}
	for _, s := range append([]string{"backendAddr=iam-authz.iam.svc:9095"}, setArgs...) {
		args = append(args, "--set", s)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\nstderr: %s", err, stderr.String())
	}
	var ds daemonSet
	if err := yaml.Unmarshal(stdout.Bytes(), &ds); err != nil {
		t.Fatalf("unmarshal rendered manifest: %v\nmanifest:\n%s", err, stdout.String())
	}
	return ds
}

// TestNodeAgentChart_IsADaemonSet guards design doc 6.2's decision (DaemonSet
// over a Pod sidecar): the cache must be shared node-wide and survive
// control-plane rolling deploys, which only a DaemonSet's node-scoped
// lifetime provides.
func TestNodeAgentChart_IsADaemonSet(t *testing.T) {
	ds := renderDaemonSet(t)
	if ds.Kind != "DaemonSet" {
		t.Fatalf("kind = %q, want %q", ds.Kind, "DaemonSet")
	}
}

// TestNodeAgentChart_DoesNotUseHostNetworkOrHostPort guards design doc 6.4's
// reason for choosing UDS over hostNetwork+hostPort: the Node Agent must not
// share the node's network namespace or claim a host port.
func TestNodeAgentChart_DoesNotUseHostNetworkOrHostPort(t *testing.T) {
	ds := renderDaemonSet(t)
	spec := ds.Spec.Template.Spec
	if spec.HostNetwork {
		t.Fatal("spec.hostNetwork = true, want false (design doc 6.4: UDS avoids sharing the node network namespace)")
	}
	for _, c := range spec.Containers {
		for _, p := range c.Ports {
			if p.HostPort != 0 {
				t.Fatalf("container %q declares hostPort %d, want none (design doc 6.4: UDS avoids host port collisions)", c.Name, p.HostPort)
			}
		}
	}
}

// TestNodeAgentChart_MountsSocketDirAsHostPathDirectoryOrCreate guards design
// doc 6.4's hostPath volume requirement: the socket directory must be a
// hostPath volume that Kubernetes creates on the node if absent, so the
// Node Agent can create its UDS listener file inside it on first start.
func TestNodeAgentChart_MountsSocketDirAsHostPathDirectoryOrCreate(t *testing.T) {
	ds := renderDaemonSet(t, "socketDir=/var/run/minerva")
	spec := ds.Spec.Template.Spec

	var hostPathVolumeName string
	found := false
	for _, v := range spec.Volumes {
		if v.HostPath != nil && v.HostPath.Path == "/var/run/minerva" {
			found = true
			hostPathVolumeName = v.Name
			if v.HostPath.Type != "DirectoryOrCreate" {
				t.Fatalf("hostPath.type = %q, want %q", v.HostPath.Type, "DirectoryOrCreate")
			}
			break
		}
	}
	if !found {
		t.Fatalf("no hostPath volume mounted at /var/run/minerva; volumes: %+v", spec.Volumes)
	}

	mounted := false
	for _, c := range spec.Containers {
		for _, vm := range c.VolumeMounts {
			if vm.Name == hostPathVolumeName {
				mounted = true
				if vm.MountPath != "/var/run/minerva" {
					t.Fatalf("volumeMount.mountPath = %q, want %q", vm.MountPath, "/var/run/minerva")
				}
				if vm.ReadOnly {
					t.Fatal("volumeMount.readOnly = true, want false: the Node Agent is the producer that must create the socket file here (design doc 6.4 marks the mount read-only only for client pods, not the Node Agent itself)")
				}
			}
		}
	}
	if !mounted {
		t.Fatal("no container mounts the hostPath socket volume")
	}
}

// TestNodeAgentChart_SetsResourceRequestsAndLimits guards the 2026-09-09
// resource-minimization architecture decision: this runs as a DaemonSet
// (design doc 6.2), one Pod per node, so an unbounded container here can
// pressure an entire node rather than a single Pod - the same node-wide
// blast radius design doc 6.2 already accepts as this placement's trade-off.
// Both requests and limits must therefore always be set, never left to
// Kubernetes' unbounded default.
func TestNodeAgentChart_SetsResourceRequestsAndLimits(t *testing.T) {
	ds := renderDaemonSet(t)
	res := ds.Spec.Template.Spec.Containers[0].Resources
	if res.Requests.CPU == "" || res.Requests.Memory == "" {
		t.Fatalf("resources.requests not set: %+v", res.Requests)
	}
	if res.Limits.CPU == "" || res.Limits.Memory == "" {
		t.Fatalf("resources.limits not set: %+v", res.Limits)
	}
}

// TestNodeAgentChart_SetsFSGroupToSocketGID guards design doc 6.4's
// defense-in-depth pairing: the socket file must end up owned by a
// dedicated GID at mode 0660, and setting the Pod's securityContext.fsGroup
// is what makes files the process creates in the mounted volume inherit
// that group (the same "two independent controls" reasoning used for the
// DB GRANT design in 6.3).
func TestNodeAgentChart_SetsFSGroupToSocketGID(t *testing.T) {
	ds := renderDaemonSet(t, "socketGID=2000")
	fsGroup := ds.Spec.Template.Spec.SecurityContext.FSGroup
	if fsGroup == nil {
		t.Fatal("securityContext.fsGroup is unset, want it set to socketGID")
	}
	if *fsGroup != 2000 {
		t.Fatalf("securityContext.fsGroup = %d, want %d", *fsGroup, 2000)
	}
}

// TestNodeAgentChart_PassesBackendAddrToTheProcess guards the one env var
// cmd/iam-nodeagent refuses to start without (IAM_NODEAGENT_BACKEND_ADDR): the
// gRPC address of iam-authz it falls back to on an L1 miss.
func TestNodeAgentChart_PassesBackendAddrToTheProcess(t *testing.T) {
	// Arrange
	const addr = "iam-authz.iam.svc:9095"

	// Act
	ds := renderDaemonSet(t, "backendAddr="+addr)

	// Assert
	for _, e := range ds.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "IAM_NODEAGENT_BACKEND_ADDR" {
			if e.Value != addr {
				t.Fatalf("IAM_NODEAGENT_BACKEND_ADDR = %q, want %q", e.Value, addr)
			}
			return
		}
	}
	t.Fatal("IAM_NODEAGENT_BACKEND_ADDR is not set on the container")
}

// TestNodeAgentChart_CreatesTheSocketInsideTheMountedSocketDir: the process
// defaults to a /tmp path, which is not the hostPath the clients mount, so
// every client would silently fall back to the direct IAM Authz call.
func TestNodeAgentChart_CreatesTheSocketInsideTheMountedSocketDir(t *testing.T) {
	// Arrange
	const dir = "/run/custom-minerva"

	// Act
	ds := renderDaemonSet(t, "backendAddr=iam-authz.iam.svc:9095", "socketDir="+dir)

	// Assert
	for _, e := range ds.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "IAM_NODEAGENT_SOCKET_PATH" {
			if want := dir + "/authz.sock"; e.Value != want {
				t.Fatalf("IAM_NODEAGENT_SOCKET_PATH = %q, want %q", e.Value, want)
			}
			return
		}
	}
	t.Fatal("IAM_NODEAGENT_SOCKET_PATH is not set on the container")
}

// TestNodeAgentChart_CanBindTheHostPathSocketAsTheSocketGroup: a fresh
// hostPath directory is root-owned, so a non-root process cannot bind in it
// (fsGroup does not apply to hostPath). The process runs as root with the
// socket GID as its primary group (so the socket file is group-owned by it)
// and every capability dropped.
func TestNodeAgentChart_CanBindTheHostPathSocketAsTheSocketGroup(t *testing.T) {
	// Arrange
	ds := renderDaemonSet(t, "backendAddr=iam-authz.iam.svc:9095", "socketGID=2345")

	// Act
	sc := ds.Spec.Template.Spec.Containers[0].SecurityContext

	// Assert
	if sc.RunAsUser == nil || *sc.RunAsUser != 0 {
		t.Errorf("runAsUser = %v, want 0", sc.RunAsUser)
	}
	if sc.RunAsGroup == nil || *sc.RunAsGroup != 2345 {
		t.Errorf("runAsGroup = %v, want 2345", sc.RunAsGroup)
	}
	if len(sc.Capabilities.Drop) != 1 || sc.Capabilities.Drop[0] != "ALL" {
		t.Errorf("capabilities.drop = %v, want [ALL]", sc.Capabilities.Drop)
	}
}

// TestNodeAgentChart_RefusesToRenderWithoutBackendAddr: the process exits at
// startup without it, so fail at render time rather than crash-loop the
// DaemonSet on every node.
func TestNodeAgentChart_RefusesToRenderWithoutBackendAddr(t *testing.T) {
	// Act
	cmd := exec.Command("helm", "template", "iam-nodeagent", ".")
	out, err := cmd.CombinedOutput()

	// Assert
	if err == nil {
		t.Fatalf("helm template succeeded without backendAddr:\n%s", out)
	}
}

// TestNodeAgentChart_DeclaresTheMetricsPort guards the Prometheus Pod discovery
// (deploy/helm/prometheus): it keeps only Pods whose container declares port
// 8085, so the DaemonSet must declare it, and must not bind it to the host.
func TestNodeAgentChart_DeclaresTheMetricsPort(t *testing.T) {
	ds := renderDaemonSet(t)
	c := ds.Spec.Template.Spec.Containers[0]
	found := false
	for _, p := range c.Ports {
		if p.ContainerPort == 8085 {
			found = true
		}
	}
	if !found {
		t.Fatalf("container declares no containerPort 8085; ports: %+v", c.Ports)
	}
}

func TestNodeAgentChart_PodsCarryTheStandardNameLabel(t *testing.T) {
	labels := renderDaemonSet(t).Spec.Template.Metadata.Labels
	if labels["app.kubernetes.io/name"] != "iam-nodeagent" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=iam-nodeagent", labels)
	}
}

func envOf(ds daemonSet) map[string]string {
	env := map[string]string{}
	for _, e := range ds.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	return env
}

// TestNodeAgentChart_DefaultsToAPlaintextBackend keeps the same-cluster
// (combined) deployment unchanged: no TLS variables and no Secret volume
// unless backendTLS is configured.
func TestNodeAgentChart_DefaultsToAPlaintextBackend(t *testing.T) {
	ds := renderDaemonSet(t)
	for k := range envOf(ds) {
		if strings.HasPrefix(k, "IAM_NODEAGENT_BACKEND_TLS_") {
			t.Fatalf("unexpected %s without backendTLS.secretName", k)
		}
	}
	for _, v := range ds.Spec.Template.Spec.Volumes {
		if v.Secret != nil {
			t.Fatalf("unexpected Secret volume %q without backendTLS.secretName", v.Name)
		}
	}
}

// TestNodeAgentChart_MountsTheBackendClientCertificate guards the workload
// cluster setup: the upstream connection to the Platform's IAM Authz is mTLS
// (Traefik RequireAndVerifyClientCert), with the cluster's client certificate
// and the CA read from a Secret mounted read-only.
func TestNodeAgentChart_MountsTheBackendClientCertificate(t *testing.T) {
	ds := renderDaemonSet(t, "backendTLS.secretName=iam-nodeagent-backend-tls", "backendTLS.serverName=iam-authz.minerva.example")
	env := envOf(ds)
	want := map[string]string{
		"IAM_NODEAGENT_BACKEND_TLS_CERT_FILE":   "/etc/minerva/backend-tls/tls.crt",
		"IAM_NODEAGENT_BACKEND_TLS_KEY_FILE":    "/etc/minerva/backend-tls/tls.key",
		"IAM_NODEAGENT_BACKEND_TLS_CA_FILE":     "/etc/minerva/backend-tls/ca.crt",
		"IAM_NODEAGENT_BACKEND_TLS_SERVER_NAME": "iam-authz.minerva.example",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
	spec := ds.Spec.Template.Spec
	volName := ""
	for _, v := range spec.Volumes {
		if v.Secret != nil && v.Secret.SecretName == "iam-nodeagent-backend-tls" {
			volName = v.Name
		}
	}
	if volName == "" {
		t.Fatalf("no Secret volume for iam-nodeagent-backend-tls: %+v", spec.Volumes)
	}
	for _, vm := range spec.Containers[0].VolumeMounts {
		if vm.Name == volName {
			if vm.MountPath != "/etc/minerva/backend-tls" || !vm.ReadOnly {
				t.Fatalf("mount = %+v, want read-only at /etc/minerva/backend-tls", vm)
			}
			return
		}
	}
	t.Fatal("the Secret volume is not mounted")
}

// TestNodeAgentChart_RequiresAServerNameWithBackendTLS: the certificate the
// Traefik entryPoint presents is for its public name, not the dial address.
func TestNodeAgentChart_RequiresAServerNameWithBackendTLS(t *testing.T) {
	cmd := exec.Command("helm", "template", "iam-nodeagent", ".",
		"--set", "backendAddr=x:443", "--set", "backendTLS.secretName=s")
	if err := cmd.Run(); err == nil {
		t.Fatal("rendering succeeded without backendTLS.serverName")
	}
}
