// Package alertmanagerbridgechart holds the Helm chart for cmd/alertmanager-bridge (OPS-04,
// ADR-0135 Decision 10) and the tests that guard its wiring: required values, secrets only by
// reference, and a listener that only the Alertmanager pod can reach.
package alertmanagerbridgechart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository":              "registry.example/minerva/alertmanager-bridge",
	"image.tag":                     "v0.0.1",
	"notificationPlatformAdminAddr": "traefik-internal.traefik.svc:8001",
	"hydra.tokenURL":                "http://hydra-public.hydra.svc:4444/oauth2/token",
	"hydra.clientID":                "alertmanager-bridge",
	"hydra.clientSecretRef.name":    "alertmanager-bridge-hydra",
	"hydra.clientSecretRef.key":     "secret",
	"token.secretRef.name":          "alertmanager-bridge-token",
}

type doc struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Replicas    *int `yaml:"replicas"`
		PodSelector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"podSelector"`
		Ingress []struct {
			From []struct {
				PodSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"podSelector"`
			} `yaml:"from"`
		} `yaml:"ingress"`
		Template struct {
			Spec struct {
				Containers []struct {
					Env []struct {
						Name      string `yaml:"name"`
						Value     string `yaml:"value"`
						ValueFrom *struct {
							SecretKeyRef *struct {
								Name string `yaml:"name"`
							} `yaml:"secretKeyRef"`
						} `yaml:"valueFrom"`
					} `yaml:"env"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func render(t *testing.T, omit string) ([]doc, error) {
	t.Helper()
	args := []string{"template", "alertmanager-bridge", "."}
	for k, v := range requiredSets {
		if k != omit {
			args = append(args, "--set", k+"="+v)
		}
	}
	var stderr bytes.Buffer
	cmd := exec.Command("helm", args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var docs []doc
	for _, part := range strings.Split(string(out), "\n---\n") {
		var d doc
		if yaml.Unmarshal([]byte(part), &d) == nil && d.Kind != "" {
			docs = append(docs, d)
		}
	}
	return docs, nil
}

func TestChart_refusesToRenderWithoutEachRequiredValue(t *testing.T) {
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			if _, err := render(t, key); err == nil {
				t.Fatalf("rendered without %s; a default would point at the wrong place", key)
			}
		})
	}
}

func TestChart_runsOneReplicaWithSecretsOnlyByReference(t *testing.T) {
	docs, err := render(t, "")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range docs {
		if d.Kind != "Deployment" {
			continue
		}
		found = true
		if d.Spec.Replicas == nil || *d.Spec.Replicas != 1 {
			t.Errorf("replicas = %v, want 1", d.Spec.Replicas)
		}
		secrets := map[string]bool{}
		for _, e := range d.Spec.Template.Spec.Containers[0].Env {
			if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
				secrets[e.Name] = true
			}
		}
		for _, name := range []string{"ALERTMANAGER_BRIDGE_HYDRA_CLIENT_SECRET", "ALERTMANAGER_BRIDGE_TOKEN"} {
			if !secrets[name] {
				t.Errorf("%s must come from a Secret reference", name)
			}
		}
	}
	if !found {
		t.Fatal("no Deployment rendered")
	}
}

func TestChart_onlyTheAlertmanagerPodCanReachTheListener(t *testing.T) {
	docs, err := render(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if d.Kind != "NetworkPolicy" {
			continue
		}
		if len(d.Spec.Ingress) != 1 || len(d.Spec.Ingress[0].From) != 1 {
			t.Fatalf("want exactly one ingress source, got %+v", d.Spec.Ingress)
		}
		if got := d.Spec.Ingress[0].From[0].PodSelector.MatchLabels["app"]; got != "alertmanager" {
			t.Errorf("ingress source app = %q, want alertmanager", got)
		}
		return
	}
	t.Fatal("no NetworkPolicy rendered: the bridge must not be open to the whole cluster")
}
