// Package caassert checks how a rendered chart hands its process a CA bundle from a ConfigMap.
package caassert

import (
	"path"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type deployment struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Env []struct {
						Name  string `yaml:"name"`
						Value string `yaml:"value"`
					} `yaml:"env"`
					VolumeMounts []struct {
						Name      string `yaml:"name"`
						MountPath string `yaml:"mountPath"`
						ReadOnly  bool   `yaml:"readOnly"`
					} `yaml:"volumeMounts"`
				} `yaml:"containers"`
				Volumes []struct {
					Name      string `yaml:"name"`
					ConfigMap *struct {
						Name  string `yaml:"name"`
						Items []any  `yaml:"items"`
					} `yaml:"configMap"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func deploymentOf(t testing.TB, rendered string) deployment {
	t.Helper()
	decoder := yaml.NewDecoder(strings.NewReader(rendered))
	for {
		var d deployment
		if err := decoder.Decode(&d); err != nil {
			t.Fatalf("no Deployment in the rendered chart: %v", err)
		}
		if d.Kind == "Deployment" {
			return d
		}
	}
}

// Mounted fails unless env names a ca.crt file on a read-only mount of the ConfigMap configMap in
// the Deployment's first container.
func Mounted(t testing.TB, rendered, env, configMap string) {
	t.Helper()
	spec := deploymentOf(t, rendered).Spec.Template.Spec
	container := spec.Containers[0]
	var file string
	for _, e := range container.Env {
		if e.Name == env {
			file = e.Value
		}
	}
	if path.Base(file) != "ca.crt" {
		t.Fatalf("%s = %q, want the path of a ca.crt file", env, file)
	}
	for _, m := range container.VolumeMounts {
		if m.MountPath != path.Dir(file) {
			continue
		}
		if !m.ReadOnly {
			t.Errorf("the CA mount %s must be read-only", m.MountPath)
		}
		for _, v := range spec.Volumes {
			if v.Name == m.Name && v.ConfigMap != nil && v.ConfigMap.Name == configMap {
				return
			}
		}
		t.Fatalf("volume %s is not the ConfigMap %s", m.Name, configMap)
	}
	t.Fatalf("nothing is mounted at %s", path.Dir(file))
}

// Absent fails if the Deployment sets env at all.
func Absent(t testing.TB, rendered, env string) {
	t.Helper()
	for _, e := range deploymentOf(t, rendered).Spec.Template.Spec.Containers[0].Env {
		if e.Name == env {
			t.Errorf("%s is set although no CA ConfigMap is named", env)
		}
	}
}
