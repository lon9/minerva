package stackvalues

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	rwxDevStorageClass     = "rwx-nfs-dev"
	rwxServerIPPlaceholder = "__NFS_SERVER_IP__"
)

type rwxObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Template struct {
			Spec struct {
				HostNetwork bool `yaml:"hostNetwork"`
			} `yaml:"spec"`
		} `yaml:"template"`
		StorageClassName string   `yaml:"storageClassName"`
		AccessModes      []string `yaml:"accessModes"`
		ReclaimPolicy    string   `yaml:"persistentVolumeReclaimPolicy"`
		NFS              struct {
			Server string `yaml:"server"`
			Path   string `yaml:"path"`
		} `yaml:"nfs"`
	} `yaml:"spec"`
	Provisioner string `yaml:"provisioner"`
}

func readRWXManifest(t *testing.T) []rwxObject {
	t.Helper()
	raw, err := os.ReadFile("../rwx-nfs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var out []rwxObject
	for {
		var o rwxObject
		if err := dec.Decode(&o); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
}

// The dev RWX class is a static-PV pool on one NFS server (plain NFS cannot limit capacity, so this
// is for trying the wiring, not for measuring capacity): the StorageClass the stack hands to the
// charts must be the one the PVs carry, or every ReadWriteMany PVC stays Pending.
func TestRWXDevManifestPoolsStaticReadWriteManyVolumesUnderTheDevStorageClass(t *testing.T) {
	// Arrange
	objs := readRWXManifest(t)

	// Act
	var class, server *rwxObject
	var pvs []rwxObject
	for i := range objs {
		switch objs[i].Kind {
		case "StorageClass":
			class = &objs[i]
		case "Deployment":
			server = &objs[i]
		case "PersistentVolume":
			pvs = append(pvs, objs[i])
		}
	}

	// Assert
	if class == nil || class.Metadata.Name != rwxDevStorageClass {
		t.Fatalf("StorageClass = %+v, want %s", class, rwxDevStorageClass)
	}
	if class.Provisioner != "kubernetes.io/no-provisioner" {
		t.Errorf("provisioner = %q, want kubernetes.io/no-provisioner", class.Provisioner)
	}
	// The kubelet's NFS client cannot reach a ClusterIP or NodePort of its own node under Cilium, so
	// the server sits on the node's network and the PVs name the node: stack.sh fills the address in.
	if server == nil || !server.Spec.Template.Spec.HostNetwork {
		t.Fatal("the NFS server must run with hostNetwork so the node's address reaches it")
	}
	if len(pvs) < 3 {
		t.Fatalf("%d PersistentVolumes, want a pool of at least 3", len(pvs))
	}
	paths := map[string]bool{}
	for _, pv := range pvs {
		if pv.Spec.StorageClassName != rwxDevStorageClass {
			t.Errorf("%s: storageClassName = %q", pv.Metadata.Name, pv.Spec.StorageClassName)
		}
		if len(pv.Spec.AccessModes) != 1 || pv.Spec.AccessModes[0] != "ReadWriteMany" {
			t.Errorf("%s: accessModes = %v", pv.Metadata.Name, pv.Spec.AccessModes)
		}
		if pv.Spec.ReclaimPolicy != "Retain" {
			t.Errorf("%s: reclaim policy = %q, want Retain", pv.Metadata.Name, pv.Spec.ReclaimPolicy)
		}
		if pv.Spec.NFS.Server != rwxServerIPPlaceholder {
			t.Errorf("%s: nfs.server = %q, want %s", pv.Metadata.Name, pv.Spec.NFS.Server, rwxServerIPPlaceholder)
		}
		if paths[pv.Spec.NFS.Path] {
			t.Errorf("%s: nfs.path %q is shared with another PV", pv.Metadata.Name, pv.Spec.NFS.Path)
		}
		paths[pv.Spec.NFS.Path] = true
	}
}

func TestStackShTurnsRWXOnInBothChartsOnlyWhenAsked(t *testing.T) {
	// Arrange
	raw, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)

	// Act / Assert
	for _, want := range []string{
		"write_rwx_overlays",
		"DEV_RWX_NFS",
		"$OVERLAYS/orchestrator/rwx.yaml",
		"$OVERLAYS/application-admin/rwx.yaml",
		"volumeRWXStorageClass: " + rwxDevStorageClass,
		"rwx-nfs.yaml",
		rwxServerIPPlaceholder,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("stack.sh does not contain %q", want)
		}
	}
}
