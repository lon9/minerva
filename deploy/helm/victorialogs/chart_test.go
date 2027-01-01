// Package victorialogschart guards the VictoriaLogs chart that holds tenant
// workload logs (ADR-0079, ADR-0099): a fixed single replica (the store is a
// single-process local database), 7-day retention, and the Service name and
// port workloadobs-admin's RBAC and backend address already commit to
// (deploy/helm/workloadobs-admin/values.yaml).
package victorialogschart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type container struct {
	Name  string   `yaml:"name"`
	Image string   `yaml:"image"`
	Args  []string `yaml:"args"`
	Ports []struct {
		ContainerPort int `yaml:"containerPort"`
	} `yaml:"ports"`
	Resources struct {
		Requests map[string]string `yaml:"requests"`
		Limits   map[string]string `yaml:"limits"`
	} `yaml:"resources"`
	ReadinessProbe struct {
		HTTPGet struct {
			Path string `yaml:"path"`
		} `yaml:"httpGet"`
	} `yaml:"readinessProbe"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
	} `yaml:"securityContext"`
	VolumeMounts []struct {
		Name      string `yaml:"name"`
		MountPath string `yaml:"mountPath"`
	} `yaml:"volumeMounts"`
}

type deployment struct {
	Spec struct {
		Replicas int `yaml:"replicas"`
		Strategy struct {
			Type string `yaml:"type"`
		} `yaml:"strategy"`
		Template struct {
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool  `yaml:"runAsNonRoot"`
					RunAsUser    *int64 `yaml:"runAsUser"`
					FSGroup      *int64 `yaml:"fsGroup"`
				} `yaml:"securityContext"`
				Containers []container `yaml:"containers"`
				Volumes    []struct {
					Name string `yaml:"name"`
					PVC  *struct {
						ClaimName string `yaml:"claimName"`
					} `yaml:"persistentVolumeClaim"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

type service struct {
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Type  string `yaml:"type"`
		Ports []struct {
			Port       int `yaml:"port"`
			TargetPort int `yaml:"targetPort"`
		} `yaml:"ports"`
	} `yaml:"spec"`
}

type pvc struct {
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		AccessModes      []string `yaml:"accessModes"`
		StorageClassName string   `yaml:"storageClassName"`
		Resources        struct {
			Requests struct {
				Storage string `yaml:"storage"`
			} `yaml:"requests"`
		} `yaml:"resources"`
	} `yaml:"spec"`
}

const requiredImage = "--set=image.tag=v1.0.0-test"

func render(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("helm", append([]string{"template", "victorialogs", "."}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func renderOne[T any](t *testing.T, kind string, args ...string) T {
	t.Helper()
	out, err := render(t, args...)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, doc := range strings.Split(out, "\n---\n") {
		var probe struct {
			Kind string `yaml:"kind"`
		}
		_ = yaml.Unmarshal([]byte(doc), &probe)
		if probe.Kind != kind {
			continue
		}
		var v T
		if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
			t.Fatalf("unmarshal %s: %v\n%s", kind, err, doc)
		}
		return v
	}
	t.Fatalf("no %s in rendered chart", kind)
	var zero T
	return zero
}

func mainContainer(t *testing.T, args ...string) container {
	t.Helper()
	d := renderOne[deployment](t, "Deployment", append([]string{requiredImage}, args...)...)
	if len(d.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("containers = %d, want 1", len(d.Spec.Template.Spec.Containers))
	}
	return d.Spec.Template.Spec.Containers[0]
}

func hasArg(c container, want string) bool {
	for _, a := range c.Args {
		if a == want {
			return true
		}
	}
	return false
}

func TestChart_RefusesToRenderWithoutAnImageTag(t *testing.T) {
	out, err := render(t)

	if err == nil {
		t.Fatalf("rendered without image.tag; want a required-value failure\n%s", out)
	}
	if !strings.Contains(out, "image.tag") {
		t.Errorf("error should name image.tag, got: %s", out)
	}
}

func TestChart_IsFixedAtOneReplicaRecreatingOnUpdate(t *testing.T) {
	d := renderOne[deployment](t, "Deployment", requiredImage, "--set=replicaCount=5")

	if d.Spec.Replicas != 1 {
		t.Errorf("replicas = %d, want 1 regardless of values", d.Spec.Replicas)
	}
	// The data volume is ReadWriteOnce and the store is single-process, so a
	// rolling update would start a second instance against the same data.
	if d.Spec.Strategy.Type != "Recreate" {
		t.Errorf("strategy = %q, want Recreate", d.Spec.Strategy.Type)
	}
}

func TestChart_KeepsLogsSevenDaysOnTheMountedVolume(t *testing.T) {
	c := mainContainer(t)

	if !hasArg(c, "-retentionPeriod=7d") {
		t.Errorf("args = %v, want -retentionPeriod=7d", c.Args)
	}
	if !hasArg(c, "-storageDataPath=/victoria-logs-data") {
		t.Errorf("args = %v, want -storageDataPath on the mounted volume", c.Args)
	}
	mounted := false
	for _, m := range c.VolumeMounts {
		mounted = mounted || m.MountPath == "/victoria-logs-data"
	}
	if !mounted {
		t.Errorf("volumeMounts = %v, want the data volume at /victoria-logs-data", c.VolumeMounts)
	}
}

func TestChart_DiskCapIsOptInSoRetentionAloneBoundsDiskByDefault(t *testing.T) {
	without := mainContainer(t)
	with := mainContainer(t, "--set=maxDiskSpaceUsageBytes=6442450944")

	for _, a := range without.Args {
		if strings.HasPrefix(a, "-retention.maxDiskSpaceUsageBytes") {
			t.Errorf("default args carry a disk cap: %v", without.Args)
		}
	}
	if !hasArg(with, "-retention.maxDiskSpaceUsageBytes=6442450944") {
		t.Errorf("args = %v, want the configured disk cap", with.Args)
	}
}

func TestChart_ServesWhatWorkloadobsAdminIsConfiguredToReach(t *testing.T) {
	svc := renderOne[service](t, "Service", requiredImage)

	if svc.Metadata.Name != "victorialogs" {
		t.Errorf("service name = %q, want victorialogs (workloadobs-admin backends default)", svc.Metadata.Name)
	}
	if svc.Spec.Type != "" && svc.Spec.Type != "ClusterIP" {
		t.Errorf("service type = %q, want ClusterIP only: tenants must not reach it", svc.Spec.Type)
	}
	if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 9428 {
		t.Errorf("ports = %+v, want exactly 9428", svc.Spec.Ports)
	}
	c := mainContainer(t)
	if !hasArg(c, "-httpListenAddr=:9428") {
		t.Errorf("args = %v, want -httpListenAddr=:9428", c.Args)
	}
}

func TestChart_PersistsToAReadWriteOncePVCTheDeploymentMounts(t *testing.T) {
	claim := renderOne[pvc](t, "PersistentVolumeClaim", requiredImage, "--set=persistence.storageClassName=fast")
	d := renderOne[deployment](t, "Deployment", requiredImage)

	if len(claim.Spec.AccessModes) != 1 || claim.Spec.AccessModes[0] != "ReadWriteOnce" {
		t.Errorf("accessModes = %v, want [ReadWriteOnce]", claim.Spec.AccessModes)
	}
	if claim.Spec.StorageClassName != "fast" {
		t.Errorf("storageClassName = %q, want fast", claim.Spec.StorageClassName)
	}
	if claim.Spec.Resources.Requests.Storage == "" {
		t.Error("PVC requests no storage")
	}
	found := false
	for _, v := range d.Spec.Template.Spec.Volumes {
		found = found || (v.PVC != nil && v.PVC.ClaimName == claim.Metadata.Name)
	}
	if !found {
		t.Errorf("deployment volumes do not mount PVC %q", claim.Metadata.Name)
	}
}

func TestChart_RunsHardenedWithBoundedResourcesAndAHealthProbe(t *testing.T) {
	d := renderOne[deployment](t, "Deployment", requiredImage)
	c := d.Spec.Template.Spec.Containers[0]

	if r := d.Spec.Template.Spec.SecurityContext.RunAsNonRoot; r == nil || !*r {
		t.Error("pod must set runAsNonRoot")
	}
	if p := c.SecurityContext.AllowPrivilegeEscalation; p == nil || *p {
		t.Error("container must disable privilege escalation")
	}
	if c.Resources.Requests["memory"] == "" || c.Resources.Limits["memory"] == "" || c.Resources.Requests["cpu"] == "" {
		t.Errorf("resources = %+v, want requests and a memory limit (2026-09-09 decision)", c.Resources)
	}
	if c.ReadinessProbe.HTTPGet.Path != "/health" {
		t.Errorf("readiness path = %q, want /health", c.ReadinessProbe.HTTPGet.Path)
	}
	if !strings.Contains(c.Image, "v1.0.0-test") {
		t.Errorf("image = %q, want the configured tag", c.Image)
	}
}

// The upstream image's user is root and names no numeric user, so runAsNonRoot
// alone leaves the pod in CreateContainerConfigError (seen on kind). The chart
// must give an explicit non-root uid and an fsGroup so the volume is writable.
func TestChart_RunsAsAnExplicitNonRootUserThatCanWriteTheVolume(t *testing.T) {
	d := renderOne[deployment](t, "Deployment", requiredImage)
	sc := d.Spec.Template.Spec.SecurityContext

	if sc.RunAsUser == nil || *sc.RunAsUser == 0 {
		t.Errorf("runAsUser = %v, want an explicit non-zero uid", sc.RunAsUser)
	}
	if sc.FSGroup == nil || *sc.FSGroup == 0 {
		t.Errorf("fsGroup = %v, want an explicit non-zero gid for the data volume", sc.FSGroup)
	}
}

// A second instance for the Control Plane's own logs (OPS-04) can share a
// cluster with the tenant one, so the Deployment, PVC and labels must follow
// service.name rather than a fixed "victorialogs".
func TestChart_NamesDeploymentAndVolumeAfterTheServiceName(t *testing.T) {
	out, err := render(t, requiredImage, "--set=service.name=victorialogs-cp")
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(strings.ReplaceAll(out, "victorialogs-cp", ""), "victorialogs") &&
		strings.Contains(strings.ReplaceAll(strings.ReplaceAll(out, "victorialogs-cp", ""), "victoriametrics/victoria-logs", ""), "app: victorialogs") {
		t.Errorf("an object still carries the default name:\n%s", out)
	}
	for _, want := range []string{"claimName: victorialogs-cp-data", "app: victorialogs-cp"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}
