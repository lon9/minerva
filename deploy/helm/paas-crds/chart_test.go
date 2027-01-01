// Package paascrdschart holds the Helm chart that installs the paas.dev CRDs
// and a test that guards the invariants of that install: the chart carries
// exactly the CRDs generated into config/crd/bases (no drift), CRDs are never
// deleted with the release, and every CRD keeps exactly one storage version.
package paascrdschart

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const sourceCRDDir = "../../../config/crd/bases"

type crd struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name        string            `yaml:"name"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Versions []struct {
			Name    string `yaml:"name"`
			Served  bool   `yaml:"served"`
			Storage bool   `yaml:"storage"`
		} `yaml:"versions"`
	} `yaml:"spec"`
}

func renderRaw(t *testing.T) []map[string]any {
	t.Helper()
	cmd := exec.Command("helm", "template", "paas-crds", ".", "--namespace", "paas-system")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}
	var docs []map[string]any
	for _, doc := range strings.Split(stdout.String(), "\n---") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var m map[string]any
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(m) > 0 {
			docs = append(docs, m)
		}
	}
	return docs
}

func toCRD(t *testing.T, raw map[string]any) crd {
	t.Helper()
	b, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var c crd
	if err := yaml.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func sourceCRDs(t *testing.T) map[string]map[string]any {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(sourceCRDDir, "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no source CRDs in %s: %v", sourceCRDDir, err)
	}
	out := map[string]map[string]any{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := yaml.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out[toCRD(t, m).Metadata.Name] = m
	}
	return out
}

func TestChartCarriesExactlyTheGeneratedCRDs(t *testing.T) {
	// Arrange
	want := sourceCRDs(t)

	// Act
	got := map[string]map[string]any{}
	for _, raw := range renderRaw(t) {
		c := toCRD(t, raw)
		if c.Kind != "CustomResourceDefinition" {
			t.Fatalf("unexpected kind %q rendered", c.Kind)
		}
		got[c.Metadata.Name] = raw
	}

	// Assert
	if len(got) != len(want) {
		t.Fatalf("chart renders %d CRDs, config/crd/bases has %d; run `make generate-crds`", len(got), len(want))
	}
	for name, src := range want {
		rendered, ok := got[name]
		if !ok {
			t.Fatalf("CRD %s missing from the chart; run `make generate-crds`", name)
		}
		// The chart only adds the keep policy; everything else must match.
		stripKeep(rendered)
		if !reflect.DeepEqual(src, rendered) {
			t.Errorf("CRD %s in the chart differs from config/crd/bases; run `make generate-crds`", name)
		}
	}
}

func stripKeep(m map[string]any) {
	meta, _ := m["metadata"].(map[string]any)
	ann, _ := meta["annotations"].(map[string]any)
	delete(ann, "helm.sh/resource-policy")
}

func TestCRDsSurviveUninstall(t *testing.T) {
	for _, raw := range renderRaw(t) {
		c := toCRD(t, raw)
		if got := c.Metadata.Annotations["helm.sh/resource-policy"]; got != "keep" {
			t.Errorf("CRD %s: helm.sh/resource-policy = %q, want keep (deleting a CRD deletes every tenant object)", c.Metadata.Name, got)
		}
	}
}

func TestEveryCRDHasExactlyOneStorageVersion(t *testing.T) {
	for _, raw := range renderRaw(t) {
		c := toCRD(t, raw)
		storage := 0
		for _, v := range c.Spec.Versions {
			if v.Storage {
				storage++
			}
		}
		if storage != 1 {
			t.Errorf("CRD %s has %d storage versions, want exactly 1", c.Metadata.Name, storage)
		}
	}
}
