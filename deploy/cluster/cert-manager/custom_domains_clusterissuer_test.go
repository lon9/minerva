package certmanager

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The custom-domain issuer (ADR-0105) is separate from the wildcard one: it
// issues per-domain certificates over HTTP-01, answered through Traefik's
// kubernetesIngress provider, so every field below is a result of spike S1.

type clusterIssuer struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		ACME struct {
			Email               string                `yaml:"email"`
			PrivateKeySecretRef struct{ Name string } `yaml:"privateKeySecretRef"`
			Solvers             []struct {
				DNS01  any `yaml:"dns01"`
				HTTP01 struct {
					Ingress struct {
						IngressClassName string `yaml:"ingressClassName"`
						ServiceType      string `yaml:"serviceType"`
						IngressTemplate  struct {
							Metadata struct {
								Annotations map[string]string `yaml:"annotations"`
							} `yaml:"metadata"`
						} `yaml:"ingressTemplate"`
					} `yaml:"ingress"`
				} `yaml:"http01"`
			} `yaml:"solvers"`
		} `yaml:"acme"`
	} `yaml:"spec"`
}

func loadCustomDomainsIssuer(t *testing.T) clusterIssuer {
	t.Helper()
	data, err := os.ReadFile("custom-domains-clusterissuer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var c clusterIssuer
	if err := yaml.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCustomDomainsIssuer_IsItsOwnClusterIssuerWithItsOwnAccountKey(t *testing.T) {
	c := loadCustomDomainsIssuer(t)
	if c.Kind != "ClusterIssuer" || c.Metadata.Name != "custom-domains-acme-http01" {
		t.Fatalf("object = %s %q, want ClusterIssuer custom-domains-acme-http01", c.Kind, c.Metadata.Name)
	}
	if got := c.Spec.ACME.PrivateKeySecretRef.Name; got == "" || got == "apps-acme-account-key" {
		t.Errorf("privateKeySecretRef = %q, want an account key distinct from the wildcard issuer's", got)
	}
	if !strings.HasPrefix(c.Spec.ACME.Email, "__ACME_EMAIL__") {
		t.Errorf("email = %q, want the __ACME_EMAIL__ placeholder (left to the infra owner)", c.Spec.ACME.Email)
	}
}

func TestCustomDomainsIssuer_SolvesHTTP01OnlyViaTheAcmeSolverIngressOnPlainHTTP(t *testing.T) {
	c := loadCustomDomainsIssuer(t)
	if len(c.Spec.ACME.Solvers) != 1 {
		t.Fatalf("solvers = %d, want exactly 1", len(c.Spec.ACME.Solvers))
	}
	s := c.Spec.ACME.Solvers[0]
	if s.DNS01 != nil {
		t.Error("custom domains cannot use DNS-01 (the customer owns the zone)")
	}
	ing := s.HTTP01.Ingress
	if ing.IngressClassName != "acme-solver" {
		t.Errorf("ingressClassName = %q, want acme-solver (the only class Traefik's kubernetesIngress provider watches)", ing.IngressClassName)
	}
	if ing.ServiceType != "ClusterIP" {
		t.Errorf("serviceType = %q, want ClusterIP", ing.ServiceType)
	}
	// Without this the challenge path would also appear on apps (443) and the
	// control plane's web entryPoint.
	if got := ing.IngressTemplate.Metadata.Annotations["traefik.ingress.kubernetes.io/router.entrypoints"]; got != "appshttp" {
		t.Errorf("router.entrypoints annotation = %q, want appshttp", got)
	}
}

func TestCertManagerValues_SolverPodsRunUnderGVisor(t *testing.T) {
	data, err := os.ReadFile("values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		CRDs struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"crds"`
		ExtraArgs []string `yaml:"extraArgs"`
	}
	if err := yaml.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	// The Environment Namespace admits only gVisor Pods (ADR-0081) and the
	// Issuer's podTemplate cannot set runtimeClassName.
	found := false
	for _, a := range v.ExtraArgs {
		found = found || a == "--acme-http01-solver-runtime-class-name=gvisor"
	}
	if !found {
		t.Errorf("extraArgs = %v, want --acme-http01-solver-runtime-class-name=gvisor", v.ExtraArgs)
	}
	if !v.CRDs.Enabled {
		t.Error("crds.enabled = false, want true")
	}
}
