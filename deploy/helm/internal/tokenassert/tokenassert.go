// Package tokenassert checks the tokens a rendered chart gives its process for the workload
// clusters (ADR-0147): one projected token per cluster, each with that cluster's own audience, so a
// token one cluster's apiserver receives is not accepted by another.
package tokenassert

import (
	"maps"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	mountPath  = "/var/run/secrets/minerva-workload"
	volumeName = "workload-token"
	prefix     = "minerva-workload-api"
)

type deployment struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					VolumeMounts []struct {
						Name      string `yaml:"name"`
						MountPath string `yaml:"mountPath"`
						ReadOnly  bool   `yaml:"readOnly"`
					} `yaml:"volumeMounts"`
				} `yaml:"containers"`
				Volumes []struct {
					Name      string `yaml:"name"`
					Projected *struct {
						Sources []struct {
							ServiceAccountToken *struct {
								Audience          string `yaml:"audience"`
								ExpirationSeconds int    `yaml:"expirationSeconds"`
								Path              string `yaml:"path"`
							} `yaml:"serviceAccountToken"`
						} `yaml:"sources"`
					} `yaml:"projected"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

type tokens struct {
	audienceByPath map[string]string
	volumes        int
	readOnlyMounts int
}

func tokensOf(t testing.TB, rendered string) tokens {
	t.Helper()
	got := tokens{audienceByPath: map[string]string{}}
	decoder := yaml.NewDecoder(strings.NewReader(rendered))
	for {
		var d deployment
		if err := decoder.Decode(&d); err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("decode the rendered chart: %v", err)
			}
			return got
		}
		if d.Kind != "Deployment" {
			continue
		}
		for _, v := range d.Spec.Template.Spec.Volumes {
			if v.Name != volumeName {
				continue
			}
			got.volumes++
			if v.Projected == nil {
				t.Fatalf("volume %s is not projected", volumeName)
			}
			for _, s := range v.Projected.Sources {
				if s.ServiceAccountToken == nil {
					t.Fatalf("volume %s has a source that is not a ServiceAccount token", volumeName)
				}
				if s.ServiceAccountToken.ExpirationSeconds <= 0 {
					t.Errorf("token %s has no expiration", s.ServiceAccountToken.Path)
				}
				got.audienceByPath[s.ServiceAccountToken.Path] = s.ServiceAccountToken.Audience
			}
		}
		for _, c := range d.Spec.Template.Spec.Containers {
			for _, m := range c.VolumeMounts {
				if m.Name == volumeName && m.MountPath == mountPath && m.ReadOnly {
					got.readOnlyMounts++
				}
			}
		}
	}
}

// PerCluster renders a chart with render, starting from base (the values the chart requires), and
// fails unless each workload cluster of kubeClusters.tokenClusterIDs gets its own audience at
// <mount>/<cluster>/token. "default" is the Platform's own cluster and gets no token.
func PerCluster(t *testing.T, base map[string]string, render func(map[string]string) (string, error)) {
	t.Helper()
	with := func(extra map[string]string) tokens {
		sets := maps.Clone(base)
		maps.Copy(sets, extra)
		out, err := render(sets)
		if err != nil {
			t.Fatalf("helm template: %v\n%s", err, out)
		}
		return tokensOf(t, out)
	}
	files := map[string]string{
		"kubeClusters.secretName":         "kube-clusters",
		"kubeClusters.tokenClusterIDs[0]": "default",
		"kubeClusters.tokenClusterIDs[1]": "w1",
		"kubeClusters.tokenClusterIDs[2]": "w2",
	}

	t.Run("each cluster has its own audience and path", func(t *testing.T) {
		sets := maps.Clone(files)
		sets["kubeClusters.tokenAudiencePrefix"] = prefix

		got := with(sets)

		want := map[string]string{"w1/token": prefix + "-w1", "w2/token": prefix + "-w2"}
		if !maps.Equal(got.audienceByPath, want) {
			t.Errorf("tokens (path: audience) = %v, want %v", got.audienceByPath, want)
		}
		if got.volumes != 1 || got.readOnlyMounts != 1 {
			t.Errorf("%d token volumes and %d read-only mounts at %s, want 1 and 1", got.volumes, got.readOnlyMounts, mountPath)
		}
	})
	t.Run("no prefix mounts no token", func(t *testing.T) {
		if got := with(files); got.volumes != 0 || got.readOnlyMounts != 0 {
			t.Errorf("got %d volumes and %d mounts, want none", got.volumes, got.readOnlyMounts)
		}
	})
	t.Run("the Platform's own cluster alone mounts no token", func(t *testing.T) {
		got := with(map[string]string{
			"kubeClusters.secretName":          "kube-clusters",
			"kubeClusters.tokenClusterIDs[0]":  "default",
			"kubeClusters.tokenAudiencePrefix": prefix,
		})
		if got.volumes != 0 || got.readOnlyMounts != 0 {
			t.Errorf("got %d volumes and %d mounts, want none", got.volumes, got.readOnlyMounts)
		}
	})
}
