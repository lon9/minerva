// Package etcdsnapshotchart guards the etcd snapshot CronJob (OPS-02, ADR-0137):
// the snapshot is encrypted before it leaves the node, the destination is off
// cluster, and no credential is in the chart.
package etcdsnapshotchart

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const goodValues = `
clusterName: platform
destination:
  endpointURL: https://backup.example.com
  bucket: minerva-etcd
  credentialsSecret: etcd-snapshot-destination
`

type container struct {
	Name            string   `yaml:"name"`
	Image           string   `yaml:"image"`
	Command         []string `yaml:"command"`
	Args            []string `yaml:"args"`
	SecurityContext struct {
		ReadOnlyRootFilesystem bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
	VolumeMounts []struct {
		Name     string `yaml:"name"`
		ReadOnly bool   `yaml:"readOnly"`
	} `yaml:"volumeMounts"`
}

type obj struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Schedule          string `yaml:"schedule"`
		ConcurrencyPolicy string `yaml:"concurrencyPolicy"`
		JobTemplate       struct {
			Spec struct {
				Template struct {
					Spec struct {
						HostNetwork  bool              `yaml:"hostNetwork"`
						NodeSelector map[string]string `yaml:"nodeSelector"`
						Volumes      []struct {
							Name     string `yaml:"name"`
							HostPath struct {
								Path string `yaml:"path"`
							} `yaml:"hostPath"`
						} `yaml:"volumes"`
						InitContainers []container `yaml:"initContainers"`
						Containers     []container `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		} `yaml:"jobTemplate"`
	} `yaml:"spec"`
}

func render(t *testing.T, values string) (obj, string, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(f, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "r", ".", "-n", "kube-system", "-f", f).CombinedOutput()
	if err != nil {
		return obj{}, string(out), err
	}
	for _, doc := range strings.Split(string(out), "\n---") {
		var o obj
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatal(err)
		}
		if o.Kind == "CronJob" {
			return o, string(out), nil
		}
	}
	t.Fatalf("no CronJob in output:\n%s", out)
	return obj{}, "", nil
}

func TestSnapshotRunsOnTheControlPlaneAndReadsEtcdPKIReadOnly(t *testing.T) {
	o, _, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	pod := o.Spec.JobTemplate.Spec.Template.Spec
	if !pod.HostNetwork {
		t.Error("hostNetwork must be true: etcd listens on the node's loopback")
	}
	if _, ok := pod.NodeSelector["node-role.kubernetes.io/control-plane"]; !ok {
		t.Errorf("nodeSelector must pin to the control plane, got %v", pod.NodeSelector)
	}
	if len(pod.InitContainers) != 1 || !strings.Contains(strings.Join(pod.InitContainers[0].Args, " "), "snapshot save") {
		t.Fatalf("the init container must run etcdctl snapshot save, got %+v", pod.InitContainers)
	}
	for _, v := range pod.Volumes {
		if v.HostPath.Path != "" && v.HostPath.Path != "/etc/kubernetes/pki/etcd" {
			t.Errorf("only the etcd PKI may be a hostPath, got %s", v.HostPath.Path)
		}
	}
	for _, m := range pod.InitContainers[0].VolumeMounts {
		if m.Name == "etcd-pki" && !m.ReadOnly {
			t.Error("the etcd PKI must be mounted read-only")
		}
	}
}

func TestSnapshotIsEncryptedBeforeUpload(t *testing.T) {
	o, out, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	pod := o.Spec.JobTemplate.Spec.Template.Spec
	if len(pod.Containers) != 1 {
		t.Fatalf("want one uploader container, got %d", len(pod.Containers))
	}
	if !pod.Containers[0].SecurityContext.ReadOnlyRootFilesystem {
		t.Error("the uploader must have a read-only root filesystem")
	}
	if !strings.Contains(out, "RCLONE_CONFIG_CRYPT_TYPE") || !strings.Contains(out, "crypt") {
		t.Error("the upload must go through an rclone crypt remote")
	}
	if !strings.Contains(out, "ENCRYPTION_KEY") {
		t.Error("the encryption key must come from the credentials Secret")
	}
	// A key limited to the bucket may not create it; rclone otherwise tries to before the upload.
	if !strings.Contains(out, "RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET") {
		t.Error("the upload needs the right to create the bucket")
	}
}

func TestSnapshotScheduleIsHourlyAndNeverOverlaps(t *testing.T) {
	o, _, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	if o.Spec.Schedule != "0 * * * *" {
		t.Errorf("schedule = %q, want hourly (ADR-0137 etcd RPO 1h)", o.Spec.Schedule)
	}
	if o.Spec.ConcurrencyPolicy != "Forbid" {
		t.Errorf("concurrencyPolicy = %q, want Forbid", o.Spec.ConcurrencyPolicy)
	}
}

func TestSnapshotRequiresItsDestination(t *testing.T) {
	for _, drop := range []string{"clusterName", "endpointURL", "bucket", "credentialsSecret"} {
		var kept []string
		for _, l := range strings.Split(goodValues, "\n") {
			if !strings.Contains(l, drop+":") {
				kept = append(kept, l)
			}
		}
		if _, _, err := render(t, strings.Join(kept, "\n")); err == nil {
			t.Errorf("rendering without %s must fail", drop)
		}
	}
}

func TestSnapshotChartCarriesNoCredential(t *testing.T) {
	_, out, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "kind: Secret") {
		t.Error("the chart must not create a Secret; the destination key is supplied out of band")
	}
}

// k3s keeps etcd's certificates elsewhere, under other names, and labels its servers "true".
func TestSnapshotReadsTheCertificatesOfK3s(t *testing.T) {
	// Arrange
	values := goodValues + `
nodeSelector:
  node-role.kubernetes.io/control-plane: "true"
etcd:
  pki:
    hostPath: /var/lib/rancher/k3s/server/tls/etcd
    ca: server-ca.crt
    cert: client.crt
    key: client.key
`
	// Act
	o, _, err := render(t, values)
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	pod := o.Spec.JobTemplate.Spec.Template.Spec
	if got := pod.NodeSelector["node-role.kubernetes.io/control-plane"]; got != "true" {
		t.Errorf("nodeSelector value = %q, want true", got)
	}
	args := strings.Join(pod.InitContainers[0].Args, " ")
	for _, want := range []string{"--cacert=/pki/server-ca.crt", "--cert=/pki/client.crt", "--key=/pki/client.key"} {
		if !strings.Contains(args, want) {
			t.Errorf("etcdctl lacks %s: %s", want, args)
		}
	}
	for _, v := range pod.Volumes {
		if v.Name == "etcd-pki" && v.HostPath.Path != "/var/lib/rancher/k3s/server/tls/etcd" {
			t.Errorf("etcd-pki = %s", v.HostPath.Path)
		}
	}
}

func TestSnapshotDefaultsToTheCertificatesOfKubeadm(t *testing.T) {
	o, _, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(o.Spec.JobTemplate.Spec.Template.Spec.InitContainers[0].Args, " ")
	for _, want := range []string{"--cacert=/pki/ca.crt", "--cert=/pki/server.crt", "--key=/pki/server.key"} {
		if !strings.Contains(args, want) {
			t.Errorf("etcdctl lacks %s: %s", want, args)
		}
	}
}

// AWS refuses a request signed for another region than the bucket's, and rclone signs for us-east-1 unless told.
func TestSnapshotUploadIsSignedForTheBucketsRegion(t *testing.T) {
	_, without, err := render(t, goodValues)
	if err != nil {
		t.Fatal(err)
	}
	_, with, err := render(t, goodValues+"  region: ap-northeast-1\n")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(without, "RCLONE_CONFIG_REMOTE_REGION") {
		t.Error("no region is set, yet one is passed")
	}
	if !regexp.MustCompile(`RCLONE_CONFIG_REMOTE_REGION\s+value: "ap-northeast-1"`).MatchString(with) {
		t.Error("the region does not reach rclone")
	}
}
